package memo

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCacheKeepsForTTL(t *testing.T) {
	now := time.Unix(1000, 0)
	c := &Cache[int, int]{TTL: 10 * time.Second, Now: func() time.Time { return now }}
	calls := 0
	fn := func() (int, error) { calls++; return calls, nil }
	if v, _ := c.Get(1, fn); v != 1 {
		t.Fatalf("first: %d", v)
	}
	now = now.Add(9 * time.Second)
	if v, _ := c.Get(1, fn); v != 1 || calls != 1 {
		t.Fatalf("within the TTL: %d after %d calls", v, calls)
	}
	if v, _ := c.Get(2, fn); v != 2 {
		t.Fatalf("another key: %d", v)
	}
	now = now.Add(2 * time.Second)
	if v, _ := c.Get(1, fn); v != 3 {
		t.Fatalf("after the TTL: %d", v)
	}
	c.Forget(1)
	if v, _ := c.Get(1, fn); v != 4 {
		t.Fatalf("forgotten: %d", v)
	}
}

func TestCacheErrorNotKept(t *testing.T) {
	c := &Cache[string, int]{TTL: time.Minute}
	boom := errors.New("boom")
	if _, err := c.Get("k", func() (int, error) { return 0, boom }); !errors.Is(err, boom) {
		t.Fatalf("error: %v", err)
	}
	if v, err := c.Get("k", func() (int, error) { return 7, nil }); err != nil || v != 7 {
		t.Fatalf("after an error: %d %v", v, err)
	}
}

func TestCacheComputesOnceForConcurrentCallers(t *testing.T) {
	c := &Cache[int, int]{TTL: time.Minute}
	var calls int32
	release := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := c.Get(1, func() (int, error) {
				atomic.AddInt32(&calls, 1)
				<-release
				return 42, nil
			})
			if err != nil || v != 42 {
				t.Errorf("got %d %v", v, err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if calls != 1 {
		t.Fatalf("computed %d times", calls)
	}
}

func TestCacheForgetWhileComputing(t *testing.T) {
	c := &Cache[int, int]{TTL: time.Minute}
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_, _ = c.Get(1, func() (int, error) { close(started); <-release; return 1, nil })
	}()
	<-started
	c.Forget(1)
	close(release)
	<-done
	if v, _ := c.Get(1, func() (int, error) { return 2, nil }); v != 2 {
		t.Fatalf("a value computed across a Forget was kept: %d", v)
	}
}

func TestCacheStaleWhileRefreshing(t *testing.T) {
	var mu sync.Mutex
	now := time.Unix(1000, 0)
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	c := &Cache[int, int]{TTL: 10 * time.Second, Stale: 20 * time.Second, Now: clock}
	var calls int32
	fn := func() (int, error) { return int(atomic.AddInt32(&calls, 1)), nil }
	if v, _ := c.Get(1, fn); v != 1 {
		t.Fatalf("first: %d", v)
	}
	mu.Lock()
	now = now.Add(15 * time.Second)
	mu.Unlock()
	// Past the TTL, within Stale: the old value at once, a new one computed.
	if v, _ := c.Get(1, fn); v != 1 {
		t.Fatalf("stale: %d", v)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if v, _ := c.Get(1, func() (int, error) { t.Error("computed in the foreground"); return 0, nil }); v == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the background refresh never landed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Past TTL+Stale: computed while the caller waits.
	mu.Lock()
	now = now.Add(time.Minute)
	mu.Unlock()
	if v, _ := c.Get(1, fn); v != 3 {
		t.Fatalf("expired: %d", v)
	}
}
