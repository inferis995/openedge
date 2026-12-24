package db

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	_ "github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

// defaultInitialAdminPassword is used only when OPENEDGE_INITIAL_ADMIN_PASSWORD
// is unset, and its use is logged as a prominent warning at startup.
const defaultInitialAdminPassword = "admin123"

// Connect establishes a connection to PostgreSQL using the provided configuration
func Connect(cfg Config) (*sql.DB, error) {
	// statement_timeout=30s: any query running longer than 30 seconds is
	// automatically cancelled by PostgreSQL. This protects the connection pool
	// from slow/hung queries without requiring context plumbing in every handler.
	connStr := fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=disable options='-c statement_timeout=30000'",
		cfg.Host,
		cfg.Port,
		cfg.User,
		cfg.Password,
		cfg.Database,
	)

	db, err := sql.Open("postgres", connStr)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	maxOpen, maxIdle := poolSize(&cfg)
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(maxIdle)
	// ConnMaxLifetime: maximum amount of time a connection may be reused
	db.SetConnMaxLifetime(5 * time.Minute)
	// ConnMaxIdleTime: maximum amount of time a connection may be idle
	db.SetConnMaxIdleTime(2 * time.Minute)

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	log.Printf("[DB] Connection pool configured: MaxOpen=%d, MaxIdle=%d, MaxLifetime=%v",
		maxOpen, maxIdle, 5*time.Minute)

	if cfg.SkipMigrations {
		return db, nil
	}
	// Run auto-migrations
	if err := runAutoMigrations(db); err != nil {
		log.Printf("Warning: Auto-migration failed: %v", err)
	}

	return db, nil
}

// poolSize is the pool's bounds: the configuration's, or 25 and 10, with the
// environment overriding both.
func poolSize(cfg *Config) (maxOpen, maxIdle int) {
	maxOpen, maxIdle = cfg.MaxOpenConns, cfg.MaxIdleConns
	if maxOpen <= 0 {
		maxOpen = 25
	}
	if maxIdle <= 0 {
		maxIdle = 10
	}
	if n, err := strconv.Atoi(os.Getenv("DB_MAX_OPEN_CONNS")); err == nil && n > 0 {
		maxOpen = n
	}
	if n, err := strconv.Atoi(os.Getenv("DB_MAX_IDLE_CONNS")); err == nil && n >= 0 {
		maxIdle = n
	}
	if maxIdle > maxOpen {
		maxIdle = maxOpen
	}
	return maxOpen, maxIdle
}

// Close closes the database connection
func Close(db *sql.DB) error {
	if db == nil {
		return nil
	}
	return db.Close()
}

// runAutoMigrations executes pending migrations
func runAutoMigrations(db *sql.DB) error {
	// Migration 008: audit_logs table
	auditLogsTable := `
	CREATE TABLE IF NOT EXISTS audit_logs (
		id SERIAL PRIMARY KEY,
		user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
		username VARCHAR(255),
		action VARCHAR(50) NOT NULL,
		ip_address VARCHAR(45),
		user_agent TEXT,
		details JSONB,
		success BOOLEAN DEFAULT true,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);`

	if _, err := db.Exec(auditLogsTable); err != nil {
		return fmt.Errorf("failed to create audit_logs table: %w", err)
	}

	// Create indexes if they don't exist
	indexes := []string{
		"CREATE INDEX IF NOT EXISTS idx_audit_logs_user_id ON audit_logs(user_id)",
		"CREATE INDEX IF NOT EXISTS idx_audit_logs_created_at ON audit_logs(created_at DESC)",
		"CREATE INDEX IF NOT EXISTS idx_audit_logs_action ON audit_logs(action)",
	}

	for _, idx := range indexes {
		if _, err := db.Exec(idx); err != nil {
			log.Printf("Warning: Failed to create index: %v", err)
		}
	}

	// Migration: i3x_write permission column on users
	if _, err := db.Exec(`ALTER TABLE users ADD COLUMN IF NOT EXISTS i3x_write BOOLEAN NOT NULL DEFAULT false`); err != nil {
		return fmt.Errorf("failed to add i3x_write column: %w", err)
	}

	// Migration: json_path on tags. Used by the MQTT driver to pull a single
	// field from a JSON payload — e.g. tag.code="factory/sensor/temp" with
	// json_path="temp" extracts 22.5 from {"temp":22.5,"humidity":55}. Empty
	// (NULL) keeps the legacy behaviour (whole payload is the value).
	if _, err := db.Exec(`ALTER TABLE tags ADD COLUMN IF NOT EXISTS json_path TEXT`); err != nil {
		return fmt.Errorf("failed to add tags.json_path column: %w", err)
	}

	// Migration: notification channel config. Operator wires email / Telegram
	// from System → Notifications in the UI; the dispatcher loads these
	// settings on first use and re-reads them once a minute so admin edits
	// take effect without restarting core-api.
	notifSeed := `
	INSERT INTO global_settings (key, value, description) VALUES
		('notif_email_enabled', 'false', 'When true, alarm events are dispatched as plain-text email.'),
		('notif_email_smtp_host', '', 'SMTP relay host (e.g. smtp.gmail.com, smtp.office365.com).'),
		('notif_email_smtp_port', '587', 'SMTP relay port. 587 = STARTTLS submission, 465 = implicit TLS.'),
		('notif_email_use_tls', 'false', 'true -> implicit TLS (port 465). false -> STARTTLS (port 587).'),
		('notif_email_username', '', 'SMTP auth username (often the same as the From address).'),
		('notif_email_password', '', 'SMTP auth password (or Gmail-style app password).'),
		('notif_email_from', '', 'From: address of outgoing alerts.'),
		('notif_email_to', '', 'Comma-separated recipient list.'),
		('notif_telegram_enabled', 'false', 'When true, alarm events are sent to a Telegram chat.'),
		('notif_telegram_bot_token', '', 'Telegram bot token from @BotFather.'),
		('notif_telegram_chat_id', '', 'Numeric chat_id (DM or group). Get it from getUpdates after messaging the bot once.'),
		('notif_min_severity', 'medium', 'Drop alarm events below this severity (low|medium|high|critical).'),
		('notif_on_cleared', 'false', 'true -> also notify when an alarm clears, not only when it fires.'),
		('notif_rate_limit_per_min', '60', 'Global cap (events per minute across all channels) to survive alarm storms.'),
		('backup_enabled', 'true', 'When true, the nightly pg_dump runs on the configured schedule.'),
		('backup_schedule', '0 3 * * *', 'Cron expression (UTC) for the nightly backup. Default: 03:00 every day.'),
		('backup_retention_days', '30', 'Older dump files are auto-pruned after this many days.'),
		('backup_age_recipient', '', 'age public key. When set, every dump is encrypted; safe to copy off-host. Leave empty for plaintext (acceptable on encrypted disks).'),
		('kpi_target_alarms_per_day',  '5',   'Soglia massima allarmi/giorno (good_when=down). Sopra = rosso.'),
		('kpi_target_open_critical',   '0',   'Critical attivi massimi tollerati. 0 = mai. Sopra = rosso.'),
		('kpi_target_bad_quality_1h',  '0',   'Tag in errore massimi tollerati nell''ultima ora.'),
		('kpi_target_writes_24h_min',  '0',   'Soglia minima write PLC nelle 24h (good_when=up). Sotto = warning.'),
		('kpi_target_recipe_loads_24h_min', '0', 'Soglia minima caricamenti ricette nelle 24h.'),
		('kpi_target_logins_24h_min',  '0',   'Soglia minima login nelle 24h.'),
		('oee_window_minutes',         '480', 'Finestra di calcolo OEE in minuti (default 480 = 8h, un turno).'),
		('oee_target',                 '85',  'Target OEE in %% (ISO 22400: 85%% = world-class). Sotto = rosso.'),
		('oee_run_time_tag',           '0',   'tag_id del segnale "macchina in marcia" (BOOL/0-1). 0 = fallback su uptime allarmi.'),
		('oee_produced_tag',           '0',   'tag_id del contatore pezzi prodotti (monotono crescente). 0 = fallback su quality samples.'),
		('oee_good_tag',               '0',   'tag_id del contatore pezzi buoni (monotono crescente). 0 = fallback.'),
		('oee_target_pieces_per_hour', '0',   'Rate target di produzione (pezzi/ora) — usato per il calcolo Performance.'),
		('retain_last_values', 'true', 'Quando true, i driver pubblicano i dati legacy con flag retained: un iscritto tardivo (app esterna, tab Ultimi valori) legge subito l ultimo valore noto. Il payload porta il timestamp, quindi si capisce quanto e vecchio.')
	ON CONFLICT (key) DO NOTHING;`
	// External MQTT logins registry (see mqtt_external_clients.go): the table
	// predates the maintenance panel, which only adds columns.
	for _, alter := range []string{
		`ALTER TABLE mqtt_external_clients ADD COLUMN IF NOT EXISTS enabled BOOL NOT NULL DEFAULT TRUE`,
		`ALTER TABLE mqtt_external_clients ADD COLUMN IF NOT EXISTS password_enc TEXT NOT NULL DEFAULT ''`,
	} {
		if _, err := db.ExecContext(context.Background(), alter); err != nil {
			log.Printf("Warning: failed to migrate mqtt_external_clients: %v", err)
		}
	}
	// Per-organization forwarding of tag values to an external broker
	// (engine-historian's forwards.go): only that organization's values, an
	// optional site/area/gateway filter, outbound only. The status columns are
	// the historian's.
	if _, err := db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS org_mqtt_forwards (
			id            SERIAL PRIMARY KEY,
			org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name          TEXT NOT NULL,
			host          TEXT NOT NULL,
			port          INT NOT NULL DEFAULT 8883,
			tls           BOOL NOT NULL DEFAULT TRUE,
			username      TEXT NOT NULL DEFAULT '',
			password_enc  TEXT NOT NULL DEFAULT '',
			client_id     TEXT NOT NULL DEFAULT '',
			topic_prefix  TEXT NOT NULL DEFAULT '',
			qos           INT NOT NULL DEFAULT 1,
			site_ids      INT[],
			area_ids      INT[],
			gateway_ids   INT[],
			enabled       BOOL NOT NULL DEFAULT TRUE,
			created_by    TEXT NOT NULL DEFAULT '',
			created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			connected     BOOL NOT NULL DEFAULT FALSE,
			last_error    TEXT,
			sent          BIGINT NOT NULL DEFAULT 0,
			last_sent_at  TIMESTAMPTZ,
			status_at     TIMESTAMPTZ
		)`); err != nil {
		log.Printf("Warning: failed to create org_mqtt_forwards: %v", err)
	}
	if _, err := db.Exec(notifSeed); err != nil {
		log.Printf("Warning: failed to seed notification settings: %v", err)
	}

	// Migration: recipe management. A recipe is a named set of
	// (tag, value) pairs the operator can "load" with one click — the
	// classic SCADA feature that turns a data viewer into a control
	// system. Three tables:
	//   recipes        — header (name, description, owner org)
	//   recipe_values  — the (tag_id, value) entries
	//   recipe_runs    — audit log of every load, append-only
	recipes := []string{
		`CREATE TABLE IF NOT EXISTS recipes (
			id SERIAL PRIMARY KEY,
			org_id INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			description TEXT,
			created_at TIMESTAMPTZ DEFAULT NOW(),
			updated_at TIMESTAMPTZ DEFAULT NOW(),
			created_by INT REFERENCES users(id) ON DELETE SET NULL,
			UNIQUE (org_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS recipe_values (
			id SERIAL PRIMARY KEY,
			recipe_id INT NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
			tag_id INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			value TEXT NOT NULL,
			UNIQUE (recipe_id, tag_id)
		)`,
		`CREATE TABLE IF NOT EXISTS recipe_runs (
			id BIGSERIAL PRIMARY KEY,
			recipe_id INT NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
			org_id INT NOT NULL,
			triggered_by INT REFERENCES users(id) ON DELETE SET NULL,
			triggered_username TEXT,
			triggered_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			status VARCHAR(20) NOT NULL DEFAULT 'pending',
			results JSONB NOT NULL DEFAULT '[]'
		)`,
		`CREATE INDEX IF NOT EXISTS idx_recipes_org ON recipes(org_id)`,
		`CREATE INDEX IF NOT EXISTS idx_recipe_runs_recipe ON recipe_runs(recipe_id, triggered_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_recipe_runs_org ON recipe_runs(org_id, triggered_at DESC)`,
	}
	for _, stmt := range recipes {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("recipes migration: %w", err)
		}
	}

	// Migration: shifts (turni). Definizione orari di lavoro + assegnamento
	// operatori. weekdays è un array di int (0=Domenica, 1=Lunedì, ..., 6=Sabato)
	// per gestire turni che vanno solo lun-ven o solo weekend. start_time può
	// essere maggiore di end_time (turno notte che incrocia mezzanotte: 22-06).
	shifts := []string{
		`CREATE TABLE IF NOT EXISTS shifts (
			id SERIAL PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			start_time TIME NOT NULL,
			end_time TIME NOT NULL,
			weekdays INT[] NOT NULL DEFAULT '{1,2,3,4,5}',
			active BOOLEAN NOT NULL DEFAULT true,
			created_at TIMESTAMPTZ DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS shift_assignments (
			id SERIAL PRIMARY KEY,
			shift_id INT NOT NULL REFERENCES shifts(id) ON DELETE CASCADE,
			user_id INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			valid_from DATE NOT NULL DEFAULT CURRENT_DATE,
			valid_to DATE,
			UNIQUE (shift_id, user_id, valid_from)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_shift_assignments_shift ON shift_assignments(shift_id)`,
		`CREATE INDEX IF NOT EXISTS idx_shift_assignments_user ON shift_assignments(user_id)`,
		// Seed dei 3 turni standard, una volta sola, su un database senza
		// turni. Il guard era per nome sugli ultimi due: cancellare
		// "Pomeriggio" lo faceva ricomparire al riavvio seguente.
		`INSERT INTO shifts (name, start_time, end_time, weekdays, active)
		SELECT v.name, v.st::time, v.et::time, '{1,2,3,4,5}', true
		FROM (VALUES ('Mattina','06:00','14:00'), ('Pomeriggio','14:00','22:00'), ('Notte','22:00','06:00'))
		     AS v(name, st, et)
		WHERE NOT EXISTS (SELECT 1 FROM shifts LIMIT 1)`,
	}
	for _, stmt := range shifts {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("shifts migration: %w", err)
		}
	}

	// Shifts belong to an organization. They did not: one table for the whole
	// installation, so on a multi-tenant server one company's admin edited —
	// and deleted — the shifts every other company's OEE was computed on, and
	// read who worked them. A shift with no organization stays as the
	// platform's default and applies to an organization until it defines its
	// own. Names are unique per organization, not across all of them.
	for _, stmt := range []string{
		`ALTER TABLE shifts ADD COLUMN IF NOT EXISTS org_id INT REFERENCES organizations(id) ON DELETE CASCADE`,
		`ALTER TABLE shifts DROP CONSTRAINT IF EXISTS shifts_name_key`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_shifts_org_name ON shifts (COALESCE(org_id, 0), name)`,
	} {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			log.Printf("Warning: shifts org scoping migration: %v", err)
		}
	}
	// Once: on an installation with a single organization the existing shifts
	// are that organization's. Marked, so a platform-wide shift the global
	// admin creates later is not claimed at the next restart.
	if _, err := db.ExecContext(context.Background(), `
		WITH done AS (
			INSERT INTO global_settings (key, value) VALUES ('shifts_org_backfilled', 'true')
			ON CONFLICT (key) DO NOTHING RETURNING 1
		)
		UPDATE shifts SET org_id = (SELECT id FROM organizations LIMIT 1)
		WHERE org_id IS NULL AND EXISTS (SELECT 1 FROM done)
		  AND (SELECT count(*) FROM organizations) = 1`); err != nil {
		log.Printf("Warning: shifts org backfill: %v", err)
	}

	// Migration: maintenance windows. Periodi di manutenzione programmata
	// durante i quali le notifiche email/Telegram sono silenziate (gli
	// allarmi restano comunque in DB per audit). Reduce drasticamente il
	// numero di "alarm spam" durante interventi e fermate pianificate —
	// fattore #1 di customer complaints nei deploy industriali.
	// Migration: custom KPI definitions. Permette all'operatore di definire
	// metriche di produzione (pezzi/h, OEE component, kWh per turno, ...)
	// senza scrivere codice — bastano: nome + tag + aggregazione + finestra.
	// Una formula completa sarebbe più potente ma rende l'UX impossibile
	// per il caporeparto; questo MVP copre l'80% dei casi reali.
	customKPIs := []string{
		`CREATE TABLE IF NOT EXISTS custom_kpis (
			id SERIAL PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			tag_id INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			aggregation TEXT NOT NULL CHECK (aggregation IN ('avg','sum','min','max','last','delta','count')),
			window_minutes INT NOT NULL DEFAULT 1440 CHECK (window_minutes > 0),
			unit TEXT DEFAULT '',
			multiplier DOUBLE PRECISION DEFAULT 1.0,
			good_when TEXT DEFAULT 'up' CHECK (good_when IN ('up','down')),
			target_value DOUBLE PRECISION,
			active BOOLEAN NOT NULL DEFAULT true,
			created_at TIMESTAMPTZ DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_custom_kpis_active ON custom_kpis(active)`,
	}
	for _, stmt := range customKPIs {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("custom KPIs migration: %w", err)
		}
	}

	maintenance := []string{
		`CREATE TABLE IF NOT EXISTS maintenance_windows (
			id SERIAL PRIMARY KEY,
			title TEXT NOT NULL,
			start_at TIMESTAMPTZ NOT NULL,
			end_at TIMESTAMPTZ NOT NULL,
			reason TEXT,
			created_by INT REFERENCES users(id) ON DELETE SET NULL,
			created_at TIMESTAMPTZ DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_maintenance_windows_range
			ON maintenance_windows(start_at, end_at)`,
	}
	for _, stmt := range maintenance {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("maintenance windows migration: %w", err)
		}
	}

	// A maintenance window belongs to an organization. It did not: one
	// company's window silenced EVERY company's alarm notifications while it
	// ran, and took the hours out of every company's OEE. A window with no
	// organization is the platform's (the global administrator's) and applies
	// to all. The existing ones go to the organization when there is only one.
	if _, err := db.ExecContext(context.Background(),
		`ALTER TABLE maintenance_windows ADD COLUMN IF NOT EXISTS org_id INT REFERENCES organizations(id) ON DELETE CASCADE`); err != nil {
		log.Printf("Warning: maintenance_windows org_id: %v", err)
	}
	if _, err := db.ExecContext(context.Background(), `
		WITH done AS (
			INSERT INTO global_settings (key, value) VALUES ('maintenance_org_backfilled', 'true')
			ON CONFLICT (key) DO NOTHING RETURNING 1
		)
		UPDATE maintenance_windows SET org_id = (SELECT id FROM organizations LIMIT 1)
		WHERE org_id IS NULL AND EXISTS (SELECT 1 FROM done)
		  AND (SELECT count(*) FROM organizations) = 1`); err != nil {
		log.Printf("Warning: maintenance_windows org backfill: %v", err)
	}

	// Migration: OEE profiles. Multi-linea/multi-reparto — ogni profilo è
	// un'unità di misura OEE indipendente (una linea, una macchina, un
	// reparto). Il fallback ai settings globali oee_* resta attivo finché
	// non c'è almeno un profilo: così le installazioni esistenti non si
	// rompono. area_id e gateway_id sono solo metadati di scoping per la
	// UI (raggruppamento/filtro); il calcolo legge sempre i 3 tag id qui.
	oeeProfiles := []string{
		`CREATE TABLE IF NOT EXISTS oee_profiles (
			id SERIAL PRIMARY KEY,
			org_id INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			description TEXT,
			area_id INT REFERENCES areas(id) ON DELETE SET NULL,
			gateway_id INT REFERENCES gateways(id) ON DELETE SET NULL,
			run_time_tag_id INT REFERENCES tags(id) ON DELETE SET NULL,
			produced_tag_id INT REFERENCES tags(id) ON DELETE SET NULL,
			good_tag_id INT REFERENCES tags(id) ON DELETE SET NULL,
			target_pieces_per_hour DOUBLE PRECISION DEFAULT 0,
			window_minutes INT NOT NULL DEFAULT 480 CHECK (window_minutes > 0),
			target_oee DOUBLE PRECISION DEFAULT 85 CHECK (target_oee >= 0 AND target_oee <= 100),
			display_order INT DEFAULT 0,
			enabled BOOLEAN NOT NULL DEFAULT true,
			created_at TIMESTAMPTZ DEFAULT NOW(),
			updated_at TIMESTAMPTZ DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_oee_profiles_org_enabled
			ON oee_profiles(org_id, enabled, display_order)`,
	}
	for _, stmt := range oeeProfiles {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("oee profiles migration: %w", err)
		}
	}

	// Migration: OEE history (snapshot persistiti) + loss categories.
	// `oee_history` è la tabella di rollup orario/giornaliero: il cron
	// worker scrive una riga per profilo per ora con A/P/Q calcolati,
	// così le query "OEE ultime 4 settimane" non devono scannerare
	// tag_history ogni volta. profile_id = NULL = riga di rollup
	// fabbrica (media tra profili).
	//
	// `oee_loss_categories` sono le Six Big Losses (ISO 22400-2): vengono
	// seedate alla migration con i 6 codici standard. Saranno usate da
	// commit successivi (loss tree + Pareto cause).
	oeeHistoryTables := []string{
		`CREATE TABLE IF NOT EXISTS oee_history (
			id BIGSERIAL PRIMARY KEY,
			profile_id INT REFERENCES oee_profiles(id) ON DELETE CASCADE,
			bucket_start TIMESTAMPTZ NOT NULL,
			bucket_size TEXT NOT NULL CHECK (bucket_size IN ('hour','day','shift')),
			oee DOUBLE PRECISION NOT NULL,
			availability DOUBLE PRECISION NOT NULL,
			performance DOUBLE PRECISION NOT NULL,
			quality DOUBLE PRECISION NOT NULL,
			planned_min DOUBLE PRECISION DEFAULT 0,
			downtime_min DOUBLE PRECISION DEFAULT 0,
			pieces_produced DOUBLE PRECISION DEFAULT 0,
			pieces_good DOUBLE PRECISION DEFAULT 0,
			shift_id INT REFERENCES shifts(id) ON DELETE SET NULL,
			created_at TIMESTAMPTZ DEFAULT NOW(),
			UNIQUE (profile_id, bucket_start, bucket_size)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_oee_history_lookup
			ON oee_history(profile_id, bucket_size, bucket_start DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_oee_history_shift
			ON oee_history(shift_id, bucket_start) WHERE shift_id IS NOT NULL`,
		`CREATE TABLE IF NOT EXISTS oee_loss_categories (
			id SERIAL PRIMARY KEY,
			code TEXT NOT NULL UNIQUE,
			loss_pillar TEXT NOT NULL CHECK (loss_pillar IN ('availability','performance','quality')),
			display_label TEXT NOT NULL,
			color TEXT DEFAULT '#888888'
		)`,
	}
	for _, stmt := range oeeHistoryTables {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("oee history migration: %w", err)
		}
	}

	// An oee_history row belongs to an organization. The factory rollup
	// (profile_id NULL) averaged every organization's lines into one row per
	// hour, and every organization read it. A profile row takes its
	// profile's organization. The existing rollups go to the organization
	// when there is only one (once); otherwise they stay NULL and only the
	// global administrator sees them.
	//
	// The rollups were also written again on every re-run of the hourly job:
	// UNIQUE (profile_id, bucket_start, bucket_size) never matches a NULL
	// profile_id, so the upsert always inserted. The duplicates go (the
	// newest is kept) before the unique indexes the upsert now conflicts on.
	oeeHistoryOrg := []struct{ what, stmt string }{
		{"org_id", `ALTER TABLE oee_history ADD COLUMN IF NOT EXISTS org_id INT REFERENCES organizations(id) ON DELETE CASCADE`},
		{"profile org backfill", `
			UPDATE oee_history h SET org_id = p.org_id
			FROM oee_profiles p
			WHERE p.id = h.profile_id AND h.org_id IS NULL`},
		{"rollup org backfill", `
			WITH done AS (
				INSERT INTO global_settings (key, value) VALUES ('oee_history_org_backfilled', 'true')
				ON CONFLICT (key) DO NOTHING RETURNING 1
			)
			UPDATE oee_history SET org_id = (SELECT id FROM organizations LIMIT 1)
			WHERE profile_id IS NULL AND org_id IS NULL AND EXISTS (SELECT 1 FROM done)
			  AND (SELECT count(*) FROM organizations) = 1`},
		{"rollup duplicates", `
			DELETE FROM oee_history a USING oee_history b
			WHERE a.profile_id IS NULL AND b.profile_id IS NULL
			  AND a.org_id IS NOT DISTINCT FROM b.org_id
			  AND a.bucket_start = b.bucket_start AND a.bucket_size = b.bucket_size
			  AND a.id < b.id`},
		{"org rollup unique", `
			CREATE UNIQUE INDEX IF NOT EXISTS uq_oee_history_org_rollup
			ON oee_history (org_id, bucket_start, bucket_size)
			WHERE profile_id IS NULL AND org_id IS NOT NULL`},
		{"platform rollup unique", `
			CREATE UNIQUE INDEX IF NOT EXISTS uq_oee_history_platform_rollup
			ON oee_history (bucket_start, bucket_size)
			WHERE profile_id IS NULL AND org_id IS NULL`},
	}
	for _, m := range oeeHistoryOrg {
		if _, err := db.ExecContext(context.Background(), m.stmt); err != nil {
			log.Printf("Warning: oee_history %s: %v", m.what, err)
		}
	}

	// Migration aggiuntiva: respect_shifts + respect_maintenance per
	// profilo OEE. Quando true (default), il calcolo Availability divide
	// per Planned Production Time (PPT = window - pause turni -
	// finestre di manutenzione) invece di wall clock. Risultato: una
	// linea che non lavora di domenica non viene penalizzata.
	oeeProfilesAlter := []string{
		`ALTER TABLE oee_profiles ADD COLUMN IF NOT EXISTS respect_shifts BOOLEAN DEFAULT TRUE`,
		`ALTER TABLE oee_profiles ADD COLUMN IF NOT EXISTS respect_maintenance BOOLEAN DEFAULT TRUE`,
	}
	for _, stmt := range oeeProfilesAlter {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("oee profiles alter: %w", err)
		}
	}

	// Seed delle 6 Big Losses standard ISO 22400-2. Servono al loss tree
	// del commit 3 ma le creiamo già ora — niente downside e schema completo.
	lossSeed := `
	INSERT INTO oee_loss_categories (code, loss_pillar, display_label, color) VALUES
		('breakdown',         'availability', 'Guasti / fermi non pianificati', '#dc2626'),
		('setup',             'availability', 'Cambio formato / setup',         '#f59e0b'),
		('minor_stop',        'performance',  'Micro-fermi (< 5 min)',          '#fbbf24'),
		('reduced_speed',     'performance',  'Velocità ridotta / rallentamenti', '#f97316'),
		('startup_defect',    'quality',      'Scarti di avvio',                '#a855f7'),
		('production_defect', 'quality',      'Scarti di produzione',           '#ec4899')
	ON CONFLICT (code) DO NOTHING;`
	if _, err := db.Exec(lossSeed); err != nil {
		log.Printf("Warning: failed to seed loss categories: %v", err)
	}

	// Migration: oee_loss_events. Singolo evento di perdita registrato dal
	// cron worker, agganciato a una causa (allarme critical, maintenance,
	// run_tag=0). Popolato per profilo: ogni profilo "vede" gli eventi che
	// gli appartengono via gateway_id (o tutti, se il profilo non ha scope).
	// UNIQUE (profile_id, source, source_ref) garantisce idempotenza.
	lossEvents := []string{
		`CREATE TABLE IF NOT EXISTS oee_loss_events (
			id BIGSERIAL PRIMARY KEY,
			profile_id INT NOT NULL REFERENCES oee_profiles(id) ON DELETE CASCADE,
			category_id INT NOT NULL REFERENCES oee_loss_categories(id),
			start_at TIMESTAMPTZ NOT NULL,
			end_at TIMESTAMPTZ NOT NULL,
			duration_min DOUBLE PRECISION NOT NULL,
			source TEXT NOT NULL CHECK (source IN ('alarm','maintenance','no_run_tag')),
			source_ref BIGINT,
			notes TEXT,
			created_at TIMESTAMPTZ DEFAULT NOW(),
			UNIQUE (profile_id, source, source_ref)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_oee_loss_events_lookup
			ON oee_loss_events(profile_id, start_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_oee_loss_events_cat
			ON oee_loss_events(profile_id, category_id, start_at)`,
	}
	for _, stmt := range lossEvents {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("oee loss events migration: %w", err)
		}
	}

	// Migration: oee_alert_rules. Regole admin-configurabili per ricevere
	// email/Telegram quando OEE (o componente) di un profilo (o rollup)
	// scende sotto soglia per N minuti consecutivi. Valutate dal cron
	// worker ogni 5 minuti contro oee_history.
	alertRules := []string{
		`CREATE TABLE IF NOT EXISTS oee_alert_rules (
			id SERIAL PRIMARY KEY,
			profile_id INT REFERENCES oee_profiles(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			metric TEXT NOT NULL CHECK (metric IN ('oee','availability','performance','quality')),
			op TEXT NOT NULL CHECK (op IN ('<','>')),
			threshold DOUBLE PRECISION NOT NULL,
			sustained_minutes INT NOT NULL DEFAULT 60 CHECK (sustained_minutes >= 60),
			severity TEXT NOT NULL CHECK (severity IN ('info','warning','critical')),
			enabled BOOLEAN NOT NULL DEFAULT true,
			last_notified_at TIMESTAMPTZ,
			last_state TEXT DEFAULT 'normal' CHECK (last_state IN ('normal','violating')),
			created_at TIMESTAMPTZ DEFAULT NOW(),
			updated_at TIMESTAMPTZ DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_oee_alert_rules_enabled
			ON oee_alert_rules(enabled) WHERE enabled = true`,
	}
	for _, stmt := range alertRules {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("oee alert rules migration: %w", err)
		}
	}

	// An OEE alert rule belongs to an organization. It had none: every
	// organization's admin listed, changed and deleted every organization's
	// rules, and a factory rule was evaluated on the rollup of all of them.
	// A rule on a profile takes the profile's organization; the factory rules
	// go to the organization when there is only one (once), otherwise they
	// stay NULL and only the global administrator sees them.
	oeeAlertOrg := []struct{ what, stmt string }{
		{"org_id", `ALTER TABLE oee_alert_rules ADD COLUMN IF NOT EXISTS org_id INT REFERENCES organizations(id) ON DELETE CASCADE`},
		{"profile org backfill", `
			UPDATE oee_alert_rules r SET org_id = p.org_id
			FROM oee_profiles p
			WHERE p.id = r.profile_id AND r.org_id IS NULL`},
		{"rollup org backfill", `
			WITH done AS (
				INSERT INTO global_settings (key, value) VALUES ('oee_alert_rules_org_backfilled', 'true')
				ON CONFLICT (key) DO NOTHING RETURNING 1
			)
			UPDATE oee_alert_rules SET org_id = (SELECT id FROM organizations LIMIT 1)
			WHERE profile_id IS NULL AND org_id IS NULL AND EXISTS (SELECT 1 FROM done)
			  AND (SELECT count(*) FROM organizations) = 1`},
		{"org index", `CREATE INDEX IF NOT EXISTS idx_oee_alert_rules_org ON oee_alert_rules(org_id)`},
	}
	for _, m := range oeeAlertOrg {
		if _, err := db.ExecContext(context.Background(), m.stmt); err != nil {
			log.Printf("Warning: oee_alert_rules %s: %v", m.what, err)
		}
	}

	// Migration: per-org MQTT credentials provisioned into Mosquitto DynSec.
	// One row per org; username is stable (org-{id}), password is random.
	orgMqttCredentials := []string{
		`CREATE TABLE IF NOT EXISTS org_mqtt_credentials (
			id         SERIAL PRIMARY KEY,
			org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			username   TEXT NOT NULL,
			password   TEXT NOT NULL,
			created_at TIMESTAMPTZ DEFAULT NOW(),
			UNIQUE (org_id),
			UNIQUE (username)
		)`,
	}
	for _, stmt := range orgMqttCredentials {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("org_mqtt_credentials migration: %w", err)
		}
	}

	// The web UI's own MQTT identity, separate from the one above.
	//
	// The row above is an EDGE credential: its role may publish tag data, because
	// a gateway must. The browser gets its own, bound to a read-only role, so a
	// signed-in user cannot publish values that look like they came off a PLC.
	// Nullable because organizations created before this column exists get their
	// viewer provisioned on first use rather than by backfilling secrets here.
	for _, stmt := range []string{
		`ALTER TABLE org_mqtt_credentials ADD COLUMN IF NOT EXISTS ui_username TEXT`,
		`ALTER TABLE org_mqtt_credentials ADD COLUMN IF NOT EXISTS ui_password TEXT`,
	} {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			return fmt.Errorf("org_mqtt_credentials ui columns migration: %w", err)
		}
	}

	// MQTT logins for external systems (a SCADA, Node-RED, a MES) reading one
	// organization's data. Read-only on the broker; the password is shown once
	// when the login is made and never stored here.
	if _, err := db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS mqtt_external_clients (
			id          SERIAL PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			username    TEXT NOT NULL UNIQUE,
			description TEXT NOT NULL DEFAULT '',
			created_by  INT,
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			enabled     BOOL NOT NULL DEFAULT TRUE,
			password_enc TEXT NOT NULL DEFAULT ''
		)`); err != nil {
		return fmt.Errorf("mqtt_external_clients migration: %w", err)
	}

	// Migration: org API keys for edge-to-cloud auth (X-API-Key header).
	orgApiKeys := []string{
		`CREATE TABLE IF NOT EXISTS org_api_keys (
			id           SERIAL PRIMARY KEY,
			org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name         TEXT NOT NULL DEFAULT 'default',
			key_prefix   TEXT NOT NULL,
			key_hash     TEXT NOT NULL,
			created_at   TIMESTAMPTZ DEFAULT NOW(),
			last_used_at TIMESTAMPTZ,
			revoked_at   TIMESTAMPTZ
		)`,
		`CREATE INDEX IF NOT EXISTS idx_org_api_keys_org_active
			ON org_api_keys(org_id) WHERE revoked_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_org_api_keys_prefix_active
			ON org_api_keys(key_prefix) WHERE revoked_at IS NULL`,
	}
	for _, stmt := range orgApiKeys {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("org_api_keys migration: %w", err)
		}
	}

	// Migration: email column on users (for password-reset flow).
	if _, err := db.Exec(`ALTER TABLE users ADD COLUMN IF NOT EXISTS email TEXT`); err != nil {
		return fmt.Errorf("failed to add users.email column: %w", err)
	}
	if _, err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email ON users (email) WHERE email IS NOT NULL`); err != nil {
		log.Printf("Warning: failed to create idx_users_email: %v", err)
	}
	// Per-org uniqueness: same email may exist in different orgs (SSO multi-tenant).
	// Global admins (org_id IS NULL) are excluded — covered by idx_users_email above.
	if _, err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_org_email ON users (org_id, email) WHERE org_id IS NOT NULL AND email IS NOT NULL`); err != nil {
		log.Printf("Warning: failed to create idx_users_org_email: %v", err)
	}

	// Migration: password_reset_tokens — one-time tokens, expire 1 hour.
	// NOTE: `token` holds the hex SHA-256 DIGEST of the emailed token, never the token
	// itself (see auth.hashResetToken) — a stolen dump or read replica must not yield
	// usable account-takeover links. No column change is needed: the digest is the same
	// 64-char hex shape the plaintext token had. Rows written before that change are
	// plaintext and will simply never match; they expire within the hour.
	pwdResetTokens := []string{
		`CREATE TABLE IF NOT EXISTS password_reset_tokens (
			id         SERIAL PRIMARY KEY,
			user_id    INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			token      TEXT NOT NULL UNIQUE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			expires_at TIMESTAMPTZ NOT NULL DEFAULT NOW() + INTERVAL '1 hour',
			used_at    TIMESTAMPTZ
		)`,
		`CREATE INDEX IF NOT EXISTS idx_password_reset_tokens_token ON password_reset_tokens (token)`,
	}
	for _, stmt := range pwdResetTokens {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("password_reset_tokens migration: %w", err)
		}
	}

	// Migration: user_invites — org admin invites users via one-time link (7d TTL).
	userInvites := []string{
		`CREATE TABLE IF NOT EXISTS user_invites (
			id          SERIAL PRIMARY KEY,
			org_id      INT         NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			email       TEXT        NOT NULL,
			role        TEXT        NOT NULL DEFAULT 'user' CHECK (role IN ('admin', 'user')),
			token       TEXT        NOT NULL UNIQUE,
			created_by  INT         NOT NULL REFERENCES users(id),
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			expires_at  TIMESTAMPTZ NOT NULL DEFAULT NOW() + INTERVAL '7 days',
			accepted_at TIMESTAMPTZ,
			accepted_by INT REFERENCES users(id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_user_invites_token ON user_invites(token) WHERE accepted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_user_invites_org   ON user_invites(org_id)`,
	}
	for _, stmt := range userInvites {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("user_invites migration: %w", err)
		}
	}

	// Migration: webhooks — outbound HTTP callbacks on platform events.
	webhooks := []string{
		`CREATE TABLE IF NOT EXISTS webhooks (
			id                SERIAL       PRIMARY KEY,
			org_id            INT          NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			url               TEXT         NOT NULL,
			secret            TEXT         NOT NULL,
			events            TEXT[]       NOT NULL DEFAULT '{}',
			enabled           BOOLEAN      NOT NULL DEFAULT true,
			created_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
			last_triggered_at TIMESTAMPTZ,
			last_status_code  INT,
			last_error        TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_webhooks_org_id  ON webhooks (org_id)`,
		`CREATE INDEX IF NOT EXISTS idx_webhooks_enabled ON webhooks (enabled) WHERE enabled = true`,
	}
	for _, stmt := range webhooks {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("webhooks migration: %w", err)
		}
	}

	// Migration: SSO/OIDC providers (Google, Azure AD) per org.
	ssoProviders := []string{
		`CREATE TABLE IF NOT EXISTS sso_providers (
			id            SERIAL PRIMARY KEY,
			org_id        INT  NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			provider      TEXT NOT NULL CHECK (provider IN ('google', 'azure')),
			client_id     TEXT NOT NULL,
			client_secret TEXT NOT NULL,
			tenant_id     TEXT,
			domain_hint   TEXT,
			enabled       BOOLEAN NOT NULL DEFAULT true,
			created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, provider)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sso_providers_org ON sso_providers(org_id) WHERE enabled = true`,
		`CREATE INDEX IF NOT EXISTS idx_sso_providers_domain ON sso_providers(domain_hint) WHERE domain_hint IS NOT NULL`,
	}
	for _, stmt := range ssoProviders {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			return fmt.Errorf("sso_providers migration: %w", err)
		}
	}

	// Migration: granular per-user permissions (extends admin/user role).
	rolePermissions := []string{
		`CREATE TABLE IF NOT EXISTS role_permissions (
			id                     SERIAL PRIMARY KEY,
			user_id                INT NOT NULL REFERENCES users(id) ON DELETE CASCADE UNIQUE,
			can_write_tags         BOOLEAN NOT NULL DEFAULT false,
			can_ack_alarms         BOOLEAN NOT NULL DEFAULT false,
			can_export_data        BOOLEAN NOT NULL DEFAULT false,
			can_manage_recipes     BOOLEAN NOT NULL DEFAULT false,
			can_manage_shifts      BOOLEAN NOT NULL DEFAULT false,
			can_view_audit         BOOLEAN NOT NULL DEFAULT false,
			can_download_installer BOOLEAN NOT NULL DEFAULT false,
			can_export_config      BOOLEAN NOT NULL DEFAULT false,
			created_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_role_permissions_user ON role_permissions(user_id)`,
	}
	for _, stmt := range rolePermissions {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			return fmt.Errorf("role_permissions migration: %w", err)
		}
	}
	// Config export flag on databases created before it existed.
	if _, err := db.ExecContext(context.Background(), `ALTER TABLE role_permissions ADD COLUMN IF NOT EXISTS can_export_config BOOLEAN NOT NULL DEFAULT false`); err != nil {
		log.Printf("Warning: role_permissions can_export_config migration: %v", err)
	}

	// Seed enterprise notification + connector settings.
	enterpriseSeed := `
	INSERT INTO global_settings (key, value, description) VALUES
		('notif_slack_enabled',    'false', 'When true, alarm events are posted to a Slack channel.'),
		('notif_slack_webhook_url','',      'Slack Incoming Webhook URL from app.slack.com.'),
		('notif_teams_enabled',    'false', 'When true, alarm events are posted to a Microsoft Teams channel.'),
		('notif_teams_webhook_url','',      'Teams Incoming Webhook URL.'),
		('notif_pagerduty_enabled','false', 'When true, alarm events trigger PagerDuty incidents.'),
		('notif_pagerduty_routing_key','',  'PagerDuty Events API v2 routing key (32 hex chars).'),
		('influx_enabled',         'false', 'When true, tag history is pushed to InfluxDB v2 in real time.'),
		('influx_url',             '',      'InfluxDB v2 base URL, e.g. https://us-east-1-1.aws.cloud2.influxdata.com'),
		('influx_token',           '',      'InfluxDB v2 API token with write access to the bucket.'),
		('influx_org',             '',      'InfluxDB organization name or ID.'),
		('influx_bucket',          '',      'InfluxDB bucket to write into.'),
		('influx_batch_size',      '500',   'Number of points to batch before flushing to InfluxDB.'),
		('influx_flush_interval',  '10',    'Seconds between forced flushes even if batch_size not reached.')
	ON CONFLICT (key) DO NOTHING;`
	if _, err := db.ExecContext(context.Background(), enterpriseSeed); err != nil {
		log.Printf("Warning: failed to seed enterprise settings: %v", err)
	}

	// NOTE: the admin bootstrap deliberately does NOT run here. See BootstrapAdmin.

	// Migration: the valid driver types (LORAWAN, BACNET_IP, KNX_IP, MBUS,
	// CALCULATED, then SNMP, ETHERNET_IP and WMBUS, then IEC_104 and DNP3).
	// The CHECK constraint must be dropped and re-created because PostgreSQL
	// does not support ALTER CONSTRAINT … for CHECK constraints.
	_, _ = db.ExecContext(context.Background(),
		`ALTER TABLE gateways DROP CONSTRAINT IF EXISTS gateways_driver_type_check`)
	if _, err := db.ExecContext(context.Background(),
		`ALTER TABLE gateways ADD CONSTRAINT gateways_driver_type_check
		 CHECK (driver_type IN ('S7','MODBUS_TCP','MQTT','OPC_UA','LORAWAN','BACNET_IP','KNX_IP','MBUS','CALCULATED',
		                        'SNMP','ETHERNET_IP','WMBUS','IEC_104','DNP3'))`); err != nil {
		log.Printf("Warning: failed to update gateways_driver_type_check: %v", err)
	}

	// Migration: LoRaWAN device auto-discovery table.
	// Stores every device that has sent at least one uplink through a LoRaWAN
	// gateway so the UI can show discovered devices and auto-create tags.
	if _, err := db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS lorawan_devices (
			id               SERIAL PRIMARY KEY,
			gateway_id       INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			device_id        VARCHAR(128) NOT NULL,
			dev_eui          VARCHAR(32)  NOT NULL DEFAULT '',
			last_seen        TIMESTAMPTZ  NOT NULL DEFAULT now(),
			last_rssi        REAL,
			last_snr         REAL,
			last_f_port      INT,
			available_fields JSONB        NOT NULL DEFAULT '{}',
			raw_payload      JSONB,
			uplink_count     BIGINT       NOT NULL DEFAULT 0,
			UNIQUE(gateway_id, device_id)
		)
	`); err != nil {
		log.Printf("Warning: lorawan_devices table: %v", err)
	}
	if _, err := db.ExecContext(context.Background(),
		`CREATE INDEX IF NOT EXISTS idx_lorawan_devices_gw ON lorawan_devices(gateway_id)`); err != nil {
		log.Printf("Warning: lorawan_devices index: %v", err)
	}

	// Migration: the BACnet catalog. driver-bacnet fills it when asked to
	// scan its network (Who-Is, then each device's object list); core-api
	// shows it and creates tags from it. bacnet_devices also remembers where
	// each device answered, so a restarted driver does not have to ask.
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS bacnet_devices (
			gateway_id      INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			device_instance BIGINT NOT NULL,
			address         TEXT NOT NULL,
			name            TEXT NOT NULL DEFAULT '',
			vendor_name     TEXT NOT NULL DEFAULT '',
			model_name      TEXT NOT NULL DEFAULT '',
			vendor_id       BIGINT,
			max_apdu        BIGINT,
			segmentation    BIGINT,
			object_count    INT NOT NULL DEFAULT 0,
			error           TEXT,
			last_seen       TIMESTAMPTZ NOT NULL DEFAULT now(),
			PRIMARY KEY (gateway_id, device_instance)
		)`,
		`CREATE TABLE IF NOT EXISTS bacnet_objects (
			gateway_id      INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			device_instance BIGINT NOT NULL,
			object_type     INT NOT NULL,
			object_instance BIGINT NOT NULL,
			name            TEXT NOT NULL DEFAULT '',
			description     TEXT NOT NULL DEFAULT '',
			units           BIGINT,
			updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
			PRIMARY KEY (gateway_id, device_instance, object_type, object_instance)
		)`,
		// A BACnet device's alarm, kept as an alarm_events row: what the
		// device needs to have it acknowledged (its event state and the
		// time stamp it gave the transition), and how that went.
		`CREATE TABLE IF NOT EXISTS bacnet_alarms (
			alarm_event_id   INT PRIMARY KEY,
			gateway_id       INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			device_instance  BIGINT NOT NULL,
			object_type      INT NOT NULL,
			object_instance  BIGINT NOT NULL,
			event_state      INT NOT NULL,
			event_stamp      BYTEA NOT NULL DEFAULT '',
			ack_required     BOOLEAN NOT NULL DEFAULT true,
			acked_in_device  BOOLEAN NOT NULL DEFAULT false,
			device_ack_at    TIMESTAMPTZ,
			device_ack_error TEXT,
			created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_bacnet_alarms_gw ON bacnet_alarms(gateway_id, device_instance)`,
		// The state texts a scan reads (multi-state state-text, binary
		// inactive/active-text), copied to the tag on import.
		`ALTER TABLE bacnet_objects ADD COLUMN IF NOT EXISTS state_texts JSONB`,
		// The devices' schedules and calendars, as last read (doc is
		// bacnet.ScheduleDoc), and how the last change asked went.
		`CREATE TABLE IF NOT EXISTS bacnet_schedules (
			gateway_id      INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			device_instance BIGINT NOT NULL,
			object_type     INT NOT NULL,
			object_instance BIGINT NOT NULL,
			name            TEXT NOT NULL DEFAULT '',
			doc             JSONB,
			read_at         TIMESTAMPTZ,
			error           TEXT,
			write_status    TEXT,
			write_error     TEXT,
			written_at      TIMESTAMPTZ,
			written_by      TEXT,
			PRIMARY KEY (gateway_id, device_instance, object_type, object_instance)
		)`,
		// The KNX bus monitor: every group address driver-knx saw, with the
		// last telegram's bytes, who sent it and how often.
		`CREATE TABLE IF NOT EXISTS knx_group_seen (
			gateway_id   INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			address      TEXT NOT NULL,
			last_raw     TEXT,
			small        BOOLEAN NOT NULL DEFAULT false,
			last_service TEXT,
			last_source  TEXT,
			telegrams    BIGINT NOT NULL DEFAULT 0,
			last_seen    TIMESTAMPTZ,
			PRIMARY KEY (gateway_id, address)
		)`,
		// The devices' trend logs, what each records and which tag it fills
		// after an outage, with the last recovery.
		`CREATE TABLE IF NOT EXISTS bacnet_trendlogs (
			gateway_id       INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			device_instance  BIGINT NOT NULL,
			object_instance  BIGINT NOT NULL,
			name             TEXT NOT NULL DEFAULT '',
			logged           TEXT NOT NULL DEFAULT '',
			tag_id           INT REFERENCES tags(id) ON DELETE SET NULL,
			record_count     BIGINT,
			log_interval_s   DOUBLE PRECISION,
			read_at          TIMESTAMPTZ,
			recovered_at     TIMESTAMPTZ,
			recovered_from   TIMESTAMPTZ,
			recovered_to     TIMESTAMPTZ,
			recovered        INT NOT NULL DEFAULT 0,
			error            TEXT,
			PRIMARY KEY (gateway_id, device_instance, object_instance)
		)`,
		// The M-Bus meters driver-mbus found (address is the tag code's
		// meter part: the primary address, or the secondary one), with the
		// records of their last answer.
		`CREATE TABLE IF NOT EXISTS mbus_meters (
			gateway_id      INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			address         TEXT NOT NULL,
			primary_address INT,
			secondary       TEXT NOT NULL DEFAULT '',
			manufacturer    TEXT NOT NULL DEFAULT '',
			version         INT,
			medium          INT,
			medium_name     TEXT NOT NULL DEFAULT '',
			records         JSONB,
			read_at         TIMESTAMPTZ,
			error           TEXT,
			PRIMARY KEY (gateway_id, address)
		)`,
		`CREATE TABLE IF NOT EXISTS mbus_discovery (
			gateway_id  INT PRIMARY KEY REFERENCES gateways(id) ON DELETE CASCADE,
			status      TEXT NOT NULL,
			started_at  TIMESTAMPTZ,
			finished_at TIMESTAMPTZ,
			meters      INT NOT NULL DEFAULT 0,
			error       TEXT
		)`,
		// SNMP: the objects driver-snmp's last walk found (oid without the
		// leading dot, the preset that walked it), the walk's status and
		// the agent's identity, and the traps received (the last thousand
		// per gateway, with the alarm they raised or cleared).
		`CREATE TABLE IF NOT EXISTS snmp_objects (
			gateway_id INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			oid        TEXT NOT NULL,
			preset     TEXT NOT NULL DEFAULT '',
			type       TEXT NOT NULL DEFAULT '',
			value      TEXT NOT NULL DEFAULT '',
			walked_at  TIMESTAMPTZ,
			PRIMARY KEY (gateway_id, oid)
		)`,
		`CREATE TABLE IF NOT EXISTS snmp_discovery (
			gateway_id    INT PRIMARY KEY REFERENCES gateways(id) ON DELETE CASCADE,
			status        TEXT NOT NULL,
			started_at    TIMESTAMPTZ,
			finished_at   TIMESTAMPTZ,
			objects       INT NOT NULL DEFAULT 0,
			error         TEXT,
			sys_descr     TEXT,
			sys_name      TEXT,
			sys_object_id TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS snmp_traps (
			id          BIGSERIAL PRIMARY KEY,
			gateway_id  INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			source      TEXT NOT NULL DEFAULT '',
			version     TEXT NOT NULL DEFAULT '',
			inform      BOOLEAN NOT NULL DEFAULT false,
			trap_oid    TEXT NOT NULL DEFAULT '',
			trap_name   TEXT NOT NULL DEFAULT '',
			varbinds    JSONB,
			alarm_key   TEXT,
			action      TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_snmp_traps_gateway ON snmp_traps (gateway_id, id DESC)`,
		// EtherNet/IP: the controller's tags as driver-enip last uploaded
		// them (controller scope, and program scope as "Program:Name.Tag"),
		// with their type, dimensions and a structure's members; the
		// upload's status and the controller's identity.
		`CREATE TABLE IF NOT EXISTS enip_tags (
			gateway_id  INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			name        TEXT NOT NULL,
			program     TEXT NOT NULL DEFAULT '',
			type        TEXT NOT NULL DEFAULT '',
			type_code   INT NOT NULL DEFAULT 0,
			dims        INT[],
			members     JSONB,
			uploaded_at TIMESTAMPTZ,
			PRIMARY KEY (gateway_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS enip_discovery (
			gateway_id   INT PRIMARY KEY REFERENCES gateways(id) ON DELETE CASCADE,
			status       TEXT NOT NULL,
			started_at   TIMESTAMPTZ,
			finished_at  TIMESTAMPTZ,
			tags         INT NOT NULL DEFAULT 0,
			error        TEXT,
			product_name TEXT,
			vendor       TEXT,
			revision     TEXT,
			serial       TEXT
		)`,
		// Wireless M-Bus: every meter driver-wmbus heard (identity, radio
		// mode, signal, whether its telegrams decrypt, the records of the
		// last one), and the meters' AES keys, encrypted with ENCRYPTION_KEY.
		`CREATE TABLE IF NOT EXISTS wmbus_meters (
			gateway_id   INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			meter_id     TEXT NOT NULL,
			manufacturer TEXT NOT NULL DEFAULT '',
			version      INT,
			device_type  INT,
			medium_name  TEXT NOT NULL DEFAULT '',
			mode         TEXT NOT NULL DEFAULT '',
			rssi_dbm     INT,
			security     INT NOT NULL DEFAULT 0,
			decrypted    BOOLEAN NOT NULL DEFAULT false,
			error        TEXT,
			records      JSONB,
			telegrams    BIGINT NOT NULL DEFAULT 0,
			first_seen   TIMESTAMPTZ NOT NULL DEFAULT now(),
			last_seen    TIMESTAMPTZ NOT NULL DEFAULT now(),
			PRIMARY KEY (gateway_id, meter_id)
		)`,
		`CREATE TABLE IF NOT EXISTS wmbus_keys (
			gateway_id INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			meter_id   TEXT NOT NULL,
			key_enc    TEXT NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_by TEXT,
			PRIMARY KEY (gateway_id, meter_id)
		)`,
		// Telecontrol (IEC 104, DNP3): the link to the remote station as the
		// driver last wrote it (every 10 s and at every change: connected,
		// the address in use, last frame, last event and its source time,
		// the store-and-forward backlog, the discovery's status), and the
		// points the station reported, for import.
		`CREATE TABLE IF NOT EXISTS telecontrol_links (
			gateway_id       INT PRIMARY KEY REFERENCES gateways(id) ON DELETE CASCADE,
			protocol         TEXT NOT NULL DEFAULT '',
			connected        BOOLEAN NOT NULL DEFAULT false,
			address          TEXT NOT NULL DEFAULT '',
			last_rx          TIMESTAMPTZ,
			last_event_at    TIMESTAMPTZ,
			last_source_time TIMESTAMPTZ,
			lag_ms           BIGINT,
			events           BIGINT NOT NULL DEFAULT 0,
			spool_bytes      BIGINT NOT NULL DEFAULT 0,
			info             TEXT NOT NULL DEFAULT '',
			discovery_status TEXT,
			discovery_at     TIMESTAMPTZ,
			discovery_error  TEXT,
			updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
		)`,
		`CREATE TABLE IF NOT EXISTS telecontrol_points (
			gateway_id  INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			address     TEXT NOT NULL,
			kind        TEXT NOT NULL DEFAULT '',
			type_name   TEXT NOT NULL DEFAULT '',
			data_type   TEXT NOT NULL DEFAULT 'REAL',
			value       DOUBLE PRECISION NOT NULL DEFAULT 0,
			quality     INT NOT NULL DEFAULT 0,
			flags       TEXT NOT NULL DEFAULT '',
			cause       TEXT NOT NULL DEFAULT '',
			source_time TIMESTAMPTZ,
			seen_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
			PRIMARY KEY (gateway_id, address, kind)
		)`,
		// SunSpec: the model chain driver-modbus walked (each model's
		// registers, decoded by internal/sunspec in core-api) and the walk.
		`CREATE TABLE IF NOT EXISTS sunspec_models (
			gateway_id INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			address    INT NOT NULL,
			model_id   INT NOT NULL,
			length     INT NOT NULL,
			registers  INT[] NOT NULL,
			read_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			PRIMARY KEY (gateway_id, address)
		)`,
		`CREATE TABLE IF NOT EXISTS sunspec_discovery (
			gateway_id  INT PRIMARY KEY REFERENCES gateways(id) ON DELETE CASCADE,
			status      TEXT NOT NULL,
			started_at  TIMESTAMPTZ,
			finished_at TIMESTAMPTZ,
			models      INT NOT NULL DEFAULT 0,
			error       TEXT,
			base        INT
		)`,
		// Utility pack, water (module water): districts metered at their
		// inputs and outputs, with a calculated tag of the net inflow (where
		// the night flow alarm is filed), and the minimum night flow of
		// each night.
		`CREATE TABLE IF NOT EXISTS water_districts (
			id                SERIAL PRIMARY KEY,
			org_id            INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name              TEXT NOT NULL,
			inputs            INT[] NOT NULL DEFAULT '{}',
			outputs           INT[] NOT NULL DEFAULT '{}',
			measure           TEXT NOT NULL DEFAULT 'flow' CHECK (measure IN ('flow','volume')),
			net_tag_id        INT REFERENCES tags(id) ON DELETE SET NULL,
			night_start_min   INT NOT NULL DEFAULT 120,
			night_end_min     INT NOT NULL DEFAULT 240,
			bucket_min        INT NOT NULL DEFAULT 15,
			mnf_threshold_m3h DOUBLE PRECISION,
			time_zone         TEXT NOT NULL DEFAULT 'Europe/Rome',
			alarm_event_id    INT,
			created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
			UNIQUE (org_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS water_mnf (
			district_id INT NOT NULL REFERENCES water_districts(id) ON DELETE CASCADE,
			night       DATE NOT NULL,
			mnf_m3h     DOUBLE PRECISION NOT NULL,
			mnf_at      TIMESTAMPTZ,
			avg_m3h     DOUBLE PRECISION NOT NULL,
			buckets     INT NOT NULL,
			over        BOOLEAN NOT NULL DEFAULT false,
			computed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			PRIMARY KEY (district_id, night)
		)`,
		// Utility pack, renewables (module renewables): photovoltaic plants
		// and the tags their performance is computed from.
		`CREATE TABLE IF NOT EXISTS pv_plants (
			id                  SERIAL PRIMARY KEY,
			org_id              INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name                TEXT NOT NULL,
			peak_power_kwp      DOUBLE PRECISION NOT NULL CHECK (peak_power_kwp > 0),
			energy_tag_id       INT REFERENCES tags(id) ON DELETE SET NULL,
			energy_unit         TEXT NOT NULL DEFAULT 'kWh' CHECK (energy_unit IN ('Wh','kWh','MWh')),
			power_tag_id        INT REFERENCES tags(id) ON DELETE SET NULL,
			power_unit          TEXT NOT NULL DEFAULT 'kW' CHECK (power_unit IN ('W','kW','MW')),
			irradiance_tag_id   INT REFERENCES tags(id) ON DELETE SET NULL,
			export_tag_id       INT REFERENCES tags(id) ON DELETE SET NULL,
			export_unit         TEXT NOT NULL DEFAULT 'kWh' CHECK (export_unit IN ('Wh','kWh','MWh')),
			threshold_wm2       DOUBLE PRECISION NOT NULL DEFAULT 50,
			created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
			UNIQUE (org_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS bacnet_discovery (
			gateway_id  INT PRIMARY KEY REFERENCES gateways(id) ON DELETE CASCADE,
			status      TEXT NOT NULL,
			started_at  TIMESTAMPTZ,
			finished_at TIMESTAMPTZ,
			devices     INT NOT NULL DEFAULT 0,
			objects     INT NOT NULL DEFAULT 0,
			error       TEXT
		)`,
	} {
		if _, err := db.ExecContext(context.Background(), q); err != nil {
			log.Printf("Warning: BACnet catalog: %v", err)
		}
	}

	// Migration: backup catalog and audit tables.
	if _, err := db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS backup_catalog (
			id             SERIAL PRIMARY KEY,
			filename       TEXT NOT NULL,
			size_bytes     BIGINT NOT NULL DEFAULT 0,
			sha256         TEXT,
			encrypted      BOOLEAN NOT NULL DEFAULT FALSE,
			schema_version TEXT,
			storage        TEXT NOT NULL DEFAULT 'local',
			s3_key         TEXT,
			created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted_at     TIMESTAMPTZ,
			UNIQUE (filename)
		)`); err != nil {
		log.Printf("Warning: failed to create backup_catalog: %v", err)
	}
	if _, err := db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS backup_audit (
			id         BIGSERIAL PRIMARY KEY,
			action     TEXT NOT NULL,
			filename   TEXT,
			user_email TEXT,
			ip_addr    TEXT,
			details    TEXT,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`); err != nil {
		log.Printf("Warning: failed to create backup_audit: %v", err)
	}
	if _, err := db.ExecContext(context.Background(),
		`CREATE INDEX IF NOT EXISTS idx_backup_audit_created ON backup_audit (created_at DESC)`); err != nil {
		log.Printf("Warning: failed to create backup_audit index: %v", err)
	}

	// Removal: UDT tables dropped (feature removed). The tables were always
	// empty in production; the drop is IF EXISTS so fresh installs and old
	// databases converge to the same schema.
	for _, stmt := range []string{
		`ALTER TABLE tags DROP COLUMN IF EXISTS udt_instance_id`,
		`ALTER TABLE tags DROP COLUMN IF EXISTS udt_member_id`,
		`DROP TABLE IF EXISTS udt_member_alarms`,
		`DROP TABLE IF EXISTS udt_members`,
		`DROP TABLE IF EXISTS udt_instances`,
		`DROP TABLE IF EXISTS udt_types`,
		`DROP INDEX IF EXISTS idx_tags_udt_instance`,
		`DROP INDEX IF EXISTS idx_udt_members_type`,
		`DROP INDEX IF EXISTS idx_udt_instances_type`,
		`DROP INDEX IF EXISTS idx_udt_member_alarms_member`,
	} {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			log.Printf("Warning: UDT removal (%s…): %v", stmt[:intMinDB(52, len(stmt))], err)
		}
	}

	// Per-organization accent color (theme_color): empty = product default.
	if _, err := db.ExecContext(context.Background(),
		`ALTER TABLE organizations ADD COLUMN IF NOT EXISTS theme_color TEXT DEFAULT ''`); err != nil {
		log.Printf("Warning: org theme_color migration: %v", err)
	}

	// Migration: OAuth 2.1 authorization server.
	//
	// This is what lets a remote client — an MCP client, a connector — obtain a
	// token by sending the user to sign in here, instead of the user pasting a
	// long-lived JWT into somebody else's configuration file.
	//
	// Codes and refresh tokens are stored as SHA-256 hashes, never in the
	// clear: a database dump is a serious event, and it should not also be a
	// bag of live credentials.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS oauth_clients (
			id                 SERIAL PRIMARY KEY,
			client_id          TEXT UNIQUE NOT NULL,
			client_secret_hash TEXT,
			client_name        TEXT NOT NULL,
			redirect_uris      TEXT NOT NULL,
			scope              TEXT NOT NULL DEFAULT 'openedge:read openedge:write',
			created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		// consumed_at is kept rather than deleting the row: a code presented
		// twice means it leaked, and the second attempt has to be detectable.
		`CREATE TABLE IF NOT EXISTS oauth_authorization_codes (
			code_hash             TEXT PRIMARY KEY,
			client_id             TEXT NOT NULL,
			user_id               INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			org_id                INT,
			redirect_uri          TEXT NOT NULL,
			scope                 TEXT NOT NULL,
			code_challenge        TEXT NOT NULL,
			code_challenge_method TEXT NOT NULL,
			resource              TEXT,
			expires_at            TIMESTAMPTZ NOT NULL,
			consumed_at           TIMESTAMPTZ,
			created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS oauth_refresh_tokens (
			token_hash TEXT PRIMARY KEY,
			client_id  TEXT NOT NULL,
			user_id    INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			org_id     INT,
			scope      TEXT NOT NULL,
			expires_at TIMESTAMPTZ NOT NULL,
			revoked_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_oauth_codes_expiry ON oauth_authorization_codes (expires_at)`,
		`CREATE INDEX IF NOT EXISTS idx_oauth_refresh_user ON oauth_refresh_tokens (client_id, user_id)`,
	} {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			log.Printf("Warning: OAuth migration (%s…): %v", stmt[:intMinDB(52, len(stmt))], err)
		}
	}

	// Migration: synoptics — SCADA mimic pages. Org-scoped canvas with a
	// background and a JSONB array of freely positioned widgets that bind to
	// tags. The whole layout is saved atomically (no per-widget sub-CRUD).
	if _, err := db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS synoptics (
			id               SERIAL PRIMARY KEY,
			org_id           INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name             TEXT NOT NULL,
			description      TEXT,
			background_color VARCHAR(20) NOT NULL DEFAULT '#0f172a',
			canvas_w         INT NOT NULL DEFAULT 1280 CHECK (canvas_w > 0),
			canvas_h         INT NOT NULL DEFAULT 720 CHECK (canvas_h > 0),
			layout           JSONB NOT NULL DEFAULT '[]',
			created_by       INT REFERENCES users(id) ON DELETE SET NULL,
			created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`); err != nil {
		log.Printf("Warning: failed to create synoptics: %v", err)
	}
	if _, err := db.ExecContext(context.Background(),
		`CREATE INDEX IF NOT EXISTS idx_synoptics_org ON synoptics(org_id, name)`); err != nil {
		log.Printf("Warning: failed to create synoptics index: %v", err)
	}

	// Named trend views, per organization: the query string the trend page
	// keeps in its address (pens, window, aggregation, comparison, axes).
	if _, err := db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS trend_views (
			id          SERIAL PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name        TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
			query       TEXT NOT NULL CHECK (length(query) <= 4096),
			created_by  INT REFERENCES users(id) ON DELETE SET NULL,
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`); err != nil {
		log.Printf("Warning: failed to create trend_views: %v", err)
	}

	// Forecasting (internal/forecast, docs/modules/FORECASTING.md).
	//
	// A profile sets forecast options for one level of the hierarchy; a tag
	// gets them merged from its organization down to itself. scope_id is the
	// id at that level (the org's own id for scope 'org').
	if _, err := db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS forecast_profiles (
			id          SERIAL PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			scope       TEXT NOT NULL CHECK (scope IN ('org','site','area','gateway','tag')),
			scope_id    INT NOT NULL,
			settings    JSONB NOT NULL DEFAULT '{}',
			updated_by  INT REFERENCES users(id) ON DELETE SET NULL,
			updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (scope, scope_id)
		)`); err != nil {
		log.Printf("Warning: failed to create forecast_profiles: %v", err)
	}
	// The latest forecast of each tag, one row per tag: the forecast runner
	// rewrites it, pages read it. The quantiles are JSON arrays with null for
	// a step that could not be forecast. next_run_at is when the runner will
	// take the tag up again.
	if _, err := db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS tag_forecasts (
			tag_id        INT PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE,
			status        TEXT NOT NULL,
			reason        TEXT NOT NULL DEFAULT '',
			kind          TEXT NOT NULL DEFAULT '',
			engine        TEXT NOT NULL DEFAULT '',
			step_seconds  INT NOT NULL DEFAULT 0,
			start_at      TIMESTAMPTZ,
			quantiles     JSONB,
			skill         DOUBLE PRECISION,
			coverage      DOUBLE PRECISION,
			details       JSONB NOT NULL DEFAULT '{}',
			generated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			next_run_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`); err != nil {
		log.Printf("Warning: failed to create tag_forecasts: %v", err)
	}
	if _, err := db.ExecContext(context.Background(),
		`CREATE INDEX IF NOT EXISTS idx_tag_forecasts_next_run ON tag_forecasts (next_run_at)`); err != nil {
		log.Printf("Warning: failed to index tag_forecasts: %v", err)
	}
	// Phase 3: machines. An asset groups the tags of one machine; its health
	// comes from their forecasts. state_tag_id, when set, is the tag that says
	// the machine is running: the members' forecasts learn from running time
	// only.
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS assets (
			id           SERIAL PRIMARY KEY,
			org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name         TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
			description  TEXT NOT NULL DEFAULT '',
			state_tag_id INT REFERENCES tags(id) ON DELETE SET NULL,
			created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS asset_tags (
			asset_id INT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
			tag_id   INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			PRIMARY KEY (asset_id, tag_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_asset_tags_tag ON asset_tags (tag_id)`,
	} {
		if _, err := db.ExecContext(context.Background(), q); err != nil {
			log.Printf("Warning: failed to create assets: %v", err)
		}
	}
	// Phase 2: the alarm rules a forecast may trip, and how the values that
	// arrived compare with the previous forecast.
	for _, q := range []string{
		`ALTER TABLE tag_forecasts ADD COLUMN IF NOT EXISTS risks JSONB NOT NULL DEFAULT '[]'`,
		`ALTER TABLE tag_forecasts ADD COLUMN IF NOT EXISTS anomaly JSONB`,
		// Phase 4: totals of a counter or a state by the end of the shift, day, month.
		`ALTER TABLE tag_forecasts ADD COLUMN IF NOT EXISTS periods JSONB NOT NULL DEFAULT '[]'`,
	} {
		if _, err := db.ExecContext(context.Background(), q); err != nil {
			log.Printf("Warning: failed to extend tag_forecasts: %v", err)
		}
	}
	// Synoptics can be filed under the plant hierarchy (site → area → line)
	// to power a navigation work tree. Both nullable: an org-level synoptic
	// with no site/area is the "General" node.
	if _, err := db.ExecContext(context.Background(),
		`ALTER TABLE synoptics ADD COLUMN IF NOT EXISTS site_id INT REFERENCES sites(id) ON DELETE SET NULL`); err != nil {
		log.Printf("Warning: failed to add synoptics.site_id: %v", err)
	}
	if _, err := db.ExecContext(context.Background(),
		`ALTER TABLE synoptics ADD COLUMN IF NOT EXISTS area_id INT REFERENCES areas(id) ON DELETE SET NULL`); err != nil {
		log.Printf("Warning: failed to add synoptics.area_id: %v", err)
	}

	// Migration: EU scaling columns on tags.
	// Adds 9 columns for raw-to-engineering-unit conversion (4-20mA, etc.).
	// All idempotent via ADD COLUMN IF NOT EXISTS.
	scalingCols := []string{
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS scaling_enabled BOOLEAN NOT NULL DEFAULT false`,
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS scaling_raw_min DOUBLE PRECISION NOT NULL DEFAULT 0`,
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS scaling_raw_max DOUBLE PRECISION NOT NULL DEFAULT 100`,
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS scaling_eu_min  DOUBLE PRECISION NOT NULL DEFAULT 0`,
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS scaling_eu_max  DOUBLE PRECISION NOT NULL DEFAULT 100`,
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS scaling_clamp   BOOLEAN NOT NULL DEFAULT true`,
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS eu_unit         TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS eu_decimals     INT  NOT NULL DEFAULT 2`,
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS invert          BOOLEAN NOT NULL DEFAULT false`,
		// Names of a tag's values (state texts), see models.ValueLabels.
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS value_labels    JSONB`,
	}
	for _, stmt := range scalingCols {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			return fmt.Errorf("scaling columns migration: %w", err)
		}
	}

	// Migration: security center — account lockout, MFA, last login tracking
	securityUserCols := []string{
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS failed_login_count INT NOT NULL DEFAULT 0`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS locked_until TIMESTAMPTZ`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_secret TEXT`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_enabled BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS last_login_at TIMESTAMPTZ`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS last_login_ip INET`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS password_changed_at TIMESTAMPTZ DEFAULT NOW()`,
		// last_totp_counter — the TOTP time step most recently accepted for this user.
		// A TOTP code is valid for the whole skew window, so without recording the step
		// an observed code can be replayed. auth.CompleteMFALogin requires each accepted
		// counter to be strictly greater than this value.
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS last_totp_counter BIGINT`,
		// token_version — JWT invalidation epoch, embedded as a claim by
		// auth.generateToken and compared on every request by
		// middleware.RequireAuth: bumping it retires the user's open sessions.
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS token_version INT NOT NULL DEFAULT 0`,
		// must_change_password — the account still has the built-in default
		// password: its token carries pwd_change and middleware.RequireAuth
		// lets it do nothing but change it. Set by bootstrapAdminIfMissing and
		// requireChangeOfDefaultPassword, cleared by a password change or reset.
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS must_change_password BOOLEAN NOT NULL DEFAULT false`,
	}
	for _, stmt := range securityUserCols {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			log.Printf("Warning: security user cols migration: %v", err)
		}
	}

	// Migration: edge agents.
	//
	// Until now everything about an installed box was keyed by organization:
	// the heartbeat, the restart command, the configuration it pulled. That
	// works exactly as long as an organization has ONE box. With two, both
	// pulled every gateway of the organization and both tried to poll them —
	// including the ones on the other site, which they cannot reach.
	if _, err := db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS edge_agents (
			id            SERIAL PRIMARY KEY,
			org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name          TEXT NOT NULL,
			created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			last_seen_at  TIMESTAMPTZ,
			agent_version VARCHAR(30)
		)`); err != nil {
		log.Printf("Warning: failed to create edge_agents: %v", err)
	}
	if _, err := db.ExecContext(context.Background(),
		`CREATE INDEX IF NOT EXISTS idx_edge_agents_org ON edge_agents (org_id)`); err != nil {
		log.Printf("Warning: idx_edge_agents_org: %v", err)
	}

	edgeAgentCols := []string{
		// Which box is responsible for a gateway. NULL means nobody has said —
		// which an organization with a single box can ignore, and one with two
		// cannot.
		`ALTER TABLE gateways ADD COLUMN IF NOT EXISTS edge_agent_id INT
		   REFERENCES edge_agents(id) ON DELETE SET NULL`,
		// Which box a key belongs to. The key is how a box proves which plant
		// it is, so it is also the natural place to record which box it is.
		// NULL on every key minted before this existed: those behave as the
		// organization's only box, which is what they were.
		`ALTER TABLE org_api_keys ADD COLUMN IF NOT EXISTS edge_agent_id INT
		   REFERENCES edge_agents(id) ON DELETE SET NULL`,
		`CREATE INDEX IF NOT EXISTS idx_gateways_edge_agent ON gateways (edge_agent_id)`,
	}
	for _, stmt := range edgeAgentCols {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			log.Printf("Warning: edge agent migration: %v", err)
		}
	}

	// A box's scope: what it polls besides the gateways assigned to it. See
	// internal/edgesync/assignment.go.
	//
	// The backfill runs only on the start that adds the column. It freezes the
	// behavior an existing organization had — its only box took everything —
	// and must never run again, or it would undo an administrator's choice on
	// every restart.
	var scopeExists bool
	if err := db.QueryRowContext(context.Background(), `
		SELECT EXISTS (SELECT 1 FROM information_schema.columns
		               WHERE table_name = 'edge_agents' AND column_name = 'scope')`).Scan(&scopeExists); err != nil {
		log.Printf("Warning: checking edge_agents.scope: %v", err)
	} else if !scopeExists {
		for _, stmt := range []string{
			`ALTER TABLE edge_agents ADD COLUMN IF NOT EXISTS scope TEXT NOT NULL DEFAULT 'assigned'
			   CHECK (scope IN ('assigned', 'all'))`,
			`UPDATE edge_agents SET scope = 'all'
			 WHERE org_id IN (SELECT org_id FROM edge_agents GROUP BY org_id HAVING COUNT(*) = 1)`,
		} {
			if _, err := db.ExecContext(context.Background(), stmt); err != nil {
				log.Printf("Warning: edge_agents.scope migration: %v", err)
			}
		}
	}
	// Two boxes that both take every unassigned gateway would poll the same
	// PLCs. The API refuses it; this makes it impossible.
	if _, err := db.ExecContext(context.Background(),
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_edge_agents_one_all_per_org
		   ON edge_agents (org_id) WHERE scope = 'all'`); err != nil {
		log.Printf("Warning: idx_edge_agents_one_all_per_org: %v", err)
	}

	// Migration: gateway heartbeat columns
	//
	// last_seen_at is written by the edge agent's heartbeat, which is sent once
	// per ORGANIZATION: it says the agent is alive, not which gateway is. The
	// health_* columns below are per gateway, written from what each driver
	// publishes on sys/health/{id}.
	gatewayHeartbeatCols := []string{
		`ALTER TABLE gateways ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMPTZ`,
		`ALTER TABLE gateways ADD COLUMN IF NOT EXISTS last_seen_ip INET`,
		`ALTER TABLE gateways ADD COLUMN IF NOT EXISTS agent_version VARCHAR(30)`,

		// What the driver last said about its link, and when.
		`ALTER TABLE gateways ADD COLUMN IF NOT EXISTS health_status VARCHAR(20)`,
		`ALTER TABLE gateways ADD COLUMN IF NOT EXISTS health_reported_at TIMESTAMPTZ`,

		// What the operator was last told. In the database rather than in
		// memory on purpose: restarting core-api must not re-announce an
		// outage that started last night and is already being worked on.
		`ALTER TABLE gateways ADD COLUMN IF NOT EXISTS health_notified_state VARCHAR(10)`,
	}
	for _, stmt := range gatewayHeartbeatCols {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			log.Printf("Warning: gateway heartbeat cols migration: %v", err)
		}
	}

	// Migration: security_events table
	if _, err := db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS security_events (
			id         BIGSERIAL PRIMARY KEY,
			org_id     INT REFERENCES organizations(id) ON DELETE CASCADE,
			event_type VARCHAR(50) NOT NULL,
			severity   VARCHAR(10) NOT NULL DEFAULT 'medium',
			actor      TEXT,
			resource   TEXT,
			detail     JSONB,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`); err != nil {
		log.Printf("Warning: security_events table migration: %v", err)
	}
	if _, err := db.ExecContext(context.Background(),
		`CREATE INDEX IF NOT EXISTS idx_sec_events_org_time ON security_events(org_id, created_at DESC)`); err != nil {
		log.Printf("Warning: security_events index: %v", err)
	}

	// Migration: OTA edge update system.
	// edge_releases: super admin publishes new edge versions.
	// org_update_approvals: per-org approval + status tracking.
	otaUpdates := []string{
		`CREATE TABLE IF NOT EXISTS edge_releases (
			id SERIAL PRIMARY KEY,
			version VARCHAR(30) NOT NULL UNIQUE,
			release_notes TEXT NOT NULL DEFAULT '',
			artifact_url TEXT NOT NULL,
			sha256_checksum CHAR(64) NOT NULL,
			published_by INT REFERENCES users(id),
			published_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			is_stable BOOLEAN NOT NULL DEFAULT TRUE
		)`,
		`CREATE TABLE IF NOT EXISTS org_update_approvals (
			id SERIAL PRIMARY KEY,
			org_id INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			release_id INT NOT NULL REFERENCES edge_releases(id),
			approved_by INT REFERENCES users(id),
			approved_at TIMESTAMPTZ,
			status VARCHAR(20) NOT NULL DEFAULT 'pending',
			started_at TIMESTAMPTZ,
			completed_at TIMESTAMPTZ,
			error_msg TEXT,
			UNIQUE(org_id, release_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_org_approvals_org ON org_update_approvals(org_id)`,
	}
	for _, stmt := range otaUpdates {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			return fmt.Errorf("ota updates migration: %w", err)
		}
	}

	// Migration: historian retention days setting
	historianSeed := `
	INSERT INTO global_settings (key, value, description) VALUES
		('historian_retention_days', '365', 'Number of days to retain historian data. 0 disables automatic cleanup.')
	ON CONFLICT (key) DO NOTHING;`
	if _, err := db.ExecContext(context.Background(), historianSeed); err != nil {
		log.Printf("Warning: failed to seed historian_retention_days: %v", err)
	}

	// How long a write command stays executable after it was issued. Read by
	// every driver when a command arrives; see internal/commands.
	if _, err := db.ExecContext(context.Background(), `
	INSERT INTO global_settings (key, value, description) VALUES
		('write_command_max_age_seconds', '30',
		 'Seconds a write command to a PLC stays valid. An older one is refused, not executed. Minimum 5.')
	ON CONFLICT (key) DO NOTHING;`); err != nil {
		log.Printf("Warning: failed to seed write_command_max_age_seconds: %v", err)
	}

	// MFA recovery codes
	if _, err := db.ExecContext(context.Background(), `CREATE TABLE IF NOT EXISTS mfa_recovery_codes (
    id SERIAL PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL,
    used_at TIMESTAMPTZ
)`); err != nil {
		log.Printf("Warning: mfa_recovery_codes migration: %v", err)
	}
	if _, err := db.ExecContext(context.Background(), `CREATE INDEX IF NOT EXISTS idx_mfa_recovery_codes_user ON mfa_recovery_codes(user_id)`); err != nil {
		log.Printf("Warning: mfa_recovery_codes index: %v", err)
	}
	// MFA required per org
	if _, err := db.ExecContext(context.Background(), `ALTER TABLE organizations ADD COLUMN IF NOT EXISTS mfa_required BOOLEAN NOT NULL DEFAULT false`); err != nil {
		log.Printf("Warning: org mfa_required migration: %v", err)
	}
	// The organization's logo, shown to its users in place of the product's.
	// Small (capped at upload), so it lives with the organization.
	if _, err := db.ExecContext(context.Background(), `ALTER TABLE organizations
		ADD COLUMN IF NOT EXISTS logo BYTEA,
		ADD COLUMN IF NOT EXISTS logo_type TEXT,
		ADD COLUMN IF NOT EXISTS logo_updated_at TIMESTAMPTZ`); err != nil {
		log.Printf("Warning: org logo migration: %v", err)
	}
	MigrateZones(context.Background(), db)

	// Which vertical modules an organization uses (internal/modules,
	// docs/reference/MODULES.md). No row for (org_id, module_key) means enabled; a row
	// with enabled=false hides the module's pages and blocks its API. Rows
	// for keys that are now core are ignored. Like the logo, a Go migration
	// so existing databases get it at startup without a manual step.
	if _, err := db.ExecContext(context.Background(), `CREATE TABLE IF NOT EXISTS organization_modules (
		org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		module_key TEXT NOT NULL,
		enabled BOOLEAN NOT NULL DEFAULT true,
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (org_id, module_key)
	)`); err != nil {
		log.Printf("Warning: organization_modules migration: %v", err)
	}
	if _, err := db.ExecContext(context.Background(), `CREATE INDEX IF NOT EXISTS idx_organization_modules_org ON organization_modules(org_id)`); err != nil {
		log.Printf("Warning: organization_modules index: %v", err)
	}

	// Migration: GIS map — gateway coordinates and area boundaries.
	//
	// latitude/longitude are decimal degrees (WGS84), NULL when nobody has
	// placed the gateway on the map yet; boundary holds the area's perimeter
	// as a GeoJSON Geometry object (Feature is also accepted) so the map page
	// can draw it without a second table. Both are guarded on
	// information_schema so the CHECK below is added only with the column,
	// keeping the migration idempotent on databases that already have it.
	var gisColsExist bool
	if err := db.QueryRowContext(context.Background(), `
		SELECT EXISTS (SELECT 1 FROM information_schema.columns
		               WHERE table_name = 'gateways' AND column_name = 'latitude')`).Scan(&gisColsExist); err != nil {
		log.Printf("Warning: checking gateways.latitude: %v", err)
	}
	// NOTE: one guard for the gateways pair (they are always added together),
	// but areas.boundary gets its OWN guard. A single shared guard once hid a
	// half-applied state — gateways done, areas missing — and every area
	// INSERT died with a bare 500 that the handler never logged.
	if !gisColsExist {
		for _, stmt := range []string{
			`ALTER TABLE gateways ADD COLUMN IF NOT EXISTS latitude DOUBLE PRECISION`,
			`ALTER TABLE gateways ADD COLUMN IF NOT EXISTS longitude DOUBLE PRECISION`,
			`ALTER TABLE gateways ADD CONSTRAINT gateways_coords_check CHECK (
				(latitude IS NULL AND longitude IS NULL) OR
				(latitude IS NOT NULL AND longitude IS NOT NULL))`,
		} {
			if _, err := db.ExecContext(context.Background(), stmt); err != nil {
				log.Printf("Warning: gis map migration: %v", err)
			}
		}
	}
	var areaBoundaryExists bool
	if err := db.QueryRowContext(context.Background(), `
		SELECT EXISTS (SELECT 1 FROM information_schema.columns
		               WHERE table_name = 'areas' AND column_name = 'boundary')`).Scan(&areaBoundaryExists); err != nil {
		log.Printf("Warning: checking areas.boundary: %v", err)
	}
	if !areaBoundaryExists {
		if _, err := db.ExecContext(context.Background(),
			`ALTER TABLE areas ADD COLUMN IF NOT EXISTS boundary JSONB`); err != nil {
			log.Printf("Warning: gis map migration (areas.boundary): %v", err)
		}
	}

	// Migration: at most one open alarm_events row per (tag_id, definition_id).
	ensureSingleOpenAlarmEvent(db)
	ensureTagBands(db)
	// The client certificate each OPC UA gateway presents to its server,
	// kept here because drivers run without a volume (internal/opcua).
	if _, err := db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS opcua_client_identities (
			gateway_id INTEGER PRIMARY KEY REFERENCES gateways(id) ON DELETE CASCADE,
			application_uri TEXT NOT NULL,
			cert_pem TEXT NOT NULL,
			key_pem TEXT NOT NULL,
			thumbprint TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`); err != nil {
		log.Printf("Warning: opcua_client_identities table: %v", err)
	}
	// The OPC UA server certificate each gateway trusts (internal/opcua,
	// TrustOnFirstUse): stored on the first secured connection, a different
	// one refused until an administrator resets it.
	if _, err := db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS opcua_server_trust (
			gateway_id INTEGER PRIMARY KEY REFERENCES gateways(id) ON DELETE CASCADE,
			thumbprint TEXT NOT NULL,
			trusted_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`); err != nil {
		log.Printf("Warning: opcua_server_trust table: %v", err)
	}
	mctx, mcancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer mcancel()
	if _, err := db.ExecContext(mctx, `ALTER TABLE oee_profiles ADD COLUMN IF NOT EXISTS availability_mode TEXT NOT NULL DEFAULT 'values'`); err != nil {
		log.Printf("[DB] oee_profiles.availability_mode: %v", err)
	}

	migrateUNS(mctx, db)
	migrateCalc(mctx, db)
	MigrateReports(mctx, db)
	MigrateMobile(mctx, db)
	MigrateEnergy(mctx, db)
	MigrateMES(mctx, db)
	MigrateBuildings(mctx, db)
	MigrateScheduling(mctx, db)
	// After the MES and the CMMS: their records carry custom fields.
	MigrateCustomFields(mctx, db)
	// GS1 identification on articles and lots (docs/modules/GS1.md).
	MigrateGS1(mctx, db)
	// ISA-88 batch control, on the MES's orders and lots (docs/modules/BATCH.md).
	MigrateBatch(mctx, db)
	// Its own deadline: the first start fills priority and ack_required
	// on every existing alarm.
	actx, acancel := context.WithTimeout(context.Background(), 5*time.Minute)
	MigrateAlarmWorkflow(actx, db)
	acancel()
	// Its own deadline too: the first start seals every existing audit
	// record into its organization's hash chain.
	cctx, ccancel := context.WithTimeout(context.Background(), 15*time.Minute)
	MigrateCompliance(cctx, db)
	ccancel()
	MigrateQualityLabor(context.Background(), db) // non-conformities, CAPA, operator labor time (docs/modules/QUALITY_NC.md, docs/modules/LABOR.md)
	MigrateAssessment(context.Background(), db)   // OT security assessments, NIS2 / IEC 62443 (docs/modules/ASSESSMENT.md)
	MigrateOTAssets(context.Background(), db)     // OT asset inventory, vulnerabilities, zones and conduits (docs/modules/OT_ASSETS.md)
	MigrateOTIDSRisk(context.Background(), db)    // passive IDS and risk assessment (docs/modules/OT_IDS.md, docs/modules/OT_RISK.md)
	MigrateMESPerformance(db)                     // the MES's indexes for a large plant (docs/development/MES_PERFORMANCE.md)
	// NIS2 incidents and their reporting timeline, the SIEM export's queue
	// and triggers (docs/modules/NIS2_INCIDENTS.md, docs/modules/SIEM.md).
	MigrateNIS2Incidents(context.Background(), db)
	MigrateSIEM(context.Background(), db)
	MigrateSSO(context.Background(), db) // single sign-on over OpenID Connect (docs/modules/SSO.md)
	// Interlocks and start/stop sequences (docs/modules/SEQUENCES.md).
	MigrateSequences(context.Background(), db)
	// Building automation: schedules, calendars, scenes (docs/modules/AUTOMATION.md).
	MigrateAutomation(context.Background(), db)
	MigrateEngineering(context.Background(), db) // bulk engineering, EDE, Haystack (docs/modules/ENGINEERING.md)
	// Shift logbook and sequence of events (docs/modules/SHIFT_LOG.md, docs/modules/SOE.md).
	MigrateShiftLogSOE(context.Background(), db)
	// OpenEdge as a BACnet/IP device and an OPC UA server (docs/modules/PROTOCOL_SERVERS.md).
	MigrateProtocolServers(context.Background(), db)
	// Tenant billing, occupancy, special systems (docs/modules/TENANT_BILLING.md,
	// OCCUPANCY.md, SPECIAL_SYSTEMS.md); after the energy meters and automation.
	MigrateTenantBilling(context.Background(), db)
	MigrateOccupancy(context.Background(), db)
	MigrateSpecialSystems(context.Background(), db)
	// Questions and predictions weeks ahead (docs/modules/FORECASTING.md); after
	// the energy meters, the CMMS and the MES they are about.
	MigrateForecastOutlook(context.Background(), db)

	log.Println("[DB] Auto-migrations completed successfully")
	return nil
}

// migrateUNS adds what the Unified Namespace (internal/uns, docs/adr/
// 0001-unified-namespace.md) needs. Idempotent.
//
//   - assets.area_id / line / equipment_type: where a machine is in the plant
//     and what it is. A machine's tags are published under the machine's own
//     area and line, not under their gateway's, so that moving a PLC to
//     another gateway does not move its topics. area_id is pinned from the
//     machine's tags the first time core-api sees it without one.
//   - uns_retained: every retained topic core-api knows of (values, metadata),
//     so that the topics of a tag deleted, renamed or moved can be cleared.
//     No foreign key on purpose: the row must outlive the tag it names.
//   - uns_topic_pins: the topics the central platform computed, mirrored on a
//     box (internal/edgesync); empty on the platform itself.
//   - mqtt_external_clients.can_write: the write grant of an external login.
func migrateUNS(ctx context.Context, db *sql.DB) {
	for _, q := range []string{
		`ALTER TABLE assets ADD COLUMN IF NOT EXISTS area_id INT REFERENCES areas(id) ON DELETE SET NULL`,
		`ALTER TABLE assets ADD COLUMN IF NOT EXISTS line TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE assets ADD COLUMN IF NOT EXISTS equipment_type TEXT NOT NULL DEFAULT ''`,
		// can_write: the external login may request writes on the namespace
		// (uns/{org}/…/{measure}/_set). Off unless an administrator says so.
		// Here, after the table is created, not with the older ALTERs.
		`ALTER TABLE mqtt_external_clients ADD COLUMN IF NOT EXISTS can_write BOOL NOT NULL DEFAULT FALSE`,
		`CREATE TABLE IF NOT EXISTS uns_retained (
			topic      TEXT PRIMARY KEY,
			org_id     INT NOT NULL,
			kind       TEXT NOT NULL,
			tag_id     INT,
			gateway_id INT,
			digest     TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_uns_retained_org ON uns_retained (org_id)`,
		`CREATE TABLE IF NOT EXISTS uns_topic_pins (
			tag_id INT PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE,
			topic  TEXT NOT NULL
		)`,
		// The state of a machine with no state tag, as the API set it
		// (PUT /api/uns/machines/{id}/state): published retained on
		// …/{machine}/_state.
		`CREATE TABLE IF NOT EXISTS uns_machine_states (
			asset_id   INT PRIMARY KEY REFERENCES assets(id) ON DELETE CASCADE,
			org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			state      TEXT NOT NULL,
			reason     TEXT NOT NULL DEFAULT '',
			set_by     TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: Unified Namespace migration: %v", err)
		}
	}
}

// migrateCalc adds the calculated tags and the rules (internal/calc,
// docs/modules/CALCULATED_TAGS.md). Idempotent.
//
//   - gateways of driver_type CALCULATED (the constraint above): one per area
//     that has calculated tags, made by the API, polled by no driver. A
//     calculated tag is an ordinary row of tags on it, so its topic, history,
//     trend, synoptics, forwards and i3X are those of any tag.
//   - calculated_tags: the expression of such a tag. inputs are the tags it
//     reads (for the dependency view and the cycle check), bindings how each
//     name of the expression was resolved when it was saved.
//   - calc_status: what the evaluator last did with it (written in batches).
//   - automation_rules, rule_state, rule_events: rules (condition, timing,
//     actions), where each stands, and every transition with what its
//     actions did. rule_events is also the queue from the evaluator
//     (engine-historian) to core-api, which carries out the actions.
func migrateCalc(ctx context.Context, db *sql.DB) {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS calculated_tags (
			tag_id      INT PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			expression  TEXT NOT NULL,
			inputs      INT[] NOT NULL DEFAULT '{}',
			bindings    JSONB NOT NULL DEFAULT '{}',
			trigger     TEXT NOT NULL DEFAULT 'on_change' CHECK (trigger IN ('on_change','periodic')),
			period_ms   INT NOT NULL DEFAULT 0 CHECK (period_ms >= 0),
			enabled     BOOLEAN NOT NULL DEFAULT TRUE,
			description TEXT NOT NULL DEFAULT '',
			created_by  INT REFERENCES users(id) ON DELETE SET NULL,
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_calculated_tags_org ON calculated_tags (org_id)`,
		`CREATE INDEX IF NOT EXISTS idx_calculated_tags_inputs ON calculated_tags USING GIN (inputs)`,
		`CREATE TABLE IF NOT EXISTS calc_status (
			tag_id       INT PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE,
			last_value   DOUBLE PRECISION,
			last_quality INT,
			last_eval_at TIMESTAMPTZ,
			last_error   TEXT NOT NULL DEFAULT '',
			evaluations  BIGINT NOT NULL DEFAULT 0,
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS automation_rules (
			id              SERIAL PRIMARY KEY,
			org_id          INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name            TEXT NOT NULL,
			description     TEXT NOT NULL DEFAULT '',
			condition       TEXT NOT NULL,
			clear_condition TEXT NOT NULL DEFAULT '',
			inputs          INT[] NOT NULL DEFAULT '{}',
			bindings        JSONB NOT NULL DEFAULT '{}',
			for_ms          INT NOT NULL DEFAULT 0 CHECK (for_ms >= 0),
			clear_for_ms    INT NOT NULL DEFAULT 0 CHECK (clear_for_ms >= 0),
			throttle_ms     INT NOT NULL DEFAULT 0 CHECK (throttle_ms >= 0),
			severity        TEXT NOT NULL DEFAULT 'warning',
			actions         JSONB NOT NULL DEFAULT '[]',
			enabled         BOOLEAN NOT NULL DEFAULT TRUE,
			template        TEXT NOT NULL DEFAULT '',
			created_by      INT REFERENCES users(id) ON DELETE SET NULL,
			created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_automation_rules_org ON automation_rules (org_id)`,
		`CREATE TABLE IF NOT EXISTS rule_state (
			rule_id        INT PRIMARY KEY REFERENCES automation_rules(id) ON DELETE CASCADE,
			state          TEXT NOT NULL DEFAULT 'inactive',
			since          TIMESTAMPTZ,
			last_fired_at  TIMESTAMPTZ,
			active_fired   BOOLEAN NOT NULL DEFAULT FALSE,
			last_value     DOUBLE PRECISION,
			last_eval_at   TIMESTAMPTZ,
			last_error     TEXT NOT NULL DEFAULT '',
			alarm_event_id INT,
			updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS rule_events (
			id         BIGSERIAL PRIMARY KEY,
			rule_id    INT NOT NULL REFERENCES automation_rules(id) ON DELETE CASCADE,
			org_id     INT NOT NULL,
			from_state TEXT NOT NULL,
			to_state   TEXT NOT NULL,
			fired      BOOLEAN NOT NULL DEFAULT FALSE,
			value      DOUBLE PRECISION,
			at         TIMESTAMPTZ NOT NULL,
			handled_at TIMESTAMPTZ,
			outcome    JSONB,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_rule_events_rule ON rule_events (rule_id, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_rule_events_pending ON rule_events (id) WHERE handled_at IS NULL`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: calculated tags migration: %v", err)
		}
	}
}

// ensureSingleOpenAlarmEvent enforces "at most one open alarm_events row per
// (tag_id, definition_id)".
//
// internal/alarms claimed to rely on a partial unique index called
// alarm_events_active_unique to deduplicate its INSERTs, but that index existed
// in no migration: the INSERT never failed, the duplicate-handling branch was
// dead code and nothing stopped two ACTIVE rows for the same alarm — one of
// which could then never be cleared, leaving a phantom alarm on the operator's
// screen forever.
//
// The migration runs in two steps and is safe to re-run:
//
//  1. De-duplicate. Existing installations may already hold duplicate open rows
//     and CREATE UNIQUE INDEX would simply fail on them, leaving the index
//     permanently absent. So the most recent open row per (tag_id, definition_id)
//     is kept and the older ones are closed (status CLEARED, clear_time set to
//     their own trigger_time so no fake alarm duration appears in reports).
//     This runs in its own transaction: either every stale duplicate is closed
//     or none is — the table is never left half-migrated.
//
//  2. Create the index. On TimescaleDB alarm_events is a hypertable partitioned
//     on trigger_time, and Postgres only accepts unique indexes on a partitioned
//     table when they contain the partitioning column — which would defeat the
//     purpose. There the CREATE fails and we log it as an explicit warning
//     rather than aborting startup: internal/alarms also enforces the invariant
//     in its INSERT (conditional on WHERE NOT EXISTS), so the index is the
//     backstop, not the only line of defence. A plain non-unique partial index
//     is created either way to keep that WHERE NOT EXISTS probe cheap.
func ensureSingleOpenAlarmEvent(db *sql.DB) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Step 0: nothing to do if the alarm pipeline has not been provisioned yet
	// (fresh DB where migrations/20250308_schema.sql has not run).
	var exists bool
	if err := db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT FROM information_schema.tables
			WHERE table_schema = 'public' AND table_name = 'alarm_events'
		)`).Scan(&exists); err != nil || !exists {
		return
	}

	// Step 1: close the duplicates, atomically.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		log.Printf("[DB] alarm_events dedup: cannot start transaction: %v", err)
		return
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE alarm_events ae
		SET status = 'CLEARED', clear_time = ae.trigger_time
		FROM (
			SELECT tag_id, definition_id, MAX(trigger_time) AS keep_time
			FROM alarm_events
			WHERE status = 'ACTIVE' AND clear_time IS NULL
			GROUP BY tag_id, definition_id
			HAVING COUNT(*) > 1
		) dup
		WHERE ae.tag_id = dup.tag_id
		  AND ae.definition_id = dup.definition_id
		  AND ae.status = 'ACTIVE'
		  AND ae.clear_time IS NULL
		  AND ae.trigger_time < dup.keep_time`)
	if err != nil {
		_ = tx.Rollback()
		log.Printf("[DB] alarm_events dedup failed, rolled back — %s index NOT created: %v",
			"alarm_events_active_unique", err)
		return
	}
	closed, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		log.Printf("[DB] alarm_events dedup: commit failed, nothing changed: %v", err)
		return
	}
	if closed > 0 {
		log.Printf("[DB] alarm_events: closed %d duplicate open alarm rows (kept the most recent per tag+definition)", closed)
	}

	// Step 2a: lookup index for the application-level duplicate check.
	if _, err := db.ExecContext(ctx, `
		CREATE INDEX IF NOT EXISTS alarm_events_active_lookup
		ON alarm_events (tag_id, definition_id)
		WHERE status = 'ACTIVE' AND clear_time IS NULL`); err != nil {
		log.Printf("Warning: alarm_events_active_lookup index: %v", err)
	}

	// Step 2b: the real constraint. Best-effort — see the doc comment.
	if _, err := db.ExecContext(ctx, `
		CREATE UNIQUE INDEX IF NOT EXISTS alarm_events_active_unique
		ON alarm_events (tag_id, definition_id)
		WHERE status = 'ACTIVE' AND clear_time IS NULL`); err != nil {
		log.Printf("[DB] alarm_events_active_unique NOT created (%v) — duplicate ACTIVE alarms "+
			"remain prevented by the conditional INSERT in internal/alarms; this is expected on "+
			"TimescaleDB, where a unique index on the alarm_events hypertable would have to "+
			"include trigger_time", err)
	}
}

// isHypertable reports whether a table is managed by TimescaleDB.
//
// It matters because the two cases need different tools, and using the wrong
// one is slow rather than wrong — which is the failure mode that only shows up
// once a plant has been running for a year.
func isHypertable(db *sql.DB, table string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var exists bool
	// timescaledb_information.hypertables is absent entirely when the extension
	// is not installed, so the query erroring IS the answer.
	if err := db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM timescaledb_information.hypertables
			WHERE hypertable_name = $1
		)`, table).Scan(&exists); err != nil {
		return false
	}
	return exists
}

// EnsureRetentionPolicies hands aging and compression to TimescaleDB.
//
// What was here before: the hypertables were created without a single policy —
// migrations/20250308_schema.sql carried add_compression_policy and
// add_retention_policy, but nothing ever executed that file, so on every real
// install the historian was an uncompressed hypertable that grew without
// bound. Aging was a Go worker issuing DELETE ... WHERE time < cutoff once a
// day.
//
// Why that is not good enough for a plant. DELETE on a hypertable rewrites
// rows, leaves dead tuples across every chunk, and needs a VACUUM afterwards
// that does not return the space to the filesystem; drop_chunks unlinks whole
// chunk tables and returns the space immediately. And without compression the
// historian occupies several times what it needs to — for append-only numeric
// series ordered by time, which is the case compression was designed for.
//
// The policies are removed and re-added rather than created if_not_exists,
// because the retention window is operator-configurable: if_not_exists would
// leave yesterday's interval in place and silently ignore the new setting.
func EnsureRetentionPolicies(db *sql.DB, historianRetentionDays int) {
	if !isHypertable(db, "tag_history") {
		log.Printf("[RETENTION] tag_history is not a hypertable — TimescaleDB policies skipped; " +
			"the fallback cleanup worker will age data with DELETE instead")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Compression pays off most on tag_history: append-only, ordered by time,
	// and read almost exclusively one tag at a time. Segmenting by tag_id keeps
	// a single-tag trend query reading one compressed batch instead of
	// decompressing the whole chunk.
	if _, err := db.ExecContext(ctx, `
		ALTER TABLE tag_history SET (
			timescaledb.compress,
			timescaledb.compress_segmentby = 'tag_id',
			timescaledb.compress_orderby   = 'time DESC'
		)`); err != nil {
		log.Printf("[RETENTION] could not enable compression on tag_history: %v", err)
	} else {
		// Seven days uncompressed: long enough that the recent window most
		// dashboards read stays uncompressed and fast, short enough that the
		// bulk of the history is compressed.
		_, _ = db.ExecContext(ctx, `SELECT remove_compression_policy('tag_history', if_exists => TRUE)`)
		if _, err := db.ExecContext(ctx,
			`SELECT add_compression_policy('tag_history', INTERVAL '7 days')`); err != nil {
			log.Printf("[RETENTION] could not add compression policy: %v", err)
		} else {
			log.Printf("[RETENTION] tag_history compressed after 7 days")
		}
	}

	// Retention, per table. system_events is operational chatter — gateway up
	// and down — and is worth far less than the tag values, so it is aged more
	// aggressively. alarm_events follows the historian window because operators
	// report on alarm history over the same period they trend values.
	policies := []struct {
		table string
		days  int
	}{
		{"tag_history", historianRetentionDays},
		{"alarm_events", historianRetentionDays},
		{"system_events", 90},
	}

	for _, p := range policies {
		if p.days <= 0 {
			// Explicitly disabled. Drop any policy left over from a previous
			// setting, or the old window would silently keep deleting.
			if isHypertable(db, p.table) {
				_, _ = db.ExecContext(ctx,
					fmt.Sprintf(`SELECT remove_retention_policy('%s', if_exists => TRUE)`, p.table))
				log.Printf("[RETENTION] %s: retention disabled, data kept indefinitely", p.table)
			}
			continue
		}
		if !isHypertable(db, p.table) {
			continue
		}
		_, _ = db.ExecContext(ctx,
			fmt.Sprintf(`SELECT remove_retention_policy('%s', if_exists => TRUE)`, p.table))
		if _, err := db.ExecContext(ctx,
			fmt.Sprintf(`SELECT add_retention_policy('%s', INTERVAL '%d days')`, p.table, p.days)); err != nil {
			log.Printf("[RETENTION] could not set retention on %s: %v", p.table, err)
			continue
		}
		log.Printf("[RETENTION] %s: chunks older than %d days dropped automatically", p.table, p.days)
	}
}

// StartHistorianRetentionWorker runs a daily cleanup of old historian data.
// retentionDays <= 0 disables cleanup.
//
// This remains as the fallback for a deployment where TimescaleDB is absent and
// tag_history is an ordinary table. When it IS a hypertable, TimescaleDB's own
// retention job owns aging and this worker drops old chunks rather than
// deleting rows — see runHistorianCleanup.
func StartHistorianRetentionWorker(db *sql.DB, retentionDays int) {
	if retentionDays <= 0 {
		return
	}
	go func() {
		time.Sleep(5 * time.Minute) // delay initial run
		for {
			runHistorianCleanup(db, retentionDays)
			time.Sleep(24 * time.Hour)
		}
	}()
}

// StartOAuthCleanupWorker prunes spent OAuth rows.
//
// Codes live two minutes and refresh tokens thirty days, but neither table
// deletes anything on its own: a consumed code is kept so a replay stays
// detectable, and a revoked refresh token is kept for the same reason. Without
// this, both grow for the life of the installation.
//
// The delay is generous — a replay arrives within seconds, not days — and the
// point is only that these tables stop growing, not that they stay small.
func StartOAuthCleanupWorker(db *sql.DB) {
	go func() {
		time.Sleep(10 * time.Minute)
		for {
			runOAuthCleanup(db)
			time.Sleep(6 * time.Hour)
		}
	}()
}

func runOAuthCleanup(db *sql.DB) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	for _, stmt := range []string{
		`DELETE FROM oauth_authorization_codes WHERE expires_at < NOW() - INTERVAL '1 day'`,
		`DELETE FROM oauth_refresh_tokens
		  WHERE expires_at < NOW() - INTERVAL '7 days'
		     OR (revoked_at IS NOT NULL AND revoked_at < NOW() - INTERVAL '7 days')`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			log.Printf("[OAUTH] cleanup: %v", err)
		}
	}
}

func runHistorianCleanup(db *sql.DB, retentionDays int) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cutoff := time.Now().AddDate(0, 0, -retentionDays)

	// On a hypertable, drop the chunks. DELETE would rewrite rows and leave
	// dead tuples spread across every chunk, and the VACUUM that follows does
	// not hand the space back to the filesystem — so a disk that filled up
	// stays full even after the cleanup "succeeded". drop_chunks unlinks whole
	// chunk tables, which is both far cheaper and actually reclaims space.
	//
	// This normally finds nothing to do: TimescaleDB's own retention policy,
	// installed by EnsureRetentionPolicies, gets there first. It stays as the
	// backstop for the case where the background scheduler is not running.
	if isHypertable(db, "tag_history") {
		if _, err := db.ExecContext(ctx,
			`SELECT drop_chunks('tag_history', older_than => $1::timestamptz)`, cutoff); err != nil {
			log.Printf("[HISTORIAN] drop_chunks failed: %v", err)
		}
		return
	}

	result, err := db.ExecContext(ctx, `DELETE FROM tag_history WHERE time < $1`, cutoff)
	if err != nil {
		log.Printf("[HISTORIAN] Cleanup error: %v", err)
		return
	}
	rows, _ := result.RowsAffected()
	if rows > 0 {
		log.Printf("[HISTORIAN] Removed %d rows older than %d days", rows, retentionDays)
		_, _ = db.ExecContext(ctx, `VACUUM ANALYZE tag_history`)
	}
}

// BootstrapAdmin creates the initial administrator when the users table is
// empty, then reports whether any global admin still uses the built-in default
// password.
//
// It is EXPORTED and called explicitly by core-api instead of running inside
// runAutoMigrations, because every service — driver-manager and all six drivers
// included — calls Connect and therefore ran the migrations. Whichever process
// reached an empty users table first created the account, and only core-api's
// container is given OPENEDGE_INITIAL_ADMIN_PASSWORD: in practice
// driver-manager usually won the race and created 'admin' with the default
// password, silently defeating the variable on every fresh install.
//
// Creating login credentials is core-api's job. Adding the variable to the
// other containers would paper over that, and would still leave the outcome
// dependent on a start-up race.
func BootstrapAdmin(db *sql.DB) {
	// The column is added by runAutoMigrations, but every service runs those
	// at the same time on a fresh install, and core-api can get here while
	// another service's run has not reached it yet: the admin was then never
	// created. Idempotent, and an error (no users table yet) is the
	// bootstrap's own to report.
	_, _ = db.ExecContext(context.Background(),
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS must_change_password BOOLEAN NOT NULL DEFAULT false`)
	if err := bootstrapAdminIfMissing(db); err != nil {
		log.Printf("Warning: bootstrap admin check failed: %v", err)
	}
	requireChangeOfDefaultPassword(db)
}

// bootstrapAdminIfMissing assicura che esista almeno un utente admin
// quando lo schema base è già stato creato ma il seed iniziale non è
// stato applicato (es. volume Postgres riusato da un'installazione
// precedente).
//
// La password iniziale viene da OPENEDGE_INITIAL_ADMIN_PASSWORD: la
// variabile è documentata in .env.example, README e nei compose file ma
// non veniva letta da nessuna parte, quindi ogni installazione restava
// raggiungibile con admin/admin123 — incluse quelle di operatori
// convinti di aver impostato una password forte. Senza la variabile
// l'admin di default viene comunque creato (altrimenti il primo accesso
// sarebbe impossibile) ma con un avviso esplicito a log.
//
// Skip silente se:
//   - la tabella users non esiste (schema base non ancora creato)
//   - esiste già almeno un utente (admin o qualunque)
func bootstrapAdminIfMissing(db *sql.DB) error {
	// Esiste la tabella users?
	var exists bool
	if err := db.QueryRow(`
		SELECT EXISTS (
			SELECT FROM information_schema.tables
			WHERE table_schema = 'public' AND table_name = 'users'
		)`).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil // schema base non ancora applicato
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil // c'è già almeno un utente
	}

	initialPassword := os.Getenv("OPENEDGE_INITIAL_ADMIN_PASSWORD")
	usingDefault := initialPassword == ""
	if usingDefault {
		initialPassword = defaultInitialAdminPassword
	}
	if len(initialPassword) < 8 {
		return fmt.Errorf("OPENEDGE_INITIAL_ADMIN_PASSWORD must be at least 8 characters")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(initialPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash initial admin password: %w", err)
	}

	if _, err := db.Exec(`
		INSERT INTO users (username, password_hash, role, full_name, org_id, must_change_password)
		VALUES ('admin', $1, 'admin', 'System Administrator', NULL, $2)
		ON CONFLICT (username) DO NOTHING`, string(hash), usingDefault); err != nil {
		return err
	}

	if usingDefault {
		warnDefaultAdminPassword("created the admin account with the DEFAULT password")
	} else {
		log.Println("[DB] Bootstrap: created admin user with the password from OPENEDGE_INITIAL_ADMIN_PASSWORD")
	}
	return nil
}

// requireChangeOfDefaultPassword checks, at every startup, whether a global
// admin still authenticates with the built-in default password, says so
// loudly, and makes the account change it at its next sign-in.
//
// Reporting alone left every such installation reachable with admin/admin123
// until somebody read the log. Rotating a live credential automatically would
// lock the operator out, so the password is left as it is: signing in with it
// still works, and leads to nothing but the change-password screen
// (users.must_change_password, middleware.RequireAuth). It runs after
// bootstrap and is best-effort: any error is ignored, since this must never
// block startup.
func requireChangeOfDefaultPassword(db *sql.DB) {
	rows, err := db.Query(`SELECT username, password_hash FROM users WHERE role = 'admin' AND org_id IS NULL`)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()

	var stale []string
	for rows.Next() {
		var username, hash string
		if err := rows.Scan(&username, &hash); err != nil {
			continue
		}
		if bcrypt.CompareHashAndPassword([]byte(hash), []byte(defaultInitialAdminPassword)) == nil {
			warnDefaultAdminPassword(fmt.Sprintf("global admin %q still uses the DEFAULT password: it must be changed at the next sign-in", username))
			stale = append(stale, username)
		}
	}
	_ = rows.Close()
	for _, u := range stale {
		_, _ = db.ExecContext(context.Background(), `UPDATE users SET must_change_password = true WHERE username = $1`, u)
	}
}

func warnDefaultAdminPassword(what string) {
	log.Printf("[DB] ############################################################")
	log.Printf("[DB] SECURITY WARNING: %s (%q).", what, defaultInitialAdminPassword)
	log.Printf("[DB] This account is a GLOBAL ADMIN: it can read every tenant's data")
	log.Printf("[DB] and write setpoints to every PLC. Change it now from the UI, or")
	log.Printf("[DB] set OPENEDGE_INITIAL_ADMIN_PASSWORD before the first start.")
	log.Printf("[DB] ############################################################")
}

// intMinDB is a local min for truncating statements in log lines.
func intMinDB(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ensureTagBands learns the "normal" value band of every tag from its own
// history: 5th/95th percentile of the last 30 days widened by a margin. OEE
// availability is judged against these bands (value inside = running), so
// thresholds follow each sensor — a 2-bar line and a 9-bar line each get
// their own — instead of one global number that fits nobody.
//
// Two rules keep the learning honest. Readings taken while the tag sat under
// an open alarm are excluded: otherwise a pressure that has been low for days
// teaches the band that low is normal and the OEE reads 100% on a leaking
// line. Tags that learned a band but go silent afterwards count as stopped,
// not as missing: a dead sensor must lower availability, never vanish from it.
// Re-learned on every startup: cheap aggregate, always follows recent healthy
// reality.
func ensureTagBands(db *sql.DB) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	if _, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS tag_bands (
			tag_id INTEGER PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE,
			band_low DOUBLE PRECISION NOT NULL,
			band_high DOUBLE PRECISION NOT NULL,
			samples BIGINT NOT NULL DEFAULT 0,
			learned_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`); err != nil {
		log.Printf("[DB] tag_bands table: %v", err)
		return
	}

	res, err := db.ExecContext(ctx, `
		INSERT INTO tag_bands (tag_id, band_low, band_high, samples, learned_at)
		SELECT t.id,
			PERCENTILE_CONT(0.05) WITHIN GROUP (ORDER BY h.value) - GREATEST((PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY h.value) - PERCENTILE_CONT(0.05) WITHIN GROUP (ORDER BY h.value)) * 0.15, ABS(AVG(h.value)) * 0.05, 0.05),
			PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY h.value) + GREATEST((PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY h.value) - PERCENTILE_CONT(0.05) WITHIN GROUP (ORDER BY h.value)) * 0.15, ABS(AVG(h.value)) * 0.05, 0.05),
			COUNT(*), NOW()
		FROM tags t
		JOIN tag_history h ON h.tag_id = t.id
		WHERE h.time > NOW() - INTERVAL '30 days'
		  AND NOT EXISTS (
			SELECT 1 FROM alarm_events ae
			WHERE ae.tag_id = t.id
			  AND h.time >= ae.trigger_time
			  AND (ae.clear_time IS NULL OR h.time <= ae.clear_time)
		  )
		GROUP BY t.id
		HAVING COUNT(*) >= 50
		ON CONFLICT (tag_id) DO UPDATE SET
			band_low = EXCLUDED.band_low,
			band_high = EXCLUDED.band_high,
			samples = EXCLUDED.samples,
			learned_at = NOW()`)
	if err != nil {
		log.Printf("[DB] tag_bands learn: %v", err)
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("[DB] tag_bands: learned bands for %d tags", n)
	}
}
