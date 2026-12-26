// driver-mqtt reads the topics of a plant's broker, or of the platform's own,
// and publishes commands on them (docs/drivers/MQTT.md): one gateway, one
// broker. What it shares with the other drivers is internal/fielddriver.
package main

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/decoder"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/logging"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqttsource"
)

func main() { fielddriver.Main("mqtt", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol {
	return &protocol{r: r, seed: maphash.MakeSeed()}
}

type protocol struct {
	r    *fielddriver.Runtime
	cfg  mqttsource.Config
	link *link
	seed maphash.Seed

	// mu is held while a message is read, and by Configure.
	mu     sync.Mutex
	topics map[string]*topic
}

// topic is one subscription, for all the tags that read it.
type topic struct {
	tags []*source
	last uint64 // the hash of the last message that was news
}

// source is what a tag reads in the messages of its topic.
type source struct {
	tag  models.Tag
	path decoder.Path
	text bool // the tag is a STRING
	// heard is the connection on which the tag last had news.
	heard int
	found bool // a decoded message had this tag's value
}

// Configure takes the broker and the topics.
func (p *protocol) Configure(_ context.Context, cfg *fielddriver.Config) error {
	fresh := cfg.ConnectionChanged || p.link == nil
	if fresh {
		p.Close()
		c, err := mqttsource.ParseConfig(cfg.Connection(), cfg.Gateway.ID)
		if err == nil && c.Decode != nil {
			err = c.Decode.Check()
		}
		if err != nil {
			return err
		}
		p.cfg = c
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	known := map[int]*source{}
	for _, t := range p.topics {
		for _, s := range t.tags {
			known[s.tag.ID] = s
		}
	}
	old := p.topics
	p.topics = map[string]*topic{}
	var again []string
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		s, err := p.source(t)
		if err != nil {
			cfg.Reject(t.ID, err)
			continue
		}
		if k := known[t.ID]; k != nil && k.reads(s) {
			s.heard, s.found = k.heard, k.found
		} else if old[t.Code] != nil {
			again = append(again, t.Code)
		}
		if p.topics[t.Code] == nil {
			p.topics[t.Code] = &topic{}
			if old[t.Code] != nil {
				p.topics[t.Code].last = old[t.Code].last
			}
		}
		p.topics[t.Code].tags = append(p.topics[t.Code].tags, s)
	}
	if fresh {
		p.link = newLink(p.r, &p.cfg, p.read, p.refused)
	}
	p.link.want(p.topics, again)
	if fresh {
		p.link.start()
	}
	return nil
}

func (p *protocol) source(t *models.Tag) (*source, error) {
	if err := decoder.CheckAddress(t.Code, t.JsonPath); err != nil {
		return nil, err
	}
	dt, _ := models.ParseDataType(t.DataType)
	s := &source{tag: *t, text: dt.Kind == models.KindString}
	if t.JsonPath != nil {
		s.path, _ = decoder.ParsePath(*t.JsonPath)
	}
	if p.cfg.Decode != nil && len(s.path) == 0 {
		s.path = decoder.Path{t.Alias}
	}
	return s, nil
}

// reads says whether two tags read the same thing.
func (s *source) reads(o *source) bool {
	return s.tag.Code == o.tag.Code && s.tag.DataType == o.tag.DataType && fmt.Sprintf("%q", s.path) == fmt.Sprintf("%q", o.path)
}

// Close leaves the broker.
func (p *protocol) Close() {
	if p.link != nil {
		p.link.close()
		p.link = nil
	}
	p.topics = nil
}

// read takes a message. It runs for one message at a time.
func (p *protocol) read(m *message) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t := p.topics[m.topic]
	if t == nil {
		p.link.unwanted(m.topic)
		return
	}
	sum := maphash.Bytes(p.seed, m.payload)
	var tags []*source
	for _, s := range t.tags {
		if m.retained && (s.heard == m.connection || (m.resumed && s.heard > 0 && sum == t.last)) {
			continue // the tag has had this, or something newer
		}
		if !m.retained {
			s.heard = m.connection
		}
		tags = append(tags, s)
	}
	if !m.retained {
		t.last = sum
	}
	switch {
	case len(tags) == 0:
	case len(m.payload) > decoder.MaxPayload:
		p.failed(tags, fmt.Errorf("a message of %d bytes: the limit is %d", len(m.payload), decoder.MaxPayload))
	case p.cfg.Decode != nil:
		p.decode(m, tags)
	default:
		doc := parse(m.payload)
		common := common(&p.cfg, m, doc.root)
		for _, s := range tags {
			r := common
			r.Tag = s.tag.ID
			if r.Err == nil {
				r.Value, r.Err = doc.value(s)
			}
			p.r.Report(r)
		}
	}
}

// decode reads a message with the gateway's decoder: records of values, each
// with its own time, the oldest first.
func (p *protocol) decode(m *message, tags []*source) {
	res, err := p.cfg.Decode.Decode(m.payload, m.topic, time.Now())
	for _, line := range res.Logs {
		logging.Debugf("decoder (%s): %s", m.topic, line)
	}
	if err != nil {
		p.failed(tags, err)
		return
	}
	for _, s := range tags {
		var readings []fielddriver.Reading
		for _, sample := range res.Samples {
			if v, ok := s.path.Lookup(sample.Values); ok {
				r := timed(m, sample.Time, sample.Timed)
				r.Tag = s.tag.ID
				r.Value, r.Err = scalar(v, s.text)
				readings = append(readings, r)
			}
		}
		for i, r := range readings {
			r.NoAlarms = i < len(readings)-1 && !p.cfg.AlarmsOnHistory
			p.r.Report(r)
		}
		// A device sends messages of several kinds, and one without a tag's
		// value says nothing of the tag. When none has had it since the start
		// the name may be wrong.
		if s.found = s.found || len(readings) > 0; !s.found && len(res.Samples) > 0 {
			p.r.Report(fielddriver.Reading{Tag: s.tag.ID, Err: fielddriver.Fault{Reason: models.ReasonNoData,
				Err: fmt.Errorf("no message has had %q yet: this one has %s", s.path, fields(res.Samples[0].Values))}})
		}
	}
}

func (p *protocol) failed(tags []*source, err error) {
	for _, s := range tags {
		p.r.Report(fielddriver.Reading{Tag: s.tag.ID, Err: err})
	}
}

// refused is a topic the broker does not let this user read.
func (p *protocol) refused(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if t := p.topics[name]; t != nil {
		p.failed(t.tags, errors.New("the broker does not allow the gateway's user to read this topic"))
	}
}

// Write publishes a value. MQTT has no answer from the device: the outcome is
// the next message of the tag's topic.
func (p *protocol) Write(ctx context.Context, w *fielddriver.Write) (fielddriver.Written, error) {
	if w.Release {
		return fielddriver.Written{}, errors.New("a point is released on BACnet only")
	}
	s, err := p.source(w.Tag)
	if err != nil {
		return fielddriver.Written{}, err
	}
	payload, err := command(w.Value, w.Tag.JsonPath, s.path)
	if err != nil {
		return fielddriver.Written{}, err
	}
	to := w.Tag.Code + p.cfg.WriteSuffix
	if err := p.link.publish(ctx, to, payload, p.cfg.WriteRetained); err != nil {
		return fielddriver.Written{}, err
	}
	return fielddriver.Written{Later: true, Message: fmt.Sprintf("published to %s; whether the device took it is in its next message", to)}, nil
}
