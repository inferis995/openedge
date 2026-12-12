package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateProtocolServers creates the tables of the protocol servers
// (docs/modules/PROTOCOL_SERVERS.md, internal/protocolserver): OpenEdge as a
// BACnet/IP device and as an OPC UA server for other supervisors.
//
//   - protocol_server_settings: per organization, each server on or off (off
//     by default), writes on or off (off by default, even with the server
//     on), the BACnet device and UDP port, the OPC UA TCP port and security.
//     Ports and device instances are unique among the servers that are on:
//     one organization never answers on another's;
//   - protocol_server_points: the tags exposed, with their BACnet object and
//     OPC UA path, writable or not;
//   - protocol_server_users: the OPC UA endpoint's users (bcrypt), apart from
//     the platform's: a BMS account never opens the web interface;
//   - opcua_server_identities: each organization's server certificate (the
//     key sealed like the OPC UA client keys);
//   - opcua_server_client_certs: the trust list, with the certificates
//     clients presented that nobody has decided on yet.
//
// Idempotent: run at every start from runAutoMigrations.
func MigrateProtocolServers(ctx context.Context, db *sql.DB) {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS protocol_server_settings (
			org_id                 INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
			bacnet_enabled         BOOLEAN NOT NULL DEFAULT FALSE,
			bacnet_writes          BOOLEAN NOT NULL DEFAULT FALSE,
			bacnet_port            INT NOT NULL DEFAULT 47808 CHECK (bacnet_port BETWEEN 1 AND 65535),
			bacnet_device_instance INT NOT NULL DEFAULT 0 CHECK (bacnet_device_instance BETWEEN 0 AND 4194302),
			bacnet_device_name     TEXT NOT NULL DEFAULT '',
			bacnet_location        TEXT NOT NULL DEFAULT '',
			opcua_enabled          BOOLEAN NOT NULL DEFAULT FALSE,
			opcua_writes           BOOLEAN NOT NULL DEFAULT FALSE,
			opcua_port             INT NOT NULL DEFAULT 4840 CHECK (opcua_port BETWEEN 1 AND 65535),
			opcua_allow_none       BOOLEAN NOT NULL DEFAULT FALSE,
			opcua_allow_anonymous  BOOLEAN NOT NULL DEFAULT FALSE,
			opcua_hostnames        TEXT NOT NULL DEFAULT '',
			updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_by             TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_protocol_server_bacnet_port ON protocol_server_settings (bacnet_port) WHERE bacnet_enabled`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_protocol_server_bacnet_device ON protocol_server_settings (bacnet_device_instance) WHERE bacnet_enabled`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_protocol_server_opcua_port ON protocol_server_settings (opcua_port) WHERE opcua_enabled`,
		`CREATE TABLE IF NOT EXISTS protocol_server_points (
			id              SERIAL PRIMARY KEY,
			org_id          INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			tag_id          INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			bacnet_enabled  BOOLEAN NOT NULL DEFAULT TRUE,
			bacnet_type     TEXT NOT NULL CHECK (bacnet_type IN ('AI','AO','AV','BI','BO','BV','MSI','MSO','MSV')),
			bacnet_instance INT NOT NULL CHECK (bacnet_instance BETWEEN 0 AND 4194302),
			bacnet_name     TEXT NOT NULL CHECK (length(bacnet_name) BETWEEN 1 AND 255),
			opcua_enabled   BOOLEAN NOT NULL DEFAULT TRUE,
			opcua_path      TEXT NOT NULL CHECK (length(opcua_path) BETWEEN 1 AND 1000),
			writable        BOOLEAN NOT NULL DEFAULT FALSE,
			units           TEXT NOT NULL DEFAULT '',
			cov_increment   DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (cov_increment >= 0),
			description     TEXT NOT NULL DEFAULT '',
			updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, tag_id)
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_protocol_server_points_object ON protocol_server_points (org_id, bacnet_type, bacnet_instance)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_protocol_server_points_name ON protocol_server_points (org_id, bacnet_name)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_protocol_server_points_path ON protocol_server_points (org_id, opcua_path)`,
		`CREATE TABLE IF NOT EXISTS protocol_server_users (
			id            SERIAL PRIMARY KEY,
			org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			username      TEXT NOT NULL CHECK (length(username) BETWEEN 1 AND 64),
			password_hash TEXT NOT NULL,
			can_write     BOOLEAN NOT NULL DEFAULT FALSE,
			created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, username)
		)`,
		`CREATE TABLE IF NOT EXISTS opcua_server_identities (
			org_id          INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
			application_uri TEXT NOT NULL,
			cert_pem        TEXT NOT NULL,
			key_pem         TEXT NOT NULL,
			thumbprint      TEXT NOT NULL,
			created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS opcua_server_client_certs (
			org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			thumbprint TEXT NOT NULL,
			cert_pem   TEXT NOT NULL,
			subject    TEXT NOT NULL DEFAULT '',
			status     TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','trusted','rejected')),
			first_seen TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			last_seen  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			decided_by TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (org_id, thumbprint)
		)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: protocol servers migration: %v", err)
		}
	}
}
