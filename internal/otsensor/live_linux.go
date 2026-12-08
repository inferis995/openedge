//go:build linux

package otsensor

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/gopacket/gopacket/pcapgo"
)

// capture reads the frames of a mirror port: an AF_PACKET socket that
// receives only (nothing is ever written to it), in promiscuous mode so
// the mirrored frames addressed to other hosts are seen.
func capture(ctx context.Context, iface string, feed func(packetSource) error, agg *Aggregator) error {
	h, err := pcapgo.NewEthernetHandle(iface)
	if err != nil {
		return err
	}
	if err = h.SetPromiscuous(true); err != nil {
		_ = h.Close()
		return err
	}
	var closed atomic.Bool
	go func() {
		<-ctx.Done()
		closed.Store(true)
		_ = h.Close()
	}()
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for !closed.Load() {
			<-t.C
			if st, serr := h.Stats(); serr == nil && st.Drops > 0 {
				// The kernel's counters reset on each read.
				agg.AddDropped(int64(st.Drops))
			}
		}
	}()
	err = feed(h)
	if closed.Load() {
		return nil
	}
	return err
}
