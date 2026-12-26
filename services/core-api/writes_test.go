package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt/mqtttest"
	"github.com/ralph/industrial-edge-middleware/internal/protocolserver"
)

// quietBroker takes the commands and answers when told to.
type quietBroker struct {
	mu   sync.Mutex
	sent []models.WriteCommand
	hear mqtt.MessageHandler
}

func (b *quietBroker) Subscribe(_ string, h mqtt.MessageHandler) error { b.hear = h; return nil }

func (b *quietBroker) Publish(_ string, payload interface{}) error {
	var cmd models.WriteCommand
	err := json.Unmarshal([]byte(payload.(string)), &cmd)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sent = append(b.sent, cmd)
	return err
}

func (b *quietBroker) commands() []models.WriteCommand {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]models.WriteCommand(nil), b.sent...)
}

func (b *quietBroker) confirm(cmd *models.WriteCommand) {
	r, _ := json.Marshal(models.WriteResult{ID: cmd.ID, TagID: cmd.TagID, Success: true, ReadBack: cmd.Value})
	b.hear("cmd/write/result/101", r)
}

func writePlant(t *testing.T) (*sql.DB, *quietBroker) {
	t.Helper()
	conn := dbtest.Open(t)
	for _, q := range []string{
		`INSERT INTO organizations (id, name) VALUES (101, 'Acme'), (102, 'Other')`,
		`INSERT INTO sites (id, org_id, name) VALUES (101, 101, 'North Plant'), (102, 102, 'North Plant')`,
		`INSERT INTO areas (id, site_id, name) VALUES (101, 101, 'Line 1'), (102, 102, 'Line 1')`,
		`INSERT INTO gateways (id, area_id, name, driver_type, connection_config) VALUES
			(101, 101, 'Press A', 'S7', '{"host":"10.0.0.1"}'), (102, 102, 'Press A', 'S7', '{"host":"10.0.0.1"}'),
			(103, 101, 'Press B', 'S7', '{"host":"10.0.0.2"}')`,
		`INSERT INTO tags (id, gateway_id, alias, code, data_type) VALUES
			(201, 101, 'Set Point', 'DB1.DBD0', 'REAL'), (202, 102, 'Set Point', 'DB1.DBD0', 'REAL'),
			(203, 103, 'Set Point', 'DB1.DBD0', 'REAL'), (204, 101, 'Speed', 'DB1.DBD4', 'REAL')`,
		`INSERT INTO tags (id, gateway_id, alias, code, data_type, write_access) VALUES (205, 101, 'Limit', 'DB1.DBD8', 'REAL', 'admin')`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	b := &quietBroker{}
	writer = handlers.NewWriter(conn, b)
	t.Cleanup(func() { writer = nil })
	return conn, b
}

func auditOf(t *testing.T, conn *sql.DB, want int) (ok bool, details string) {
	t.Helper()
	n := 0
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if err := conn.QueryRow(`SELECT count(*) FROM audit_logs WHERE action = 'tag.write'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n >= want {
			break
		}
	}
	if n != want {
		t.Fatalf("%d writes audited, want %d", n, want)
	}
	if err := conn.QueryRow(`SELECT success, details::text FROM audit_logs WHERE action = 'tag.write' ORDER BY id DESC LIMIT 1`).
		Scan(&ok, &details); err != nil {
		t.Fatal(err)
	}
	return ok, details
}

// A request that comes as a message is taken and the next one is not kept
// waiting; what became of it is in the audit trail once the device said so.
func TestAWriteThatComesAsAMessageDoesNotHoldTheNext(t *testing.T) {
	conn, b := writePlant(t)
	start := time.Now()
	handleWriteCommand("sys/write/101/north-plant/line-1/press-a/set-point", []byte(`{"value": 21.5}`), conn, nil, "mqtt")
	handleWriteCommand("sys/write/101/Speed", []byte(`{"v": 3, "ts": 1790000000}`), conn, nil, "mqtt")
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("two requests held the queue for %s", d)
	}
	cmds := b.commands()
	if len(cmds) != 2 || cmds[0].TagID != 201 || cmds[0].Value != 21.5 || cmds[1].TagID != 204 || cmds[1].IssuedAt != 1790000000000 {
		t.Fatalf("commands: %+v", cmds)
	}
	b.confirm(&cmds[0])
	if ok, details := auditOf(t, conn, 1); !ok || !strings.Contains(details, `"read_back": 21.5`) || !strings.Contains(details, "press-a/set-point") {
		t.Errorf("audit: %v %s", ok, details)
	}
	b.confirm(&cmds[1])
	auditOf(t, conn, 2)
}

// The BACnet or OPC UA client of a device that does not answer hears that
// nobody knows, not that nothing was written.
func TestAProtocolServerHearsThatAWriteIsNotConfirmed(t *testing.T) {
	conn, b := writePlant(t)
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO eng_points (tag_id, org_id, writable) VALUES (201, 101, true)`); err != nil {
		t.Fatal(err)
	}
	s := protocolserver.DefaultSettings(101)
	s.BACnetEnabled, s.BACnetWrites = true, true
	if err := protocolserver.SaveSettings(t.Context(), conn, &s, "admin"); err != nil {
		t.Fatal(err)
	}
	cands, err := protocolserver.LoadCandidates(t.Context(), conn, 101)
	if err != nil {
		t.Fatal(err)
	}
	if err = protocolserver.SavePoints(t.Context(), conn, 101, protocolserver.Generate(cands, nil, func(int) bool { return true })); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/write", func(c *gin.Context) { protocolServerWrite(c, conn, &mqtt.Client{}) })
	post := func(tag int) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"org_id":101,"tag_id":%d,"value":21.5,"protocol":"bacnet","client":"10.0.0.9"}`, tag)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/write", strings.NewReader(body)))
		return w
	}
	writer.Timeout = 50 * time.Millisecond
	if w := post(201); w.Code != http.StatusGatewayTimeout || !strings.Contains(w.Body.String(), `"code":"not_confirmed"`) || len(b.commands()) != 1 {
		t.Errorf("%d %s, %d commands", w.Code, w.Body, len(b.commands()))
	}
	if w := post(204); w.Code != http.StatusForbidden || len(b.commands()) != 1 {
		t.Errorf("a tag not exposed: %d %s", w.Code, w.Body)
	}
}

// A request a broker kept is carried out once, when it is made: not again at
// every start of core-api, days later.
func TestARetainedWriteRequestIsNotRepeated(t *testing.T) {
	conn, plant := writePlant(t)
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO global_settings (key, value) VALUES ($1, '101') ON CONFLICT (key) DO UPDATE SET value = '101'`,
		handlers.MQTTWriteOrgsSetting); err != nil {
		t.Fatal(err)
	}
	b := mqtttest.New(t)
	b.Start()
	const topic = "sys/write/101/Speed"
	start := func() *mqtt.Client {
		c := mqtt.NewClient(mqtt.Config{Host: b.Host, Port: b.Port, ClientID: "core-api", CleanSession: true})
		_ = c.SubscribeRetained("sys/write/#", func(topic string, payload []byte, retained bool) {
			handleMQTTWrite(topic, payload, retained, conn, c)
		})
		if err := c.Connect(); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(5 * time.Second); b.Subscribers("sys/write/#") == 0 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			continue
		}
		return c
	}
	c := start()
	b.Publish(topic, `{"value": 1450}`, true)
	for end := time.Now().Add(5 * time.Second); len(plant.commands()) == 0 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		continue
	}
	if n := len(plant.commands()); n != 1 || b.Retained(topic) == "" {
		t.Fatalf("%d commands, kept %q", n, b.Retained(topic))
	}
	plant.confirm(&plant.commands()[0])
	c.Disconnect(100)

	c = start()
	defer c.Disconnect(100)
	if ok, details := auditOf(t, conn, 2); ok || !strings.Contains(details, "retained write request") {
		t.Errorf("%v %s", ok, details)
	}
	for end := time.Now().Add(5 * time.Second); b.Retained(topic) != "" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		continue
	}
	if n := len(plant.commands()); n != 1 || b.Retained(topic) != "" {
		t.Errorf("after a restart: %d commands, kept %q", n, b.Retained(topic))
	}
}

func TestAWriteRequestNamesOneTag(t *testing.T) {
	conn, b := writePlant(t)
	for i, x := range []struct{ topic, payload, why string }{
		{"sys/write/101/set-point", `{"value": 1}`, "2 tags have this name"},
		{"sys/write/101/north-plant/line-1/press-c/set-point", `{"value": 1}`, "no tag with this name"},
		{"sys/write/101/north-plant/line-1/press-a/temperature", `{"value": 1}`, "no tag with this name"},
		{"sys/write/101/speed", `{"valore": 1}`, "carries no value"},
		{"sys/write/101/speed", `{"value": `, "unreadable"},
		// What an administrator keeps for administrators is not for whoever
		// has a login on the broker.
		{"sys/write/101/limit", `{"value": 1}`, "only an administrator"},
	} {
		handleWriteCommand(x.topic, []byte(x.payload), conn, nil, "mqtt")
		if ok, details := auditOf(t, conn, i+1); ok || !strings.Contains(details, x.why) {
			t.Errorf("%s %s: %v %s", x.topic, x.payload, ok, details)
		}
	}
	for _, topic := range []string{"sys/write/0/speed", "sys/write/x/speed", "sys/write/101", "sys/write/101/a/b/speed"} {
		handleWriteCommand(topic, []byte(`{"value": 1}`), conn, nil, "mqtt")
	}
	if n := len(b.commands()); n != 0 {
		t.Errorf("%d commands sent", n)
	}
	// The other press has its own.
	handleWriteCommand("sys/write/101/North Plant/Line 1/Press B/Set Point", []byte(`{"value": 1}`), conn, nil, "cloud")
	if cmds := b.commands(); len(cmds) != 1 || cmds[0].TagID != 203 {
		t.Errorf("commands: %+v", cmds)
	}
}

// A rule, a sequence and an interlock are told what the device made of the
// value, not that a message left.
func TestARuleHearsWhatTheDeviceDid(t *testing.T) {
	conn, b := writePlant(t)
	writer.Timeout = 50 * time.Millisecond
	target := writeTarget{ID: 205, GatewayID: 101, Code: "DB1.DBD8", DataType: "REAL"}
	if err := sendWrite(conn, nil, target, 4.0, 0, "rule", 101, "rule 1"); !errors.Is(err, handlers.ErrNotConfirmed) {
		t.Errorf("a silent device: %v", err)
	}
	if ok, details := auditOf(t, conn, 1); ok || !strings.Contains(details, "not confirmed") {
		t.Errorf("audit: %v %s", ok, details)
	}
	writer.Timeout = 5 * time.Second
	done := make(chan error)
	go func() { done <- sendWrite(conn, nil, target, 5.0, 0, "rule", 101, "rule 1") }()
	for len(b.commands()) < 2 {
		time.Sleep(time.Millisecond)
	}
	b.confirm(&b.commands()[1])
	if err := <-done; err != nil {
		t.Errorf("a device that took the value: %v", err)
	}
	if err := sendWrite(conn, nil, target, 5.0, 0, "rule", 102, "rule 9"); err == nil || !strings.Contains(err.Error(), "not a tag of this organization") {
		t.Errorf("another organization's tag: %v", err)
	}
}
