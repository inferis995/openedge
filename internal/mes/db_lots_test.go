package mes

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/db"
)

func conflictCode(err error) string {
	var c *ConflictError
	if errors.As(err, &c) {
		return c.Code
	}
	return ""
}

func lotOrder(t *testing.T, st *Store, code string) int64 {
	t.Helper()
	o, err := st.CreateOrder(context.Background(), 1, &OrderInput{Code: strp(code)}, "t", "", 0, "")
	must(t, err)
	return o.ID
}

// A lot changed without naming its state or kind keeps them: correcting the
// notes of a lot in quarantine does not release it.
func TestLotKeepsTheStateNotGiven(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	l, err := st.SaveLot(ctx, 1, 0, &Lot{Code: "Q-1", Kind: "finished", Status: "quarantine", Quantity: 5})
	must(t, err)
	l, err = st.SaveLot(ctx, 1, l.ID, &Lot{Code: "Q-1", Quantity: 5, Notes: "ricontato"})
	must(t, err)
	if l.Status != "quarantine" || l.Kind != "finished" || l.Notes != "ricontato" {
		t.Errorf("after a change of the notes: %s %s %q", l.Status, l.Kind, l.Notes)
	}
	// Moved meanwhile by somebody else: a writer who saw another state is told.
	_, err = st.SaveLot(ctx, 1, l.ID, &Lot{Code: "Q-1", Status: "released", SeenStatus: "available"})
	if conflictCode(err) != LotMoved {
		t.Errorf("a state changed from one it no longer has: %v", err)
	}
}

// What may go into an order: material that is there, not held, not expired.
func TestConsumptionChecksTheLot(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	st.Now = func() time.Time { return time.Date(2026, 12, 7, 12, 0, 0, 0, time.Local) }
	order := lotOrder(t, st, "C")
	lot := func(l *Lot) *Lot {
		t.Helper()
		l, err := st.SaveLot(ctx, 1, 0, l)
		must(t, err)
		return l
	}
	use := func(l *Lot, q float64, uom string) error {
		_, err := st.AddLink(ctx, 1, &LinkInput{Kind: LinkConsumed, OrderID: order, LotID: l.ID, Quantity: q, UOM: uom}, "op")
		return err
	}
	for _, status := range []string{"quarantine", "blocked", "consumed"} {
		if err := use(lot(&Lot{Code: status, Status: status, Quantity: 10}), 1, ""); conflictCode(err) != LotNotAvailable {
			t.Errorf("a lot %s: %v", status, err)
		}
	}
	if err := use(lot(&Lot{Code: "exp", ExpiryDate: strp("2026-12-06")}), 1, ""); conflictCode(err) != LotExpired {
		t.Errorf("a lot expired yesterday: %v", err)
	}
	must(t, use(lot(&Lot{Code: "today", ExpiryDate: strp("2026-12-07")}), 1, ""))
	five := lot(&Lot{Code: "five", Quantity: 5, UOM: "kg"})
	must(t, use(five, 3, "kg"))
	if err := use(five, 2.5, ""); conflictCode(err) != LotShort {
		t.Errorf("5.5 out of 5: %v", err)
	}
	must(t, use(five, 2, ""))
	// Nothing to compare: a lot without a quantity, another unit.
	must(t, use(lot(&Lot{Code: "unknown", UOM: "kg"}), 1000, "kg"))
	must(t, use(lot(&Lot{Code: "rolls", Quantity: 2, UOM: "rotoli"}), 300, "m"))
	var n int
	must(t, conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM lot_links`).Scan(&n))
	if n != 5 {
		t.Errorf("%d consumptions recorded, want the 5 accepted", n)
	}
	// The states the quality module adds.
	for _, status := range []string{"scrapped", "returned"} {
		if err := consumable(&Lot{Status: status}, 1, 10, "2026-12-07"); conflictCode(err) != LotNotAvailable {
			t.Errorf("a lot %s: %v", status, err)
		}
	}
	// Producing into a lot held or finished is not consuming it.
	_, err := st.AddLink(ctx, 1, &LinkInput{Kind: LinkProduced, OrderID: order, LotCode: "quarantine", Quantity: 1}, "op")
	must(t, err)
}

// Quality may use a lot the check refuses, saying why; nobody else.
func TestConsumptionOverride(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	order := lotOrder(t, st, "O")
	l, err := st.SaveLot(ctx, 1, 0, &Lot{Code: "Q", Status: "quarantine", Quantity: 5})
	must(t, err)
	in := LinkInput{Kind: LinkConsumed, OrderID: order, LotID: l.ID, Quantity: 1, Override: "deroga 12"}
	if _, err = st.AddLink(ctx, 1, &in, "op"); conflictCode(err) != LotNotAvailable {
		t.Errorf("an operator's override: %v", err)
	}
	in.Quality = true
	v, err := st.AddLink(ctx, 1, &in, "qa")
	must(t, err)
	if v.Override != "deroga 12" {
		t.Errorf("the reason is not kept: %+v", v)
	}
	in.Override = " "
	if _, err = st.AddLink(ctx, 1, &in, "qa"); conflictCode(err) != LotNotAvailable {
		t.Errorf("quality without a reason: %v", err)
	}
	// Not needed, not recorded.
	ok, err := st.SaveLot(ctx, 1, 0, &Lot{Code: "OK"})
	must(t, err)
	v, err = st.AddLink(ctx, 1, &LinkInput{Kind: LinkConsumed, OrderID: order, LotID: ok.ID, Quantity: 1, Override: "x", Quality: true}, "qa")
	must(t, err)
	if v.Override != "" {
		t.Errorf("an override nobody needed: %q", v.Override)
	}
}

// Two consumptions at the same moment do not take the same material twice.
func TestConsumptionsTogetherStayInTheLot(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	order := lotOrder(t, st, "T")
	l, err := st.SaveLot(ctx, 1, 0, &Lot{Code: "L", Quantity: 5})
	must(t, err)
	err = whileUncommitted(t, conn, func(tx *sql.Tx) error {
		_, failed := st.link(ctx, tx, 1, &LinkInput{Kind: LinkConsumed, OrderID: order, Quantity: 4}, l.ID, "2026-12-07", "op")
		return failed
	}, func() error {
		_, failed := st.AddLink(ctx, 1, &LinkInput{Kind: LinkConsumed, OrderID: order, LotID: l.ID, Quantity: 4}, "op")
		return failed
	})
	if conflictCode(err) != LotShort {
		t.Errorf("4 and 4 out of 5: %v", err)
	}
}

// A code nobody received is a typing mistake, not a new material: it is
// made only when asked. What an order produces is new by nature.
func TestConsumptionOfAnUnknownLot(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	order := lotOrder(t, st, "U")
	in := LinkInput{Kind: LinkConsumed, OrderID: order, LotCode: "RAW-1", Quantity: 10}
	var v *ValidationError
	if _, err := st.AddLink(ctx, 1, &in, "op"); !errors.As(err, &v) || v.Code != LotUnknown {
		t.Errorf("a lot nobody received: %v", err)
	}
	if _, err := st.LotByCode(ctx, 1, "RAW-1"); err != ErrNotFound {
		t.Errorf("the lot was made: %v", err)
	}
	in.CreateLot = true
	for i := 0; i < 2; i++ {
		// What was consumed first is not what the lot holds.
		_, err := st.AddLink(ctx, 1, &in, "op")
		must(t, err)
	}
	l, err := st.LotByCode(ctx, 1, "RAW-1")
	if err != nil || l.Quantity != 0 || l.Kind != "raw" {
		t.Errorf("the lot made on request: %+v %v", l, err)
	}
	// Said, what it holds is checked.
	in.LotCode, in.LotQuantity = "RAW-2", 15
	_, err = st.AddLink(ctx, 1, &in, "op")
	must(t, err)
	if _, err = st.AddLink(ctx, 1, &in, "op"); conflictCode(err) != LotShort {
		t.Errorf("10 and 10 out of 15: %v", err)
	}
	in.LotCode, in.LotQuantity = "RAW-3", 5
	if _, err = st.AddLink(ctx, 1, &in, "op"); !IsValidation(err) {
		t.Errorf("10 out of a new lot of 5: %v", err)
	}
	if _, err = st.LotByCode(ctx, 1, "RAW-3"); err != ErrNotFound {
		t.Errorf("a lot made by a refused consumption: %v", err)
	}
}

// A lot an order fills in several times holds all of it.
func TestProducedLotAddsUp(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	order := lotOrder(t, st, "P")
	for _, q := range []float64{38, 20} {
		_, err := st.AddLink(ctx, 1, &LinkInput{Kind: LinkProduced, OrderID: order, LotCode: "FIN", Quantity: q}, "op")
		must(t, err)
	}
	if l, _ := st.LotByCode(ctx, 1, "FIN"); l.Quantity != 58 {
		t.Errorf("38 and 20 produced: %v", l.Quantity)
	}
	// Registered beforehand with what is expected: not doubled.
	_, err := st.SaveLot(ctx, 1, 0, &Lot{Code: "PLAN", Quantity: 100})
	must(t, err)
	_, err = st.AddLink(ctx, 1, &LinkInput{Kind: LinkProduced, OrderID: order, LotCode: "PLAN", Quantity: 100}, "op")
	must(t, err)
	if l, _ := st.LotByCode(ctx, 1, "PLAN"); l.Quantity != 100 {
		t.Errorf("100 expected and 100 produced: %v", l.Quantity)
	}
}

// What quality scrapped does not come back with the next pieces, and a
// quantity recorded by mistake leaves with its link.
func TestProducedLotKeepsWhatLeftIt(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	order := lotOrder(t, st, "P")
	produce := func(q float64) *LotLinkView {
		t.Helper()
		v, err := st.AddLink(ctx, 1, &LinkInput{Kind: LinkProduced, OrderID: order, LotCode: "FIN", Quantity: q}, "op")
		must(t, err)
		return v
	}
	has := func(when string, want float64) *Lot {
		t.Helper()
		l, err := st.LotByCode(ctx, 1, "FIN")
		must(t, err)
		if l.Quantity != want {
			t.Errorf("%s: %v, want %v", when, l.Quantity, want)
		}
		return l
	}
	produce(200)
	l := has("200 produced", 200)
	l.Quantity = 160
	_, err := st.SaveLot(ctx, 1, l.ID, l)
	must(t, err)
	produce(10)
	has("40 scrapped, 10 more produced", 170)
	wrong := produce(380)
	has("380 typed for 38", 550)
	_, err = st.DeleteLink(ctx, 1, wrong.ID)
	must(t, err)
	has("the wrong link removed", 170)
	produce(38)
	has("38 produced", 208)
}

// A change names what it changes: the rest stays as it is, also when it
// was written by somebody else since the page was read.
func TestLotChangeKeepsWhatItDoesNotName(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	l, err := st.SaveLot(ctx, 1, 0, &Lot{Code: "L", Item: "ACC", Quantity: 38, UOM: "kg", Supplier: "S", Notes: "n"})
	must(t, err)
	change := func(body string) (*Lot, *Lot, error) {
		t.Helper()
		in, perr := ParseLotChange([]byte(body))
		must(t, perr)
		return st.ChangeLot(ctx, 1, l.ID, in, true)
	}
	got, was, err := change(`{"status":"quarantine","quantity":null}`)
	must(t, err)
	if got.Code != "L" || got.Item != "ACC" || got.Quantity != 38 || got.UOM != "kg" || got.Supplier != "S" || got.Notes != "n" ||
		got.Status != "quarantine" || was.Status != "available" {
		t.Errorf("only the state named: %+v (it was %+v)", got, was)
	}
	got, _, err = change(`{"quantity":0,"notes":""}`)
	must(t, err)
	if got.Quantity != 0 || got.Notes != "" || got.Status != "quarantine" {
		t.Errorf("emptied: %+v", got)
	}
	// The state the page showed is not the lot's any more.
	if _, _, err = change(`{"status":"released","seen_status":"available"}`); conflictCode(err) != LotMoved {
		t.Errorf("released from a page that showed it available: %v", err)
	}
	if _, err = ParseLotChange([]byte(`{"quantity":"x"}`)); err == nil {
		t.Error("a quantity that is no number")
	}
}

// What a lot holds as productions are recorded and removed, and its
// quantity corrected by a person: what it was registered with is filled
// first, the rest adds to it and leaves with its movement.
func TestLotQuantityFollowsItsProductions(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	for i, c := range []struct {
		name       string
		registered float64 // -1: made on the way
		steps      string  // +q produced, -n the n-th production removed, =q corrected
		want       []float64
	}{
		{"counted again, there was more", -1, "+100 =130 +20", []float64{100, 130, 150}},
		{"counted again, some is missing", -1, "+100 =90 +20", []float64{100, 90, 110}},
		{"600 typed for 60, more made before it is removed", 100, "+600 +50 -1 +60", []float64{600, 650, 100, 110}},
		{"the first of two removed", 100, "+60 +60 -1", []float64{100, 120, 100}},
		{"all removed", 100, "+60 +60 -1 -2", []float64{100, 120, 100, 100}},
		{"more registered while it is filled", 100, "+40 =120 +80 +10", []float64{100, 120, 120, 130}},
		{"less registered while it is filled", 100, "+40 =30 +10", []float64{100, 30, 40}},
		{"registered with none, then filled", 0, "+100 +50 -1", []float64{100, 150, 50}},
		{"nobody knows how much there is any more", -1, "+100 =0 +20 -1 =50 +5", []float64{100, 0, 0, 0, 50, 55}},
		{"unknown, then all removed", -1, "+100 =0 -1 +20", []float64{100, 0, 0, 20}},
	} {
		order := lotOrder(t, st, "O"+strconv.Itoa(i))
		code := "L" + strconv.Itoa(i)
		if c.registered >= 0 {
			_, err := st.SaveLot(ctx, 1, 0, &Lot{Code: code, Quantity: c.registered})
			must(t, err)
		}
		var made []int64
		for n, step := range strings.Fields(c.steps) {
			q, err := strconv.ParseFloat(step[1:], 64)
			must(t, err)
			switch step[0] {
			case '+':
				v, lerr := st.AddLink(ctx, 1, &LinkInput{Kind: LinkProduced, OrderID: order, LotCode: code, Quantity: q}, "op")
				must(t, lerr)
				made = append(made, v.ID)
			case '-':
				_, err = st.DeleteLink(ctx, 1, made[int(q)-1])
				must(t, err)
			case '=':
				l, _ := st.LotByCode(ctx, 1, code)
				_, _, err = st.ChangeLot(ctx, 1, l.ID, &Lot{Quantity: q, given: map[string]bool{"quantity": true}}, false)
				must(t, err)
			}
			if l, _ := st.LotByCode(ctx, 1, code); l.Quantity != c.want[n] {
				t.Errorf("%s: %v after %s, want %v", c.name, l.Quantity, strings.Join(strings.Fields(c.steps)[:n+1], " "), c.want[n])
			}
		}
	}
	// What was consumed of it, a scrapped lot and another unit.
	order := lotOrder(t, st, "X")
	must(t, func() error {
		_, err := st.AddLink(ctx, 1, &LinkInput{Kind: LinkConsumed, OrderID: order, LotCode: "RAW", CreateLot: true, LotQuantity: 50, Quantity: 10}, "op")
		return err
	}())
	dbExec(t, conn, `ALTER TABLE lots DROP CONSTRAINT lots_status_check`) // the quality migration widens it
	dbExec(t, conn, `INSERT INTO lots (org_id, code, uom, status) VALUES (1, 'GONE', 'kg', 'scrapped')`)
	for _, c := range []struct {
		code, uom string
		q, want   float64
	}{{"RAW", "", 45, 50}, {"RAW", "", 10, 55}, {"GONE", "kg", 5, 5}, {"GONE", "kg", 5, 10}, {"GONE", "pz", 100, 10}} {
		_, err := st.AddLink(ctx, 1, &LinkInput{Kind: LinkProduced, OrderID: order, LotCode: c.code, UOM: c.uom, Quantity: c.q}, "op")
		must(t, err)
		if l, _ := st.LotByCode(ctx, 1, c.code); l.Quantity != c.want {
			t.Errorf("%v %s produced into %s: %v, want %v", c.q, c.uom, c.code, l.Quantity, c.want)
		}
	}
}

// An order that never ran is deleted with its movements: what it had put
// into a lot leaves it, what other orders made stays.
func TestDeleteOrderTakesItsProductionsOut(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	right := lotOrder(t, st, "A")
	o, err := st.CreateOrder(ctx, 1, &OrderInput{Code: strp("B"), Quantity: floatp(1)}, "op", "", 0, "")
	must(t, err)
	for _, l := range []struct {
		order int64
		q     float64
	}{{right, 50}, {o.ID, 100}, {o.ID, 7}} {
		_, err = st.AddLink(ctx, 1, &LinkInput{Kind: LinkProduced, OrderID: l.order, LotCode: "Z", Quantity: l.q}, "op")
		must(t, err)
	}
	// A production being recorded into the same lot is not lost.
	lot, _ := st.LotByCode(ctx, 1, "Z")
	err = whileUncommitted(t, conn, func(tx *sql.Tx) error {
		_, lerr := st.link(ctx, tx, 1, &LinkInput{Kind: LinkProduced, OrderID: right, Quantity: 5}, lot.ID, "2026-12-01", "op")
		return lerr
	}, func() error { return st.DeleteOrder(ctx, 1, o.ID) })
	must(t, err)
	if lot, _ = st.LotByCode(ctx, 1, "Z"); lot.Quantity != 55 {
		t.Errorf("50 and 5 made by the order that stays: %v", lot.Quantity)
	}
	_, err = st.ApplyAction(ctx, 1, right, ActionStart, "op", "")
	must(t, err)
	if err = st.DeleteOrder(ctx, 1, right); !IsValidation(err) {
		t.Errorf("an order that ran: %v", err)
	}
	if err = st.DeleteOrder(ctx, 1, o.ID); err != ErrNotFound {
		t.Errorf("deleted twice: %v", err)
	}
}

// A lot is changed as it is when the change is written: what somebody else
// wrote while it waited is kept.
func TestLotChangeOverAnother(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	l, err := st.SaveLot(ctx, 1, 0, &Lot{Code: "L", Item: "ACC", Quantity: 100, Supplier: "S"})
	must(t, err)
	err = whileUncommitted(t, conn, func(tx *sql.Tx) error {
		_, failed := tx.ExecContext(ctx, `UPDATE lots SET supplier = 'T', quantity = 150 WHERE id = $1`, l.ID)
		return failed
	}, func() error {
		in, _ := ParseLotChange([]byte(`{"notes":"x"}`))
		_, _, failed := st.ChangeLot(ctx, 1, l.ID, in, false)
		return failed
	})
	must(t, err)
	if l, _ = st.GetLot(ctx, 1, l.ID); l.Supplier != "T" || l.Quantity != 150 || l.Notes != "x" {
		t.Errorf("a note over another change: %+v", l)
	}
	// Expired meanwhile: who has not quality's role no longer moves the date.
	err = whileUncommitted(t, conn, func(tx *sql.Tx) error {
		_, failed := tx.ExecContext(ctx, `UPDATE lots SET expiry_date = '2020-01-01' WHERE id = $1`, l.ID)
		return failed
	}, func() error {
		in, _ := ParseLotChange([]byte(`{"expiry_date":"2030-01-01"}`))
		_, _, failed := st.ChangeLot(ctx, 1, l.ID, in, false)
		return failed
	})
	if !errors.Is(err, ErrQualityRole) {
		t.Errorf("the date of a lot that expired meanwhile: %v", err)
	}
	// However it is written.
	for _, d := range []string{" 2030-01-01", "\t2030-01-01", "  "} {
		if _, _, err = st.ChangeLot(ctx, 1, l.ID, &Lot{ExpiryDate: &d, given: map[string]bool{"expiry_date": true}}, false); !errors.Is(err, ErrQualityRole) {
			t.Errorf("an expired lot given %q: %v", d, err)
		}
	}
}

// Before this version a lot made on the way by a consumption had as its
// quantity what was first consumed, and one filled in several times what
// was first produced: the check on what is left would refuse them. They
// are put right once.
func TestLotQuantitiesPutRightOnUpgrade(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	order := lotOrder(t, st, "O")
	at := func(code, more string, quantity, seconds float64, links string) {
		dbExec(t, conn, `INSERT INTO lots (org_id, code, quantity, created_at) VALUES (1, $1, $2, '2026-12-01T08:00:00Z')`, code, quantity)
		if more != "" {
			dbExec(t, conn, `UPDATE lots SET `+more+` WHERE code = $1`, code)
		}
		if links != "" {
			dbExec(t, conn, `INSERT INTO lot_links (org_id, kind, lot_id, order_id, quantity, at) SELECT 1, x.kind, l.id, $2, x.q,
				l.created_at + make_interval(secs => $3::float8 + x.n * 3600) FROM lots l, `+links+` WHERE l.code = $1`, code, order, seconds)
		}
	}
	at("way", "", 10, 0.02, `(VALUES ('consumed', 10, 0), ('consumed', 7, 1)) AS x(kind, q, n)`)
	at("way2", "", 50, 0.02, `(VALUES ('consumed', 50, 0), ('produced', 200, 1)) AS x(kind, q, n)`)
	at("received", "", 10, 60, `(VALUES ('consumed', 10, 0)) AS x(kind, q, n)`)
	at("measured", "", 50, 0.02, `(VALUES ('consumed', 10, 0)) AS x(kind, q, n)`)
	at("script", "", 500, 1, `(VALUES ('consumed', 500, 0)) AS x(kind, q, n)`)
	at("delivered", "supplier = 'ACME'", 500, 0.02, `(VALUES ('consumed', 500, 0)) AS x(kind, q, n)`)
	at("weighed", "uom = 'kg'", 500, 0.02, `(VALUES ('consumed', 500, 0)) AS x(kind, q, n)`)
	at("dated", "expiry_date = '2027-01-01'", 500, 0.02, `(VALUES ('consumed', 500, 0)) AS x(kind, q, n)`)
	at("filled", "", 38, 0.02, `(VALUES ('produced', 38, 0), ('produced', 20, 1), ('consumed', 5, 2)) AS x(kind, q, n)`)
	at("scrapped", "", 30, 0.02, `(VALUES ('produced', 38, 0), ('produced', 20, 1)) AS x(kind, q, n)`)
	at("hand", "", 0, 60, `(VALUES ('produced', 100, 0), ('produced', 50, 1)) AS x(kind, q, n)`)
	at("alone", "", 4, 0, "")
	quantities := func() string {
		var s string
		must(t, conn.QueryRowContext(ctx, `SELECT string_agg(code || ' ' || quantity, ', ' ORDER BY id) FROM lots`).Scan(&s))
		return s
	}
	want := "way 0, way2 200, received 10, measured 50, script 500, delivered 500, weighed 500, dated 500, filled 58, scrapped 30, hand 0, alone 4"
	dbExec(t, conn, `ALTER TABLE lots DROP COLUMN registered`)
	db.MigrateMES(ctx, conn)
	if got := quantities(); got != want {
		t.Errorf("after the upgrade: %s\nwant %s", got, want)
	}
	// Once: what is written since is as people want it.
	dbExec(t, conn, `UPDATE lots SET quantity = 10 WHERE code = 'way'`)
	db.MigrateMES(ctx, conn)
	if got := quantities(); got != "way 10"+want[len("way 0"):] {
		t.Errorf("started again: %s", got)
	}
	// From then on they go on as the others: what is made adds to them, one
	// nobody gave a quantity to stays unknown.
	for _, c := range []struct {
		code  string
		after float64
	}{{"way2", 210}, {"filled", 68}, {"scrapped", 40}, {"hand", 0}, {"alone", 10}} {
		_, err := st.AddLink(ctx, 1, &LinkInput{Kind: LinkProduced, OrderID: order, LotCode: c.code, Quantity: 10}, "op")
		must(t, err)
		if l, _ := st.LotByCode(ctx, 1, c.code); l.Quantity != c.after {
			t.Errorf("10 more made into %s: %v, want %v", c.code, l.Quantity, c.after)
		}
	}
	// What was recorded before the upgrade leaves its lot too.
	var first int64
	must(t, conn.QueryRowContext(ctx, `SELECT MIN(k.id) FROM lot_links k JOIN lots l ON l.id = k.lot_id WHERE l.code = 'filled'`).Scan(&first))
	_, err := st.DeleteLink(ctx, 1, first)
	must(t, err)
	if l, _ := st.LotByCode(ctx, 1, "filled"); l.Quantity != 30 {
		t.Errorf("38 of 68 removed: %v", l.Quantity)
	}
}

// A link removed answers what it was, for the audit trail; one that a
// batch record holds stays.
func TestDeleteLink(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	order := lotOrder(t, st, "D")
	link := func() *LotLinkView {
		v, err := st.AddLink(ctx, 1, &LinkInput{Kind: LinkConsumed, OrderID: order, LotCode: "M", CreateLot: true, Quantity: 0}, "op")
		must(t, err)
		return v
	}
	a, b := link(), link()
	if _, err := st.DeleteLink(ctx, 2, a.ID); err != ErrNotFound {
		t.Errorf("another organization removes it: %v", err)
	}
	gone, err := st.DeleteLink(ctx, 1, a.ID)
	must(t, err)
	if gone.LotCode != "M" || gone.OrderCode != "D" || gone.By != "op" {
		t.Errorf("what was removed: %+v", gone)
	}
	for _, q := range []string{`CREATE TABLE batches (id BIGINT, org_id INT, code TEXT)`, `CREATE TABLE batch_materials (batch_id BIGINT, link_id BIGINT)`,
		`INSERT INTO batches VALUES (1, 1, 'B-1')`} {
		_, err = conn.ExecContext(ctx, q)
		must(t, err)
	}
	_, err = conn.ExecContext(ctx, `INSERT INTO batch_materials VALUES (1, $1)`, b.ID)
	must(t, err)
	if _, err = st.DeleteLink(ctx, 1, b.ID); conflictCode(err) != LinkInBatch {
		t.Errorf("a link of a batch record: %v", err)
	}
	// Nor does it leave with its lot.
	if _, _, err = st.DeleteLot(ctx, 1, b.LotID); conflictCode(err) != LinkInBatch {
		t.Errorf("the lot of a batch record: %v", err)
	}
	dbExec(t, conn, `DELETE FROM batch_materials`)
	if _, _, err = st.DeleteLot(ctx, 2, b.LotID); err != ErrNotFound {
		t.Errorf("another organization deletes it: %v", err)
	}
	lot, links, err := st.DeleteLot(ctx, 1, b.LotID)
	must(t, err)
	if lot.Code != "M" || len(links) != 1 || links[0].OrderCode != "D" {
		t.Errorf("what was deleted: %+v %+v", lot, links)
	}
	if _, err = st.GetLot(ctx, 1, b.LotID); err != ErrNotFound {
		t.Errorf("still there: %v", err)
	}
}
