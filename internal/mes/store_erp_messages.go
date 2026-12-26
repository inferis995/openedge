package mes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
)

// The messages to the ERP (table erp_messages, docs/modules/MES.md "Scambio
// con l'ERP"). A message is recorded before it is sent (claimMessage, status
// "sending"): the unique sequence number lets one claim win, so it is sent
// once even when two runs or two core-api meet. Afterwards, by what became
// of the send (settleMessage):
//   - sent: the ERP accepted it; its id is kept;
//   - refused: the ERP answered no, or the request never left; the error is
//     kept and the next run sends it again, with what is true then;
//   - unknown: the request was written and no answer came (timeout, cut
//     connection, a gateway's 502/504); it is not sent again on its own, nor
//     is anything else about that order, until someone checks the ERP and
//     says so (ResendMessage, HandleMessage).
//
// A core-api that stops between the claim and the answer leaves it
// "sending": not sent again either (at most once).

// staleSending is how long a message may stay "sending" before it counts as
// abandoned (a core-api stopped mid-send): its outcome is unknown.
const staleSending = 15 * time.Minute

// msgStatus is a message's status with an abandoned one read as unknown.
var msgStatus = fmt.Sprintf(`(CASE WHEN m.status = 'sending' AND m.sent_at < NOW() - interval '%d seconds' THEN 'unknown' ELSE m.status END)`,
	int(staleSending.Seconds()))

// erpTarget is what a connector's messages are about: an order, or an
// operation of it.
type erpTarget struct {
	Order *Order
	Op    *Operation
}

func (t *erpTarget) opID() int64 {
	if t.Op == nil {
		return 0
	}
	return t.Op.ID
}

// label names the target in the run's log: the order's code, with the
// operation's number.
func (t *erpTarget) label() string {
	if t.Op == nil {
		return t.Order.Code
	}
	return t.Order.Code + "/" + operationNumber(t.Op)
}

// want is what the ERP should know of the target now.
func (c *Connector) want(t *erpTarget) erpWant {
	if t.Op != nil {
		done := t.Op.Status == OpCompleted
		begun := t.Op.Status == OpRunning || t.Op.Status == OpPaused
		return erpWant{Good: t.Op.Good, Scrap: t.Op.Scrap, Final: done, Active: done || (begun && c.Config.PartialConfirmations)}
	}
	o := t.Order
	done := o.Status == StatusClosed || (o.Status == StatusCompleted && c.Config.ConfirmOn == StatusCompleted)
	begun := o.Status == StatusRunning || o.Status == StatusPaused || o.Status == StatusCompleted
	return erpWant{Good: o.Good, Scrap: o.Scrap, Final: done, Active: done || (begun && c.Config.PartialConfirmations)}
}

// takesTotals: a confirmation says all that was made so far (a record is
// written over), not what was made since the last one.
func (c *Connector) takesTotals(byOperation bool) bool {
	if c.Kind == "odoo" && c.Config.Odoo != nil {
		if byOperation {
			return c.Config.Odoo.OperationConfirmMethod == "write"
		}
		return c.Config.Odoo.ConfirmMethod == "write"
	}
	return c.Config.ConfirmQuantities == "total"
}

// takesReversals: the ERP can be asked to take a confirmation back.
func (c *Connector) takesReversals(byOperation bool) bool {
	if c.takesTotals(byOperation) {
		return false
	}
	if c.Kind == "sap" {
		return c.Config.SAP != nil && c.Config.SAP.CancelFunction != "" && c.Config.SAP.CancelFunction != "-"
	}
	return (c.Kind == "rest" || c.Kind == "dynamics") && c.Config.ReversalURL != ""
}

// outgoing is a message being sent.
type outgoing struct {
	erpMessage
	erpTarget
	org, connector int
	// reverses is the ERP's id of the message it takes back.
	reversesID string
	// good and scrap are the quantities as written: the difference, or the
	// total (takesTotals).
	good, scrap float64
	labor       *erp.Labor
}

// key is the message's own, the same each time it is sent: an ERP that
// deduplicates knows it by it (Idempotency-Key).
func (m *outgoing) key(kind string) string {
	id := m.Order.ID
	if m.Op != nil {
		id = m.Op.ID
	}
	k := fmt.Sprintf("openedge-%d-%d-%s%d", m.org, m.connector, kind, id)
	if m.Seq > 1 {
		k += fmt.Sprintf("-%d", m.Seq)
	}
	return k
}

// confirmation is the message as an order's.
func (m *outgoing) confirmation() *erp.Confirmation {
	o := m.Order
	return &erp.Confirmation{Code: o.Code, ExternalRef: o.ExternalRef, Item: o.Item, Status: o.Status, Good: m.good, Scrap: m.scrap,
		UOM: o.UOM, Machine: o.AssetName, StartedAt: o.StartedAt, CompletedAt: o.CompletedAt, ClosedAt: o.ClosedAt,
		Kind: m.Kind, Custom: customfields.RawTexts(o.Custom), Labor: m.labor}
}

func operationNumber(op *Operation) string {
	if op.ExternalRef != "" {
		return op.ExternalRef
	}
	return fmt.Sprintf("%04d", op.Seq)
}

// operationConfirmation is the message as an operation's: its ERP number (or
// its sequence, four digits), final for the last stage's.
func (m *outgoing) operationConfirmation() *erp.OperationConfirmation {
	o, op := m.Order, m.Op
	return &erp.OperationConfirmation{Code: o.Code, ExternalRef: o.ExternalRef, Operation: operationNumber(op), OperationName: op.Name,
		WorkCenter: op.WorkCenter, Machine: op.AssetName, Good: m.good, Scrap: m.scrap, UOM: o.UOM, StartedAt: op.StartedAt,
		CompletedAt: op.CompletedAt, Final: m.Final && op.Last, Kind: m.Kind, Custom: customfields.RawTexts(op.Custom), Labor: m.labor}
}

// erpSender is how a kind of connector writes and sends a message.
type erpSender struct {
	// build writes the message; nil for an error that refuses it before it
	// is sent.
	build func(m *outgoing) map[string]interface{}
	// send sends it and answers the ERP's id.
	send func(ctx context.Context, m *outgoing, doc map[string]interface{}) (string, error)
	// goesOn: after this error the next message can be tried.
	goesOn func(err error) bool
	// orders and operations: which of the two it sends.
	orders, operations bool
}

const targetStats = ` LEFT JOIN (SELECT %s AS target, SUM(good) FILTER (WHERE status IN ('sent','handled')) AS good,
		SUM(scrap) FILTER (WHERE status IN ('sent','handled')) AS scrap,
		BOOL_OR(final AND NOT reversed AND kind <> 'reversal' AND status IN ('sent','handled')) AS final,
		BOOL_OR(status IN ('sending','unknown')) AS waits, BOOL_OR(status IN ('refused','queued')) AS open, MAX(attempts) AS attempts
	FROM erp_messages WHERE connector_id = $2 AND %s GROUP BY 1) m ON m.target = %s `

// targetDue: a message is due (planMessage says which).
const targetDue = ` NOT COALESCE(m.waits, FALSE) AND (COALESCE(m.open, FALSE)
	OR (%s AND (NOT COALESCE(m.final, FALSE) OR ABS(%s - COALESCE(m.good, 0)) > 1e-6 OR ABS(%s - COALESCE(m.scrap, 0)) > 1e-6))
	OR (%s AND (ABS(%s - COALESCE(m.good, 0)) > 1e-6 OR ABS(%s - COALESCE(m.scrap, 0)) > 1e-6))) `

// ordersDue are the connector's orders with a message due, at most 1000 a
// run (the next run sends the rest), those that keep being refused last.
// only: that order (0: all).
func (s *Store) ordersDue(ctx context.Context, org int, c *Connector, only int64) ([]erpTarget, error) {
	done, begun := []string{StatusClosed}, []string{}
	if c.Config.ConfirmOn == StatusCompleted {
		done = append(done, StatusCompleted)
	}
	if c.Config.PartialConfirmations {
		begun = []string{StatusRunning, StatusPaused, StatusCompleted}
	}
	//nolint:gosec // G202: only constants of this package are joined in; every value is an argument
	rows, err := s.DB.QueryContext(ctx, `SELECT `+orderCols+orderFrom+fmt.Sprintf(targetStats, "order_id", "operation_id IS NULL", "o.id")+`
		WHERE o.org_id = $1 AND o.connector_id = $2 AND ($6 = 0 OR o.id = $6) AND `+
		fmt.Sprintf(targetDue, "o.status = ANY($3)", "o.good_qty", "o.scrap_qty", "o.status = ANY($4)", "o.good_qty", "o.scrap_qty")+`
		-- A routing confirmed operation by operation is not confirmed again as a whole.
		AND (NOT $5 OR NOT EXISTS (SELECT 1 FROM production_order_operations x WHERE x.order_id = o.id))
		ORDER BY COALESCE(m.attempts, 0), o.id LIMIT 1000`, org, c.ID, pq.Array(done), pq.Array(begun), c.confirmsOperations(), only)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []erpTarget
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, erpTarget{Order: o})
	}
	return out, rows.Err()
}

// operationsDue are the operations of the connector's orders with a message
// due, in the order they completed.
func (s *Store) operationsDue(ctx context.Context, org int, c *Connector, only int64) ([]erpTarget, error) {
	if !c.confirmsOperations() {
		return nil, nil
	}
	begun := []string{}
	if c.Config.PartialConfirmations {
		begun = []string{OpRunning, OpPaused}
	}
	ops, err := s.queryOperations(ctx, s.DB, fmt.Sprintf(targetStats, "operation_id", "operation_id IS NOT NULL", "op.id")+`
		WHERE op.org_id = $1 AND o.connector_id = $2 AND ($4 = 0 OR op.id = $4) AND `+
		fmt.Sprintf(targetDue, "op.status = 'completed'", "op.good_qty", "op.scrap_qty", "op.status = ANY($3)", "op.good_qty", "op.scrap_qty")+`
		ORDER BY COALESCE(m.attempts, 0), op.completed_at, op.id LIMIT 1000`, org, c.ID, pq.Array(begun), only)
	if err != nil {
		return nil, err
	}
	orders := map[int64]*Order{}
	out := make([]erpTarget, 0, len(ops))
	for i := range ops {
		o := orders[ops[i].OrderID]
		if o == nil {
			if o, err = s.GetOrder(ctx, org, ops[i].OrderID); err != nil {
				continue
			}
			orders[o.ID] = o
		}
		out = append(out, erpTarget{Order: o, Op: &ops[i]})
	}
	return out, nil
}

// targetMessages are the messages of one order or operation, first to last.
func (s *Store) targetMessages(ctx context.Context, c *Connector, t *erpTarget) ([]erpMessage, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, seq, kind, final, good, scrap, COALESCE(reverses, 0), reversed, status, external_id, attempts
		FROM erp_messages WHERE connector_id = $1 AND order_id = $2 AND COALESCE(operation_id, 0) = $3 ORDER BY seq`, c.ID, t.Order.ID, t.opID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []erpMessage
	for rows.Next() {
		var m erpMessage
		if err := rows.Scan(&m.ID, &m.Seq, &m.Kind, &m.Final, &m.Good, &m.Scrap, &m.Reverses, &m.Reversed, &m.Status, &m.ExternalID, &m.Attempts); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// nextOutgoing is the target's next message; nil when none is due.
func (s *Store) nextOutgoing(ctx context.Context, org int, c *Connector, t *erpTarget) (*outgoing, error) {
	msgs, err := s.targetMessages(ctx, c, t)
	if err != nil {
		return nil, err
	}
	byOp := t.Op != nil
	act, next := planMessage(msgs, c.want(t), c.takesReversals(byOp))
	if act == "" {
		return nil, nil
	}
	if act == "drop" {
		// Refused, and not wanted any more (the order was opened again).
		_, err = s.DB.ExecContext(ctx, `DELETE FROM erp_messages WHERE id = $1 AND status = 'refused'`, next.ID)
		return nil, err
	}
	m := &outgoing{erpMessage: *next, erpTarget: *t, org: org, connector: c.ID, good: next.Good, scrap: next.Scrap}
	if c.takesTotals(byOp) {
		good, scrap, _ := told(msgs)
		m.good, m.scrap = round6(good+next.Good), round6(scrap+next.Scrap)
	}
	for i := range msgs {
		if msgs[i].ID == next.Reverses {
			m.reversesID = msgs[i].ExternalID
		}
	}
	if m.Final && m.Kind == MsgFinal {
		// The labor clocked is a total: it goes once, with the final one.
		m.labor = s.laborOf(ctx, org, t.Order.ID, t.opID())
	}
	return m, nil
}

// claimMessage records a message as being sent; false when another run has
// it.
func (s *Store) claimMessage(ctx context.Context, m *outgoing, payload interface{}) bool {
	doc, _ := json.Marshal(payload)
	var op, reverses interface{}
	if m.Op != nil {
		op = m.Op.ID
	}
	if m.Reverses > 0 {
		reverses = m.Reverses
	}
	var err error
	if m.ID == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO erp_messages (org_id, connector_id, order_id, operation_id, seq, kind, final, good, scrap, reverses, payload, status)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'sending') ON CONFLICT DO NOTHING RETURNING id`,
			m.org, m.connector, m.Order.ID, op, m.Seq, m.Kind, m.Final, m.Good, m.Scrap, reverses, doc).Scan(&m.ID)
	} else {
		err = s.DB.QueryRowContext(ctx, `UPDATE erp_messages SET kind = $3, final = $4, good = $5, scrap = $6, reverses = $7, payload = $8,
			status = 'sending', attempts = attempts + 1, sent_at = NOW() WHERE id = $1 AND attempts = $2 AND status IN ('refused','queued') RETURNING id`,
			m.ID, m.Attempts, m.Kind, m.Final, m.Good, m.Scrap, reverses, doc).Scan(&m.ID)
	}
	return err == nil
}

// settleMessage records what became of a claimed message.
func (s *Store) settleMessage(ctx context.Context, id int64, externalID string, err error) {
	// The outcome is written even when the caller has gone: a message left
	// "sending" would have to be checked by hand.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	status, text := MsgSent, ""
	if err != nil {
		status, text = MsgRefused, err.Error()
		if errors.Is(err, errOutcomeUnknown) {
			status = MsgUnknown
		}
		if len(text) > 1000 {
			text = strings.ToValidUTF8(text[:1000], "")
		}
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE erp_messages SET status = $2, external_id = $3, error = $4, sent_at = NOW() WHERE id = $1`, id, status, externalID, text)
	if err == nil {
		s.markReversed(ctx, id)
	}
}

// markReversed marks the message a reversal took back.
func (s *Store) markReversed(ctx context.Context, id int64) {
	_, _ = s.DB.ExecContext(ctx, `UPDATE erp_messages o SET reversed = TRUE FROM erp_messages r WHERE r.id = $1 AND r.reverses = o.id`, id)
}

// maxSteps bounds the messages one order or operation gets in a run: each
// earlier one taken back, then the new one.
const maxSteps = 100

// push sends what is due: the operations' messages, then the orders'. only:
// one order or operation (nil: all).
func (s *Store) push(ctx context.Context, org int, c *Connector, snd *erpSender, only *erpTarget) (*RunResult, error) {
	res := &RunResult{Direction: "export"}
	var list []erpTarget
	if snd.operations && (only == nil || only.Op != nil) {
		var id int64
		if only != nil {
			id = only.Op.ID
		}
		ops, err := s.operationsDue(ctx, org, c, id)
		if err != nil {
			return res, err
		}
		list = append(list, ops...)
	}
	if snd.orders && (only == nil || only.Op == nil) {
		var id int64
		if only != nil {
			id = only.Order.ID
		}
		orders, err := s.ordersDue(ctx, org, c, id)
		if err != nil {
			return res, err
		}
		list = append(list, orders...)
	}
	for i := range list {
		if err := s.pushTarget(ctx, org, c, snd, &list[i], res); err != nil {
			return res, err
		}
	}
	return res, nil
}

func (s *Store) pushTarget(ctx context.Context, org int, c *Connector, snd *erpSender, t *erpTarget, res *RunResult) error {
	for step := 0; step < maxSteps; step++ {
		m, err := s.nextOutgoing(ctx, org, c, t)
		if err != nil || m == nil {
			return err
		}
		doc := snd.build(m)
		if !s.claimMessage(ctx, m, doc) {
			return nil // another run is sending it
		}
		extID, err := snd.send(ctx, m, doc)
		s.settleMessage(ctx, m.ID, extID, err)
		if err != nil {
			res.Errors++
			res.note("%s: %v", t.label(), err)
			if snd.goesOn(err) {
				return nil
			}
			return err
		}
		res.Created++
		res.Orders = append(res.Orders, t.label())
	}
	return nil
}

// RequeueConfirmations takes back a connector's messages whose outcome is
// unknown (and those left "sending" for longer than staleSending): the next
// run sends them again, as they were. Call it once the ERP has been checked
// and does not have them — sending is at most once, so this and
// ResendMessage are the only ways a message goes out twice.
func (s *Store) RequeueConfirmations(ctx context.Context, org, connectorID int) (int, error) {
	//nolint:gosec // G202: only constants of this package are joined in; every value is an argument
	res, err := s.DB.ExecContext(ctx, `UPDATE erp_messages m SET status = 'queued' WHERE m.connector_id = $1 AND m.org_id = $2 AND `+msgStatus+` = 'unknown'`,
		connectorID, org)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// ERPMessage is a message to an ERP as it is shown.
type ERPMessage struct {
	ID            int64           `json:"id"`
	ConnectorID   int             `json:"connector_id"`
	Connector     string          `json:"connector"`
	ConnectorKind string          `json:"connector_kind"`
	OrderID       int64           `json:"order_id"`
	OrderCode     string          `json:"order_code"`
	OperationID   *int64          `json:"operation_id,omitempty"`
	Operation     string          `json:"operation,omitempty"`
	Kind          string          `json:"kind"` // partial | final | correction | reversal
	Good          float64         `json:"good"`
	Scrap         float64         `json:"scrap"`
	UOM           string          `json:"uom,omitempty"`
	Status        string          `json:"status"` // sending | sent | refused | unknown | queued | handled
	Reversed      bool            `json:"reversed"`
	ExternalID    string          `json:"external_id,omitempty"`
	Error         string          `json:"error,omitempty"`
	Attempts      int             `json:"attempts"`
	CreatedAt     time.Time       `json:"created_at"`
	SentAt        time.Time       `json:"sent_at"`
	HandledBy     string          `json:"handled_by,omitempty"`
	Note          string          `json:"note,omitempty"`
	Payload       json.RawMessage `json:"payload"`
}

// ERPMessageFilter narrows the messages listed.
type ERPMessageFilter struct {
	ConnectorID int
	OrderID     int64
	// Status: open (default: refused, unknown, queued), all, or one status.
	Status string
	Query  string // in the order's code
	Before int64  // ids below it: the next page
	Limit  int
	id     int64
}

// ERPMessages lists the messages to the ERPs, last first.
func (s *Store) ERPMessages(ctx context.Context, org int, f ERPMessageFilter) ([]ERPMessage, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	var in []string
	switch f.Status {
	case "", "open":
		in = []string{MsgRefused, MsgUnknown, MsgQueued}
	case "all":
		in = []string{MsgSending, MsgSent, MsgRefused, MsgUnknown, MsgQueued, MsgHandled}
	case MsgSending, MsgSent, MsgRefused, MsgUnknown, MsgQueued, MsgHandled:
		in = []string{f.Status}
	default:
		return nil, invalid("status: open, all, refused, unknown, queued, sending, sent or handled")
	}
	//nolint:gosec // G202: only constants of this package are joined in; every value is an argument
	rows, err := s.DB.QueryContext(ctx, `SELECT m.id, m.connector_id, c.name, c.kind, m.order_id, o.code, m.operation_id,
			COALESCE(NULLIF(p.external_ref, ''), LPAD(p.seq::text, 4, '0'), '') || COALESCE(' ' || NULLIF(p.name, ''), ''),
			m.kind, m.good, m.scrap, o.uom, `+msgStatus+`, m.reversed, m.external_id, m.error, m.attempts, m.created_at, m.sent_at,
			m.handled_by, m.note, m.payload
		FROM erp_messages m JOIN erp_connectors c ON c.id = m.connector_id JOIN production_orders o ON o.id = m.order_id
		LEFT JOIN production_order_operations p ON p.id = m.operation_id
		WHERE m.org_id = $1 AND ($2 = 0 OR m.connector_id = $2) AND ($3 = 0 OR m.order_id = $3) AND `+msgStatus+` = ANY($4)
			AND ($5 = '' OR POSITION(LOWER($5) IN LOWER(o.code)) > 0) AND ($6 = 0 OR m.id < $6) AND ($7 = 0 OR m.id = $7)
		ORDER BY m.id DESC LIMIT $8`, org, f.ConnectorID, f.OrderID, pq.Array(in), strings.TrimSpace(f.Query), f.Before, f.id, f.Limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ERPMessage{}
	for rows.Next() {
		var m ERPMessage
		var op sql.NullInt64
		var payload []byte
		if err := rows.Scan(&m.ID, &m.ConnectorID, &m.Connector, &m.ConnectorKind, &m.OrderID, &m.OrderCode, &op, &m.Operation, &m.Kind, &m.Good,
			&m.Scrap, &m.UOM, &m.Status, &m.Reversed, &m.ExternalID, &m.Error, &m.Attempts, &m.CreatedAt, &m.SentAt, &m.HandledBy, &m.Note, &payload); err != nil {
			return nil, err
		}
		if op.Valid {
			m.OperationID = &op.Int64
		}
		m.Payload = payload
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetERPMessage reads one message.
func (s *Store) GetERPMessage(ctx context.Context, org int, id int64) (*ERPMessage, error) {
	list, err := s.ERPMessages(ctx, org, ERPMessageFilter{Status: "all", id: id, Limit: 1})
	if err != nil {
		return nil, err
	}
	if id <= 0 || len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

// openMessage reads a message somebody can still act on.
func (s *Store) openMessage(ctx context.Context, org int, id int64) (*ERPMessage, error) {
	m, err := s.GetERPMessage(ctx, org, id)
	if err != nil {
		return nil, err
	}
	switch m.Status {
	case MsgSent, MsgHandled:
		return nil, &ConflictError{Msg: "the ERP has this message already"}
	case MsgSending:
		return nil, &ConflictError{Msg: "the message is being sent: wait for its outcome"}
	}
	return m, nil
}

// ResendMessage sends one message again, now: a refused one with what is
// true now, one whose outcome is unknown as it was (the caller has checked
// that the ERP does not have it). A CSV connector's goes into the next file.
// The message is answered as it is afterwards, refused again included.
func (s *Store) ResendMessage(ctx context.Context, org int, id int64) (*ERPMessage, error) {
	m, err := s.openMessage(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if m.Status == MsgUnknown {
		//nolint:gosec // G202: only constants of this package are joined in; every value is an argument
		if _, err = s.DB.ExecContext(ctx, `UPDATE erp_messages m SET status = 'queued' WHERE m.id = $1 AND `+msgStatus+` = 'unknown'`, id); err != nil {
			return nil, err
		}
	}
	c, err := s.GetConnector(ctx, org, m.ConnectorID)
	if err != nil {
		return nil, err
	}
	if c.Kind != "csv" {
		only := &erpTarget{Order: &Order{ID: m.OrderID}}
		if m.OperationID != nil {
			only.Op = &Operation{ID: *m.OperationID}
		}
		var res *RunResult
		res, err = s.pushOnly(ctx, org, c, only)
		if res.Created+res.Errors > 0 || err != nil {
			s.logRun(ctx, c, res, err)
		}
		if err != nil && res.Errors == 0 {
			// It did not get as far as the message (a login refused).
			return nil, &UnavailableError{Msg: err.Error()}
		}
	}
	after, err := s.GetERPMessage(ctx, org, id)
	if errors.Is(err, ErrNotFound) {
		// Not wanted any more: the order was opened again.
		return nil, &ConflictError{Msg: "the message is not needed any more: the order changed"}
	}
	return after, err
}

// UnavailableError: the ERP could not be reached.
type UnavailableError struct{ Msg string }

func (e *UnavailableError) Error() string { return e.Msg }

// HandleMessage closes a message settled in the ERP by hand: its quantities
// count as told, and it is not sent again. externalID, when given, is the
// ERP's number of it (a later correction can then take it back).
func (s *Store) HandleMessage(ctx context.Context, org int, id int64, externalID, note, by string) (*ERPMessage, error) {
	if len(externalID) > 200 || len(note) > 500 {
		return nil, invalid("external_id up to 200 characters, note up to 500")
	}
	if _, err := s.openMessage(ctx, org, id); err != nil {
		return nil, err
	}
	//nolint:gosec // G202: only constants of this package are joined in; every value is an argument
	res, err := s.DB.ExecContext(ctx, `UPDATE erp_messages m SET status = 'handled', handled_by = $3, note = $4,
		external_id = CASE WHEN $5 <> '' THEN $5 ELSE external_id END WHERE m.id = $1 AND m.org_id = $2 AND `+msgStatus+` IN ('refused','unknown','queued')`,
		id, org, by, strings.TrimSpace(note), strings.TrimSpace(externalID))
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, &ConflictError{Msg: "the message is being sent: wait for its outcome"}
	}
	s.markReversed(ctx, id)
	return s.GetERPMessage(ctx, org, id)
}

// ERPImportError is a record the ERP sent that was not taken.
type ERPImportError struct {
	ID          int64     `json:"id"`
	ConnectorID int       `json:"connector_id"`
	Connector   string    `json:"connector"`
	ExternalRef string    `json:"external_ref"`
	OrderCode   string    `json:"order_code"`
	Error       string    `json:"error"`
	Times       int       `json:"times"`
	FirstAt     time.Time `json:"first_at"`
	LastAt      time.Time `json:"last_at"`
}

// ERPImportErrors lists the ERP's records not taken, last first (at most 500).
func (s *Store) ERPImportErrors(ctx context.Context, org, connectorID int) ([]ERPImportError, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT e.id, e.connector_id, c.name, e.external_ref, e.order_code, e.error, e.times, e.first_at, e.last_at
		FROM erp_import_errors e JOIN erp_connectors c ON c.id = e.connector_id
		WHERE e.org_id = $1 AND ($2 = 0 OR e.connector_id = $2) ORDER BY e.last_at DESC, e.id DESC LIMIT 500`, org, connectorID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ERPImportError{}
	for rows.Next() {
		var e ERPImportError
		if err := rows.Scan(&e.ID, &e.ConnectorID, &e.Connector, &e.ExternalRef, &e.OrderCode, &e.Error, &e.Times, &e.FirstAt, &e.LastAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DismissImportError forgets a record not taken; it comes back if the ERP
// sends it again and it still cannot be.
func (s *Store) DismissImportError(ctx context.Context, org int, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM erp_import_errors WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// importIssues records, for one import, the records not taken and forgets
// those that are.
type importIssues struct {
	s     *Store
	c     *Connector
	org   int
	known map[string]bool
}

func (s *Store) importIssues(ctx context.Context, org int, c *Connector) *importIssues {
	is := &importIssues{s: s, c: c, org: org, known: map[string]bool{}}
	rows, err := s.DB.QueryContext(ctx, `SELECT external_ref FROM erp_import_errors WHERE connector_id = $1`, c.ID)
	if err != nil {
		return is
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var ref string
		if rows.Scan(&ref) == nil {
			is.known[ref] = true
		}
	}
	return is
}

// report keeps why a record was not taken ("" when it was).
func (is *importIssues) report(ctx context.Context, rec erp.Record, why string) {
	ref := rec.Ref()
	if ref == "" {
		ref = "#" + rec.Hash()[:16]
	}
	if len(ref) > 200 {
		ref = ref[:200]
	}
	if why == "" {
		if is.known[ref] {
			_, _ = is.s.DB.ExecContext(ctx, `DELETE FROM erp_import_errors WHERE connector_id = $1 AND external_ref = $2`, is.c.ID, ref)
		}
		return
	}
	if len(why) > 1000 {
		why = strings.ToValidUTF8(why[:1000], "")
	}
	_, _ = is.s.DB.ExecContext(ctx, `INSERT INTO erp_import_errors (org_id, connector_id, external_ref, order_code, error) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (connector_id, external_ref) DO UPDATE SET error = EXCLUDED.error, order_code = EXCLUDED.order_code,
			times = erp_import_errors.times + 1, last_at = NOW()`, is.org, is.c.ID, ref, rec[erp.FieldCode], why)
}
