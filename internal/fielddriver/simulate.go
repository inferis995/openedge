package fielddriver

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
)

// simulator stands in for the device of a gateway with "simulation" on in its
// connection_config: a plant's screens, alarms and trends can be prepared, and
// people trained, before there is a plant. Every value says that it is
// simulated.
type simulator struct {
	r       *Runtime
	start   time.Time
	mu      sync.Mutex
	written map[int]interface{}
}

func newSimulator(r *Runtime) *simulator {
	return &simulator{r: r, start: time.Now(), written: map[int]interface{}{}}
}

// Scan gives each tag a slow wave over its raw range, each with its own pace;
// a written tag holds what was written.
func (s *simulator) Scan(_ context.Context, g *Group) error {
	t := time.Since(s.start).Seconds()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, tag := range g.Tags {
		v, ok := s.written[tag.ID]
		if !ok {
			v = wave(tag, t)
		}
		s.r.Report(Reading{Tag: tag.ID, Value: v, Quality: models.QualityUncertain, Reason: models.ReasonSimulated})
	}
	return nil
}

func wave(tag *models.Tag, t float64) interface{} {
	period := 60 + float64(tag.ID*37%240) // seconds, one to five minutes
	x := (1 + math.Sin(2*math.Pi*t/period+float64(tag.ID))) / 2
	dt, _ := models.ParseDataType(tag.DataType)
	switch dt.Kind {
	case models.KindBool:
		return x > 0.5
	case models.KindString:
		return "simulated"
	}
	lo, hi := 0.0, 100.0
	if tag.ScalingEnabled {
		cfg := scaling.FromTag(tag)
		if lo, hi = cfg.RawMin, cfg.RawMax; cfg.Mode == scaling.Table && len(cfg.Table) > 0 {
			lo, hi = cfg.Table[0].Raw, cfg.Table[len(cfg.Table)-1].Raw
		}
	}
	v := lo + x*(hi-lo)
	if dt.Integer() {
		v = math.Round(v)
	}
	return v
}

// Write keeps a value until the driver starts again.
func (s *simulator) Write(_ context.Context, w *Write) (Written, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w.Release {
		delete(s.written, w.Tag.ID)
		return Written{Message: "released (simulated)"}, nil
	}
	s.written[w.Tag.ID] = w.Value
	return Written{Read: w.Value, Message: "written (simulated)"}, nil
}
