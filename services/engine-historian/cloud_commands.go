package main

import (
	"context"
	"database/sql"
	"log"
	"strconv"
	"strings"
	"time"
)

// Commands from the external cloud broker.
//
// The historian forwarded every {prefix}cmd/# message from the cloud broker
// to the local one unchanged. Every local cmd/ topic is a driver's write
// handler (cmd/write/<gateway> and the legacy cmd/<org>/<site>/<area>/<gw>/
// <tag>), so anyone able to publish under the prefix on a broker that is not
// ours wrote any PLC of any organization — past the gate core-api applies to
// the same cloud writes (cloud_write_org_ids, System > Cloud sync).
//
// A command is now forwarded only for an organization that setting enables,
// the same rule as core-api's sys/write path; with the setting empty, as it
// is by default, nothing is.

// cloudWriteOrgsSetting is handlers.CloudWriteOrgsSetting (not imported: the
// historian does not link the API's handlers).
const cloudWriteOrgsSetting = "cloud_write_org_ids"

// cloudCommandOrg is the organization a local cmd/ topic commands: read from
// the legacy topic, or from the gateway of cmd/write/<gateway>. 0 when the
// topic is neither.
func cloudCommandOrg(ctx context.Context, db *sql.DB, topic string) int {
	parts := strings.Split(topic, "/")
	if len(parts) < 3 || parts[0] != "cmd" {
		return 0
	}
	if parts[1] == "write" {
		if len(parts) != 3 {
			return 0 // cmd/write/result/... and the like are not commands
		}
		gw, err := strconv.Atoi(parts[2])
		if err != nil || gw <= 0 {
			return 0
		}
		var org int
		if err := db.QueryRowContext(ctx, `
			SELECT s.org_id FROM gateways g
			JOIN areas a ON a.id = g.area_id
			JOIN sites s ON s.id = a.site_id
			WHERE g.id = $1`, gw).Scan(&org); err != nil {
			return 0
		}
		return org
	}
	org, err := strconv.Atoi(parts[1])
	if err != nil || org <= 0 || len(parts) != 6 {
		return 0
	}
	return org
}

// orgInList reports whether org is in a "3, 1,3" list.
func orgInList(list string, org int) bool {
	for _, f := range strings.Split(list, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(f)); err == nil && n == org {
			return true
		}
	}
	return false
}

// cloudCommandAllowed reports whether a command from the cloud broker may
// reach the local drivers. An error reading the setting refuses it.
func cloudCommandAllowed(db *sql.DB, localTopic string) (int, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	org := cloudCommandOrg(ctx, db, localTopic)
	if org == 0 {
		return 0, false
	}
	var list string
	if err := db.QueryRowContext(ctx, `SELECT value FROM global_settings WHERE key = $1`, cloudWriteOrgsSetting).Scan(&list); err != nil {
		return org, false
	}
	return org, orgInList(list, org)
}

// forwardCloudCommand hands one cloud command to the local broker, if its
// organization accepts writes from the cloud.
func (s *HistorianService) forwardCloudCommand(baseTopic, topic string, payload []byte) {
	localTopic := topic
	if baseTopic != "" {
		localTopic = strings.TrimPrefix(topic, baseTopic)
	}
	if org, ok := cloudCommandAllowed(s.db, localTopic); !ok {
		log.Printf("[CLOUD SYNC] REJECTED command %q: organization %d does not accept writes from the cloud broker (System > Cloud sync)", topic, org)
		return
	}
	log.Printf("[CLOUD SYNC] Received command from cloud: %s -> Forwarding to local: %s", topic, localTopic)
	if s.mqttClient != nil && s.mqttClient.IsConnected() {
		s.mqttClient.PublishWithQoS(localTopic, string(payload), 1, false)
	}
}
