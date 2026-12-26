package handlers

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/livevalue"
	"github.com/ralph/industrial-edge-middleware/internal/telemetry"
)

// The WebSocket library allows one writer at a time and panics on a second:
// the ping and the values used to be written by two goroutines, and a client
// that stopped reading was enough to have both in a write at once. Everything
// a connection sends now goes through wsConn.run, the only place that writes.

// wsTimings are the timings of a connection. They are the handler's and not
// variables of the package: a test that shortens them must not reach the
// connections another one left behind.
type wsTimings struct {
	ping  time.Duration // a ping this often
	pong  time.Duration // without an answer for this long the client is gone
	write time.Duration // as long as a client may keep a write waiting
	check time.Duration // the session and the limits of who opened it are looked at again this often
}

var wsDefaults = wsTimings{ping: 30 * time.Second, pong: 75 * time.Second /* two pings missed */, write: 10 * time.Second,
	check: 30 * time.Second}

// wsMaxEvents is how many events (alarm transitions) may wait for one client. They cannot be summarized like values: a client
// this far behind is closed, reconnects, and reads the current state again.
const wsMaxEvents = 1000

// wsMaxAsk is the longest message a client may send: a list of 100,000 tags.
const wsMaxAsk = 1 << 20

// wsConn sends to one client: what the client has not taken yet waits in the
// outbox.
type wsConn struct {
	conn    *websocket.Conn
	out     wsOutbox
	timings wsTimings
	limits  *feedLimits      // what its account may see
	tags    map[int]struct{} // the tags it shows, nil for all; the feed's to use
}

// shows says whether the client gets the values of a tag.
func (w *wsConn) shows(tag int) bool {
	if w.tags != nil {
		if _, ok := w.tags[tag]; !ok {
			return false
		}
	}
	return w.limits.see(tag)
}

// run writes to the client, and gives said what the client sends, until ctx
// ends or the client is gone; it closes the connection.
func (w *wsConn) run(ctx context.Context, said func(ctx context.Context, w *wsConn, msg []byte)) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer func() { _ = w.conn.Close() }() // also ends the reader

	// Reading is also how a closed or vanished client is noticed: pongs,
	// close frames, errors.
	w.conn.SetReadLimit(wsMaxAsk)
	_ = w.conn.SetReadDeadline(time.Now().Add(w.timings.pong))
	w.conn.SetPongHandler(func(string) error {
		return w.conn.SetReadDeadline(time.Now().Add(w.timings.pong))
	})
	bg.Go("websocket reader", func() {
		defer cancel()
		for {
			_, msg, err := w.conn.ReadMessage()
			if err != nil {
				return
			}
			_ = w.conn.SetReadDeadline(time.Now().Add(w.timings.pong))
			said(ctx, w, msg)
		}
	})

	ping := time.NewTicker(w.timings.ping)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			if err := w.write(websocket.PingMessage, nil); err != nil {
				return
			}
		case <-w.out.wake():
			for {
				msg, ok := w.out.take()
				if !ok {
					break
				}
				if err := w.write(websocket.TextMessage, msg); err != nil {
					if ctx.Err() == nil {
						log.Printf("[WS] closing %s: %v", w.conn.RemoteAddr(), err)
					}
					return
				}
				// A client that always has something waiting must still be
				// pinged, or its read deadline would run out.
				select {
				case <-ping.C:
					if err := w.write(websocket.PingMessage, nil); err != nil {
						return
					}
				default:
				}
			}
		}
	}
}

func (w *wsConn) write(kind int, msg []byte) error {
	if err := w.conn.SetWriteDeadline(time.Now().Add(w.timings.write)); err != nil {
		return err
	}
	return w.conn.WriteMessage(kind, msg)
}

// wsOutbox is what waits for one client: for each tag only its latest value
// (a screen shows the last one, whatever it missed in between), and every
// event. So a slow client costs at most one value per tag.
type wsOutbox struct {
	mu     sync.Mutex
	order  []wsItem
	latest map[int]json.RawMessage // waiting values, by tag
	events int
	signal chan struct{}
}

type wsItem struct {
	tag   int    // of a value
	event []byte // or an event
}

type wsValue struct {
	tag int
	raw json.RawMessage
}

func newWSOutbox() wsOutbox {
	return wsOutbox{latest: map[int]json.RawMessage{}, signal: make(chan struct{}, 1)}
}

func (o *wsOutbox) wake() <-chan struct{} { return o.signal }

// putValues queues the values of the tags wanted.
func (o *wsOutbox) putValues(values []wsValue, wanted func(tag int) bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, v := range values {
		if !wanted(v.tag) {
			continue
		}
		if _, waiting := o.latest[v.tag]; waiting {
			telemetry.WebSocketMessagesDropped.Inc()
		} else {
			o.order = append(o.order, wsItem{tag: v.tag})
		}
		o.latest[v.tag] = v.raw
	}
	if len(o.order) > 0 {
		o.ring()
	}
}

// putEvent queues a message that is not of values; false when too many wait.
func (o *wsOutbox) putEvent(msg []byte) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.events >= wsMaxEvents {
		return false
	}
	o.events++
	o.order = append(o.order, wsItem{event: msg})
	o.ring()
	return true
}

func (o *wsOutbox) ring() {
	select {
	case o.signal <- struct{}{}:
	default:
	}
}

// take is the next message to send: an event, or the values up to the next
// one.
func (o *wsOutbox) take() ([]byte, bool) {
	const atMost = 1000 // values in a message
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.order) == 0 {
		o.order = nil
		return nil, false
	}
	if e := o.order[0].event; e != nil {
		o.order = o.order[1:]
		o.events--
		return e, true
	}
	var values []json.RawMessage
	for len(o.order) > 0 && o.order[0].event == nil && len(values) < atMost {
		tag := o.order[0].tag
		values = append(values, o.latest[tag])
		delete(o.latest, tag)
		o.order = o.order[1:]
	}
	return livevalue.Message(values), true
}
