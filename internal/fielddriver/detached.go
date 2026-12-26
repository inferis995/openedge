package fielddriver

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Detached is a runtime without a database and a broker: load gives the
// configuration, and what the driver publishes goes to publish, the values of
// the tags as well as the rest (health, diagnostics, results of the writes).
// Package drivertest tests the protocols with it.
func Detached(name string, newProtocol func(*Runtime) Protocol, load func() (models.Gateway, []models.Tag), publish func(topic string, payload []byte)) *Runtime {
	r := newRuntime(name, 1)
	r.OrgID, r.conn = 1, published(publish)
	r.maxAge = func(context.Context) time.Duration { return 30 * time.Second }
	r.gate = newGate(func(v models.TagPayload) {
		r.enqueue(v.TagID, func() {
			payload, err := json.Marshal(v)
			if err != nil {
				panic(err)
			}
			publish(ValueTopic(v.TagID), payload)
		})
	}, func(*models.Tag, interface{}, time.Time, bool) {}, func() (time.Duration, float64) { return time.Minute, 0 })
	r.load = func(context.Context) (*Config, map[int]string, error) {
		g, tags := load()
		c := &Config{Gateway: g, OrgID: 1, OrgName: "Org", Site: "Site", Area: "Area", all: tags}
		for i := range tags {
			if tags[i].Enabled {
				c.Tags = append(c.Tags, tags[i])
			}
		}
		return c, nil, nil
	}
	r.proto = newProtocol(r)
	return r
}

// ValueTopic is where a detached runtime publishes a tag.
func ValueTopic(tag int) string { return fmt.Sprintf("value/%d", tag) }

// Reload has the runtime read its configuration again, as the message of the
// platform does.
func (r *Runtime) Reload() {
	select {
	case r.reload <- struct{}{}:
	default:
	}
}

// Command is a write, as it arrives from the platform.
func (r *Runtime) Command(cmd models.WriteCommand) { //nolint:gocritic // hugeParam: it is kept
	payload, err := json.Marshal(cmd)
	if err != nil {
		panic(err)
	}
	r.onWrite("", payload)
}

type published func(topic string, payload []byte)

func (p published) PublishNow(topic string, payload interface{}, qos byte, retained bool) error {
	return p.PublishQuiet(topic, payload, qos, retained)
}

func (p published) PublishQuiet(topic string, payload interface{}, _ byte, _ bool) error {
	switch v := payload.(type) {
	case []byte:
		p(topic, v)
	case string:
		p(topic, []byte(v))
	default:
		return fmt.Errorf("a payload of type %T", payload)
	}
	return nil
}
