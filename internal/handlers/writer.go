package handlers

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/ralph/industrial-edge-middleware/internal/commands"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
	"github.com/ralph/industrial-edge-middleware/internal/sequences"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// Writer is the one way a value reaches a device. The tag write behind the
// screens, the API, the CLI and MCP; i3X; recipes, batches, schedules and
// scenes; rules, sequences and interlocks; the namespace's _set, Sparkplug,
// MQTT and the protocol servers all give it a WriteOrder. It checks them all
// the same way, sends the command to the tag's driver and hears from the
// driver what the device made of it: a write is done when the device holds
// the value, not when the message left.
//
// The order of the checks: the gateway takes writes; the tag may be written,
// by this caller; the value, converted to the device's units, fits; an
// electronic signature, where the tag wants one; the interlocks.
type Writer struct {
	db  *sql.DB
	bus Bus
	// Timeout is how long a driver has to answer.
	Timeout time.Duration

	mu      sync.Mutex
	pending map[string]*PendingWrite
}

// Bus is the broker as the writer uses it.
type Bus interface {
	Publish(topic string, payload interface{}) error
	Subscribe(topic string, handler mqtt.MessageHandler) error
}

// WriteTimeout is how long a write waits for the device's confirmation: more
// than a driver takes to give up on a device that does not answer
// (commands.DeviceTime), so that what became of the write is known.
const WriteTimeout = commands.DeviceTime + 5*time.Second

// Why a write was not made. A value that does not fit the tag has the error
// of scaling.ToDevice.
var (
	// ErrWriteAdminOnly: the tag's write access is "admin".
	ErrWriteAdminOnly = errors.New("only an administrator may write this tag")
	// ErrSignatureNeeded: nobody can sign where this write comes from.
	ErrSignatureNeeded = errors.New("writes to this tag need an electronic signature (Compliance pack): write it from the OpenEdge interface")
	// ErrNoBroker: the command could not leave.
	ErrNoBroker = errors.New("the MQTT broker is not connected: the write was not sent")
	// ErrNotReleasable: the tag's point holds no command to give back.
	ErrNotReleasable = errors.New("only a BACnet point holds a command to release")
	// ErrWriteFailed: the driver or the device refused.
	ErrWriteFailed = errors.New("the device did not take the value")
	// ErrNotConfirmed: no answer. The value may still have been written.
	ErrNotConfirmed = errors.New("not confirmed")
)

// WriteOrder is a write somebody asks for.
type WriteOrder struct {
	Tag   *models.Tag
	OrgID int
	// Value is in engineering units, as people read the tag.
	Value interface{}
	// Release gives back the command the platform holds on a BACnet point
	// instead of writing a value.
	Release bool
	// Source is who writes, for the interlocks' log and the audit trail.
	Source string
	// Admin: an administrator writes, or something an administrator set up
	// (a rule, a sequence, a recipe).
	Admin bool
	// Signed: the write carries the electronic signature the tag wants, or
	// the caller found that it wants none.
	Signed bool
	// IssuedAt is when the caller gave the command; zero is now. A driver
	// refuses a command that is too old (internal/commands).
	IssuedAt    time.Time
	RecipeRunID int64

	device  interface{} // Value as the device takes it
	checked bool
}

// WriteOutcome is what became of a write that was sent.
type WriteOutcome struct {
	// Err is nil when the device confirmed the write; ErrWriteFailed or
	// ErrNotConfirmed otherwise.
	Err error
	// ReadBack is what the device holds after the write, in engineering
	// units; nil when the driver could not read it.
	ReadBack interface{}
	// Detail is what the driver says it did: "written at priority 10 and
	// read back".
	Detail string
	// Took is how long the answer took.
	Took time.Duration
}

// PendingWrite is a write on its way.
type PendingWrite struct {
	ID    string
	tag   *models.Tag
	sent  time.Time
	timer *time.Timer
	done  chan struct{}
	out   WriteOutcome
}

// NewWriter makes the writer and listens to the drivers' answers.
func NewWriter(db *sql.DB, bus Bus) *Writer {
	w := &Writer{db: db, bus: bus, Timeout: WriteTimeout, pending: map[string]*PendingWrite{}}
	if bus != nil {
		_ = bus.Subscribe("cmd/write/result/+", w.answered)
	}
	return w
}

// Check decides whether an order may be carried out, short of the signature
// and the interlocks, which Send looks at. A caller that asks a person for a
// signature calls it first: nobody signs a write that will be refused.
func (w *Writer) Check(ctx context.Context, o *WriteOrder) error {
	if o.Tag.WriteAccess == models.WriteAccessAdmin && !o.Admin {
		return ErrWriteAdminOnly
	}
	if o.Release {
		// Giving a point back changes what the device does, as a write does.
		if err := releasable(ctx, w.db, o.Tag); err != nil {
			return err
		}
	} else {
		v, err := deviceValue(ctx, w.db, o.Tag, o.Value)
		if err != nil {
			return err
		}
		o.device = v
	}
	o.checked = true
	return nil
}

// releasable: only a BACnet point has a priority array to give a command back
// to.
func releasable(ctx context.Context, db *sql.DB, t *models.Tag) error {
	if err := GatewayAcceptsWrites(ctx, db, t.GatewayID, t.Code); err != nil {
		return err
	}
	if t.WriteAccess == models.WriteAccessNone {
		return ErrTagReadOnly
	}
	var driver string
	if err := db.QueryRowContext(ctx, `SELECT driver_type FROM gateways WHERE id = $1`, t.GatewayID).Scan(&driver); err != nil {
		return fmt.Errorf("%w: %v", ErrScalingUnknown, err)
	}
	if driver != "BACNET_IP" {
		return ErrNotReleasable
	}
	return nil
}

// Send checks an order and gives it to the tag's driver. An error means that
// nothing was sent.
func (w *Writer) Send(ctx context.Context, o *WriteOrder) (*PendingWrite, error) {
	if !o.checked {
		if err := w.Check(ctx, o); err != nil {
			return nil, err
		}
	}
	if !o.Signed && Signatures.WriteNeedsSignature(ctx, o.OrgID, o.Tag.ID) {
		return nil, ErrSignatureNeeded
	}
	if !o.Release {
		if err := CheckInterlocks(ctx, o.Tag.ID, o.Value, o.Source); err != nil {
			return nil, err
		}
	}
	if w.bus == nil {
		return nil, ErrNoBroker
	}
	cmd := models.NewWriteCommand(o.Tag.ID, o.Tag.Code, o.device, o.Tag.DataType)
	cmd.ID, cmd.RecipeRunID, cmd.Release = uuid.NewString(), o.RecipeRunID, o.Release
	if !o.IssuedAt.IsZero() {
		cmd.IssuedAt = o.IssuedAt.UnixMilli()
	}
	body, err := json.Marshal(cmd)
	if err != nil {
		return nil, err
	}
	p := &PendingWrite{ID: cmd.ID, tag: o.Tag, sent: time.Now(), done: make(chan struct{})}
	w.mu.Lock()
	w.pending[p.ID] = p
	p.timer = time.AfterFunc(w.Timeout, func() {
		w.finish(p.ID, 0, WriteOutcome{Err: fmt.Errorf("%w by the gateway within %s: it may be off, or its device may not answer",
			ErrNotConfirmed, w.Timeout)})
	})
	w.mu.Unlock()
	if err := w.bus.Publish("cmd/write/"+strconv.Itoa(o.Tag.GatewayID), string(body)); err != nil {
		w.finish(p.ID, 0, WriteOutcome{Err: ErrNoBroker})
		return nil, fmt.Errorf("%w (%v)", ErrNoBroker, err)
	}
	return p, nil
}

// Write sends an order and waits for its outcome. The error is Send's, or
// the outcome's.
func (w *Writer) Write(ctx context.Context, o *WriteOrder) (WriteOutcome, error) {
	p, err := w.Send(ctx, o)
	if err != nil {
		return WriteOutcome{Err: err}, err
	}
	out := p.Wait(ctx)
	return out, out.Err
}

// Wait is the outcome, at the latest when the driver's time is up. A caller
// that goes away first is told that the write is not confirmed.
func (p *PendingWrite) Wait(ctx context.Context) WriteOutcome {
	select {
	case <-p.done:
		return p.out
	case <-ctx.Done():
		return WriteOutcome{Err: fmt.Errorf("%w: %v", ErrNotConfirmed, ctx.Err()), Took: time.Since(p.sent)}
	}
}

// answered takes a driver's answer, cmd/write/result/{gateway}.
func (w *Writer) answered(topic string, payload []byte) {
	var r models.WriteResult
	gw := resultTopicGateway(topic)
	if gw == 0 || json.Unmarshal(payload, &r) != nil || r.ID == "" {
		return
	}
	out := WriteOutcome{ReadBack: r.ReadBack, Detail: r.Message}
	if !r.Success {
		out.Err = fmt.Errorf("%w: %s", ErrWriteFailed, r.Message)
	}
	w.finish(r.ID, gw, out)
}

// finish ends a pending write, once. An answer counts only when it arrives
// from the gateway the command went to (gateway 0 is the writer itself):
// every edge login may publish on its own gateways' result topics.
func (w *Writer) finish(id string, gateway int, out WriteOutcome) {
	w.mu.Lock()
	p := w.pending[id]
	if p == nil || (gateway != 0 && gateway != p.tag.GatewayID) {
		w.mu.Unlock()
		return
	}
	delete(w.pending, id)
	w.mu.Unlock()
	p.timer.Stop()
	if out.ReadBack != nil {
		// The driver reads the device's own units; people read the tag's.
		cfg := scaling.FromTag(p.tag)
		out.ReadBack = scaling.Convert(out.ReadBack, &cfg).Value
	}
	out.Took = time.Since(p.sent)
	p.out = out
	close(p.done)
}

// resultTopicGateway is the gateway of a cmd/write/result/{gateway} topic, or
// 0 when the topic has another shape.
func resultTopicGateway(topic string) int {
	id, ok := strings.CutPrefix(topic, "cmd/write/result/")
	if !ok {
		return 0
	}
	n, err := strconv.Atoi(id)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// OrderFor is an order for a tag known by its id: the tag as it is now, and
// its organization.
func (w *Writer) OrderFor(ctx context.Context, tagID int) (*WriteOrder, error) {
	t, err := tagstore.Get(ctx, w.db, tagID)
	if err != nil {
		return nil, err
	}
	o := &WriteOrder{Tag: t}
	err = w.db.QueryRowContext(ctx, `SELECT s.org_id FROM gateways g JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id WHERE g.id = $1`, t.GatewayID).Scan(&o.OrgID)
	return o, err
}

// WriteProblem is how the API answers a write that was not made: the status,
// a code for programs and the text for people.
func WriteProblem(err error) (status int, code, message string) {
	var blocked *sequences.BlockedError
	switch {
	case errors.As(err, &blocked):
		return http.StatusConflict, sequences.CodeBlocked, blocked.Error()
	case errors.Is(err, ErrScalingUnknown):
		return http.StatusServiceUnavailable, "config_unavailable", err.Error()
	case errors.Is(err, ErrNoBroker):
		return http.StatusServiceUnavailable, "broker_unavailable", err.Error()
	case errors.Is(err, tagaddr.ErrNotWritten), errors.Is(err, ErrNotReleasable):
		return http.StatusConflict, "not_writable", err.Error()
	case errors.Is(err, ErrTagReadOnly):
		return http.StatusConflict, "read_only", err.Error()
	case errors.Is(err, ErrWriteAdminOnly):
		return http.StatusForbidden, "write_admin_only", err.Error()
	case errors.Is(err, ErrSignatureNeeded):
		return http.StatusForbidden, "signature_required", err.Error()
	case errors.Is(err, ErrWriteFailed):
		return http.StatusConflict, "write_failed", err.Error()
	case errors.Is(err, ErrNotConfirmed):
		return http.StatusAccepted, "not_confirmed", err.Error()
	}
	return http.StatusBadRequest, "invalid_value", err.Error()
}

// Record adds the outcome to the write's audit entry.
func (out *WriteOutcome) Record(details map[string]interface{}) {
	if out.Err != nil {
		details["error"] = out.Err.Error()
	}
	if out.ReadBack != nil {
		details["read_back"] = out.ReadBack
	}
	if out.Err == nil && out.Detail != "" {
		details["result"] = out.Detail
	}
}

// writeAnswer is the API's answer to a write: 200 confirmed, with what the
// device holds; 202 sent but not confirmed in time; anything else is why it
// was not made.
func writeAnswer(out *WriteOutcome) (int, gin.H) {
	body := gin.H{"confirmed": out.Err == nil}
	if out.ReadBack != nil {
		body["read_back"] = out.ReadBack
	}
	if out.Took > 0 {
		body["took_ms"] = out.Took.Milliseconds()
	}
	if out.Err == nil {
		body["message"] = cmp.Or(out.Detail, "written and confirmed by the device")
		return http.StatusOK, body
	}
	status, code, message := WriteProblem(out.Err)
	body["code"], body["message"] = code, message
	if status != http.StatusAccepted {
		body["error"] = message
	}
	var b *sequences.BlockedError
	if errors.As(out.Err, &b) {
		body["interlock_id"], body["interlock"], body["condition"], body["reason"] = b.InterlockID, b.Interlock, b.Condition, b.Reason
	}
	return status, body
}
