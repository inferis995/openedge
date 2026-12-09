package otassets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// Vulnerabilities (docs/modules/OT_ASSETS.md, "Vulnerabilities"): CSAF advisories
// imported from files or fetched from a URL, their products matched to
// the inventory (MatchVulnerability), a person's decision on every
// suggestion, CISA's KEV catalog, remediation actions.

// Match statuses.
const (
	MatchSuggested = "suggested"
	MatchConfirmed = "confirmed"
	MatchDismissed = "dismissed"
)

// ImportResult says what an advisory import did.
type ImportResult struct {
	Kind       string `json:"kind"` // csaf | kev
	AdvisoryID int64  `json:"advisory_id,omitempty"`
	TrackingID string `json:"tracking_id,omitempty"`
	Title      string `json:"title,omitempty"`
	Vulns      int    `json:"vulnerabilities"`
	Products   int    `json:"products"`
	Updated    bool   `json:"updated"`
	KEV        int    `json:"kev,omitempty"`
	Matches    int    `json:"matches"`
	NewMatches int    `json:"new_matches"`
}

// ImportAdvisory reads a CSAF advisory (or CISA's KEV catalog) and matches
// the inventory against it. An advisory imported again (same tracking id)
// is replaced by its new version: its vulnerabilities are updated in
// place, so the decisions taken on their matches stay.
func (s *Store) ImportAdvisory(ctx context.Context, org int, raw []byte, source, url string, a *Actor) (*ImportResult, error) {
	if a != nil && !a.Writer {
		return nil, ErrForbidden
	}
	if len(raw) > MaxCSAFBytes {
		return nil, ErrTooLarge
	}
	by := "system"
	if a != nil {
		by = a.Username
	}
	if k, ok := ParseKEV(raw); ok {
		n, err := s.importKEV(ctx, org, k)
		if err != nil {
			return nil, err
		}
		return &ImportResult{Kind: "kev", KEV: n}, nil
	}
	adv, err := ParseCSAF(raw)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	adv.SHA256 = hex.EncodeToString(sum[:])
	res := &ImportResult{Kind: "csaf", TrackingID: adv.TrackingID, Title: adv.Title, Vulns: len(adv.Vulns), Products: len(adv.Products)}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var existing sql.NullInt64
	_ = tx.QueryRowContext(ctx, `SELECT id FROM ot_advisories WHERE org_id = $1 AND tracking_id = $2`, org, adv.TrackingID).Scan(&existing)
	res.Updated = existing.Valid
	if err = tx.QueryRowContext(ctx, `INSERT INTO ot_advisories (org_id, tracking_id, title, publisher, version, release_date, current_release,
		source, url, sha256, products, notes, imported_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (org_id, tracking_id) DO UPDATE SET title = EXCLUDED.title, publisher = EXCLUDED.publisher, version = EXCLUDED.version,
			release_date = EXCLUDED.release_date, current_release = EXCLUDED.current_release, source = EXCLUDED.source, url = EXCLUDED.url,
			sha256 = EXCLUDED.sha256, products = EXCLUDED.products, notes = EXCLUDED.notes, imported_by = EXCLUDED.imported_by, imported_at = NOW()
		RETURNING id`, org, adv.TrackingID, adv.Title, adv.Publisher, adv.Version, adv.ReleaseDate, adv.CurrentRelease, source, url, adv.SHA256,
		encodeJSON(adv.Products), adv.Notes, by).Scan(&res.AdvisoryID); err != nil {
		return nil, err
	}
	keep := []int64{}
	for i := range adv.Vulns {
		v := &adv.Vulns[i]
		key := v.CVE
		var vid int64
		err = tx.QueryRowContext(ctx, `SELECT id FROM ot_advisory_vulns WHERE advisory_id = $1 AND (($2 <> '' AND cve = $2) OR ($2 = '' AND title = $3))
			ORDER BY id LIMIT 1`, res.AdvisoryID, key, v.Title).Scan(&vid)
		args := []interface{}{org, res.AdvisoryID, v.CVE, v.Title, v.CWE, v.CVSS3, v.CVSS3Vector, v.CVSS4, v.CVSS4Vector, v.KEV,
			encodeJSON(v.Affected), encodeJSON(v.Fixed), encodeJSON(v.Remediations), i}
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if err = tx.QueryRowContext(ctx, `INSERT INTO ot_advisory_vulns (org_id, advisory_id, cve, title, cwe, cvss3, cvss3_vector, cvss4,
				cvss4_vector, kev, affected, fixed, remediations, position) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING id`,
				args...).Scan(&vid); err != nil {
				return nil, err
			}
		case err != nil:
			return nil, err
		default:
			if _, err = tx.ExecContext(ctx, `UPDATE ot_advisory_vulns SET cve = $3, title = $4, cwe = $5, cvss3 = $6, cvss3_vector = $7,
				cvss4 = $8, cvss4_vector = $9, kev = $10, affected = $11, fixed = $12, remediations = $13, position = $14
				WHERE id = $15 AND org_id = $1 AND advisory_id = $2`, append(args, vid)...); err != nil {
				return nil, err
			}
		}
		keep = append(keep, vid)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM ot_advisory_vulns WHERE advisory_id = $1 AND NOT (id = ANY($2::bigint[]))`, res.AdvisoryID,
		int64Array(keep)); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	mr, err := s.RunMatching(ctx, org)
	if err != nil {
		return nil, err
	}
	res.Matches, res.NewMatches = mr.Matches, mr.New
	return res, nil
}

func int64Array(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprint(id)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func (s *Store) importKEV(ctx context.Context, org int, k *KEVCatalog) (int, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	n := 0
	for _, v := range k.Vulnerabilities {
		cve := strings.ToUpper(strings.TrimSpace(v.CVEID))
		if !strings.HasPrefix(cve, "CVE-") {
			continue
		}
		var added interface{}
		if t, err := time.Parse("2006-01-02", v.DateAdded); err == nil {
			added = t
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO ot_kev (org_id, cve, added_on, note) VALUES ($1, $2, $3, $4)
			ON CONFLICT (org_id, cve) DO UPDATE SET added_on = EXCLUDED.added_on, note = EXCLUDED.note`, org, cve, added,
			strings.TrimSpace(v.Vendor+" "+v.Product)); err != nil {
			return 0, err
		}
		n++
	}
	return n, tx.Commit()
}

// KEVCount answers how many known exploited CVEs the organization holds.
func (s *Store) KEVCount(ctx context.Context, org int) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM ot_kev WHERE org_id = $1`, org).Scan(&n)
	return n, err
}

// loadAdvisories reads the organization's advisories with their vulnerabilities.
func (s *Store) loadAdvisories(ctx context.Context, org int, only int64) ([]*Advisory, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, tracking_id, title, publisher, version, release_date, current_release, source, url, sha256,
		products, notes, imported_by, imported_at FROM ot_advisories WHERE org_id = $1 AND ($2 = 0 OR id = $2)
		ORDER BY COALESCE(current_release, imported_at) DESC, id DESC`, org, only)
	if err != nil {
		return nil, err
	}
	var out []*Advisory
	byID := map[int64]*Advisory{}
	for rows.Next() {
		var a Advisory
		var products []byte
		var at time.Time
		if err = rows.Scan(&a.ID, &a.TrackingID, &a.Title, &a.Publisher, &a.Version, &a.ReleaseDate, &a.CurrentRelease, &a.Source, &a.URL,
			&a.SHA256, &products, &a.Notes, &a.ImportedBy, &at); err != nil {
			_ = rows.Close()
			return nil, err
		}
		a.ImportedAt = &at
		decodeJSON(products, &a.Products)
		if a.Products == nil {
			a.Products = []Product{}
		}
		a.Vulns = []Vulnerability{}
		out = append(out, &a)
		byID[a.ID] = &a
	}
	_ = rows.Close()
	vrows, err := s.DB.QueryContext(ctx, `SELECT v.id, v.advisory_id, v.cve, v.title, v.cwe, v.cvss3, v.cvss3_vector, v.cvss4, v.cvss4_vector,
		v.kev OR EXISTS (SELECT 1 FROM ot_kev k WHERE k.org_id = v.org_id AND k.cve = v.cve), v.affected, v.fixed, v.remediations
		FROM ot_advisory_vulns v WHERE v.org_id = $1 AND ($2 = 0 OR v.advisory_id = $2) ORDER BY v.advisory_id, v.position`, org, only)
	if err != nil {
		return nil, err
	}
	defer func() { _ = vrows.Close() }()
	for vrows.Next() {
		var v Vulnerability
		var aid int64
		var c3, c4 sql.NullFloat64
		var aff, fix, rem []byte
		if err := vrows.Scan(&v.ID, &aid, &v.CVE, &v.Title, &v.CWE, &c3, &v.CVSS3Vector, &c4, &v.CVSS4Vector, &v.KEV, &aff, &fix, &rem); err != nil {
			return nil, err
		}
		if c3.Valid {
			v.CVSS3 = &c3.Float64
		}
		if c4.Valid {
			v.CVSS4 = &c4.Float64
		}
		decodeJSON(aff, &v.Affected)
		decodeJSON(fix, &v.Fixed)
		decodeJSON(rem, &v.Remediations)
		if adv := byID[aid]; adv != nil {
			adv.Vulns = append(adv.Vulns, v)
		}
	}
	return out, vrows.Err()
}

// MatchRun says what a matching run found.
type MatchRun struct {
	Matches int `json:"matches"`
	New     int `json:"new"`
	Removed int `json:"removed"`
}

// RunMatching matches every advisory against every asset still in service
// or spare. A new match is suggested; an existing one keeps its decision
// (its confidence and reasons are refreshed); a suggestion that no longer
// matches (the firmware was updated, the asset corrected) goes. Confirmed
// and dismissed matches stay: a person decided them.
func (s *Store) RunMatching(ctx context.Context, org int) (*MatchRun, error) {
	advs, err := s.loadAdvisories(ctx, org, 0)
	if err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('ot_vuln_matches'), $1)`, org); err != nil {
		return nil, err
	}
	assets, err := loadForMerge(ctx, tx, org)
	if err != nil {
		return nil, err
	}
	run := &MatchRun{}
	found := map[[2]int64]bool{}
	for _, adv := range advs {
		for vi := range adv.Vulns {
			v := &adv.Vulns[vi]
			for _, a := range assets {
				m, ok := MatchVulnerability(a, adv, v)
				if !ok {
					continue
				}
				found[[2]int64{a.ID, v.ID}] = true
				run.Matches++
				var inserted bool
				if err = tx.QueryRowContext(ctx, `INSERT INTO ot_vuln_matches (org_id, asset_id, vuln_id, product_id, confidence, reasons)
					VALUES ($1, $2, $3, $4, $5, $6)
					ON CONFLICT (asset_id, vuln_id) DO UPDATE SET product_id = EXCLUDED.product_id, confidence = EXCLUDED.confidence,
						reasons = EXCLUDED.reasons, matched_at = NOW()
					RETURNING (xmax = 0)`, org, a.ID, v.ID, m.ProductID, m.Confidence, encodeJSON(m.Reasons)).Scan(&inserted); err != nil {
					return nil, err
				}
				if inserted {
					run.New++
				}
			}
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, asset_id, vuln_id FROM ot_vuln_matches WHERE org_id = $1 AND status = 'suggested'`, org)
	if err != nil {
		return nil, err
	}
	var gone []int64
	for rows.Next() {
		var id, aid, vid int64
		if err := rows.Scan(&id, &aid, &vid); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if !found[[2]int64{aid, vid}] {
			gone = append(gone, id)
		}
	}
	_ = rows.Close()
	if len(gone) > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM ot_vuln_matches WHERE org_id = $1 AND id = ANY($2::bigint[])`, org, int64Array(gone)); err != nil {
			return nil, err
		}
		run.Removed = len(gone)
	}
	return run, tx.Commit()
}

// Advisories lists the organization's advisories with their figures.
func (s *Store) Advisories(ctx context.Context, org int) ([]Advisory, error) {
	advs, err := s.loadAdvisories(ctx, org, 0)
	if err != nil {
		return nil, err
	}
	counts := map[int64][2]int{}
	rows, err := s.DB.QueryContext(ctx, `SELECT v.advisory_id, count(*) FILTER (WHERE m.status <> 'dismissed'), count(*) FILTER (WHERE m.status = 'confirmed')
		FROM ot_vuln_matches m JOIN ot_advisory_vulns v ON v.id = m.vuln_id WHERE m.org_id = $1 GROUP BY v.advisory_id`, org)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var n, c int
		if err := rows.Scan(&id, &n, &c); err != nil {
			_ = rows.Close()
			return nil, err
		}
		counts[id] = [2]int{n, c}
	}
	_ = rows.Close()
	out := make([]Advisory, 0, len(advs))
	for _, a := range advs {
		x := *a
		x.VulnCount = len(x.Vulns)
		for i := range x.Vulns {
			if sc := x.Vulns[i].Score(); sc != nil && (x.MaxScore == nil || *sc > *x.MaxScore) {
				v := *sc
				x.MaxScore = &v
			}
		}
		x.Matches, x.Confirmed = counts[x.ID][0], counts[x.ID][1]
		x.Products = nil
		x.Vulns = nil
		out = append(out, x)
	}
	return out, nil
}

// Advisory answers one advisory with its products and vulnerabilities.
func (s *Store) Advisory(ctx context.Context, org int, id int64) (*Advisory, error) {
	advs, err := s.loadAdvisories(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if len(advs) == 0 {
		return nil, ErrNotFound
	}
	a := advs[0]
	a.VulnCount = len(a.Vulns)
	return a, nil
}

// DeleteAdvisory removes an advisory and its matches.
func (s *Store) DeleteAdvisory(ctx context.Context, org int, id int64, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM ot_advisories WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// VulnMatch is a vulnerability matched to an asset, with what a person
// needs to decide it.
type VulnMatch struct {
	ID           int64         `json:"id"`
	AssetID      int64         `json:"asset_id"`
	AssetName    string        `json:"asset_name"`
	AssetIP      string        `json:"asset_ip"`
	Vendor       string        `json:"vendor"`
	Model        string        `json:"model"`
	Firmware     string        `json:"firmware_version"`
	Criticality  int           `json:"criticality"`
	ZoneID       *int64        `json:"zone_id"`
	ZoneName     string        `json:"zone_name"`
	VulnID       int64         `json:"vuln_id"`
	CVE          string        `json:"cve"`
	Title        string        `json:"title"`
	CVSS3        *float64      `json:"cvss3"`
	CVSS4        *float64      `json:"cvss4"`
	Score        *float64      `json:"score"`
	Severity     string        `json:"severity"`
	KEV          bool          `json:"kev"`
	AdvisoryID   int64         `json:"advisory_id"`
	TrackingID   string        `json:"tracking_id"`
	Publisher    string        `json:"publisher"`
	ProductID    string        `json:"product_id"`
	ProductName  string        `json:"product_name"`
	Confidence   int           `json:"confidence"`
	Reasons      []Reason      `json:"reasons"`
	Status       string        `json:"status"`
	Note         string        `json:"note"`
	DecidedBy    string        `json:"decided_by"`
	DecidedAt    *time.Time    `json:"decided_at"`
	Remediations []Remediation `json:"remediations"`
	ActionID     *int64        `json:"action_id"`
	ActionStatus string        `json:"action_status"`
	Exposure     float64       `json:"exposure"`
}

// MatchFilter narrows the matches.
type MatchFilter struct {
	Status        string
	AssetID       int64
	ZoneID        int64
	AdvisoryID    int64
	MinConfidence int
	KEV           bool
	Limit         int
}

// Severity names a CVSS score's band.
func Severity(score *float64) string {
	if score == nil {
		return "unknown"
	}
	switch x := *score; {
	case x >= 9:
		return "critical"
	case x >= 7:
		return "high"
	case x >= 4:
		return "medium"
	case x > 0:
		return "low"
	}
	return "none"
}

// Matches lists matches, highest exposure first.
func (s *Store) Matches(ctx context.Context, org int, f MatchFilter) ([]VulnMatch, error) {
	limit := f.Limit
	if limit <= 0 || limit > 10000 {
		limit = 2000
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT m.id, a.id, a.name, a.ip, a.vendor, a.model, a.firmware_version, a.criticality, a.zone_id,
		COALESCE(z.name, ''), v.id, v.cve, v.title, v.cvss3, v.cvss4, v.kev OR k.cve IS NOT NULL, d.id, d.tracking_id, d.publisher, m.product_id,
		COALESCE((SELECT p->>'name' FROM jsonb_array_elements(d.products) p WHERE p->>'id' = m.product_id LIMIT 1), ''),
		m.confidence, m.reasons, m.status, m.note, m.decided_by, m.decided_at, v.remediations, ra.id, COALESCE(ra.status, '')
		FROM ot_vuln_matches m JOIN ot_assets a ON a.id = m.asset_id AND a.org_id = m.org_id
		JOIN ot_advisory_vulns v ON v.id = m.vuln_id JOIN ot_advisories d ON d.id = v.advisory_id
		LEFT JOIN ot_zones z ON z.id = a.zone_id LEFT JOIN ot_kev k ON k.org_id = m.org_id AND k.cve = v.cve
		LEFT JOIN LATERAL (SELECT id, status FROM remediation_actions r WHERE r.ot_match_id = m.id AND r.org_id = m.org_id
			ORDER BY r.status = 'cancelled', r.id DESC LIMIT 1) ra ON TRUE
		WHERE m.org_id = $1 AND ($2 = '' OR m.status = ANY(string_to_array($2, ','))) AND ($3 = 0 OR m.asset_id = $3)
		AND ($4 = 0 OR a.zone_id = $4) AND ($5 = 0 OR d.id = $5) AND m.confidence >= $6 AND (NOT $7 OR v.kev OR k.cve IS NOT NULL)
		ORDER BY m.status = 'dismissed', COALESCE(v.cvss4, v.cvss3, 0) * a.criticality DESC, m.confidence DESC, m.id LIMIT $8`,
		org, f.Status, f.AssetID, f.ZoneID, f.AdvisoryID, f.MinConfidence, f.KEV, limit)
	if err != nil {
		return nil, err
	}
	out := []VulnMatch{}
	for rows.Next() {
		var x VulnMatch
		var zone, action sql.NullInt64
		var c3, c4 sql.NullFloat64
		var reasons, rem []byte
		if err = rows.Scan(&x.ID, &x.AssetID, &x.AssetName, &x.AssetIP, &x.Vendor, &x.Model, &x.Firmware, &x.Criticality, &zone, &x.ZoneName,
			&x.VulnID, &x.CVE, &x.Title, &c3, &c4, &x.KEV, &x.AdvisoryID, &x.TrackingID, &x.Publisher, &x.ProductID, &x.ProductName,
			&x.Confidence, &reasons, &x.Status, &x.Note, &x.DecidedBy, &x.DecidedAt, &rem, &action, &x.ActionStatus); err != nil {
			_ = rows.Close()
			return nil, err
		}
		x.ZoneID, x.ActionID = n64(zone), n64(action)
		if c3.Valid {
			x.CVSS3 = &c3.Float64
		}
		if c4.Valid {
			x.CVSS4 = &c4.Float64
		}
		x.Score = x.CVSS4
		if x.Score == nil {
			x.Score = x.CVSS3
		}
		x.Severity = Severity(x.Score)
		decodeJSON(reasons, &x.Reasons)
		decodeJSON(rem, &x.Remediations)
		x.Remediations = remediationsFor(x.Remediations, x.ProductID)
		out = append(out, x)
	}
	_ = rows.Close()
	ex, err := s.exposureEnv(ctx, org)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Exposure = ex.Score(out[i].Score, out[i].KEV, out[i].Criticality, out[i].ZoneID)
	}
	return out, nil
}

// remediationsFor keeps the remediations that apply to a product (those
// that name no product apply to all).
func remediationsFor(list []Remediation, product string) []Remediation {
	out := []Remediation{}
	for _, r := range list {
		if len(r.Products) == 0 || contains(r.Products, product) {
			r.Products = nil
			out = append(out, r)
		}
	}
	return out
}

// Decide confirms, dismisses or reopens a match.
func (s *Store) Decide(ctx context.Context, org int, id int64, status, note string, a *Actor) (*VulnMatch, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	switch status {
	case MatchConfirmed, MatchDismissed, MatchSuggested:
	default:
		return nil, invalid("status: confirmed, dismissed or suggested")
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE ot_vuln_matches SET status = $3, note = $4, decided_by = $5,
		decided_at = CASE WHEN $3 = 'suggested' THEN NULL ELSE NOW() END WHERE id = $1 AND org_id = $2`, id, org, status, note, a.Username)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.match(ctx, org, id)
}

func (s *Store) match(ctx context.Context, org int, id int64) (*VulnMatch, error) {
	var aid int64
	if err := s.DB.QueryRowContext(ctx, `SELECT asset_id FROM ot_vuln_matches WHERE id = $1 AND org_id = $2`, id, org).Scan(&aid); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	list, err := s.Matches(ctx, org, MatchFilter{AssetID: aid, Limit: 10000})
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, ErrNotFound
}

// ActionInput makes a remediation action of a confirmed match.
type ActionInput struct {
	OwnerID *int    `json:"owner_id"`
	DueAt   *string `json:"due_at"`
}

// CreateAction makes a remediation action (the Assessment module's generic
// table, source vulnerability) of a confirmed match: one per match (asking
// again finds it), its title the CVE and the asset, its description the
// advisory and what it says to do, due by the severity (30 days for a
// known exploited or critical one, 90 for a high one, 365 otherwise).
//
//nolint:gocyclo // the action is built field by field
func (s *Store) CreateAction(ctx context.Context, org int, id int64, in *ActionInput, a *Actor) (int64, bool, error) {
	if !a.Writer {
		return 0, false, ErrForbidden
	}
	m, err := s.match(ctx, org, id)
	if err != nil {
		return 0, false, err
	}
	if m.Status != MatchConfirmed {
		return 0, false, invalid("confirm the vulnerability for this asset first")
	}
	var existing int64
	err = s.DB.QueryRowContext(ctx, `SELECT id FROM remediation_actions WHERE org_id = $1 AND ot_match_id = $2 AND status <> 'cancelled'`, org, id).Scan(&existing)
	if err == nil {
		return existing, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	horizon, days := "12_months", 365
	switch {
	case m.KEV || m.Score != nil && *m.Score >= 9:
		horizon, days = "quick_win", 30
	case m.Score != nil && *m.Score >= 7:
		horizon, days = "3_months", 90
	}
	due := s.now().AddDate(0, 0, days).Format("2006-01-02")
	if in.DueAt != nil && *in.DueAt != "" {
		d, ok := ParseDate(*in.DueAt)
		if !ok {
			return 0, false, invalid("due_at: YYYY-MM-DD")
		}
		due = d
	}
	owner := ""
	if in.OwnerID != nil && *in.OwnerID > 0 {
		err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(full_name, ''), username) FROM users WHERE id = $1
			AND (org_id = $2 OR id IN (SELECT user_id FROM assessment_assignments WHERE org_id = $2))`, *in.OwnerID, org).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, invalid("user %d is not a user of this organization", *in.OwnerID)
		}
		if err != nil {
			return 0, false, err
		}
	} else {
		in.OwnerID = nil
	}
	cve := m.CVE
	if cve == "" {
		cve = m.TrackingID
	}
	title := fmt.Sprintf("[%s] %s", cve, AssetLabel(&Asset{Name: m.AssetName, IP: m.AssetIP}))
	if m.Title != "" {
		title += ": " + m.Title
	}
	if len(title) > 300 {
		title = title[:297] + "…"
	}
	var desc strings.Builder
	fmt.Fprintf(&desc, "%s %s", m.TrackingID, m.Publisher)
	if m.Score != nil {
		fmt.Fprintf(&desc, " · CVSS %.1f (%s)", *m.Score, m.Severity)
	}
	if m.KEV {
		desc.WriteString(" · KEV")
	}
	if m.ProductName != "" {
		desc.WriteString("\n" + m.ProductName)
	}
	for _, r := range m.Remediations {
		fmt.Fprintf(&desc, "\n- %s: %s", r.Category, r.Details)
		if r.URL != "" {
			desc.WriteString(" (" + r.URL + ")")
		}
	}
	risk := math.Round(m.Exposure/20*10) / 10
	var aid int64
	if err := s.DB.QueryRowContext(ctx, `INSERT INTO remediation_actions (org_id, source, title, description, owner_id, owner_name, due_at, horizon,
		risk, zone_name, question_id, ot_match_id, created_by) VALUES ($1, 'vulnerability', $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`,
		org, title, desc.String(), in.OwnerID, owner, due, horizon, risk, m.ZoneName, cve, id, a.Username).Scan(&aid); err != nil {
		return 0, false, err
	}
	return aid, true, nil
}

// ---- feeds -----------------------------------------------------------------

// Feed is a URL advisories are fetched from (off until switched on).
type Feed struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	URL         string     `json:"url"`
	Enabled     bool       `json:"enabled"`
	LastFetchAt *time.Time `json:"last_fetch_at"`
	LastStatus  string     `json:"last_status"`
	CreatedBy   string     `json:"created_by"`
}

// Feeds lists the organization's feeds.
func (s *Store) Feeds(ctx context.Context, org int) ([]Feed, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, url, enabled, last_fetch_at, last_status, created_by FROM ot_advisory_feeds
		WHERE org_id = $1 ORDER BY name, id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Feed{}
	for rows.Next() {
		var f Feed
		if err := rows.Scan(&f.ID, &f.Name, &f.URL, &f.Enabled, &f.LastFetchAt, &f.LastStatus, &f.CreatedBy); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// FeedInput creates or changes a feed.
type FeedInput struct {
	Name    *string `json:"name"`
	URL     *string `json:"url"`
	Enabled *bool   `json:"enabled"`
}

// SaveFeed creates (id 0) or changes a feed; check validates the URL
// against the outbound policy.
func (s *Store) SaveFeed(ctx context.Context, org int, id int64, in *FeedInput, check func(context.Context, string) error, a *Actor) (*Feed, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	if in.URL != nil {
		u := strings.TrimSpace(*in.URL)
		if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return nil, invalid("url: http(s)://…")
		}
		if check != nil {
			if err := check(ctx, u); err != nil {
				return nil, invalid("url: %v", err)
			}
		}
		in.URL = &u
	}
	if id == 0 {
		if in.URL == nil {
			return nil, invalid("url required")
		}
		name := ""
		if in.Name != nil {
			name = *in.Name
		}
		enabled := in.Enabled != nil && *in.Enabled
		if err := s.DB.QueryRowContext(ctx, `INSERT INTO ot_advisory_feeds (org_id, name, url, enabled, created_by) VALUES ($1, $2, $3, $4, $5)
			RETURNING id`, org, name, *in.URL, enabled, a.Username).Scan(&id); err != nil {
			if strings.Contains(err.Error(), "duplicate key") {
				return nil, invalid("this URL is already a feed")
			}
			return nil, err
		}
	} else {
		res, err := s.DB.ExecContext(ctx, `UPDATE ot_advisory_feeds SET name = COALESCE($3, name), url = COALESCE($4, url),
			enabled = COALESCE($5, enabled) WHERE id = $1 AND org_id = $2`, id, org, in.Name, in.URL, in.Enabled)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, ErrNotFound
		}
	}
	list, err := s.Feeds(ctx, org)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, ErrNotFound
}

// DeleteFeed removes a feed (the advisories fetched stay).
func (s *Store) DeleteFeed(ctx context.Context, org int, id int64, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM ot_advisory_feeds WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FeedURL answers a feed's URL and whether it is on.
func (s *Store) FeedURL(ctx context.Context, org int, id int64) (string, bool, error) {
	var u string
	var on bool
	err := s.DB.QueryRowContext(ctx, `SELECT url, enabled FROM ot_advisory_feeds WHERE id = $1 AND org_id = $2`, id, org).Scan(&u, &on)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, ErrNotFound
	}
	return u, on, err
}

// FeedFetched records how a fetch went.
func (s *Store) FeedFetched(ctx context.Context, org int, id int64, status string) {
	if len(status) > 500 {
		status = status[:497] + "…"
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE ot_advisory_feeds SET last_fetch_at = NOW(), last_status = $3 WHERE id = $1 AND org_id = $2`, id, org, status)
}

// DueFeeds lists the switched-on feeds (of every organization) not fetched
// in the last day.
func DueFeeds(ctx context.Context, db *sql.DB) ([][2]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT org_id, id FROM ot_advisory_feeds WHERE enabled
		AND (last_fetch_at IS NULL OR last_fetch_at < NOW() - INTERVAL '23 hours') ORDER BY org_id, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out [][2]int64
	for rows.Next() {
		var org, id int64
		if err := rows.Scan(&org, &id); err != nil {
			return nil, err
		}
		out = append(out, [2]int64{org, id})
	}
	return out, rows.Err()
}
