package mes

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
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
	_, err := st.AddLink(ctx, 1, &in, "op")
	must(t, err)
	l, err := st.LotByCode(ctx, 1, "RAW-1")
	if err != nil || l.Quantity != 10 || l.Kind != "raw" {
		t.Errorf("the lot made on request: %+v %v", l, err)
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
}
