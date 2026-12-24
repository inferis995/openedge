package redis

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// ErrUnavailable is what every command returns while a watched Redis does not
// answer.
var ErrUnavailable = errors.New("redis is not reachable")

const (
	probeEvery   = 2 * time.Second
	probeTimeout = 2 * time.Second
)

// availability is what the watcher knows. Without a watcher (the other
// services that use this package) commands go through as they always did.
type availability struct {
	watched atomic.Bool
	up      atomic.Bool
}

// Watch follows whether Redis answers until ctx ends, and calls changed with
// the first result and with every change after it.
//
// While Redis is away, commands fail at once with ErrUnavailable. Left to the
// driver, each one dials, retries and backs off for seconds: with a value a
// second for each of a thousand tags the callers pile up behind it, and
// everything that shares their goroutines stops with them.
func (c *Client) Watch(ctx context.Context, changed func(up bool, err error)) {
	probe := redis.NewClient(&redis.Options{
		Addr: c.client.Options().Addr, Password: c.client.Options().Password, DB: c.client.Options().DB,
		PoolSize: 1, MaxRetries: -1, DialerRetries: 1,
		DialTimeout: probeTimeout, ReadTimeout: probeTimeout, WriteTimeout: probeTimeout,
	})
	defer func() { _ = probe.Close() }()

	tick := time.NewTicker(probeEvery)
	defer tick.Stop()
	for {
		pctx, cancel := context.WithTimeout(ctx, probeTimeout)
		err := probe.Ping(pctx).Err()
		cancel()
		if ctx.Err() != nil {
			return
		}
		up := err == nil
		if was, first := c.state.up.Swap(up), !c.state.watched.Swap(true); was != up || first {
			if changed != nil {
				changed(up, err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Available reports whether Redis answers: what the watcher last saw, or a
// ping without one.
func (c *Client) Available() bool {
	if c.state.watched.Load() {
		return c.state.up.Load()
	}
	return c.Ping() == nil
}

// gate refuses commands while the watcher sees no Redis.
type gate struct{ state *availability }

func (g gate) refuse() error {
	if g.state.watched.Load() && !g.state.up.Load() {
		return ErrUnavailable
	}
	return nil
}

func (g gate) DialHook(next redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) { return next(ctx, network, addr) }
}

func (g gate) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if err := g.refuse(); err != nil {
			err = fmt.Errorf("%s: %w", cmd.Name(), err)
			cmd.SetErr(err)
			return err
		}
		return next(ctx, cmd)
	}
}

func (g gate) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		if err := g.refuse(); err != nil {
			for _, cmd := range cmds {
				cmd.SetErr(err)
			}
			return err
		}
		return next(ctx, cmds)
	}
}
