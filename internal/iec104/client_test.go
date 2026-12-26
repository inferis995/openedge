package iec104

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/iec104/iec104test"
)

// An answer that came before the connection was lost counts, although both are
// there when they are looked at.
func TestAnswerBeforeTheLoss(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(io.EOF)
	for range 100 { // select takes one of the two at random
		r := &request{l: &link{ctx: ctx}, answers: make(chan *ASDU, 1)}
		r.answers <- &ASDU{COT: CotActCon}
		if err := r.confirmed(t.Context(), time.Minute); err != nil {
			t.Fatal(err)
		}
		if err := r.terminated(t.Context(), time.Minute); !errors.Is(err, errLost) {
			t.Fatalf("without an answer: %v", err)
		}
	}
}

// A station that never says that it finished does not keep an interrogation
// going: not with values that change meanwhile, nor by sending the ones it was
// asked for for ever.
func TestInterrogationWithoutAnEnd(t *testing.T) {
	t.Parallel()
	const spontaneous, interrogated = 3, 20
	for name, c := range map[string]struct {
		cause            int
		silence, longest time.Duration
	}{
		"values change":         {spontaneous, time.Second, time.Hour},
		"it repeats its answer": {interrogated, time.Hour, time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			value := iec104test.Object{IOA: 1, Element: iec104test.Float(1, 0)}
			s := iec104test.New(t, 1, iec104test.Point{Type: 13, CA: 1, Object: value})
			s.Behave(func(b *iec104test.Behavior) { b.NoTermination = true })
			cfg, err := ParseGatewayConfig(map[string]interface{}{"host": "127.0.0.1", "port": s.Port(0)})
			if err != nil {
				t.Fatal(err)
			}
			up := make(chan struct{})
			client := Start(&cfg, Handler{Started: func(context.Context, string) { close(up) }, Stopped: func(err error) { t.Error(err) },
				Take: func(*ASDU) bool { return true }, Keep: func(context.Context) bool { return true }})
			defer client.Close()
			client.silence, client.longest = c.silence, c.longest
			<-up
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			go func() {
				for ctx.Err() == nil {
					s.Send(13, c.cause, 1, value)
					time.Sleep(50 * time.Millisecond)
				}
			}()
			if complete, err := client.Interrogate(ctx, 1, false); complete || err != nil {
				t.Errorf("complete: %v, %v", complete, err)
			}
		})
	}
}
