package db

import (
	"context"
	"log"
)

// migrateERPMessages creates what the ERP connectors keep of their exchange
// (docs/modules/MES.md "Scambio con l'ERP"): every message sent, with its
// quantities, outcome and error, and the orders the ERP sent that could not
// be taken.
func migrateERPMessages(ctx context.Context, db Execer) {
	for _, q := range []string{
		// One row per message to the ERP: what an order (operation_id null)
		// or an operation still has to be told is what it made less what its
		// messages say. seq numbers the messages of one order or operation:
		// its uniqueness lets one claim win (mes.claimMessage).
		//   status: sending; sent; refused (or never left: sent again at the
		//   next run); unknown (it may have reached the ERP, no answer came:
		//   somebody checks); queued (checked: send it again as it was);
		//   handled (settled in the ERP by hand).
		`CREATE TABLE IF NOT EXISTS erp_messages (
			id           BIGSERIAL PRIMARY KEY,
			org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			connector_id INT NOT NULL REFERENCES erp_connectors(id) ON DELETE CASCADE,
			order_id     BIGINT NOT NULL REFERENCES production_orders(id) ON DELETE CASCADE,
			operation_id BIGINT REFERENCES production_order_operations(id) ON DELETE CASCADE,
			seq          INT NOT NULL DEFAULT 1,
			kind         TEXT NOT NULL CHECK (kind IN ('partial','final','correction','reversal')),
			final        BOOLEAN NOT NULL DEFAULT FALSE,
			good         DOUBLE PRECISION NOT NULL DEFAULT 0,
			scrap        DOUBLE PRECISION NOT NULL DEFAULT 0,
			reverses     BIGINT REFERENCES erp_messages(id) ON DELETE CASCADE,
			reversed     BOOLEAN NOT NULL DEFAULT FALSE,
			payload      JSONB NOT NULL DEFAULT '{}',
			external_id  TEXT NOT NULL DEFAULT '',
			status       TEXT NOT NULL CHECK (status IN ('sending','sent','refused','unknown','queued','handled')),
			error        TEXT NOT NULL DEFAULT '',
			attempts     INT NOT NULL DEFAULT 1,
			created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			sent_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			handled_by   TEXT NOT NULL DEFAULT '',
			note         TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_erp_messages_seq ON erp_messages (connector_id, order_id, COALESCE(operation_id, 0), seq)`,
		`CREATE INDEX IF NOT EXISTS idx_erp_messages_order ON erp_messages (order_id)`,
		`CREATE INDEX IF NOT EXISTS idx_erp_messages_operation ON erp_messages (operation_id) WHERE operation_id IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_erp_messages_reverses ON erp_messages (reverses) WHERE reverses IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_erp_messages_org ON erp_messages (org_id, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_erp_messages_open ON erp_messages (connector_id, status) WHERE status NOT IN ('sent','handled')`,
		// The two tables of confirmations sent, one per order and one per
		// operation, are this one now.
		`DO $$ BEGIN
			IF to_regclass('erp_confirmations') IS NOT NULL THEN
				INSERT INTO erp_messages (org_id, connector_id, order_id, kind, final, good, scrap, payload, external_id, status, created_at, sent_at)
				SELECT x.org_id, x.connector_id, x.order_id, 'final', TRUE, o.good_qty, o.scrap_qty, x.payload, x.external_id, x.status, x.sent_at, x.sent_at
				FROM erp_confirmations x JOIN production_orders o ON o.id = x.order_id
				ON CONFLICT DO NOTHING;
				DROP TABLE erp_confirmations;
			END IF;
			IF to_regclass('erp_operation_confirmations') IS NOT NULL THEN
				INSERT INTO erp_messages (org_id, connector_id, order_id, operation_id, kind, final, good, scrap, payload, external_id, status, created_at, sent_at)
				SELECT x.org_id, x.connector_id, p.order_id, p.id, 'final', TRUE, p.good_qty, p.scrap_qty, x.payload, x.external_id, x.status, x.sent_at, x.sent_at
				FROM erp_operation_confirmations x JOIN production_order_operations p ON p.id = x.operation_id
				ON CONFLICT DO NOTHING;
				DROP TABLE erp_operation_confirmations;
			END IF;
		END $$`,
		// The records of the ERP that did not become (or change) an order,
		// and why; gone when the ERP sends them again and they are taken.
		`CREATE TABLE IF NOT EXISTS erp_import_errors (
			id           BIGSERIAL PRIMARY KEY,
			org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			connector_id INT NOT NULL REFERENCES erp_connectors(id) ON DELETE CASCADE,
			external_ref TEXT NOT NULL,
			order_code   TEXT NOT NULL DEFAULT '',
			error        TEXT NOT NULL,
			times        INT NOT NULL DEFAULT 1,
			first_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			last_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (connector_id, external_ref)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_erp_import_errors_org ON erp_import_errors (org_id, last_at DESC)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: ERP messages migration: %v", err)
		}
	}
}
