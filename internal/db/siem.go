package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateSIEM creates the SIEM export of the "Sicurezza OT" pack
// (docs/modules/SIEM.md):
//
//   - siem_destinations: where an organization's security events go
//     (syslog RFC 5424 over UDP, TCP or TLS, or an HTTPS endpoint: JSON
//     lines, Splunk HEC, Elastic/OpenSearch bulk), with their filters and
//     health; org_id NULL is a platform-wide destination of the global
//     administrator;
//   - siem_queue: the persistent queue, one row per event and destination,
//     deleted when delivered (at-least-once);
//   - siem_enqueue(): puts an event in the queue of every destination that
//     wants it (organization, category, minimum severity), or counts it as
//     dropped while the destination's queue is full;
//   - triggers that feed it from the audit trail (sign-ins and failures,
//     permission and configuration changes, writes to the plant,
//     e-signatures, incident changes), from security_events (lockouts) and
//     from alarm_events (raised, acknowledged, cleared).
//
// Any writer is covered — the API, the drivers' own INSERTs — because the
// database queues the event in the writer's own transaction: an event is
// queued if and only if it is committed. The triggers never make the
// writer fail: an error is a warning in the server log. With no destination
// at all they cost one indexed lookup. Idempotent.
func MigrateSIEM(ctx context.Context, db *sql.DB) {
	for _, q := range siemDDL {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: siem migration: %v\n%s", err, firstLine(q))
		}
	}
}

var siemDDL = []string{
	`CREATE TABLE IF NOT EXISTS siem_destinations (
		id                   BIGSERIAL PRIMARY KEY,
		org_id               INT REFERENCES organizations(id) ON DELETE CASCADE,
		name                 TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		enabled              BOOLEAN NOT NULL DEFAULT TRUE,
		transport            TEXT NOT NULL CHECK (transport IN ('syslog_udp','syslog_tcp','syslog_tls','https')),
		format               TEXT NOT NULL CHECK (format IN ('rfc5424','cef','leef','json','json_lines','splunk_hec','elastic_bulk')),
		host                 TEXT NOT NULL DEFAULT '',
		port                 INT NOT NULL DEFAULT 0,
		url                  TEXT NOT NULL DEFAULT '',
		framing              TEXT NOT NULL DEFAULT 'octet' CHECK (framing IN ('octet','lf')),
		tls_ca_pem           TEXT NOT NULL DEFAULT '',
		tls_server_name      TEXT NOT NULL DEFAULT '',
		tls_client_cert_pem  TEXT NOT NULL DEFAULT '',
		tls_client_key_enc   TEXT NOT NULL DEFAULT '',
		auth_header          TEXT NOT NULL DEFAULT '',
		auth_value_enc       TEXT NOT NULL DEFAULT '',
		options              JSONB NOT NULL DEFAULT '{}',
		categories           TEXT[] NOT NULL DEFAULT '{}',
		min_severity         INT NOT NULL DEFAULT 0 CHECK (min_severity BETWEEN 0 AND 10),
		max_queue            INT NOT NULL DEFAULT 100000 CHECK (max_queue BETWEEN 100 AND 10000000),
		batch_size           INT NOT NULL DEFAULT 200 CHECK (batch_size BETWEEN 1 AND 5000),
		overflow             BOOLEAN NOT NULL DEFAULT FALSE,
		consecutive_failures INT NOT NULL DEFAULT 0,
		next_attempt_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		last_attempt_at      TIMESTAMPTZ,
		last_success_at      TIMESTAMPTZ,
		last_error           TEXT NOT NULL DEFAULT '',
		last_error_at        TIMESTAMPTZ,
		last_latency_ms      INT NOT NULL DEFAULT 0,
		sent_total           BIGINT NOT NULL DEFAULT 0,
		dropped_total        BIGINT NOT NULL DEFAULT 0,
		rejected_total       BIGINT NOT NULL DEFAULT 0,
		created_by           TEXT NOT NULL DEFAULT '',
		created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_siem_destinations_enabled ON siem_destinations (org_id) WHERE enabled`,
	`CREATE TABLE IF NOT EXISTS siem_queue (
		id             BIGSERIAL PRIMARY KEY,
		destination_id BIGINT NOT NULL REFERENCES siem_destinations(id) ON DELETE CASCADE,
		org_id         INT,
		uid            TEXT NOT NULL,
		category       TEXT NOT NULL,
		severity       SMALLINT NOT NULL,
		event_time     TIMESTAMPTZ NOT NULL,
		payload        JSONB NOT NULL,
		attempts       INT NOT NULL DEFAULT 0,
		created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_siem_queue_dest ON siem_queue (destination_id, id)`,
	// The queue of every destination that wants the event. A platform-wide
	// destination (org_id NULL) takes every organization's events; an
	// organization's destination its own, unless the organization switched
	// siem_export off.
	`CREATE OR REPLACE FUNCTION siem_enqueue(p_org int, p_uid text, p_category text, p_severity int, p_time timestamptz, p_payload jsonb)
	RETURNS int LANGUAGE plpgsql AS $$
	DECLARE d record; n int := 0;
	BEGIN
		FOR d IN SELECT x.id, x.overflow FROM siem_destinations x
			WHERE x.enabled AND (x.org_id IS NULL OR x.org_id = p_org)
			AND (cardinality(x.categories) = 0 OR p_category = ANY(x.categories))
			AND p_severity >= x.min_severity
			AND (x.org_id IS NULL OR NOT EXISTS (SELECT 1 FROM organization_modules m
				WHERE m.org_id = x.org_id AND m.module_key = 'siem_export' AND NOT m.enabled))
		LOOP
			IF d.overflow THEN
				UPDATE siem_destinations SET dropped_total = dropped_total + 1 WHERE id = d.id;
			ELSE
				INSERT INTO siem_queue (destination_id, org_id, uid, category, severity, event_time, payload)
				VALUES (d.id, p_org, p_uid, p_category, p_severity, COALESCE(p_time, NOW()), p_payload);
				n := n + 1;
			END IF;
		END LOOP;
		RETURN n;
	END $$`,
	// The category of an audit action (docs/modules/SIEM.md, "Categories").
	`CREATE OR REPLACE FUNCTION siem_audit_category(a text) RETURNS text LANGUAGE sql IMMUTABLE AS $$
		SELECT CASE
			WHEN a IN ('login','logout','auth.login','auth.logout','esign.reauth') OR a LIKE 'mfa%' OR a LIKE 'auth.%' OR a LIKE 'sso.%' THEN 'auth'
			WHEN a LIKE 'esign.%' OR a LIKE 'compliance.signatures%' THEN 'esign'
			WHEN a LIKE 'incident.%' OR a LIKE 'incidents.%' THEN 'incident'
			WHEN a LIKE 'users.%' OR a LIKE 'user.%' OR a LIKE '%permission%' OR a LIKE 'invites.%' OR a LIKE '%roles%'
				OR a LIKE 'api-keys.%' OR a LIKE 'apikeys.%' OR a LIKE '%assignments%' OR a LIKE '%.modules%' OR a = 'organization.modules'
				OR a LIKE 'connected-apps%' OR a LIKE 'oauth%' THEN 'access'
			WHEN a IN ('tag.write','tag.release','recipe.load','batch.op','mqtt.client.write','system.op','bacnet.schedule.write')
				OR a LIKE '%.write' OR a LIKE '%command%' THEN 'command'
			WHEN a LIKE 'alarm.%' OR a LIKE 'alarms.%' THEN 'alarm'
			WHEN a LIKE '%.export' THEN 'export'
			WHEN a LIKE 'audit.%' OR a LIKE 'retention.%' THEN 'audit'
			ELSE 'config' END
	$$`,
	// Its severity on the 0–10 scale of CEF.
	`CREATE OR REPLACE FUNCTION siem_audit_severity(a text, ok boolean, d jsonb) RETURNS int LANGUAGE sql IMMUTABLE AS $$
		SELECT CASE
			WHEN siem_audit_category(a) = 'incident' THEN
				CASE COALESCE(d->>'severity', '') WHEN 'critical' THEN 10 WHEN 'high' THEN 8 WHEN 'medium' THEN 6 WHEN 'low' THEN 4 ELSE 5 END
			WHEN siem_audit_category(a) = 'auth' AND ok IS FALSE THEN 5
			WHEN siem_audit_category(a) = 'auth' THEN 2
			WHEN ok IS FALSE THEN 6
			WHEN siem_audit_category(a) IN ('access','command') THEN 6
			WHEN siem_audit_category(a) = 'audit' AND a LIKE '%verify%' THEN 5
			WHEN siem_audit_category(a) = 'esign' THEN 3
			ELSE 4 END
	$$`,
	`CREATE OR REPLACE FUNCTION siem_audit_event() RETURNS trigger LANGUAGE plpgsql AS $$
	DECLARE a text := lower(COALESCE(NEW.action, ''));
	BEGIN
		IF NOT EXISTS (SELECT 1 FROM siem_destinations WHERE enabled) THEN RETURN NULL; END IF;
		BEGIN
			PERFORM siem_enqueue(NEW.org_id, 'audit:' || NEW.id, siem_audit_category(a), siem_audit_severity(a, NEW.success, NEW.details),
				NEW.created_at, jsonb_build_object(
					'source', 'audit',
					'event', CASE WHEN a IN ('login','auth.login') AND NEW.success IS FALSE THEN 'login_failed' ELSE NEW.action END,
					'action', NEW.action,
					'outcome', CASE WHEN NEW.success IS FALSE THEN 'failure' ELSE 'success' END,
					'user_id', NEW.user_id, 'username', NEW.username,
					'src_ip', NEW.ip_address, 'user_agent', NEW.user_agent,
					'details', NEW.details, 'audit_id', NEW.id, 'audit_seq', NEW.chain_seq, 'audit_hash', NEW.hash));
		EXCEPTION WHEN OTHERS THEN
			RAISE WARNING 'siem: audit record % not queued: %', NEW.id, SQLERRM;
		END;
		RETURN NULL;
	END $$`,
	`DO $$ BEGIN
		IF to_regclass('audit_logs') IS NOT NULL AND NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'audit_logs_siem' AND tgrelid = 'audit_logs'::regclass) THEN
			CREATE TRIGGER audit_logs_siem AFTER INSERT ON audit_logs FOR EACH ROW EXECUTE FUNCTION siem_audit_event();
		END IF;
	END $$`,
	`CREATE OR REPLACE FUNCTION siem_security_event() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		IF NOT EXISTS (SELECT 1 FROM siem_destinations WHERE enabled) THEN RETURN NULL; END IF;
		BEGIN
			PERFORM siem_enqueue(NEW.org_id, 'security:' || NEW.id,
				CASE WHEN NEW.event_type LIKE 'account_lock%' OR NEW.event_type LIKE '%login%' THEN 'auth' ELSE 'security' END,
				CASE lower(NEW.severity) WHEN 'critical' THEN 10 WHEN 'high' THEN 8 WHEN 'medium' THEN 5 WHEN 'low' THEN 3 ELSE 5 END,
				NEW.created_at, jsonb_build_object('source', 'security', 'event', NEW.event_type, 'action', NEW.event_type,
					'outcome', 'failure', 'username', NEW.actor, 'src_ip', NEW.resource, 'details', NEW.detail));
		EXCEPTION WHEN OTHERS THEN
			RAISE WARNING 'siem: security event % not queued: %', NEW.id, SQLERRM;
		END;
		RETURN NULL;
	END $$`,
	`DO $$ BEGIN
		IF to_regclass('security_events') IS NOT NULL AND NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'security_events_siem' AND tgrelid = 'security_events'::regclass) THEN
			CREATE TRIGGER security_events_siem AFTER INSERT ON security_events FOR EACH ROW EXECUTE FUNCTION siem_security_event();
		END IF;
	END $$`,
	// Alarms: raised, then each change of state (acknowledged, cleared…).
	`CREATE OR REPLACE FUNCTION siem_alarm_event() RETURNS trigger LANGUAGE plpgsql AS $$
	DECLARE o int; alias text;
	BEGIN
		IF TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status THEN RETURN NULL; END IF;
		IF NOT EXISTS (SELECT 1 FROM siem_destinations WHERE enabled) THEN RETURN NULL; END IF;
		BEGIN
			SELECT s.org_id, t.alias INTO o, alias FROM tags t JOIN gateways g ON g.id = t.gateway_id
				JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.id = NEW.tag_id;
			PERFORM siem_enqueue(o, 'alarm:' || NEW.id || ':' || NEW.status, 'alarm',
				CASE lower(NEW.severity) WHEN 'critical' THEN 9 WHEN 'high' THEN 8 WHEN 'warning' THEN 6 WHEN 'medium' THEN 5
					WHEN 'info' THEN 3 WHEN 'low' THEN 3 ELSE 5 END,
				CASE WHEN TG_OP = 'INSERT' THEN NEW.trigger_time ELSE NOW() END,
				jsonb_build_object('source', 'alarm', 'event', 'alarm.' || lower(NEW.status), 'action', 'alarm.' || lower(NEW.status),
					'outcome', 'success', 'alarm_id', NEW.id, 'definition_id', NEW.definition_id, 'tag_id', NEW.tag_id, 'tag', alias,
					'status', NEW.status, 'alarm_type', NEW.alarm_type, 'alarm_severity', NEW.severity, 'message', NEW.message,
					'value', NEW.value_at_trigger, 'trigger_time', NEW.trigger_time, 'username', NEW.bg_ack_user));
		EXCEPTION WHEN OTHERS THEN
			RAISE WARNING 'siem: alarm event % not queued: %', NEW.id, SQLERRM;
		END;
		RETURN NULL;
	END $$`,
	`DO $$ BEGIN
		IF to_regclass('alarm_events') IS NOT NULL AND NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'alarm_events_siem' AND tgrelid = 'alarm_events'::regclass) THEN
			CREATE TRIGGER alarm_events_siem AFTER INSERT OR UPDATE OF status ON alarm_events FOR EACH ROW EXECUTE FUNCTION siem_alarm_event();
		END IF;
	END $$`,
}
