package fdd

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
)

// The learning detector's pass over one unit: it (re)trains the model on the
// unit's own history once a day, then judges the latest buckets.

// gateRole is the role that says the unit runs: its buckets only count
// while it does.
func gateRole(template string) string {
	switch template {
	case TplAHU:
		return "supply_fan"
	case TplFCU:
		return "fan"
	case TplChiller, TplBoiler:
		return "run"
	}
	return ""
}

// LearnConfig scales the detector (the acceptance run shortens it).
type LearnConfig struct {
	// BucketS is the bucket length (default 300 s).
	BucketS int
	// RetrainAfter is how old a model may get (default 24 h).
	RetrainAfter time.Duration
}

func (c LearnConfig) bucket() int {
	if c.BucketS <= 0 {
		return DefaultBucket
	}
	return c.BucketS
}

// series reads a tag's history for (from, to].
func (st *Store) series(ctx context.Context, tag int, from, to time.Time) ([]calc.Sample, error) {
	return calc.History(ctx, st.DB, tag, from.UnixMilli(), to.UnixMilli(), 500_000)
}

// rows reads a unit's buckets over (from, to].
func (st *Store) rows(ctx context.Context, e *Equipment, target string, inputs []string, from, to time.Time, bucketS int) ([]Row, error) {
	ts, err := st.series(ctx, e.Roles[target], from, to)
	if err != nil {
		return nil, err
	}
	ins := make([][]calc.Sample, len(inputs))
	for i, in := range inputs {
		if ins[i], err = st.series(ctx, e.Roles[in], from, to); err != nil {
			return nil, err
		}
	}
	var gate []calc.Sample
	if g := gateRole(e.Template); g != "" && e.Roles[g] > 0 {
		if gate, err = st.series(ctx, e.Roles[g], from, to); err != nil {
			return nil, err
		}
	}
	// Align the buckets on the bucket length.
	step := int64(bucketS) * 1000
	start := from.UnixMilli() / step * step
	return Buckets(ts, ins, gate, start, to.UnixMilli(), bucketS), nil
}

// boundInputs are the template's learning inputs the unit binds.
func boundInputs(e *Equipment) (string, []string) {
	target, inputs := learnSpec(e.Template)
	if target == "" || e.Roles[target] <= 0 {
		return "", nil
	}
	var out []string
	for _, in := range inputs {
		if e.Roles[in] > 0 {
			out = append(out, in)
		}
	}
	return target, out
}

// Learn runs the detector on one unit: retrains when due, then judges the
// latest buckets, opening or clearing the unit's learned fault.
func (st *Store) Learn(ctx context.Context, e *Equipment, s Settings, now time.Time, cfg LearnConfig) (Transition, *Finding, error) {
	target, inputs := boundInputs(e)
	if target == "" || len(inputs) == 0 {
		return Transition{Action: "none"}, nil, nil
	}
	bucket := cfg.bucket()
	retrain := cfg.RetrainAfter
	if retrain <= 0 {
		retrain = 24 * time.Hour
	}
	if e.Model == nil || e.ModelAt == nil || now.Sub(*e.ModelAt) > retrain || !sameInputs(e.Model, target, inputs) {
		from := now.Add(-time.Duration(s.LearningDays) * 24 * time.Hour)
		rows, err := st.rows(ctx, e, target, inputs, from, now, bucket)
		if err != nil {
			return Transition{}, nil, err
		}
		m, err := Fit(target, inputs, rows)
		if errors.Is(err, ErrNotEnoughData) {
			// Not enough history yet: nothing to judge with.
			return Transition{Action: "none"}, nil, nil
		}
		if err != nil {
			return Transition{}, nil, err
		}
		m.BucketS = bucket
		if err := st.SaveModel(ctx, e.OrgID, e.ID, m); err != nil {
			return Transition{}, nil, err
		}
		t := now
		e.Model, e.ModelAt = m, &t
	}
	if !e.Model.Usable() {
		return Transition{Action: "none"}, nil, nil
	}
	from := now.Add(-time.Duration((MinRun+1)*bucket) * time.Second)
	recent, err := st.rows(ctx, e, target, inputs, from, now, bucket)
	if err != nil {
		return Transition{}, nil, err
	}
	f := e.Model.Detect(recent, ZLimit, MinRun)
	if len(recent) == 0 {
		return Transition{Action: "none"}, nil, nil
	}
	if f.Deviation {
		tr, err := st.OpenLearned(ctx, e, f, now)
		return tr, &f, err
	}
	// Back within three quarters of the limit: the deviation is over.
	if math.Abs(f.Z) < 0.75*ZLimit {
		tr, err := st.ClearLearned(ctx, e.OrgID, e.ID, now)
		return tr, &f, err
	}
	return Transition{Action: "none"}, &f, nil
}

func sameInputs(m *Model, target string, inputs []string) bool {
	if m.Target != target || len(m.Inputs) != len(inputs) {
		return false
	}
	for i := range inputs {
		if m.Inputs[i] != inputs[i] {
			return false
		}
	}
	return true
}
