package handlers

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/redis/go-redis/v9"
)

// floodRedis speaks just enough of the Redis protocol for one SUBSCRIBE and
// then publishes without a pause.
func floodRedis(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				in := bufio.NewReader(conn)
				word := func() string { line, _ := in.ReadString('\n'); return strings.TrimSpace(line) }
				for {
					// A command is "*n", then a length and a word n times.
					var n int
					if _, err := fmt.Sscanf(word(), "*%d", &n); err != nil {
						return
					}
					args := make([]string, n)
					for i := range args {
						word()
						args[i] = word()
					}
					if !strings.EqualFold(args[0], "subscribe") {
						fmt.Fprint(conn, "-ERR unknown command\r\n")
						continue
					}
					name := args[1]
					fmt.Fprintf(conn, "*3\r\n$9\r\nsubscribe\r\n$%d\r\n%s\r\n:1\r\n", len(name), name)
					body := strings.Repeat("x", 4096)
					for {
						if _, err := fmt.Fprintf(conn, "*3\r\n$7\r\nmessage\r\n$%d\r\n%s\r\n$%d\r\n%s\r\n", len(name), name, len(body), body); err != nil {
							return
						}
					}
				}
			}()
		}
	}()
	return ln.Addr().String()
}

type subscriber struct{ client *redis.Client }

func (s subscriber) Get(string) (string, error) { return "", redis.Nil }
func (s subscriber) Subscribe(channel string) *redis.PubSub {
	return s.client.Subscribe(context.Background(), channel)
}

// A plant that sends updates while a keep-alive goes out must not stop the
// service: a websocket accepts one writer at a time and panics on a second.
func TestRealtimeUpdatesAndPingsShareOneWriter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	client := redis.NewClient(&redis.Options{Addr: floodRedis(t)})
	defer func() { _ = client.Close() }()
	h := NewRealtimeHandler(subscriber{client}, nil)
	h.pingEvery = time.Millisecond

	r := gin.New()
	r.GET("/ws", func(c *gin.Context) { c.Set(middleware.ContextKeyOrganizationID, 1); h.HandleRealtime(c) })
	srv := httptest.NewServer(r)
	defer srv.Close()

	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	defer func() { _ = conn.Close() }()
	pings, updates := 0, 0
	conn.SetPingHandler(func(string) error { pings++; return nil })
	_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	for pings < 50 || updates < 500 {
		if _, _, err := conn.ReadMessage(); err != nil {
			t.Fatalf("after %d updates and %d pings: %v", updates, pings, err)
		}
		updates++
	}
}
