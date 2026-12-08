package sparkplug

import "testing"

type spoolingConn struct {
	fakeConn
	pending int64
}

func (s *spoolingConn) SpoolPending() int64 { return s.pending }

// The backlog a driver reports includes the edge node's own connection:
// with Sparkplug on, the values are spooled there while the site is cut off.
func TestEdgeNodeSpoolPending(t *testing.T) {
	var nilEdge *EdgeNode
	if got := nilEdge.SpoolPending(); got != 0 {
		t.Fatalf("no edge node: %d, want 0", got)
	}
	var nilPub *Publisher
	if got := nilPub.SpoolPending(); got != 0 {
		t.Fatalf("no publisher: %d, want 0", got)
	}
	e := &EdgeNode{}
	if got := e.SpoolPending(); got != 0 {
		t.Fatalf("not connected: %d, want 0", got)
	}
	e.conn = &fakeConn{}
	if got := e.SpoolPending(); got != 0 {
		t.Fatalf("a connection without a spool: %d, want 0", got)
	}
	e.conn = &spoolingConn{pending: 508}
	if got := e.SpoolPending(); got != 508 {
		t.Fatalf("spooled: %d, want 508", got)
	}
	p := &Publisher{edge: e}
	if got := p.SpoolPending(); got != 508 {
		t.Fatalf("through the publisher: %d, want 508", got)
	}
}
