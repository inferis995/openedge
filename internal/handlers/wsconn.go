package handlers

import (
	"bytes"
	"context"
	"io"
	"log"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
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

// wsMaxEvents is how many messages that are not values (alarm transitions)
// may wait for one client. They cannot be summarized like values: a client
// this far behind is closed, reconnects, and reads the current state again.
const wsMaxEvents = 1000

// wsConn sends to one client. send never blocks: what the client has not
// taken yet waits in the outbox.
type wsConn struct {
	conn    *websocket.Conn
	out     wsOutbox
	timings wsTimings
}

// send queues a message; false when the client is too far behind to be
// worth keeping.
func (w *wsConn) send(msg []byte) bool { return w.out.put(msg) }

// run writes to the client until ctx ends or the client is gone, and closes
// the connection. cancel is called on the way out, so that whoever feeds the
// connection stops too.
func (w *wsConn) run(ctx context.Context, cancel context.CancelFunc) {
	defer cancel()
	defer func() { _ = w.conn.Close() }() // also ends the reader

	// The client is not expected to say anything, but reading is how a
	// closed or vanished one is noticed: pongs, close frames, errors.
	w.conn.SetReadLimit(4096)
	_ = w.conn.SetReadDeadline(time.Now().Add(w.timings.pong))
	w.conn.SetPongHandler(func(string) error {
		return w.conn.SetReadDeadline(time.Now().Add(w.timings.pong))
	})
	bg.Go("websocket reader", func() {
		defer cancel()
		for {
			_, r, err := w.conn.NextReader()
			if err != nil {
				return
			}
			if _, err := io.Copy(io.Discard, r); err != nil {
				return
			}
			_ = w.conn.SetReadDeadline(time.Now().Add(w.timings.pong))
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
// other message. So a slow client costs at most one message per tag.
type wsOutbox struct {
	mu     sync.Mutex
	order  []wsItem
	latest map[string][]byte // waiting values, by tag
	events int
	signal chan struct{}
}

type wsItem struct {
	tag string // of a value; empty for any other message
	msg []byte // of any other message
}

func newWSOutbox() wsOutbox {
	return wsOutbox{latest: map[string][]byte{}, signal: make(chan struct{}, 1)}
}

func (o *wsOutbox) wake() <-chan struct{} { return o.signal }

func (o *wsOutbox) put(msg []byte) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if tag := wsTagOf(msg); tag != "" {
		if _, waiting := o.latest[tag]; waiting {
			telemetry.WebSocketMessagesDropped.Inc()
		} else {
			o.order = append(o.order, wsItem{tag: tag})
		}
		o.latest[tag] = msg
	} else {
		if o.events >= wsMaxEvents {
			return false
		}
		o.events++
		o.order = append(o.order, wsItem{msg: msg})
	}
	select {
	case o.signal <- struct{}{}:
	default:
	}
	return true
}

func (o *wsOutbox) take() ([]byte, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.order) == 0 {
		o.order = nil
		return nil, false
	}
	it := o.order[0]
	o.order[0] = wsItem{}
	o.order = o.order[1:]
	if it.tag == "" {
		o.events--
		return it.msg, true
	}
	msg := o.latest[it.tag]
	delete(o.latest, it.tag)
	return msg, true
}

var wsValuePrefix = []byte(`{"tag_id":`)

// wsTagOf is the tag of a live value (models.TagPayload, whose first field
// it is), "" for anything else. Not a full parse: this runs for every value
// and every connected screen.
func wsTagOf(msg []byte) string {
	if !bytes.HasPrefix(msg, wsValuePrefix) || bytes.Contains(msg, []byte(`"kind":`)) {
		return ""
	}
	rest := msg[len(wsValuePrefix):]
	end := bytes.IndexByte(rest, ',')
	if end <= 0 || end > 20 {
		return ""
	}
	return string(rest[:end])
}
