package apikeys

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"
)

// Notice tells an organization's administrators (the platform's, where it has
// none) that some of its keys are about to stop working.
type Notice struct {
	OrgID    int
	UserIDs  []int
	Keys     []Key
	Location *time.Location
}

// warnDays are the days before the end when a key is announced. A key made to
// last less than that is not: who made it knows.
var warnDays = []int{14, 2}

// Warn sends the notices that are due, each once. A notice that could not be
// sent is tried again at the next run.
func Warn(ctx context.Context, db *sql.DB, location func(ctx context.Context, org int) *time.Location, send func(context.Context, *Notice) error) (int, error) {
	sent := 0
	for i := len(warnDays) - 1; i >= 0; i-- {
		notices, err := due(ctx, db, warnDays[i])
		if err != nil {
			return sent, err
		}
		for _, n := range notices {
			n.Location = location(ctx, n.OrgID)
			if err := send(ctx, n); err != nil {
				return sent, fmt.Errorf("organization %d: %w", n.OrgID, err)
			}
			ids := make([]int, len(n.Keys))
			for j := range n.Keys {
				ids[j] = n.Keys[j].ID
			}
			if _, err := db.ExecContext(ctx, `UPDATE org_api_keys SET warned_days = $2 WHERE id = ANY($1)`, pq.Array(ids), warnDays[i]); err != nil {
				return sent, err
			}
			sent++
		}
	}
	return sent, nil
}

// due are the keys that end within days and were not announced this close yet,
// by organization. A box's own key is left out: it does not end.
func due(ctx context.Context, db *sql.DB, days int) ([]*Notice, error) {
	rows, err := db.QueryContext(ctx, `SELECT k.org_id, k.id, k.name, k.key_prefix, k.scopes, k.expires_at, k.last_used_at,
			ARRAY(SELECT u.id FROM users u WHERE u.role = 'admin' AND (u.org_id = k.org_id OR u.org_id IS NULL
				AND NOT EXISTS (SELECT 1 FROM users a WHERE a.role = 'admin' AND a.org_id = k.org_id)) ORDER BY u.id)
		FROM org_api_keys k
		WHERE k.revoked_at IS NULL AND k.expires_at > NOW() AND k.expires_at <= NOW() + make_interval(days => $1)
		  AND k.expires_at > k.created_at + make_interval(days => $1)
		  AND COALESCE(k.warned_days > $1, TRUE)
		ORDER BY k.org_id, k.expires_at, k.id`, days)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []*Notice
	for rows.Next() {
		var k Key
		var admins pq.Int64Array
		if err := rows.Scan(&k.OrgID, &k.ID, &k.Name, &k.Prefix, pq.Array(&k.Scopes), &k.ExpiresAt, &k.LastUsedAt, &admins); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].OrgID != k.OrgID {
			n := &Notice{OrgID: k.OrgID}
			for _, id := range admins {
				n.UserIDs = append(n.UserIDs, int(id))
			}
			out = append(out, n)
		}
		n := out[len(out)-1]
		n.Keys = append(n.Keys, k)
	}
	return out, rows.Err()
}

func (n *Notice) day(t time.Time) string { return t.In(n.Location).Format("02/01/2006") }

// Subject is the notice in one line.
func (n *Notice) Subject() string {
	if len(n.Keys) == 1 {
		return fmt.Sprintf("La chiave API «%s» scade il %s", oneLine(n.Keys[0].Name), n.day(*n.Keys[0].ExpiresAt))
	}
	return fmt.Sprintf("%d chiavi API stanno per scadere", len(n.Keys))
}

// Body is the text of the notice.
func (n *Notice) Body() string {
	var b strings.Builder
	for i := range n.Keys {
		k := &n.Keys[i]
		fmt.Fprintf(&b, "- %s (%s…): scade il %s, ", oneLine(k.Name), k.Prefix, n.day(*k.ExpiresAt))
		if k.LastUsedAt == nil {
			b.WriteString("mai usata\n")
		} else {
			fmt.Fprintf(&b, "ultimo uso il %s\n", n.day(*k.LastUsedAt))
		}
	}
	b.WriteString("\nDopo la scadenza il sistema che la usa non potrà più inviare dati. Crea una chiave nuova in OpenEdge, " +
		"Impostazioni › Sicurezza › Chiavi API, mettila nel sistema che la usa e poi revoca quella vecchia.\n")
	return b.String()
}

// oneLine: what was typed as a name is also a mail's subject.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
