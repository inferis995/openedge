package handlers

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

// fakeBroker accepts one connection and answers the CONNECT with a CONNACK
// carrying the given return code (0 accepted, 5 not authorized).
func fakeBroker(t *testing.T, code byte) int {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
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
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				buf := make([]byte, 512)
				if _, err := c.Read(buf); err != nil {
					return
				}
				_, _ = c.Write([]byte{0x20, 0x02, 0x00, code})
				_, _ = c.Read(buf) // wait for DISCONNECT or close
			}(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestTheBrokerProbeSaysWhyItFailed(t *testing.T) {
	ctx := context.Background()

	ok := probeBroker(ctx, MQTTProbeRequest{Target: "cloud", Host: "127.0.0.1", Port: fakeBroker(t, 0)})
	if !ok.OK || ok.Scheme != "tcp" {
		t.Errorf("an accepting broker: %+v", ok)
	}

	auth := probeBroker(ctx, MQTTProbeRequest{Target: "cloud", Host: "127.0.0.1", Port: fakeBroker(t, 5),
		Username: "u", Password: "wrong"})
	if auth.OK || auth.Code != "auth" {
		t.Errorf("a refused password: %+v", auth)
	}

	// A port nobody listens on.
	ln, _ := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	refused := probeBroker(ctx, MQTTProbeRequest{Target: "cloud", Host: "127.0.0.1", Port: port})
	if refused.OK || refused.Code != "refused" {
		t.Errorf("a closed port: %+v", refused)
	}
}

// The page tests what is saved without having the password, and a password in
// clear goes only to the broker it was saved for.
func TestTheBrokerProbeKeepsTheSavedPassword(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	secret, err := crypto.Encrypt("the saved one")
	if err != nil {
		t.Fatal(err)
	}
	ours, theirs := fakeBroker(t, 0), fakeBroker(t, 0)
	db := schemaDB(t, `CREATE TABLE global_settings (key TEXT PRIMARY KEY, value TEXT)`)
	for k, v := range map[string]string{
		"cloud_mqtt_host": "127.0.0.1", "cloud_mqtt_port": strconv.Itoa(ours), "cloud_mqtt_username": "plant", "cloud_mqtt_password": secret,
		"mqtt_external_host": "127.0.0.1", "mqtt_external_port": strconv.Itoa(ours), "mqtt_username": "ext", "mqtt_password": secret,
	} {
		if _, err := db.ExecContext(t.Context(), `INSERT INTO global_settings VALUES ($1, $2)`, k, v); err != nil {
			t.Fatal(err)
		}
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/test", (&SystemHandler{db: db}).TestMQTTBroker)
	for _, c := range []struct {
		what string
		req  MQTTProbeRequest
		code string
	}{
		{"what is saved", MQTTProbeRequest{Target: "cloud", Host: "127.0.0.1", Port: ours, Username: "plant"}, ""},
		{"the external one", MQTTProbeRequest{Target: "external", Host: "127.0.0.1", Port: ours, Username: "ext"}, ""},
		{"another address", MQTTProbeRequest{Target: "cloud", Host: "127.0.0.1", Port: theirs, Username: "plant"}, "password_needed"},
		{"another user", MQTTProbeRequest{Target: "cloud", Host: "127.0.0.1", Port: ours, Username: "ext"}, "password_needed"},
		{"another address and its password", MQTTProbeRequest{Target: "cloud", Host: "127.0.0.1", Port: theirs, Username: "x", Password: "y"}, ""},
		{"another address without a login", MQTTProbeRequest{Target: "cloud", Host: "127.0.0.1", Port: theirs}, ""},
	} {
		body, _ := json.Marshal(c.req)
		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/test", strings.NewReader(string(body)))
		r.ServeHTTP(w, req)
		var got MQTTProbeResult
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusOK || got.Code != c.code || got.OK != (c.code == "") {
			t.Errorf("%s: %d %+v", c.what, w.Code, got)
		}
	}
}
