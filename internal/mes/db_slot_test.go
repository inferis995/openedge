package mes

import (
	"context"
	"sync"
	"testing"
	"time"
)

// Two core-api (high availability: both active during a switchover, or
// several behind a balancer) each run the MES runtime on the same values:
// one automatic SPC subgroup is stored per characteristic and sampling
// slot, whichever runtime takes it first, and only that one is judged.
func TestAutomaticSamplesOncePerSlotWithTwoRuntimes(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	alarms := 0
	var mu sync.Mutex
	hooks := Hooks{SPCAlarm: func(context.Context, int, int, bool, int, string, string, float64, time.Time) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		alarms++
		return alarms, nil
	}}
	st.Hooks = hooks
	vars, err := st.SaveCharacteristic(ctx, 1, 0, &Characteristic{Name: "Diametro", Chart: "imr", SubgroupSize: 1, TagID: intp(4),
		Sampling: "auto", IntervalS: 10, Enabled: true})
	must(t, err)
	attr, err := st.SaveCharacteristic(ctx, 1, 0, &Characteristic{Name: "Scarti", Chart: "p", SubgroupSize: 25, TagID: intp(2),
		SizeTagID: intp(1), Sampling: "auto", IntervalS: 10, Enabled: true})
	must(t, err)

	// Two runtimes, each with its own store on the same database.
	rts := []*Runtime{NewRuntime(&Store{DB: conn, Hooks: hooks}), NewRuntime(&Store{DB: conn, Hooks: hooks})}
	for _, rt := range rts {
		rt.reload(ctx, true)
		if len(rt.chars) != 2 {
			t.Fatalf("the runtime follows %d characteristics, want 2", len(rt.chars))
		}
	}
	// Slot-aligned start; the second runtime ticks 3 s later in each slot
	// (its clock and its ticker are its own) — same slot.
	t0 := time.Unix(SampleSlot(time.Now(), 10)*10-100, 0)
	const slots = 6
	var wg sync.WaitGroup
	for i, rt := range rts {
		wg.Add(1)
		go func(i int, rt *Runtime) {
			defer wg.Done()
			for k := 0; k <= slots; k++ {
				at := t0.Add(time.Duration(k)*10*time.Second + time.Duration(1+3*i)*time.Second)
				for tag, v := range map[int]float64{4: 10 + float64(k%3)/100, 1: float64(100 * (k + 1)), 2: float64(3 * (k + 1))} {
					rt.handleValue(ctx, valueMsg{tag: tag, value: v, ok: true, at: at})
				}
				rt.tickSamples(ctx, at)
				// Again later in the same slot: nothing new.
				rt.tickSamples(ctx, at.Add(5*time.Second))
			}
		}(i, rt)
	}
	wg.Wait()

	count := func(char int) (n, distinct int) {
		t.Helper()
		must(t, conn.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(DISTINCT slot) FROM quality_samples WHERE characteristic_id = $1 AND source = 'auto'`,
			char).Scan(&n, &distinct))
		return
	}
	// The variables chart: a subgroup in each of the 7 slots.
	if n, d := count(vars.ID); n != slots+1 || d != n {
		t.Fatalf("variables chart: %d samples in %d slots, want %d, one per slot", n, d, slots+1)
	}
	// The p chart: the first slot is where the counters start, then one
	// subgroup per slot (100 inspected, 3 defective).
	if n, d := count(attr.ID); n != slots || d != n {
		t.Fatalf("p chart: %d samples in %d slots, want %d, one per slot", n, d, slots)
	}
	var size int
	var defects float64
	must(t, conn.QueryRowContext(ctx, `SELECT MIN(sample_size), MAX(defects) FROM quality_samples WHERE characteristic_id = $1`, attr.ID).
		Scan(&size, &defects))
	if size != 100 || defects != 3 {
		t.Fatalf("p chart subgroups: size %d defects %v, want 100 and 3", size, defects)
	}

	// A sample of a slot already stored is dropped, not an error to log.
	slot := SampleSlot(t0.Add(10*time.Second), 10)
	at := t0.Add(10 * time.Second)
	if _, err := st.AddSample(ctx, 1, vars.ID, &SampleInput{Values: []float64{9.9}, TakenAt: &at, Slot: &slot}, "auto", "auto"); err != ErrSlotTaken {
		t.Fatalf("a taken slot: %v", err)
	}
	// Manual samples carry no slot: any number of them.
	for i := 0; i < 2; i++ {
		if _, err := st.AddSample(ctx, 1, vars.ID, &SampleInput{Values: []float64{10}}, "manual", "op"); err != nil {
			t.Fatal(err)
		}
	}
	// A restarted runtime starts after the last slot stored.
	rt := NewRuntime(&Store{DB: conn})
	rt.reload(ctx, true)
	if got, want := rt.chars[vars.ID].slot, SampleSlot(time.Now(), 10); got < want-1 || got > want {
		t.Fatalf("restored slot %d, want about %d", got, want)
	}
}
