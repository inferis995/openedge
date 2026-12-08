package cluster

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Two servers (two pools on one database) tick the same job at once: it
// runs on one; once done, the next tick runs again; another job is not
// held by it.
func TestExclusiveOneServerAtATime(t *testing.T) {
	a, b := testDB(t), testDB(t)
	ctx := context.Background()
	var runs int32
	inside := make(chan struct{})
	release := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ran, err := Exclusive(ctx, a, "test-job", func(context.Context) {
			atomic.AddInt32(&runs, 1)
			close(inside)
			<-release
		})
		if err != nil || !ran {
			t.Errorf("first server: ran %v, %v", ran, err)
		}
	}()
	<-inside
	ran, err := Exclusive(ctx, b, "test-job", func(context.Context) { atomic.AddInt32(&runs, 1) })
	if err != nil || ran {
		t.Fatalf("second server ran the job while the first did: %v %v", ran, err)
	}
	other, err := Exclusive(ctx, b, "another-job", func(context.Context) {})
	if err != nil || !other {
		t.Fatalf("another job was held: %v %v", other, err)
	}
	close(release)
	wg.Wait()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ran, err = Exclusive(ctx, b, "test-job", func(context.Context) { atomic.AddInt32(&runs, 1) })
		if err != nil {
			t.Fatal(err)
		}
		if ran || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ran || atomic.LoadInt32(&runs) != 2 {
		t.Fatalf("after the first: ran %v, %d runs", ran, runs)
	}
}
