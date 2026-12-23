package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/qms/qmstest"
)

// lotsFix: bob is a quality manager, carla an operator, alice the administrator.
type lotsFix struct {
	t  *testing.T
	db *sql.DB
	h  *MESHandler
}

const (
	alice = 1
	bob   = 2
	carla = 3
)

func newLotsFix(t *testing.T) *lotsFix {
	db := qmstest.Open(t)
	f := &lotsFix{t: t, db: db, h: &MESHandler{Store: &mes.Store{DB: db}}}
	f.exec(`CREATE TABLE audit_logs (id BIGSERIAL PRIMARY KEY, user_id INT, username TEXT, action TEXT, ip_address TEXT, user_agent TEXT,
		details JSONB, success BOOLEAN, org_id INT, created_at TIMESTAMPTZ DEFAULT NOW())`)
	f.exec(`INSERT INTO mes_user_roles (org_id, user_id, role) VALUES (1, 2, 'quality_manager')`)
	return f
}

func (f *lotsFix) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.db.ExecContext(context.Background(), q, args...); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
}

// call is one request of a user of organization 1, answered in out.
func (f *lotsFix) call(h gin.HandlerFunc, user int, id int64, body map[string]any) (code int, out map[string]any) {
	f.t.Helper()
	gin.SetMode(gin.TestMode)
	b, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodPut, "/", bytes.NewReader(b))
	c.Request.Header.Set("Content-Type", "application/json")
	if id != 0 {
		c.Params = gs1ID(id)
	}
	role := "user"
	if user == alice {
		role = "admin"
	}
	c.Set(middleware.UserKey, jwt.MapClaims{"role": role, "org_id": 1.0, "user_id": float64(user)})
	c.Set(middleware.ContextKeyOrganizationID, 1)
	h(c)
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return c.Writer.Status(), out
}

func (f *lotsFix) lot(code, status string) int64 {
	f.t.Helper()
	l, err := f.h.Store.SaveLot(context.Background(), 1, 0, &mes.Lot{Code: code, Status: status, Quantity: 10})
	if err != nil {
		f.t.Fatal(err)
	}
	return l.ID
}

// audited waits for the audit trail, written after the answer.
func (f *lotsFix) audited(want int, where string) {
	f.t.Helper()
	n := 0
	for range 40 {
		if err := f.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE `+where).Scan(&n); err != nil {
			f.t.Fatal(err)
		}
		if n == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	f.t.Errorf("%d in the audit trail, want %d: %s", n, want, where)
}

func (f *lotsFix) status(id int64) string {
	f.t.Helper()
	l, err := f.h.Store.GetLot(context.Background(), 1, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return l.Status
}

// Anybody holds a lot; only quality gives it back to production.
func TestOnlyQualityReleasesALot(t *testing.T) {
	f := newLotsFix(t)
	id := f.lot("L", "available")
	put := func(user int, status string) (int, map[string]any) {
		return f.call(f.h.SaveLot, user, id, map[string]any{"code": "L", "quantity": 10, "status": status})
	}
	if code, _ := put(carla, "quarantine"); code != http.StatusOK {
		t.Fatalf("an operator holds a lot: %d", code)
	}
	for _, status := range []string{"released", "available", "consumed"} {
		if code, out := put(carla, status); code != http.StatusForbidden || out["code"] != "quality_role" {
			t.Errorf("an operator takes it out as %s: %d %v", status, code, out)
		}
	}
	// Nor by another way: from one hold to another (closing a
	// non-conformity releases a quarantine), or under another code.
	for _, change := range []map[string]any{{"status": "blocked"}, {"code": "L-old"}, {"quantity": 50}, {"item": "ALTRO"},
		{"expiry_date": "2030-01-01"}} {
		if code, out := f.call(f.h.SaveLot, carla, id, change); code != http.StatusForbidden || out["code"] != "quality_role" {
			t.Errorf("an operator changes a held lot: %v: %d %v", change, code, out)
		}
	}
	// Its notes stay theirs to correct.
	if code, out := f.call(f.h.SaveLot, carla, id, map[string]any{"code": "L", "quantity": 10, "notes": "riga 2"}); code != http.StatusOK ||
		out["status"] != "quarantine" || out["notes"] != "riga 2" {
		t.Errorf("an operator corrects the notes: %d %v", code, out)
	}
	if code, _ := put(bob, "released"); code != http.StatusOK || f.status(id) != "released" {
		t.Errorf("a quality manager releases it: %d %s", code, f.status(id))
	}
	_, _ = put(bob, "blocked")
	if code, _ := put(alice, "available"); code != http.StatusOK {
		t.Errorf("an administrator releases it: %d", code)
	}
	f.audited(1, `action = 'mes.lot.save' AND details->>'from' = 'quarantine' AND details->>'to' = 'released'`)
}

// Once a lot has expired its date is for quality to move: with it goes
// the check on what is consumed. Who changed what is in the audit trail.
func TestOnlyQualityPostponesAnExpiredLot(t *testing.T) {
	f := newLotsFix(t)
	id := f.lot("E", "available")
	expiry := func(user int, date string) int {
		code, _ := f.call(f.h.SaveLot, user, id, map[string]any{"expiry_date": date})
		return code
	}
	future := time.Now().AddDate(1, 0, 0).Format("2006-01-02")
	if code := expiry(carla, "2026-01-31"); code != http.StatusOK {
		t.Fatalf("an operator sets the date: %d", code)
	}
	for _, date := range []string{"", future} {
		if code := expiry(carla, date); code != http.StatusForbidden {
			t.Errorf("an operator moves the date of an expired lot to %q: %d", date, code)
		}
	}
	if code, _ := f.call(f.h.SaveLot, carla, id, map[string]any{"code": "E-old"}); code != http.StatusForbidden {
		t.Errorf("an operator gives its code to another lot: %d", code)
	}
	if code := expiry(carla, "2026-01-30"); code != http.StatusOK {
		t.Errorf("an operator brings it forward: %d", code)
	}
	if code, _ := f.call(f.h.SaveLot, carla, id, map[string]any{"status": "quarantine"}); code != http.StatusOK {
		t.Errorf("an operator holds it: %d", code)
	}
	if code := expiry(bob, future); code != http.StatusOK {
		t.Errorf("quality postpones it: %d", code)
	}
	if code, _ := f.call(f.h.SaveLot, bob, id, map[string]any{"quantity": 7, "code": "E2"}); code != http.StatusOK {
		t.Errorf("quality corrects it: %d", code)
	}
	f.audited(1, `action = 'mes.lot.save' AND details->'expiry_date'->>0 = '2026-01-30' AND details->'expiry_date'->>1 = '`+future+`'`)
	f.audited(1, `action = 'mes.lot.save' AND details->'quantity' = '[10, 7]' AND details->'code' = '"E2"' AND details->>'was' = 'E'`)
	if code, _ := f.call(f.h.DeleteLot, alice, id, nil); code != http.StatusNoContent {
		t.Errorf("deleted: %d", code)
	}
	f.audited(1, `action = 'mes.lot.delete' AND details->>'code' = 'E2' AND details ? 'links'`)
}

// A lot an open non-conformity holds leaves with its disposition.
func TestALotOfAnOpenNCStays(t *testing.T) {
	f := newLotsFix(t)
	id := f.lot("L", "quarantine")
	f.exec(`INSERT INTO quality_nc (org_id, number, title, source, lot_id) VALUES (1, 'NC-7', 'x', 'internal', $1)`, id)
	body := map[string]any{"code": "L", "status": "released"}
	code, out := f.call(f.h.SaveLot, bob, id, body)
	if code != http.StatusConflict || out["code"] != "lot_in_nc" || !strings.Contains(out["error"].(string), "NC-7") {
		t.Errorf("released around its NC: %d %v", code, out)
	}
	// The module off: nobody could close that NC.
	f.exec(`INSERT INTO organization_modules VALUES (1, 'quality_nc', false)`)
	if code, out = f.call(f.h.SaveLot, bob, id, body); code != http.StatusOK {
		t.Errorf("quality_nc off: %d %v", code, out)
	}
	f.exec(`DELETE FROM organization_modules`)
	f.exec(`UPDATE lots SET status = 'quarantine'`)
	f.exec(`UPDATE quality_nc SET status = 'closed'`)
	if code, out = f.call(f.h.SaveLot, bob, id, body); code != http.StatusOK {
		t.Errorf("its NC closed: %d %v", code, out)
	}
}

func TestConsumptionOfAHeldLot(t *testing.T) {
	f := newLotsFix(t)
	id := f.lot("L", "quarantine")
	order := "O"
	o, err := f.h.Store.CreateOrder(context.Background(), 1, &mes.OrderInput{Code: &order}, "t", "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"kind": "consumed", "order_id": o.ID, "lot_id": id, "quantity": 1, "override": "deroga 12"}
	if code, out := f.call(f.h.AddLink, carla, 0, body); code != http.StatusConflict || out["code"] != mes.LotNotAvailable {
		t.Errorf("an operator overrides: %d %v", code, out)
	}
	code, out := f.call(f.h.AddLink, bob, 0, body)
	if code != http.StatusCreated || out["override"] != "deroga 12" {
		t.Fatalf("a quality manager overrides: %d %v", code, out)
	}
	if code, _ = f.call(f.h.DeleteLink, alice, int64(out["id"].(float64)), nil); code != http.StatusNoContent {
		t.Errorf("the link removed: %d", code)
	}
	f.audited(1, `action = 'mes.lot.consumed' AND details->>'override' = 'deroga 12'`)
	f.audited(1, `action = 'mes.lot.link_delete' AND details->>'lot' = 'L' AND details->>'order' = 'O'`)
	if code, out = f.call(f.h.AddLink, carla, 0, map[string]any{"kind": "consumed", "order_id": o.ID, "lot_code": "NEW"}); code != http.StatusBadRequest ||
		out["code"] != mes.LotUnknown {
		t.Errorf("a code nobody received: %d %v", code, out)
	}
}
