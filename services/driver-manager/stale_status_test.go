package main

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
)

// statuses keeps what the manager says of each gateway.
type statuses []string

func (s *statuses) Publish(topic string, payload interface{}) error {
	return s.PublishWithQoS(topic, payload, 0, false)
}

func (s *statuses) PublishWithQoS(topic string, payload interface{}, _ byte, retained bool) error {
	*s = append(*s, fmt.Sprintf("%s %s %v", topic, payload.(GatewayStatus).Status, retained))
	return nil
}

// A gateway whose driver never started has "error" as its last, kept status.
// Disabled, nothing stopped and so nothing said otherwise: it stayed in error
// for good, also across a restart of the manager and a restored database.
func TestADisabledGatewayIsNotLeftInError(t *testing.T) {
	conn := compliancetest.Open(t, compliancetest.Options{Before: []string{
		`ALTER TABLE gateways ADD COLUMN driver_type TEXT DEFAULT 'S7', ADD COLUMN connection_config JSONB DEFAULT '{}',
			ADD COLUMN scan_rate_ms INT DEFAULT 1000, ADD COLUMN enabled BOOLEAN DEFAULT false, ADD COLUMN edge_agent_id INT,
			ADD COLUMN health_status VARCHAR(20)`,
		`INSERT INTO gateways (area_id, name, health_status) VALUES (1, 'restored', 'error'), (1, 'stopped', 'offline')`,
	}})
	var said statuses
	m := &Manager{database: conn, ctx: context.Background(), mqttClient: &said, onBox: true, spoolsCheckedAt: time.Now(),
		gatewayStates: map[int]*GatewayState{
			1: {LastError: "failed to create container: No such image"},
			2: {}, // stopped in the ordinary way
		}}
	if err := m.syncGateways(); err != nil {
		t.Fatal(err)
	}
	want := statuses{"sys/health/1 offline true", "sys/health/3 offline true"}
	if !reflect.DeepEqual(said, want) {
		t.Errorf("said %q, want %q", said, want)
	}
	// core-api has written it down: nothing is said twice.
	compliancetest.Exec(t, conn, `UPDATE gateways SET health_status = 'offline'`)
	if err := m.syncGateways(); err != nil || len(said) != len(want) {
		t.Errorf("said again: %q %v", said, err)
	}
}
