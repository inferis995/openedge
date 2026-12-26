package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

type sunspecBroker []string

func (b *sunspecBroker) Publish(topic string, payload interface{}) error {
	switch payload.(type) {
	case string, []byte: // what the client of the broker takes
		*b = append(*b, fmt.Sprintf("%s %s", topic, payload))
		return nil
	}
	return fmt.Errorf("a message cannot be a %T", payload)
}

func (b *sunspecBroker) PublishWithQoS(topic string, payload interface{}, _ byte, _ bool) error {
	return b.Publish(topic, payload)
}

//nolint:gocyclo // one scenario against Postgres, step by step
func TestSunSpecImport(t *testing.T) {
	db := dbtest.Open(t)
	exec := func(q string, args ...interface{}) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO organizations (id, name) VALUES (71, 'Org'), (72, 'Other');
		INSERT INTO sites (id, org_id, name) VALUES (71, 71, 'Site');
		INSERT INTO areas (id, site_id, name) VALUES (71, 71, 'Area');
		INSERT INTO gateways (id, area_id, name, driver_type, connection_config) VALUES (71, 71, 'Inverter', 'MODBUS_TCP', '{}'), (72, 71, 'PLC', 'S7', '{}')`)
	var broker sunspecBroker
	h := NewSunSpecHandler(db, &broker)
	call := func(org, gateway int, body string) (int, map[string]interface{}) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(body))
		c.Request.Header.Set("User-Agent", "openedge-cli/1")
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(gateway)}}
		c.Set(middleware.UserKey, jwt.MapClaims{"role": "admin", "org_id": float64(org), "username": "anna"})
		c.Set(middleware.ContextKeyOrganizationID, org)
		h.Import(c)
		var out map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v", w.Body, err)
		}
		return w.Code, out
	}
	want := func(what string, body string, created, skipped, errs int) {
		t.Helper()
		code, out := call(71, 71, body)
		list, _ := out["errors"].([]interface{})
		if code != http.StatusOK || out["created"] != float64(created) || out["skipped"] != float64(skipped) || list == nil || len(list) != errs {
			t.Errorf("%s: %d %v; want %d created, %d skipped, %d errors", what, code, out, created, skipped, errs)
		}
	}

	if code, _ := call(71, 71, `{"models":[103]}`); code != http.StatusConflict {
		t.Errorf("before the discovery: %d", code)
	}
	for _, c := range []struct{ org, gateway, status int }{{72, 71, 404}, {71, 72, 400}, {71, 999, 404}} {
		if code, out := call(c.org, c.gateway, `{"models":[103]}`); code != c.status {
			t.Errorf("gateway %d as organization %d: %d %v", c.gateway, c.org, code, out)
		}
	}

	// A model 103 at register 40070: 40000 W with a scale factor of 1 (60000
	// is a power beyond the range of an INT), an energy of 3 GWh, 50.01 Hz.
	inverter := make([]int64, 50)
	for i := range inverter {
		inverter[i] = 0x8000 // of an int16: not there
	}
	for i, v := range map[int]int64{0: 60000, 4: 0xFFFE, 8: 0xFFFF, 9: 0xFFFF, 10: 0xFFFF, 11: 0, 12: 4000, 13: 1, 14: 5001, 15: 0xFFFE,
		22: 3000000000 >> 16, 23: 3000000000 & 0xFFFF, 24: 0, 27: 0xFFFF, 28: 0, 36: 4} {
		inverter[i] = v
	}
	exec(`INSERT INTO sunspec_models (gateway_id, address, model_id, length, registers) VALUES (71, 40070, 103, 50, $1)`, pq.Array(inverter))

	want("nothing that is there", `{"models":[203],"points":[{"model":103,"point":"XYZ"}]}`, 0, 0, 2)
	want("a model", `{"models":[103],"prefix":"inv","historize":false}`, 5, 8, 0)
	want("the same again", `{"models":[103],"prefix":"inv"}`, 0, 13, 0)
	want("a name that is taken", `{"points":[{"model":103,"point":"StVnd","name":"INV_103_W"}]}`, 0, 0, 1)
	// One that cannot be saved does not take the others with it.
	exec(`DELETE FROM tags WHERE code = '440109'`)
	want("a good one after a bad one", `{"points":[{"model":103,"point":"StVnd","name":"inv_103_w"},{"model":103,"point":"St"}]}`, 1, 0, 1)
	if want := []string{"sys/command/reload/71 reload", "sys/command/reload/71 reload"}; !reflect.DeepEqual([]string(broker), want) {
		t.Errorf("published %q, want %q", broker, want)
	}

	tags, err := tagstore.List(t.Context(), db, `WHERE t.gateway_id = 71 ORDER BY t.code`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*models.Tag{}
	for i := range tags {
		got[tags[i].Alias] = &tags[i]
	}
	for _, c := range []struct {
		alias, code, dataType, unit string
		raw, want                   float64
	}{
		// The gateway counts from 1: register 40072 is 440073.
		{"inv_103_a", "440073", "UINT", "A", 60000, 600},
		{"inv_103_w", "440085", "INT", "W", 4000, 40000},
		{"inv_103_hz", "440087", "UINT", "Hz", 5001, 50.01},
		{"inv_103_wh", "440095", "UDINT", "Wh", 3000000000, 3000000000},
		{"sunspec_103_st", "440109", "UINT", "", 4, 4},
	} {
		tag := got[c.alias]
		if tag == nil {
			t.Errorf("%s was not made: %v", c.alias, tags)
			continue
		}
		cfg := scaling.FromTag(tag)
		value, _ := models.Number(scaling.Convert(c.raw, &cfg).Value)
		if tag.Code != c.code || tag.DataType != c.dataType || tag.EuUnit != c.unit || value < c.want*0.999999 || value > c.want*1.000001 {
			t.Errorf("%s: %+v; a raw %v is %v, want %v", c.alias, tag, c.raw, value, c.want)
		}
	}
	if tag := got["inv_103_w"]; tag != nil && (tag.Historize || tag.WriteAccess != models.WriteAccessNone) {
		t.Errorf("%+v", tag)
	}
	var user, source string
	if err := db.QueryRowContext(t.Context(), `SELECT username, source FROM tag_revisions WHERE tag_id = $1 ORDER BY id LIMIT 1`, got["inv_103_w"].ID).Scan(&user, &source); err != nil || user != "anna" || source != "cli" {
		t.Errorf("the history says %q, %q, %v", user, source, err)
	}
}
