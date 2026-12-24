package db

import (
	"context"
	"log"
)

// MigrateAlarmWorkflow adds the alarm management of ISA-18.2 / IEC 62682
// (internal/alarms, internal/alarms/workflow, docs/modules/ALARMS.md). Idempotent.
//
// alarm_events keeps its columns and its status (ACTIVE, ACKNOWLEDGED,
// CLEARED) for every reader and writer there is; the ISA-18.2 state is
// derived from clear_time, ack_time, ack_required and hidden_by:
//
//   - priority: 1 (critical) to 4 (low), from the definition or, when it
//     sets none, from the severity. Filled by a trigger, whoever inserts.
//   - ack_required: a return to normal waits for an acknowledgement
//     (RTNUN). Rows already back to normal and never acknowledged when this
//     column is added are marked as not needing it: they were finished
//     under the old rules, and must not flood the console with RTNUN.
//   - ack_comment, cleared_by, clear_note: what the operator said.
//   - hidden_by: shelved, out_of_service, design (suppressed) or ” — the
//     overlay of the alarm's point, kept on the occurrence while it is open.
//   - annunciated: shown to an operator when raised (false when its point
//     was shelved, suppressed or out of service): the KPIs count these.
//
// alarm_transitions is the log of every transition: raise, clear and ack
// are written by a trigger on alarm_events (so every writer is covered: the
// drivers, the rules, BACnet devices, the sweeps), the others (shelve,
// suppress, out of service, escalate, close notes) by core-api.
func MigrateAlarmWorkflow(ctx context.Context, db Execer) {
	var hadAckRequired, hadTransitions bool
	_ = db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'alarm_events' AND column_name = 'ack_required')`).Scan(&hadAckRequired)
	_ = db.QueryRowContext(ctx, `SELECT to_regclass('alarm_transitions') IS NOT NULL`).Scan(&hadTransitions)

	// What fills a new column or table goes in the same statement as the
	// column or table: a start interrupted in between would find it there and
	// leave it empty for good.
	//
	// ack_required: the alarms already there are finished under the old rules
	// (the column arrives FALSE for them, without rewriting the table), except
	// the ones still open.
	ackRequired := `ALTER TABLE alarm_events ADD COLUMN IF NOT EXISTS ack_required BOOLEAN NOT NULL DEFAULT TRUE`
	oldPriorities := "" // the trigger below gives the new ones theirs
	if !hadAckRequired {
		// Before ack_required, whose presence says that this is done.
		oldPriorities = `UPDATE alarm_events SET priority = CASE lower(trim(COALESCE(severity, '')))
			WHEN 'critical' THEN 1 WHEN 'high' THEN 2 WHEN 'warning' THEN 3 WHEN 'medium' THEN 3 ELSE 4 END
			WHERE priority IS NULL`
		ackRequired = `ALTER TABLE alarm_events ADD COLUMN ack_required BOOLEAN NOT NULL DEFAULT FALSE;
			ALTER TABLE alarm_events ALTER COLUMN ack_required SET DEFAULT TRUE;
			UPDATE alarm_events SET ack_required = TRUE WHERE clear_time IS NULL`
	}
	transitions := `CREATE TABLE IF NOT EXISTS alarm_transitions (
			id            BIGSERIAL PRIMARY KEY,
			org_id        INT NOT NULL,
			event_id      INT,
			tag_id        INT,
			definition_id INT,
			alarm_type    TEXT NOT NULL DEFAULT '',
			action        TEXT NOT NULL,
			from_state    TEXT NOT NULL DEFAULT '',
			to_state      TEXT NOT NULL DEFAULT '',
			by            TEXT NOT NULL DEFAULT '',
			comment       TEXT NOT NULL DEFAULT '',
			detail        JSONB,
			at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`
	if !hadTransitions {
		// The log starts with the last 90 days of what alarm_events says.
		transitions += `;
			INSERT INTO alarm_transitions (org_id, event_id, tag_id, definition_id, alarm_type, action, from_state, to_state, by, comment, at)
			SELECT s.org_id, e.id, e.tag_id, e.definition_id, e.alarm_type, x.action, x.f, x.t, x.by, '', x.at
			FROM alarm_events e
			JOIN tags tg ON tg.id = e.tag_id JOIN gateways g ON g.id = tg.gateway_id
			JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
			CROSS JOIN LATERAL (VALUES
				('raise', 'NORM', 'UNACK', 'process', e.trigger_time),
				('ack', 'UNACK', 'ACKED', COALESCE(e.bg_ack_user, ''), e.ack_time),
				('clear', 'UNACK', 'NORM', 'process', e.clear_time)) AS x(action, f, t, by, at)
			WHERE e.trigger_time > NOW() - INTERVAL '90 days' AND x.at IS NOT NULL`
	}

	stmts := []string{
		`CREATE TABLE IF NOT EXISTS alarm_settings (
			org_id     INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
			settings   JSONB NOT NULL DEFAULT '{}',
			updated_by TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS alarm_escalation_policies (
			id                SERIAL PRIMARY KEY,
			org_id            INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name              TEXT NOT NULL,
			description       TEXT NOT NULL DEFAULT '',
			priorities        INT[] NOT NULL DEFAULT '{}',
			levels            JSONB NOT NULL DEFAULT '[]',
			repeat_count      INT NOT NULL DEFAULT 0,
			repeat_interval_s INT NOT NULL DEFAULT 0,
			stop_on_clear     BOOLEAN NOT NULL DEFAULT TRUE,
			enabled           BOOLEAN NOT NULL DEFAULT TRUE,
			created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS oncall_schedules (
			id              SERIAL PRIMARY KEY,
			org_id          INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name            TEXT NOT NULL,
			description     TEXT NOT NULL DEFAULT '',
			timezone        TEXT NOT NULL,
			rotation        TEXT NOT NULL CHECK (rotation IN ('daily', 'weekly')),
			handoff_time    TEXT NOT NULL DEFAULT '08:00',
			handoff_weekday INT NOT NULL DEFAULT 1,
			start_date      DATE NOT NULL,
			participants    INT[] NOT NULL DEFAULT '{}',
			enabled         BOOLEAN NOT NULL DEFAULT TRUE,
			created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS oncall_overrides (
			id          SERIAL PRIMARY KEY,
			schedule_id INT NOT NULL REFERENCES oncall_schedules(id) ON DELETE CASCADE,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			user_id     INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			starts_at   TIMESTAMPTZ NOT NULL,
			ends_at     TIMESTAMPTZ NOT NULL CHECK (ends_at > starts_at),
			reason      TEXT NOT NULL DEFAULT '',
			created_by  TEXT NOT NULL DEFAULT '',
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_oncall_overrides_schedule ON oncall_overrides (schedule_id, ends_at)`,

		// The rationalization of each alarm (the master alarm database).
		`ALTER TABLE alarm_definitions ADD COLUMN IF NOT EXISTS priority SMALLINT CHECK (priority BETWEEN 1 AND 4)`,
		`ALTER TABLE alarm_definitions ADD COLUMN IF NOT EXISTS cause TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE alarm_definitions ADD COLUMN IF NOT EXISTS consequence TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE alarm_definitions ADD COLUMN IF NOT EXISTS corrective_action TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE alarm_definitions ADD COLUMN IF NOT EXISTS response_time_s INT CHECK (response_time_s >= 0)`,
		`ALTER TABLE alarm_definitions ADD COLUMN IF NOT EXISTS ack_comment_required BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE alarm_definitions ADD COLUMN IF NOT EXISTS escalation_policy_id INT REFERENCES alarm_escalation_policies(id) ON DELETE SET NULL`,
		`ALTER TABLE alarm_definitions ADD COLUMN IF NOT EXISTS suppress_when_not_running BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE alarm_definitions ADD COLUMN IF NOT EXISTS suppress_rule_id INT REFERENCES automation_rules(id) ON DELETE SET NULL`,

		`ALTER TABLE alarm_events ADD COLUMN IF NOT EXISTS priority SMALLINT`,
		oldPriorities,
		// The same column MigrateMobile adds (it runs first): one definition.
		`ALTER TABLE alarm_events ADD COLUMN IF NOT EXISTS ack_comment TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE alarm_events ADD COLUMN IF NOT EXISTS cleared_by TEXT`,
		`ALTER TABLE alarm_events ADD COLUMN IF NOT EXISTS clear_note TEXT`,
		ackRequired,
		`ALTER TABLE alarm_events ADD COLUMN IF NOT EXISTS hidden_by TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE alarm_events ADD COLUMN IF NOT EXISTS annunciated BOOLEAN NOT NULL DEFAULT TRUE`,
		`CREATE INDEX IF NOT EXISTS idx_alarm_events_open_wf ON alarm_events (tag_id)
			WHERE clear_time IS NULL OR (ack_time IS NULL AND ack_required)`,

		transitions,
		`CREATE INDEX IF NOT EXISTS idx_alarm_transitions_event ON alarm_transitions (event_id, id)`,
		`CREATE INDEX IF NOT EXISTS idx_alarm_transitions_org ON alarm_transitions (org_id, at DESC)`,

		// Shelving and out of service, per point: a definition, or a tag's
		// alarm of one type when no definition describes it. One open row
		// per kind and point (ended_at NULL).
		`CREATE TABLE IF NOT EXISTS alarm_shelves (
			id            SERIAL PRIMARY KEY,
			org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			tag_id        INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			definition_id INT REFERENCES alarm_definitions(id) ON DELETE CASCADE,
			alarm_type    TEXT NOT NULL DEFAULT '',
			kind          TEXT NOT NULL CHECK (kind IN ('shelved', 'out_of_service')),
			reason        TEXT NOT NULL,
			created_by    TEXT NOT NULL DEFAULT '',
			created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			until         TIMESTAMPTZ,
			ended_at      TIMESTAMPTZ,
			ended_by      TEXT,
			end_reason    TEXT
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS alarm_shelves_open ON alarm_shelves
			(kind, tag_id, COALESCE(definition_id, 0), alarm_type) WHERE ended_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_alarm_shelves_org ON alarm_shelves (org_id) WHERE ended_at IS NULL`,
		// Suppression by design, as the worker last judged it.
		`CREATE TABLE IF NOT EXISTS alarm_suppressions (
			definition_id INT PRIMARY KEY REFERENCES alarm_definitions(id) ON DELETE CASCADE,
			org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			reason        TEXT NOT NULL DEFAULT '',
			since         TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		// Where each occurrence's escalation stands. No foreign key:
		// alarm_events is a hypertable.
		`CREATE TABLE IF NOT EXISTS alarm_escalations (
			event_id    INT PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			policy_id   INT REFERENCES alarm_escalation_policies(id) ON DELETE CASCADE,
			started_at  TIMESTAMPTZ NOT NULL,
			cycle       INT NOT NULL DEFAULT 0,
			level       INT NOT NULL DEFAULT 0,
			next_at     TIMESTAMPTZ,
			last_sent_at TIMESTAMPTZ,
			stopped_at  TIMESTAMPTZ,
			stop_reason TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_alarm_escalations_due ON alarm_escalations (next_at) WHERE stopped_at IS NULL`,

		// The priority of every occurrence, whoever inserts it, and the
		// organization's choice about acknowledging a return to normal.
		`CREATE OR REPLACE FUNCTION openedge_alarm_event_defaults() RETURNS trigger AS $$
		BEGIN
			IF NEW.priority IS NULL THEN
				NEW.priority := (SELECT d.priority FROM alarm_definitions d WHERE d.id = NEW.definition_id);
			END IF;
			IF NEW.priority IS NULL THEN
				NEW.priority := CASE lower(trim(COALESCE(NEW.severity, '')))
					WHEN 'critical' THEN 1 WHEN 'urgent' THEN 1 WHEN 'emergency' THEN 1
					WHEN 'high' THEN 2 WHEN 'major' THEN 2
					WHEN 'warning' THEN 3 WHEN 'medium' THEN 3 WHEN 'minor' THEN 3
					ELSE 4 END;
			END IF;
			IF NEW.ack_required AND EXISTS (
				SELECT 1 FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
				JOIN sites s ON s.id = a.site_id JOIN alarm_settings st ON st.org_id = s.org_id
				WHERE t.id = NEW.tag_id AND st.settings->>'rtn_ack_required' = 'false') THEN
				NEW.ack_required := FALSE;
			END IF;
			RETURN NEW;
		END $$ LANGUAGE plpgsql`,
		// Raise, clear, acknowledge and close, recorded whoever writes them.
		`CREATE OR REPLACE FUNCTION openedge_alarm_event_transition() RETURNS trigger AS $$
		DECLARE
			org INT;
		BEGIN
			SELECT s.org_id INTO org FROM tags t JOIN gateways g ON g.id = t.gateway_id
				JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.id = NEW.tag_id;
			IF org IS NULL THEN
				RETURN NULL;
			END IF;
			IF TG_OP = 'INSERT' THEN
				INSERT INTO alarm_transitions (org_id, event_id, tag_id, definition_id, alarm_type, action, from_state, to_state, by, at)
				VALUES (org, NEW.id, NEW.tag_id, NEW.definition_id, NEW.alarm_type, 'raise', 'NORM', 'UNACK', 'process', NEW.trigger_time);
				IF NEW.ack_time IS NOT NULL THEN
					INSERT INTO alarm_transitions (org_id, event_id, tag_id, definition_id, alarm_type, action, from_state, to_state, by, comment, at)
					VALUES (org, NEW.id, NEW.tag_id, NEW.definition_id, NEW.alarm_type, 'ack', 'UNACK',
						CASE WHEN NEW.clear_time IS NOT NULL AND NEW.clear_time <= NEW.ack_time THEN 'NORM' ELSE 'ACKED' END,
						COALESCE(NEW.bg_ack_user, ''), COALESCE(NEW.ack_comment, ''), NEW.ack_time);
				END IF;
				IF NEW.clear_time IS NOT NULL THEN
					INSERT INTO alarm_transitions (org_id, event_id, tag_id, definition_id, alarm_type, action, from_state, to_state, by, comment, at)
					VALUES (org, NEW.id, NEW.tag_id, NEW.definition_id, NEW.alarm_type, 'clear',
						CASE WHEN NEW.ack_time IS NOT NULL AND NEW.ack_time <= NEW.clear_time THEN 'ACKED' ELSE 'UNACK' END,
						CASE WHEN NEW.ack_time IS NOT NULL OR NOT NEW.ack_required THEN 'NORM' ELSE 'RTNUN' END,
						COALESCE(NEW.cleared_by, 'process'), COALESCE(NEW.clear_note, ''), NEW.clear_time);
				END IF;
				RETURN NULL;
			END IF;
			IF OLD.clear_time IS NULL AND NEW.clear_time IS NOT NULL AND OLD.ack_time IS NULL AND NEW.ack_time IS NOT NULL THEN
				INSERT INTO alarm_transitions (org_id, event_id, tag_id, definition_id, alarm_type, action, from_state, to_state, by, comment, at)
				VALUES (org, NEW.id, NEW.tag_id, NEW.definition_id, NEW.alarm_type, 'close', 'UNACK', 'NORM',
					COALESCE(NEW.cleared_by, NEW.bg_ack_user, ''), COALESCE(NEW.clear_note, ''), NEW.clear_time);
				RETURN NULL;
			END IF;
			IF OLD.ack_time IS NULL AND NEW.ack_time IS NOT NULL THEN
				INSERT INTO alarm_transitions (org_id, event_id, tag_id, definition_id, alarm_type, action, from_state, to_state, by, comment, at)
				VALUES (org, NEW.id, NEW.tag_id, NEW.definition_id, NEW.alarm_type,
					'ack',
					CASE WHEN OLD.clear_time IS NULL THEN 'UNACK' ELSE 'RTNUN' END,
					CASE WHEN NEW.clear_time IS NULL THEN 'ACKED' ELSE 'NORM' END,
					COALESCE(NEW.bg_ack_user, ''), COALESCE(NEW.ack_comment, ''), NEW.ack_time);
			END IF;
			IF OLD.clear_time IS NULL AND NEW.clear_time IS NOT NULL THEN
				INSERT INTO alarm_transitions (org_id, event_id, tag_id, definition_id, alarm_type, action, from_state, to_state, by, comment, at)
				VALUES (org, NEW.id, NEW.tag_id, NEW.definition_id, NEW.alarm_type, 'clear',
					CASE WHEN NEW.ack_time IS NULL THEN 'UNACK' ELSE 'ACKED' END,
					CASE WHEN NEW.ack_time IS NOT NULL OR NOT NEW.ack_required THEN 'NORM' ELSE 'RTNUN' END,
					COALESCE(NEW.cleared_by, 'process'), COALESCE(NEW.clear_note, ''), NEW.clear_time);
			END IF;
			RETURN NULL;
		END $$ LANGUAGE plpgsql`,
	}
	for _, q := range stmts {
		if q == "" {
			continue
		}
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: alarm workflow migration: %v", err)
		}
	}

	// The triggers, once: dropping and creating them at every start would
	// lock the whole hypertable each time.
	for name, def := range map[string]string{
		"openedge_alarm_event_defaults": `CREATE TRIGGER openedge_alarm_event_defaults BEFORE INSERT ON alarm_events
			FOR EACH ROW EXECUTE FUNCTION openedge_alarm_event_defaults()`,
		"openedge_alarm_event_transition": `CREATE TRIGGER openedge_alarm_event_transition
			AFTER INSERT OR UPDATE OF ack_time, clear_time ON alarm_events
			FOR EACH ROW EXECUTE FUNCTION openedge_alarm_event_transition()`,
	} {
		var exists bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_trigger
			WHERE tgname = $1 AND tgrelid = 'alarm_events'::regclass)`, name).Scan(&exists); err != nil {
			log.Printf("Warning: alarm workflow trigger %s: %v", name, err)
			continue
		}
		if !exists {
			if _, err := db.ExecContext(ctx, def); err != nil {
				log.Printf("Warning: alarm workflow trigger %s: %v", name, err)
			}
		}
	}
}
