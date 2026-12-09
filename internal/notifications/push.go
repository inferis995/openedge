package notifications

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/push"
)

// pushDeliverer is what the push channel needs of internal/push (a fake in
// the tests).
type pushDeliverer interface {
	Enabled() bool
	Deliver(ctx context.Context, a *push.Alert) (push.Report, error)
}

// pushChannel sends alarms as Web Push notifications to the devices of the
// users of the event's organization (docs/modules/MOBILE.md). Unlike the other
// channels it has no destination of its own: each user chose their devices
// and their preferences (lowest severity, quiet hours), which push applies
// per user after the platform-wide filters of the Dispatcher.
//
// On unless notif_push_enabled is "false", and only when the server has its
// VAPID keys (ENCRYPTION_KEY set).
type pushChannel struct {
	svc     pushDeliverer
	enabled bool
}

func newPushChannel(svc pushDeliverer, cfg map[string]string) Channel {
	enabled := svc != nil && svc.Enabled() && !strings.EqualFold(strings.TrimSpace(cfg["notif_push_enabled"]), "false")
	return &pushChannel{svc: svc, enabled: enabled}
}

func (p *pushChannel) Name() string  { return "push" }
func (p *pushChannel) Enabled() bool { return p.enabled }

func (p *pushChannel) Send(ctx context.Context, e *Event) error {
	rep, err := p.svc.Deliver(ctx, &push.Alert{
		AlarmID: e.AlarmID, OrgID: e.OrgID, TagAlias: e.TagAlias, Severity: e.Severity, Status: e.Status,
		Value: e.Value, Threshold: e.Threshold, Description: e.Description, OccurredAt: e.OccurredAt, UserIDs: e.UserIDs,
	})
	if err != nil {
		return err
	}
	if rep.Recipients > 0 || rep.Removed > 0 {
		log.Printf("[NOTIF/push] alarm %d: %d sent, %d failed, %d expired removed, %d filtered by preferences",
			e.AlarmID, rep.Sent, rep.Failed, rep.Removed, rep.Skipped)
	}
	if rep.Recipients > 0 && rep.Sent == 0 && rep.Failed > 0 {
		return errors.New("no device could be reached")
	}
	return nil
}

// SetPush gives the Dispatcher the Web Push service (core-api, at start) and
// rebuilds the channels so that push is among them at once.
func (d *Dispatcher) SetPush(s *push.Service) {
	d.mu.Lock()
	if s != nil {
		d.push = s
	}
	d.mu.Unlock()
	d.reload()
}
