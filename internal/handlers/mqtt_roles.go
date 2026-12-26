package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
)

// Keeping the broker's per-tenant ACLs as narrow as the data allows.
//
// The organization's roles name its gateways (cmd/write/{gateway},
// sys/command/reload/{gateway}, …), so they are rebuilt whenever one appears
// or disappears, and for every organization at start-up (MQTTRoleReconciler).
// Everything else is keyed by the organization's id: a rename moves nothing.
func refreshOrgMQTTRoles(ctx context.Context, db *sql.DB, dynsec *mqtt.DynsecClient, orgID int) {
	if dynsec == nil || db == nil {
		return
	}
	scope, err := orgMQTTScope(ctx, db, orgID)
	if err != nil {
		slog.Warn("mqtt roles: could not read the organization", "org_id", orgID, "error", err)
		return
	}
	// Never fatal to the caller. A site rename must not fail because the broker
	// is briefly unreachable — the reconciler retries.
	if err := applyOrgMQTTRoles(dynsec, scope); err != nil {
		slog.Warn("mqtt roles: could not refresh", "org_id", orgID, "error", err)
	}
}

func applyOrgMQTTRoles(dynsec *mqtt.DynsecClient, scope mqtt.TenantScope) error {
	if err := dynsec.UpdateOrgRole(scope); err != nil {
		return fmt.Errorf("edge role: %w", err)
	}
	if err := dynsec.UpdateOrgViewerRole(scope); err != nil {
		return fmt.Errorf("web UI role: %w", err)
	}
	return nil
}

// orgMQTTScope reads what an organization's broker roles are built from: its
// gateways, which pin the topics keyed by gateway id. sql.ErrNoRows when
// there is no such organization.
func orgMQTTScope(ctx context.Context, db *sql.DB, orgID int) (mqtt.TenantScope, error) {
	s := mqtt.TenantScope{OrgID: orgID}
	var ids pq.Int64Array
	err := db.QueryRowContext(ctx, `
		SELECT COALESCE(array_agg(g.id ORDER BY g.id) FILTER (WHERE g.id IS NOT NULL), '{}')
		FROM organizations o
		LEFT JOIN sites si ON si.org_id = o.id
		LEFT JOIN areas a ON a.site_id = si.id
		LEFT JOIN gateways g ON g.area_id = a.id
		WHERE o.id = $1 GROUP BY o.id`, orgID).Scan(&ids)
	for _, id := range ids {
		s.GatewayIDs = append(s.GatewayIDs, int(id))
	}
	return s, err
}

// MQTTRoleReconciler keeps the broker's logins and roles equal to what the
// database calls for.
//
// The logins: the broker's own file is a copy. An organization's edge login,
// the web UI's, the external systems' are in the database, and whatever the
// broker does not have — a new volume after a disaster, the standby server's
// own broker after a failover, an organization created while the broker was
// down — is created there again, with the password it always had. One the
// platform made and the database no longer has (revoked, or its organization
// deleted, while the broker was down or before it was restored from an older
// copy) is removed. Logins made by hand on the broker are left alone.
//
// The roles: gateways come and go through more paths than one handler (the API, the setup wizard,
// LoRaWAN discovery, a cascade from a deleted area), and a role that is not
// rebuilt keeps the gateway topics of a gateway that moved, or lacks those of
// a new one. So this compares each organization's scope with the one last
// applied, and rebuilds what changed.
//
// A pass runs every minute and after every connection to the broker. After a
// connection, the one at start-up included, what was applied before counts for
// nothing: the broker may have come back with an older file. Then the marks on
// its roles (internal/mqtt/dynsec_repair.go) say which ones are to be rebuilt,
// among them those made by an older, wider builder. On a standby server a pass
// does everything that only reads the database.
type MQTTRoleReconciler struct {
	db      *sql.DB
	dynsec  *mqtt.DynsecClient
	kick    chan struct{}
	applied map[int]string
	fresh   bool // connected since the last pass
	lastErr map[string]string
	// Logins found on the broker and not in the database by the previous
	// pass. Two passes must agree: one being created is on the broker first.
	orphans map[string]bool
}

// NewMQTTRoleReconciler returns a reconciler; Run starts it.
func NewMQTTRoleReconciler(db *sql.DB, dynsec *mqtt.DynsecClient) *MQTTRoleReconciler {
	return &MQTTRoleReconciler{db: db, dynsec: dynsec, kick: make(chan struct{}, 1),
		applied: map[int]string{}, fresh: true, lastErr: map[string]string{}, orphans: map[string]bool{}}
}

// Kick asks for a pass now: the broker was just reached, and may not be the
// one it was.
func (r *MQTTRoleReconciler) Kick() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

// Run reconciles now and then every interval, until ctx is done.
func (r *MQTTRoleReconciler) Run(ctx context.Context, every time.Duration) {
	if r == nil || r.dynsec == nil || r.db == nil {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		r.Once(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-r.kick:
			r.fresh = true
		}
	}
}

// problem logs an error once, until it changes or goes away.
func (r *MQTTRoleReconciler) problem(about, msg string, err error) {
	if err == nil {
		delete(r.lastErr, about)
		return
	}
	if r.lastErr[about] != err.Error() {
		r.lastErr[about] = err.Error()
		slog.Warn("mqtt logins: "+msg, "of", about, "error", err)
	}
}

// orgLogins are the identities of one organization, as the database has them.
type orgLogins struct {
	id                             int
	user, pass, viewer, viewerPass string
	external                       []mqtt.Login
	// Stored with another ENCRYPTION_KEY: it cannot be read.
	passLost, viewerPassLost bool
}

// Once reconciles every organization.
func (r *MQTTRoleReconciler) Once(ctx context.Context) {
	if !r.dynsec.Connected() {
		return // the next connection asks for a pass
	}
	// The broker before the database: a login made between the two is then in
	// the database's list and at worst repaired for nothing.
	fresh := r.fresh
	state, err := r.dynsec.State(fresh)
	r.problem("the broker", "could not read the broker's logins", err)
	if err != nil {
		return
	}
	orgs, err := r.read(ctx)
	r.problem("the database", "could not read the organizations' logins", err)
	if err != nil {
		return
	}
	var standby bool
	if err := r.db.QueryRowContext(ctx, `SELECT pg_is_in_recovery()`).Scan(&standby); err != nil {
		return
	}

	if fresh {
		r.fresh, r.applied = false, map[int]string{}
	}
	known := map[string]bool{}
	created := 0
	for i := range orgs {
		o := &orgs[i]
		about := fmt.Sprintf("organization %d", o.id)
		for _, l := range o.logins() {
			known[l.Username] = true
		}
		scope, err := orgMQTTScope(ctx, r.db, o.id)
		if err != nil {
			r.problem(about, "could not read the organization", err)
			continue
		}
		// The boxes in the field have that password: as long as the broker knows
		// it they go on working, and a new one would leave them outside.
		_, onBroker := state.Clients[o.user]
		kept := o.passLost && onBroker
		if kept {
			o.passLost = false
		}
		if !standby {
			if err := r.complete(ctx, scope, o); err != nil {
				r.problem(about, "could not give the organization its logins", err)
				continue
			}
		}
		// The role before its members, so that they are disconnected once.
		fp := scopeFingerprint(scope)
		if r.applied[o.id] != fp {
			n, err := r.dynsec.RepairRoles(scope, state)
			if err != nil {
				r.problem(about, "could not rebuild the roles", err)
				continue
			}
			r.applied[o.id] = fp
			if n > 0 {
				slog.Info("mqtt roles: rebuilt", "org_id", o.id, "gateways", len(scope.GatewayIDs))
			}
		}
		var problem error
		if kept {
			problem = fmt.Errorf("the password of %s was stored with another ENCRYPTION_KEY: its edge boxes keep working, "+
				"a new one cannot be installed (docs/deploy/DISASTER_RECOVERY.md)", o.user)
		}
		for _, l := range o.logins() {
			known[l.Username] = true
			if l.Password == "" {
				if _, there := state.Clients[l.Username]; !there {
					problem = fmt.Errorf("%s is not on the broker and its password was never stored: set a new one (System > MQTT)", l.Username)
				}
				continue
			}
			_, there := state.Clients[l.Username]
			if _, err := r.dynsec.RepairLogin(scope, l, state); err != nil {
				problem = err
				continue
			}
			if !there {
				created++
			}
		}
		r.problem(about, "could not restore a login", problem)
	}
	if created > 0 {
		slog.Info("mqtt logins: created again on the broker, which did not have them", "logins", created)
	}
	r.removeOrphans(state, known)
}

// platformLogin are the names the platform gives (mqtt.OrgViewerUsername,
// externalUsername).
var platformLogin = regexp.MustCompile(`^org-[0-9]+(-ui|-ext-.+-[0-9a-f]{6})?$`)

func (r *MQTTRoleReconciler) removeOrphans(state mqtt.BrokerState, known map[string]bool) {
	orphans := map[string]bool{}
	for username := range state.Clients {
		if known[username] || !platformLogin.MatchString(username) {
			continue
		}
		if !r.orphans[username] {
			orphans[username] = true
			continue
		}
		if err := r.dynsec.DeleteExternalReader(username); err != nil {
			orphans[username] = true
			continue
		}
		slog.Info("mqtt logins: removed from the broker, no longer in the database", "username", username)
	}
	r.orphans = orphans
}

// logins lists what the broker must know.
func (o *orgLogins) logins() []mqtt.Login {
	var out []mqtt.Login
	if o.user != "" {
		out = append(out, mqtt.Login{Username: o.user, Password: o.pass})
	}
	if o.viewer != "" {
		out = append(out, mqtt.Login{Username: o.viewer, Password: o.viewerPass, Viewer: true})
	}
	return append(out, o.external...)
}

// complete gives an organization the logins it has never had: one created
// while the broker was unreachable, or by a version that made none, or whose
// only login is the web UI's (which cannot publish, so a driver started with
// it reads the machine and delivers nothing). A password stored with another
// ENCRYPTION_KEY is replaced too.
func (r *MQTTRoleReconciler) complete(ctx context.Context, scope mqtt.TenantScope, o *orgLogins) error {
	edge := o.user == "" || o.user == o.viewer || o.passLost
	viewer := o.viewer == "" || o.viewerPassLost
	if !edge && !viewer {
		return nil
	}
	n := *o
	n.passLost, n.viewerPassLost = false, false
	var err error
	if edge {
		n.user = fmt.Sprintf("org-%d", o.id)
		if n.pass, err = mqtt.GeneratePassword(); err != nil {
			return err
		}
	}
	if viewer {
		n.viewer = mqtt.OrgViewerUsername(o.id)
		if n.viewerPass, err = mqtt.GeneratePassword(); err != nil {
			return err
		}
	}
	// Broker first: a password in the database is one the broker accepts.
	if n.pass != "" {
		if err = r.dynsec.EnsureOrgUser(scope, n.user, n.pass); err != nil {
			return err
		}
	}
	if err = r.dynsec.EnsureOrgViewer(scope, n.viewer, n.viewerPass); err != nil {
		return err
	}
	sealed, err := sealAll(n.pass, n.viewerPass)
	if err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO org_mqtt_credentials (org_id, username, password, ui_username, ui_password) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (org_id) DO UPDATE SET username = $2, password = COALESCE(NULLIF($3, ''), org_mqtt_credentials.password),
			ui_username = $4, ui_password = $5`,
		o.id, n.user, sealed[0], n.viewer, sealed[1]); err != nil {
		return err
	}
	slog.Info("mqtt logins: created for an organization that had none", "org_id", o.id)
	*o = n
	return nil
}

// read lists the organizations with their logins, whole or not at all.
func (r *MQTTRoleReconciler) read(ctx context.Context) ([]orgLogins, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT o.id, COALESCE(c.username, ''), COALESCE(c.password, ''), COALESCE(c.ui_username, ''), COALESCE(c.ui_password, '')
		FROM organizations o LEFT JOIN org_mqtt_credentials c ON c.org_id = o.id ORDER BY o.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var orgs []orgLogins
	at := map[int]int{}
	for rows.Next() {
		var o orgLogins
		if err = rows.Scan(&o.id, &o.user, &o.pass, &o.viewer, &o.viewerPass); err != nil {
			return nil, err
		}
		if o.pass, err = crypto.Open(o.pass); err != nil {
			o.passLost = true
		}
		if o.viewerPass, err = crypto.Open(o.viewerPass); err != nil {
			o.viewerPassLost = true
		}
		at[o.id] = len(orgs)
		orgs = append(orgs, o)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}

	ext, err := r.db.QueryContext(ctx, `SELECT org_id, username, password_enc, enabled, can_write FROM mqtt_external_clients ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = ext.Close() }()
	for ext.Next() {
		var org int
		var enc string
		var enabled bool
		l := mqtt.Login{Viewer: true}
		if err = ext.Scan(&org, &l.Username, &enc, &enabled, &l.CanWrite); err != nil {
			return nil, err
		}
		l.Disabled = !enabled
		if enc != "" {
			if l.Password, err = crypto.Decrypt(enc); err != nil {
				r.problem(l.Username, "the stored password cannot be read (another ENCRYPTION_KEY?)", err)
				l.Password = ""
			}
		}
		if i, ok := at[org]; ok {
			orgs[i].external = append(orgs[i].external, l)
		}
	}
	return orgs, ext.Err()
}

// sealAll encrypts values for the columns of db.SealedColumns.
func sealAll(values ...string) ([]string, error) {
	out := make([]string, len(values))
	for i, v := range values {
		sealed, err := crypto.Seal(v)
		if err != nil {
			return nil, err
		}
		out[i] = sealed
	}
	return out, nil
}

func scopeFingerprint(s mqtt.TenantScope) string {
	return fmt.Sprint(s.GatewayIDs)
}
