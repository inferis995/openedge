package mes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
)

// pushOnly sends the messages due about one order or operation, now.
func (s *Store) pushOnly(ctx context.Context, org int, c *Connector, only *erpTarget) (*RunResult, error) {
	res := &RunResult{Direction: "export"}
	switch c.Kind {
	case "rest":
		return s.pushREST(ctx, org, c, only)
	case "dynamics":
		rc, err := c.Config.Dynamics.restView(c)
		if err != nil {
			return res, err
		}
		return s.pushREST(ctx, org, rc, only)
	case "sap":
		ss, err := newSAPSession(c)
		if err != nil {
			return res, err
		}
		return s.pushSAP(ctx, org, c, ss, only)
	case "odoo":
		od, err := newOdooSession(ctx, c)
		if err != nil {
			return res, err
		}
		return s.pushOdoo(ctx, org, c, od, only)
	}
	return res, invalid("a %s connector sends nothing on its own", c.Kind)
}

// What a connection test can find of a step.
const (
	CheckOK      = "ok"
	CheckFailed  = "failed"
	CheckSkipped = "skipped" // nothing configured, or nothing that can be tried without writing in the ERP
)

// ConnectionStep is one thing a connection test tried.
type ConnectionStep struct {
	Step   string `json:"step"` // orders | confirmations | folder_in | folder_out
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	TookMs int64  `json:"took_ms"`
	// Orders read: how many on the first page, and the first ones as the
	// mapping reads them.
	Records int           `json:"records,omitempty"`
	Sample  []SampleOrder `json:"sample,omitempty"`
}

// SampleOrder is an order of the ERP as the mapping reads it.
type SampleOrder struct {
	Code     string   `json:"code"`
	Item     string   `json:"item,omitempty"`
	Quantity *float64 `json:"quantity,omitempty"`
	Machine  string   `json:"machine,omitempty"`
	Error    string   `json:"error,omitempty"`
}

// ConnectionTest is what a connection test found.
type ConnectionTest struct {
	OK    bool             `json:"ok"`
	Steps []ConnectionStep `json:"steps"`
}

func (t *ConnectionTest) try(step string, f func(st *ConnectionStep) error) {
	st := ConnectionStep{Step: step, Status: CheckOK}
	from := time.Now()
	if err := f(&st); err != nil {
		st.Status, st.Detail = CheckFailed, err.Error()
		t.OK = false
	}
	st.TookMs = time.Since(from).Milliseconds()
	t.Steps = append(t.Steps, st)
}

func (t *ConnectionTest) skip(step, why string) {
	t.Steps = append(t.Steps, ConnectionStep{Step: step, Status: CheckSkipped, Detail: why})
}

// notTried is why a REST ERP's confirmations are not tested: a call there
// would book something.
const notTried = "not tried: a test would book a confirmation"

// TestConnection tries a connector without importing an order or sending a
// confirmation: the login, the first page of orders as the mapping reads
// them, and what of the confirmations can be tried without writing.
//
//nolint:gocyclo // one branch per kind of connector
func (s *Store) TestConnection(ctx context.Context, org int, c *Connector) *ConnectionTest {
	t := &ConnectionTest{OK: true, Steps: []ConnectionStep{}}
	sample := func(st *ConnectionStep, recs []erp.Record) {
		st.Records, st.Sample = len(recs), s.sampleOrders(ctx, org, c, recs)
	}
	switch c.Kind {
	case "csv":
		for _, sub := range []string{"in", "out"} {
			t.try("folder_"+sub, func(st *ConnectionStep) error {
				st.Detail = s.connectorDir(c, sub)
				return writable(st.Detail)
			})
		}
	case "rest", "dynamics":
		rc := c
		if c.Kind == "dynamics" {
			var err error
			if rc, err = c.Config.Dynamics.restView(c); err != nil {
				t.try("orders", func(*ConnectionStep) error { return err })
				return t
			}
		}
		if rc.Config.PullURL == "" {
			t.skip("orders", "no address to read the orders from")
		} else {
			t.try("orders", func(st *ConnectionStep) error {
				one := *rc
				if one.Config.Paging != nil {
					p := *one.Config.Paging
					p.MaxPages = 1
					one.Config.Paging = &p
				}
				recs, err := s.fetchRecords(ctx, &one)
				sample(st, recs)
				return err
			})
		}
		if rc.Config.PushURL == "" && rc.Config.OperationPushURL == "" {
			t.skip("confirmations", "no address to send the confirmations to")
		} else {
			t.skip("confirmations", notTried)
		}
	case "sap":
		ss, err := newSAPSession(c)
		if err != nil {
			t.try("orders", func(*ConnectionStep) error { return err })
			return t
		}
		if ss.sc.OrderServiceURL == "" {
			t.skip("orders", "no address to read the orders from")
		} else {
			t.try("orders", func(st *ConnectionStep) error {
				one := *ss.sc
				one.MaxPages = 1
				ss.sc = &one
				recs, err := ss.orders(ctx)
				sample(st, recs)
				return err
			})
		}
		if ss.sc.ConfirmationServiceURL == "" {
			t.skip("confirmations", "no address to send the confirmations to")
		} else {
			// The service answers and gives a CSRF token: nothing is booked.
			t.try("confirmations", func(*ConnectionStep) error { return ss.fetchCSRF(ctx) })
		}
	case "odoo":
		t.try("orders", func(st *ConnectionStep) error {
			od, err := newOdooSession(ctx, c)
			if err != nil {
				return err
			}
			one := *od.o
			one.MaxPages, one.PageSize = 1, 20
			od.o = &one
			recs, err := od.orders(ctx, c)
			sample(st, recs)
			return err
		})
		t.skip("confirmations", notTried)
	}
	return t
}

// writable checks that a folder is there (made if it is not) and takes a file.
func writable(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".openedge-test-*")
	if err != nil {
		return err
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

func (s *Store) sampleOrders(ctx context.Context, org int, c *Connector, recs []erp.Record) []SampleOrder {
	loc := s.connectorZone(ctx, org, c)
	assets := s.assetNames(ctx, org)
	var out []SampleOrder
	for i, rec := range recs {
		if i == 5 {
			break
		}
		o := SampleOrder{Code: rec[erp.FieldCode], Item: rec[erp.FieldItem], Machine: rec[erp.FieldMachine]}
		eo, err := rec.ToOrder(c.Config.DateLayout, loc)
		if err == nil {
			o.Quantity = eo.Quantity
			_, err = recordInput(eo, assets)
		}
		if err != nil {
			o.Error = fmt.Sprint(err)
		}
		out = append(out, o)
	}
	return out
}
