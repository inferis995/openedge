package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

var errWritesOff = errors.New("commands are off for this gateway: switch them on in its settings (writes_enabled)")

// settleTime is how long an object can take to show what it was told.
const settleTime = 2 * time.Second

// write commands a point at the gateway's priority, or gives that priority back,
// and reads who holds the point after it.
func (n *network) write(ctx context.Context, w *fielddriver.Write) (fielddriver.Written, error) {
	n.mu.Lock()
	p := n.view.points[w.Tag.ID]
	n.mu.Unlock()
	var value interface{} // nil: given back
	var err error
	switch {
	case !n.cfg.WritesEnabled:
		err = errWritesOff
	case !reportable(p):
		err = fmt.Errorf("only a present value is commanded, not %s", bacnet.PropertyName(p.ref.Property))
	case !bacnet.IsCommandable(p.ref.Object.Type):
		err = fmt.Errorf("%s points are not commanded: only outputs and values are", bacnet.ObjectTypeName(p.ref.Object.Type))
	case !w.Release:
		value, err = bacnet.PresentValueFor(p.ref.Object.Type, w.Value)
	}
	if err != nil {
		return fielddriver.Written{}, err
	}
	c, dev, err := n.answering(p.ref.Device)
	if err != nil {
		return fielddriver.Written{}, err
	}
	prio := n.cfg.WritePriority
	err = c.WriteProperty(ctx, dev.Addr, p.ref.Object, bacnet.PropPresentValue, nil, value, prio)
	silent := errors.Is(err, bacnet.ErrTimeout)
	if err != nil && !silent {
		return fielddriver.Written{}, fmt.Errorf("the device refused: %w", err)
	}
	// The one that did not confirm may hold the value all the same, at our
	// priority, until somebody releases it.
	done, undone := n.readBack(ctx, c, dev, p, value)
	switch {
	case silent && undone != nil:
		return done, fmt.Errorf("the device did not confirm the command, and it has no effect: %w", undone)
	case silent && done.ReadErr != nil:
		return fielddriver.Written{}, fmt.Errorf("%w: the command may have been carried out, and hold the point at priority %d", err, prio)
	}
	return done, undone
}

// holder is who holds a point: the highest priority in use, 0 for none, and
// what ours has. known is false for an object without priorities.
type holder struct {
	known  bool
	active int
	ours   interface{}
}

func holderOf(r *bacnet.PropertyResult, prio uint8) holder {
	slots, _ := r.Value.([]interface{})
	if r.Err != nil || len(slots) != bacnet.MaxPriority {
		return holder{}
	}
	h := holder{known: true, ours: slots[prio-1]}
	for i, v := range slots {
		if v != nil {
			h.active = i + 1
			break
		}
	}
	return h
}

// readBack reads what became of a command. A higher priority that holds the
// point is an error, which names it: the point does not do what it was told.
func (n *network) readBack(ctx context.Context, c *bacnet.Client, dev bacnet.Device, p *point, written interface{}) (fielddriver.Written, error) {
	plan := bacnet.NewPlan(dev, []bacnet.PointRef{{Object: p.ref.Object, Property: bacnet.PropPresentValue},
		{Object: p.ref.Object, Property: bacnet.PropStatusFlags}, {Object: p.ref.Object, Property: bacnet.PropPriorityArray}})
	prio := int(n.cfg.WritePriority)
	same := func(v interface{}) bool {
		a, err1 := bacnet.Plain(written)
		b, err2 := bacnet.Plain(v)
		return err1 == nil && err2 == nil && models.SameValue(a, b, p.tag.DataType)
	}
	for end := time.Now().Add(settleTime); ; {
		res, err := c.Read(ctx, dev, plan)
		if err == nil {
			err = res[0].Err
		}
		if err != nil {
			return fielddriver.Written{ReadErr: err, Message: fmt.Sprintf("written at priority %d; it could not be read back: %v", prio, err)}, nil
		}
		pv, h := res[0].Value, holderOf(&res[2], n.cfg.WritePriority)
		settled := written == nil || same(pv)
		if h.known {
			ours := h.ours == nil
			if written != nil {
				ours = h.ours != nil && same(h.ours)
			}
			settled = ours && (settled || h.active < prio)
		}
		if !settled && time.Now().Before(end) {
			select {
			case <-time.After(settleTime / 10):
				continue
			case <-ctx.Done():
			}
		}
		flags := bacnet.StatusFlagsOf(res[1].Value)
		n.out.Lock()
		p.told = time.Now() // a reading asked before the command is older than this
		seen := p.reading(pv, nil, flags, nil)
		n.r.Report(seen)
		n.out.Unlock()
		message, err := outcome(prio, written == nil, settled, h, seen.Value)
		if err != nil {
			return fielddriver.Written{}, err
		}
		// The value is reported already, with the flags the device gives it.
		return fielddriver.Written{Read: seen.Value, Message: message, Later: seen.Err != nil || seen.Quality != models.QualityGood}, nil
	}
}

// outcome says how a command ended.
func outcome(prio int, release, settled bool, h holder, value interface{}) (string, error) {
	switch {
	case release && !h.known:
		return "given back; the device does not say who holds the point", nil
	case release && !settled:
		return "", fmt.Errorf("given back, but priority %d still holds %v", prio, h.ours)
	case release && h.active == 0:
		return fmt.Sprintf("released priority %d: the point is at its relinquish default, %v", prio, value), nil
	case release:
		return fmt.Sprintf("released priority %d: priority %d now holds the point at %v", prio, h.active, value), nil
	case h.known && h.active != 0 && h.active < prio:
		return "", fmt.Errorf("written at priority %d, but priority %d is higher and holds the point at %v: the command takes effect when that one is released", prio, h.active, value)
	case !settled:
		return "", fmt.Errorf("written at priority %d, but the point is at %v", prio, value)
	case !h.known:
		return "written and read back: this point has no priorities", nil
	}
	return fmt.Sprintf("written at priority %d and read back", prio), nil
}

// auditEntry records what the device made of a change that core-api only asked
// for. A command is not here: core-api hears its outcome and records it.
func (n *network) auditEntry(action string, details map[string]interface{}, ok bool) {
	if n.r.DB == nil {
		return
	}
	body, err := json.Marshal(details)
	if err != nil {
		log.Printf("audit: %v", err)
		return
	}
	source := n.source()
	n.spawn("the audit", func() {
		// Also of a gateway that is being switched off.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(n.ctx), 5*time.Second)
		defer cancel()
		if _, err := n.r.DB.ExecContext(ctx, `
			INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success)
			VALUES (NULL, $1, $2, '0.0.0.0', $3, $4, $5)`, source, action, "openedge/"+source, body, ok); err != nil {
			log.Printf("audit: %v", err)
		}
	})
}

// source is what the driver signs with what it changes.
func (n *network) source() string { return fmt.Sprintf("driver-bacnet:%d", n.r.GatewayID) }
