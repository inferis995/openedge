package otrisk

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/otassets"
	"github.com/ralph/industrial-edge-middleware/internal/otids"
)

// Errors.
var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
)

// IsValidation reports a validation error.
func IsValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

// Actor is who calls (the inventory's rule: Writer for an administrator
// or an assessor of the organization).
type Actor = otassets.Actor

// Store is the risk assessment's data.
type Store struct {
	DB  *sql.DB
	Now func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func jsonOf(v interface{}) []byte {
	b, _ := json.Marshal(v)
	return b
}

// ---- scales ----------------------------------------------------------------------

// Settings answers the organization's scales (the shipped ones until it
// writes its own).
func (s *Store) Settings(ctx context.Context, org int) (*Scales, error) {
	def := DefaultScales()
	var lk, im, bd []byte
	var tol, rev int
	err := s.DB.QueryRowContext(ctx, `SELECT likelihood, impacts, bands, tolerable, review_months FROM ot_risk_settings WHERE org_id = $1`, org).
		Scan(&lk, &im, &bd, &tol, &rev)
	if errors.Is(err, sql.ErrNoRows) {
		return &def, nil
	}
	if err != nil {
		return nil, err
	}
	sc := def
	var x Scales
	if json.Unmarshal(lk, &x.Likelihood) == nil && len(x.Likelihood) == 5 {
		sc.Likelihood = x.Likelihood
	}
	if json.Unmarshal(im, &x.Impacts) == nil && len(x.Impacts) > 0 {
		sc.Impacts = x.Impacts
	}
	if json.Unmarshal(bd, &x.Bands) == nil && len(x.Bands) >= 2 {
		sc.Bands = x.Bands
	}
	sc.Tolerable, sc.ReviewMonths = tol, rev
	return &sc, nil
}

// SaveSettings writes the organization's scales.
func (s *Store) SaveSettings(ctx context.Context, org int, sc *Scales, a *Actor) (*Scales, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO ot_risk_settings (org_id, likelihood, impacts, bands, tolerable, review_months, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (org_id) DO UPDATE SET likelihood = EXCLUDED.likelihood, impacts = EXCLUDED.impacts,
		bands = EXCLUDED.bands, tolerable = EXCLUDED.tolerable, review_months = EXCLUDED.review_months, updated_by = EXCLUDED.updated_by, updated_at = NOW()`,
		org, jsonOf(sc.Likelihood), jsonOf(sc.Impacts), jsonOf(sc.Bands), sc.Tolerable, sc.ReviewMonths, a.Username); err != nil {
		return nil, err
	}
	return s.Settings(ctx, org)
}

// ---- threats ---------------------------------------------------------------------

// Threats lists the shipped threats and the organization's own.
func (s *Store) Threats(ctx context.Context, org int) ([]Threat, error) {
	out := append([]Threat(nil), Catalog...)
	rows, err := s.DB.QueryContext(ctx, `SELECT id, key, name, description, category, likelihood, impacts, attacker_sl, frs, countermeasures, detectable
		FROM ot_risk_threats WHERE org_id = $1 ORDER BY key`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var t Threat
		var name, desc string
		var im, frs, cms []byte
		if err := rows.Scan(&t.ID, &t.Key, &name, &desc, &t.Category, &t.Likelihood, &im, &t.AttackerSL, &frs, &cms, &t.Detectable); err != nil {
			return nil, err
		}
		t.Name, t.Description, t.Custom = Text{It: name, En: name}, Text{It: desc, En: desc}, true
		_ = json.Unmarshal(im, &t.Impacts)
		_ = json.Unmarshal(frs, &t.FRs)
		_ = json.Unmarshal(cms, &t.Countermeasures)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) threat(ctx context.Context, org int, key string) (*Threat, error) {
	if t, ok := ShippedThreat(key); ok {
		return t, nil
	}
	list, err := s.Threats(ctx, org)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Key == key {
			return &list[i], nil
		}
	}
	return nil, nil
}

// ThreatInput is an organization's own threat.
type ThreatInput struct {
	Name            string         `json:"name"`
	Description     string         `json:"description"`
	Category        string         `json:"category"`
	Likelihood      int            `json:"likelihood"`
	Impacts         map[string]int `json:"impacts"`
	AttackerSL      int            `json:"attacker_sl"`
	FRs             []string       `json:"frs"`
	Countermeasures []string       `json:"countermeasures"`
	Detectable      bool           `json:"detectable"`
}

// SaveThreat adds (id 0) or changes an organization's threat.
//
//nolint:gocyclo // one check per field, then insert or update
func (s *Store) SaveThreat(ctx context.Context, org int, id int64, in *ThreatInput, a *Actor) (*Threat, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 200 {
		return nil, invalid("name: 1 to 200 characters")
	}
	if in.Likelihood < 1 || in.Likelihood > 5 {
		in.Likelihood = 3
	}
	if in.AttackerSL < 1 || in.AttackerSL > 4 {
		in.AttackerSL = 2
	}
	for k, v := range in.Impacts {
		if v < 1 || v > 5 {
			return nil, invalid("impacts.%s: 1 to 5", k)
		}
	}
	cms := make([]Text, 0, len(in.Countermeasures))
	for _, c := range in.Countermeasures {
		if c = strings.TrimSpace(c); c != "" {
			cms = append(cms, Text{It: c, En: c})
		}
	}
	if id == 0 {
		var n int
		if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM ot_risk_threats WHERE org_id = $1`, org).Scan(&n); err != nil {
			return nil, err
		}
		key := fmt.Sprintf("ORG-%02d", n+1)
		for {
			var taken bool
			if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ot_risk_threats WHERE org_id = $1 AND key = $2)`, org, key).Scan(&taken); err != nil {
				return nil, err
			}
			if !taken {
				break
			}
			n++
			key = fmt.Sprintf("ORG-%02d", n+1)
		}
		if err := s.DB.QueryRowContext(ctx, `INSERT INTO ot_risk_threats (org_id, key, name, description, category, likelihood, impacts, attacker_sl, frs,
			countermeasures, detectable, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`, org, key, in.Name, in.Description,
			in.Category, in.Likelihood, jsonOf(in.Impacts), in.AttackerSL, jsonOf(in.FRs), jsonOf(cms), in.Detectable, a.Username).Scan(&id); err != nil {
			return nil, err
		}
	} else {
		res, err := s.DB.ExecContext(ctx, `UPDATE ot_risk_threats SET name = $3, description = $4, category = $5, likelihood = $6, impacts = $7, attacker_sl = $8,
			frs = $9, countermeasures = $10, detectable = $11 WHERE org_id = $1 AND id = $2`, org, id, in.Name, in.Description, in.Category, in.Likelihood,
			jsonOf(in.Impacts), in.AttackerSL, jsonOf(in.FRs), jsonOf(cms), in.Detectable)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, ErrNotFound
		}
	}
	list, err := s.Threats(ctx, org)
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

// DeleteThreat removes an organization's threat (its risks keep their text).
func (s *Store) DeleteThreat(ctx context.Context, org int, id int64, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM ot_risk_threats WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- risks -------------------------------------------------------------------------

// Approval is how a risk was accepted: an electronic signature or an
// approval.
type Approval struct {
	Kind        string    `json:"kind"` // signature | approval
	SignatureID *int64    `json:"signature_id,omitempty"`
	By          string    `json:"by"`
	Name        string    `json:"name"`
	Meaning     string    `json:"meaning,omitempty"`
	Note        string    `json:"note,omitempty"`
	At          time.Time `json:"at"`
}

// ActionRef is a treatment action of a risk.
type ActionRef struct {
	ID        int64   `json:"id"`
	Title     string  `json:"title"`
	Status    string  `json:"status"`
	OwnerName string  `json:"owner_name"`
	DueAt     *string `json:"due_at"`
}

// Risk is a threat scenario of a zone or a conduit.
type Risk struct {
	ID               int64            `json:"id"`
	Number           string           `json:"number"`
	ZoneID           *int64           `json:"zone_id"`
	ZoneName         string           `json:"zone_name"`
	ZoneSL           int              `json:"zone_sl_target"`
	ConduitID        *int64           `json:"conduit_id"`
	ConduitName      string           `json:"conduit_name"`
	ThreatKey        string           `json:"threat_key"`
	ThreatName       Text             `json:"threat_name"`
	AttackerSL       int              `json:"attacker_sl"`
	Title            string           `json:"title"`
	Scenario         string           `json:"scenario"`
	Consequences     string           `json:"consequences"`
	Likelihood       int              `json:"likelihood"`
	Impacts          map[string]int   `json:"impacts"`
	Countermeasures  []Countermeasure `json:"countermeasures"`
	Treatment        string           `json:"treatment"`
	OwnerID          *int             `json:"owner_id"`
	OwnerName        string           `json:"owner_name"`
	Status           string           `json:"status"`
	Acceptance       *Approval        `json:"acceptance"`
	AcceptedResidual *int             `json:"accepted_residual"`
	AcceptUntil      *string          `json:"accept_until"`
	AcceptanceValid  bool             `json:"acceptance_valid"`
	NeedsDecision    bool             `json:"needs_decision"`
	Result           Result           `json:"result"`
	Actions          []ActionRef      `json:"actions"`
	CreatedBy        string           `json:"created_by"`
	CreatedAt        time.Time        `json:"created_at"`
	UpdatedBy        string           `json:"updated_by"`
	UpdatedAt        time.Time        `json:"updated_at"`
	zoneA, zoneB     *int64
}

const riskCols = `r.id, r.number, r.zone_id, COALESCE(z.name, ''), COALESCE(z.sl_target, 0), r.conduit_id, COALESCE(c.name, ''), c.zone_a, c.zone_b,
	r.threat_key, r.title, r.scenario, r.consequences, r.likelihood, r.impacts, r.countermeasures, r.treatment, r.owner_id, r.owner_name, r.status,
	r.acceptance, r.accepted_residual, to_char(r.accept_until, 'YYYY-MM-DD'), r.created_by, r.created_at, r.updated_by, r.updated_at`

const riskFrom = ` FROM ot_risks r LEFT JOIN ot_zones z ON z.id = r.zone_id LEFT JOIN ot_conduits c ON c.id = r.conduit_id `

func scanRisk(r interface{ Scan(...interface{}) error }) (*Risk, error) {
	var x Risk
	var zone, conduit, za, zb sql.NullInt64
	var owner, accRes sql.NullInt64
	var until sql.NullString
	var im, cms, acc []byte
	if err := r.Scan(&x.ID, &x.Number, &zone, &x.ZoneName, &x.ZoneSL, &conduit, &x.ConduitName, &za, &zb, &x.ThreatKey, &x.Title, &x.Scenario,
		&x.Consequences, &x.Likelihood, &im, &cms, &x.Treatment, &owner, &x.OwnerName, &x.Status, &acc, &accRes, &until, &x.CreatedBy, &x.CreatedAt,
		&x.UpdatedBy, &x.UpdatedAt); err != nil {
		return nil, err
	}
	p := func(v sql.NullInt64) *int64 {
		if !v.Valid {
			return nil
		}
		y := v.Int64
		return &y
	}
	x.ZoneID, x.ConduitID, x.zoneA, x.zoneB = p(zone), p(conduit), p(za), p(zb)
	if owner.Valid {
		v := int(owner.Int64)
		x.OwnerID = &v
	}
	if accRes.Valid {
		v := int(accRes.Int64)
		x.AcceptedResidual = &v
	}
	if until.Valid {
		x.AcceptUntil = &until.String
	}
	_ = json.Unmarshal(im, &x.Impacts)
	_ = json.Unmarshal(cms, &x.Countermeasures)
	if len(acc) > 0 && string(acc) != "null" {
		var a Approval
		if json.Unmarshal(acc, &a) == nil {
			x.Acceptance = &a
		}
	}
	if x.Impacts == nil {
		x.Impacts = map[string]int{}
	}
	if x.Countermeasures == nil {
		x.Countermeasures = []Countermeasure{}
	}
	x.Actions = []ActionRef{}
	return &x, nil
}

// Filter narrows the register.
type Filter struct {
	ZoneID    int64
	ConduitID int64
	Band      string // of the residual risk
	Status    string
	Q         string
}

// List is the risk register, worst residual first.
func (s *Store) List(ctx context.Context, org int, f *Filter) ([]Risk, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+riskCols+riskFrom+` WHERE r.org_id = $1 AND ($2 = 0 OR r.zone_id = $2 OR c.zone_a = $2 OR c.zone_b = $2)
		AND ($3 = 0 OR r.conduit_id = $3) AND ($4 = '' OR r.status = $4) AND ($5 = '' OR r.title ILIKE '%' || $5 || '%' OR r.number ILIKE '%' || $5 || '%')
		ORDER BY r.number`, org, f.ZoneID, f.ConduitID, f.Status, strings.TrimSpace(f.Q))
	if err != nil {
		return nil, err
	}
	var out []Risk
	for rows.Next() {
		x, err := scanRisk(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, *x)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.evaluate(ctx, org, out); err != nil {
		return nil, err
	}
	res := []Risk{}
	for ri := range out {
		r := &out[ri]
		if f.Band == "" || r.Result.ResidualBand == f.Band {
			res = append(res, *r)
		}
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].Result.Residual > res[j].Result.Residual })
	return res, nil
}

// Get answers a risk with its treatment actions.
func (s *Store) Get(ctx context.Context, org int, id int64) (*Risk, error) {
	x, err := scanRisk(s.DB.QueryRowContext(ctx, `SELECT `+riskCols+riskFrom+` WHERE r.org_id = $1 AND r.id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	list := []Risk{*x}
	if err := s.evaluate(ctx, org, list); err != nil {
		return nil, err
	}
	return &list[0], nil
}

// live is what the countermeasures and factors are checked against.
type live struct {
	answers  map[int64][3]string // id -> value, assessment number, question
	matches  map[int64][2]string // id -> status, CVE (with "done" when its action is)
	coverage map[int64]otids.ZoneCoverage
	idsOn    bool
	vulns    map[int64][3]int // zone -> confirmed open, KEV, critical
}

func idList(rs []Risk, kind string) []int64 {
	var out []int64
	for ri := range rs {
		r := &rs[ri]
		for ci := range r.Countermeasures {
			c := &r.Countermeasures[ci]
			if c.Kind == kind && c.Ref > 0 {
				out = append(out, c.Ref)
			}
		}
	}
	return out
}

//nolint:gocyclo // the four sources of facts
func (s *Store) load(ctx context.Context, org int, rs []Risk) (*live, error) {
	l := &live{answers: map[int64][3]string{}, matches: map[int64][2]string{}, coverage: map[int64]otids.ZoneCoverage{}, vulns: map[int64][3]int{}}
	if ids := idList(rs, CMAssessment); len(ids) > 0 {
		rows, err := s.DB.QueryContext(ctx, `SELECT x.id, x.value, COALESCE(a.number, ''), x.framework || ' ' || x.question_id FROM assessment_answers x
			JOIN assessments a ON a.id = x.assessment_id WHERE x.org_id = $1 AND x.id = ANY($2)`, org, pq.Array(ids))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var v, n, q string
			if err := rows.Scan(&id, &v, &n, &q); err != nil {
				_ = rows.Close()
				return nil, err
			}
			l.answers[id] = [3]string{v, n, q}
		}
		_ = rows.Close()
	}
	if ids := idList(rs, CMVulnerability); len(ids) > 0 {
		rows, err := s.DB.QueryContext(ctx, `SELECT m.id, m.status, COALESCE(v.cve, ''),
				EXISTS (SELECT 1 FROM remediation_actions x WHERE x.ot_match_id = m.id AND x.status = 'done')
			FROM ot_vuln_matches m JOIN ot_advisory_vulns v ON v.id = m.vuln_id WHERE m.org_id = $1 AND m.id = ANY($2)`, org, pq.Array(ids))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var st, cve string
			var done bool
			if err := rows.Scan(&id, &st, &cve, &done); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if done {
				st = "done"
			}
			l.matches[id] = [2]string{st, cve}
		}
		_ = rows.Close()
	}
	l.idsOn = modules.Enabled(ctx, s.DB, org, modules.OTIDS)
	if l.idsOn {
		cov, err := otids.Coverage(ctx, s.DB, org, s.now())
		if err != nil {
			return nil, err
		}
		for _, c := range cov {
			l.coverage[c.ZoneID] = c
		}
	}
	// Open confirmed vulnerabilities per zone, KEV and critical ones.
	rows, err := s.DB.QueryContext(ctx, `SELECT a.zone_id, count(*), count(*) FILTER (WHERE v.kev OR k.cve IS NOT NULL),
			count(*) FILTER (WHERE COALESCE(v.cvss4, v.cvss3, 0) >= 9)
		FROM ot_vuln_matches m JOIN ot_assets a ON a.id = m.asset_id JOIN ot_advisory_vulns v ON v.id = m.vuln_id
		LEFT JOIN ot_kev k ON k.org_id = m.org_id AND k.cve = v.cve AND v.cve <> ''
		WHERE m.org_id = $1 AND m.status = 'confirmed' AND a.zone_id IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM remediation_actions x WHERE x.ot_match_id = m.id AND x.status = 'done')
		GROUP BY a.zone_id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var z int64
		var n, kev, crit int
		if err := rows.Scan(&z, &n, &kev, &crit); err != nil {
			return nil, err
		}
		l.vulns[z] = [3]int{n, kev, crit}
	}
	return l, rows.Err()
}

func (r *Risk) zones() []int64 {
	var out []int64
	for _, z := range []*int64{r.ZoneID, r.zoneA, r.zoneB} {
		if z != nil {
			out = append(out, *z)
		}
	}
	return out
}

// evaluate checks each countermeasure against the facts and computes the risks.
//
//nolint:gocyclo // one case per kind of countermeasure
func (s *Store) evaluate(ctx context.Context, org int, rs []Risk) error {
	if len(rs) == 0 {
		return nil
	}
	sc, err := s.Settings(ctx, org)
	if err != nil {
		return err
	}
	l, err := s.load(ctx, org, rs)
	if err != nil {
		return err
	}
	threats, err := s.Threats(ctx, org)
	if err != nil {
		return err
	}
	tby := map[string]Threat{}
	for ti := range threats {
		t := &threats[ti]
		tby[t.Key] = *t
	}
	ids := make([]int64, len(rs))
	for i := range rs {
		ids[i] = rs[i].ID
	}
	actions := map[int64][]ActionRef{}
	arows, err := s.DB.QueryContext(ctx, `SELECT ot_risk_id, id, title, status, owner_name, to_char(due_at, 'YYYY-MM-DD') FROM remediation_actions
		WHERE org_id = $1 AND ot_risk_id = ANY($2) ORDER BY id`, org, pq.Array(ids))
	if err != nil {
		return err
	}
	for arows.Next() {
		var rid int64
		var a ActionRef
		var due sql.NullString
		if err := arows.Scan(&rid, &a.ID, &a.Title, &a.Status, &a.OwnerName, &due); err != nil {
			_ = arows.Close()
			return err
		}
		if due.Valid {
			a.DueAt = &due.String
		}
		actions[rid] = append(actions[rid], a)
	}
	_ = arows.Close()
	today := s.now().Format("2006-01-02")
	for i := range rs {
		r := &rs[i]
		t, ok := tby[r.ThreatKey]
		r.AttackerSL = 2
		if ok {
			r.ThreatName, r.AttackerSL = t.Name, t.AttackerSL
		}
		for j := range r.Countermeasures {
			c := &r.Countermeasures[j]
			c.Levels = clamp(c.Levels, 1, 2)
			c.Effective, c.Credit = false, 0
			c.because("", "")
			switch c.Kind {
			case CMManual:
				c.Effective, c.Credit = true, c.Levels
				c.because("declared", "declared")
			case CMAssessment:
				a, found := l.answers[c.Ref]
				if !found {
					c.because("answer not found", "answer_missing")
					break
				}
				switch a[0] {
				case "yes":
					c.Credit = c.Levels
				case "partial":
					c.Credit = c.Levels - 1
				}
				c.Effective = c.Credit > 0
				c.because(fmt.Sprintf("%s %s: %s", a[1], a[2], firstNonEmpty(a[0], "not answered")),
					"answer", "assessment", a[1], "question", a[2], "value", firstNonEmpty(a[0], "none"))
			case CMVulnerability:
				m, found := l.matches[c.Ref]
				if !found {
					c.because("vulnerability not found", "vulnerability_missing")
					break
				}
				words := m[1] + ": " + m[0]
				if m[0] == "done" || m[0] == "dismissed" {
					c.Effective, c.Credit = true, c.Levels
				} else {
					words += ", remediation not done"
				}
				c.because(words, "vulnerability", "cve", m[1], "status", m[0])
			case CMIDS:
				if !l.idsOn {
					c.because("IDS module off", "ids_off")
					break
				}
				c.because("no sensor sees this zone", "ids_blind")
				for _, z := range r.zones() {
					if cv, has := l.coverage[z]; has && cv.Covered {
						c.Effective, c.Credit = true, c.Levels
						c.because(fmt.Sprintf("%s: %d/%d assets seen in 24 h", cv.ZoneName, cv.Seen, cv.Assets),
							"ids_seen", "zone", cv.ZoneName, "seen", strconv.Itoa(cv.Seen), "assets", strconv.Itoa(cv.Assets))
					}
				}
			default:
				c.because("unknown kind", "")
			}
		}
		var factors []Factor
		seenZone := map[int64]bool{}
		for _, z := range r.zones() {
			if seenZone[z] {
				continue
			}
			seenZone[z] = true
			v := l.vulns[z]
			if v[1] > 0 || v[2] > 0 {
				factors = append(factors, Factor{Kind: "vulnerabilities", Delta: 1, Open: v[0], KEV: v[1], Critical: v[2],
					Reason: fmt.Sprintf("%d confirmed vulnerabilities not remediated (%d KEV, %d critical)", v[0], v[1], v[2])})
			}
		}
		base := 3
		if ok {
			base = t.Likelihood
		}
		r.Result = Compute(sc, r.Likelihood, r.Impacts, r.Countermeasures, factors, base)
		r.AcceptanceValid = r.Status == "accepted" && r.AcceptedResidual != nil && *r.AcceptedResidual == r.Result.Residual &&
			(r.AcceptUntil == nil || *r.AcceptUntil >= today)
		r.Actions = actions[r.ID]
		if r.Actions == nil {
			r.Actions = []ActionRef{}
		}
		open := 0
		for _, a := range r.Actions {
			if a.Status == "open" || a.Status == "in_progress" {
				open++
			}
		}
		r.NeedsDecision = !r.Result.Tolerable && !r.AcceptanceValid && open == 0
	}
	return nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// Input is a risk as a person writes it.
type Input struct {
	ZoneID          *int64            `json:"zone_id"`
	ConduitID       *int64            `json:"conduit_id"`
	ThreatKey       *string           `json:"threat_key"`
	Title           *string           `json:"title"`
	Scenario        *string           `json:"scenario"`
	Consequences    *string           `json:"consequences"`
	Likelihood      *int              `json:"likelihood"`
	Impacts         map[string]int    `json:"impacts"`
	Countermeasures *[]Countermeasure `json:"countermeasures"`
	Treatment       *string           `json:"treatment"`
	OwnerID         *int              `json:"owner_id"`
}

func newCMID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

//nolint:gocyclo // one check per field
func (s *Store) check(ctx context.Context, org int, r *Risk, in *Input) error {
	sc, err := s.Settings(ctx, org)
	if err != nil {
		return err
	}
	if in.ZoneID != nil {
		r.ZoneID = nil
		if *in.ZoneID > 0 {
			z := *in.ZoneID
			r.ZoneID = &z
		}
	}
	if in.ConduitID != nil {
		r.ConduitID = nil
		if *in.ConduitID > 0 {
			c := *in.ConduitID
			r.ConduitID = &c
		}
	}
	if (r.ZoneID == nil) == (r.ConduitID == nil) {
		return invalid("a risk is about one zone or one conduit")
	}
	if r.ZoneID != nil {
		var ok bool
		if err = s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ot_zones WHERE id = $1 AND org_id = $2)`, *r.ZoneID, org).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return invalid("zone_id: not a zone of this organization")
		}
	}
	if r.ConduitID != nil {
		var ok bool
		if err = s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ot_conduits WHERE id = $1 AND org_id = $2)`, *r.ConduitID, org).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return invalid("conduit_id: not a conduit of this organization")
		}
	}
	if in.ThreatKey != nil {
		r.ThreatKey = strings.TrimSpace(*in.ThreatKey)
	}
	var t *Threat
	if r.ThreatKey != "" {
		if t, err = s.threat(ctx, org, r.ThreatKey); err != nil {
			return err
		}
		if t == nil {
			return invalid("threat_key %q: not a threat of the catalog", r.ThreatKey)
		}
	}
	// From the threat, what the person did not say.
	if in.Title != nil {
		r.Title = strings.TrimSpace(*in.Title)
	}
	if r.Title == "" && t != nil {
		r.Title = t.Name.It
	}
	if r.Title == "" || len(r.Title) > 300 {
		return invalid("title: 1 to 300 characters")
	}
	if in.Scenario != nil {
		r.Scenario = *in.Scenario
	} else if r.Scenario == "" && t != nil {
		r.Scenario = t.Description.It
	}
	if in.Consequences != nil {
		r.Consequences = *in.Consequences
	}
	if in.Likelihood != nil {
		r.Likelihood = *in.Likelihood
	} else if r.Likelihood == 0 && t != nil {
		r.Likelihood = t.Likelihood
	}
	if r.Likelihood == 0 {
		r.Likelihood = 3
	}
	if r.Likelihood < 1 || r.Likelihood > 5 {
		return invalid("likelihood: 1 to 5")
	}
	if in.Impacts != nil {
		r.Impacts = map[string]int{}
		for k, v := range in.Impacts {
			r.Impacts[k] = v
		}
	} else if len(r.Impacts) == 0 && t != nil {
		r.Impacts = t.Impacts
	}
	cats := map[string]bool{}
	for _, c := range sc.Impacts {
		cats[c.Key] = true
	}
	for k, v := range r.Impacts {
		if !cats[k] {
			return invalid("impacts.%s: not a category of the organization's scales", k)
		}
		if v < 1 || v > 5 {
			return invalid("impacts.%s: 1 to 5", k)
		}
	}
	if len(r.Impacts) == 0 {
		return invalid("impacts: at least one category")
	}
	if in.Countermeasures != nil {
		r.Countermeasures = []Countermeasure{}
		for ci := range *in.Countermeasures {
			c := &(*in.Countermeasures)[ci]
			switch c.Kind {
			case CMManual, CMAssessment, CMVulnerability, CMIDS:
			default:
				return invalid("countermeasure kind: manual, assessment, vulnerability or ids")
			}
			if c.Reduces != "impact" {
				c.Reduces = "likelihood"
			}
			c.Levels = clamp(c.Levels, 1, 2)
			c.Label = strings.TrimSpace(c.Label)
			if c.Label == "" || len(c.Label) > 300 {
				return invalid("countermeasure label: 1 to 300 characters")
			}
			if (c.Kind == CMAssessment || c.Kind == CMVulnerability) && c.Ref <= 0 {
				return invalid("countermeasure %q: ref (the answer or the vulnerability)", c.Label)
			}
			if c.ID == "" {
				c.ID = newCMID()
			}
			c.Effective, c.Credit = false, 0
			c.because("", "")
			r.Countermeasures = append(r.Countermeasures, *c)
		}
		if len(r.Countermeasures) > 50 {
			return invalid("at most 50 countermeasures")
		}
	}
	if in.Treatment != nil {
		switch *in.Treatment {
		case "", "reduce", "accept", "transfer", "avoid":
			r.Treatment = *in.Treatment
		default:
			return invalid("treatment: reduce, accept, transfer or avoid")
		}
	}
	if in.OwnerID != nil {
		r.OwnerID, r.OwnerName = nil, ""
		if *in.OwnerID > 0 {
			var name string
			if err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(full_name, ''), username) FROM users WHERE id = $1 AND (org_id = $2 OR org_id IS NULL)`,
				*in.OwnerID, org).Scan(&name); err != nil {
				return invalid("owner_id: not a user of this organization")
			}
			o := *in.OwnerID
			r.OwnerID, r.OwnerName = &o, name
		}
	}
	return nil
}

func nint64(p *int64) interface{} {
	if p == nil {
		return nil
	}
	return *p
}

func nint(p *int) interface{} {
	if p == nil {
		return nil
	}
	return *p
}

// Create adds a risk (from a threat of the catalog: its text, likelihood
// and impacts are the starting point).
func (s *Store) Create(ctx context.Context, org int, in *Input, a *Actor) (*Risk, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	r := &Risk{Impacts: map[string]int{}, Countermeasures: []Countermeasure{}}
	if err := s.check(ctx, org, r, in); err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('ot_risks'), $1)`, org); err != nil {
		return nil, err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(max(substring(number from 3)::int), 0) FROM ot_risks WHERE org_id = $1 AND number ~ '^R-[0-9]+$'`, org).
		Scan(&n); err != nil {
		return nil, err
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO ot_risks (org_id, number, zone_id, conduit_id, threat_key, title, scenario, consequences, likelihood, impacts,
		countermeasures, treatment, owner_id, owner_name, status, created_by, updated_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14,
		'assessed', $15, $15) RETURNING id`, org, fmt.Sprintf("R-%03d", n+1), nint64(r.ZoneID), nint64(r.ConduitID), r.ThreatKey, r.Title, r.Scenario,
		r.Consequences, r.Likelihood, jsonOf(r.Impacts), jsonOf(r.Countermeasures), r.Treatment, nint(r.OwnerID), r.OwnerName, a.Username).Scan(&id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, org, id)
}

// Update changes a risk. A change of what the residual risk is made of
// leaves an acceptance that no longer matches it lapsed (shown as such).
func (s *Store) Update(ctx context.Context, org int, id int64, in *Input, a *Actor) (*Risk, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	r, err := s.Get(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if err := s.check(ctx, org, r, in); err != nil {
		return nil, err
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE ot_risks SET zone_id = $3, conduit_id = $4, threat_key = $5, title = $6, scenario = $7, consequences = $8,
		likelihood = $9, impacts = $10, countermeasures = $11, treatment = $12, owner_id = $13, owner_name = $14, updated_by = $15, updated_at = NOW()
		WHERE org_id = $1 AND id = $2`, org, id, nint64(r.ZoneID), nint64(r.ConduitID), r.ThreatKey, r.Title, r.Scenario, r.Consequences, r.Likelihood,
		jsonOf(r.Impacts), jsonOf(r.Countermeasures), r.Treatment, nint(r.OwnerID), r.OwnerName, a.Username); err != nil {
		return nil, err
	}
	return s.Get(ctx, org, id)
}

// Delete removes a risk (its actions stay, without the link).
func (s *Store) Delete(ctx context.Context, org int, id int64, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM ot_risks WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Accept records the acceptance of a risk's residual level as it is now,
// until a date (the review period by default). The handler gets the
// signature first when one is required.
func (s *Store) Accept(ctx context.Context, org int, id int64, ap *Approval, until string, a *Actor) (*Risk, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	r, err := s.Get(ctx, org, id)
	if err != nil {
		return nil, err
	}
	sc, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	if until == "" {
		until = s.now().AddDate(0, sc.ReviewMonths, 0).Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", until); err != nil || until < s.now().Format("2006-01-02") {
		return nil, invalid("until: a date (YYYY-MM-DD) from today")
	}
	ap.At = s.now()
	if _, err := s.DB.ExecContext(ctx, `UPDATE ot_risks SET status = 'accepted', acceptance = $3, accepted_residual = $4, accepted_at = $5, accept_until = $6,
		treatment = CASE WHEN treatment = '' THEN 'accept' ELSE treatment END, updated_by = $7, updated_at = NOW() WHERE org_id = $1 AND id = $2`,
		org, id, jsonOf(ap), r.Result.Residual, ap.At, until, a.Username); err != nil {
		return nil, err
	}
	return s.Get(ctx, org, id)
}

// Revoke withdraws an acceptance.
func (s *Store) Revoke(ctx context.Context, org int, id int64, a *Actor) (*Risk, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE ot_risks SET status = 'assessed', acceptance = NULL, accepted_residual = NULL, accepted_at = NULL, accept_until = NULL,
		updated_by = $3, updated_at = NOW() WHERE org_id = $1 AND id = $2`, org, id, a.Username)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.Get(ctx, org, id)
}

// SignRecord is what an acceptance signs: the risk as computed now.
func (s *Store) SignRecord(ctx context.Context, org int, id int64) (interface{}, error) {
	r, err := s.Get(ctx, org, id)
	if err != nil {
		return nil, err
	}
	// The record's hash is compared for years: a field added to the answer
	// since the first signatures stays out of it.
	measures := slices.Clone(r.Countermeasures)
	for i := range measures {
		measures[i].ReasonCode, measures[i].ReasonArgs = "", nil
	}
	return map[string]interface{}{"number": r.Number, "title": r.Title, "zone": r.ZoneName, "conduit": r.ConduitName, "threat": r.ThreatKey,
		"likelihood": r.Likelihood, "impacts": r.Impacts, "inherent": r.Result.Inherent, "residual": r.Result.Residual,
		"residual_band": r.Result.ResidualBand, "countermeasures": measures, "treatment": r.Treatment}, nil
}

// ActionInput is a treatment action.
type ActionInput struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	OwnerID     *int   `json:"owner_id"`
	DueAt       string `json:"due_at"`
}

// AddAction makes a treatment action of a risk in the pack's remediation
// actions (source risk), listed with the others in Azioni di rientro.
func (s *Store) AddAction(ctx context.Context, org int, id int64, in *ActionInput, a *Actor) (int64, error) {
	if !a.Writer {
		return 0, ErrForbidden
	}
	r, err := s.Get(ctx, org, id)
	if err != nil {
		return 0, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = r.Number + ": " + r.Title
	}
	if len(title) > 300 {
		title = title[:300]
	}
	var due interface{}
	if in.DueAt != "" {
		if _, err := time.Parse("2006-01-02", in.DueAt); err != nil {
			return 0, invalid("due_at: YYYY-MM-DD")
		}
		due = in.DueAt
	} else {
		days := 365
		switch r.Result.ResidualBand {
		case "critical":
			days = 30
		case "high":
			days = 90
		case "medium":
			days = 180
		}
		due = s.now().AddDate(0, 0, days).Format("2006-01-02")
	}
	var owner interface{}
	ownerName := ""
	if in.OwnerID != nil && *in.OwnerID > 0 {
		if err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(full_name, ''), username) FROM users WHERE id = $1 AND (org_id = $2 OR org_id IS NULL)`,
			*in.OwnerID, org).Scan(&ownerName); err != nil {
			return 0, invalid("owner_id: not a user of this organization")
		}
		owner = *in.OwnerID
	}
	zone := r.ZoneName
	if zone == "" {
		zone = r.ConduitName
	}
	desc := in.Description
	if desc == "" {
		desc = fmt.Sprintf("%s, %s\n%s\nRischio iniziale %d, residuo %d (%s).", r.Number, r.Title, r.Scenario, r.Result.Inherent, r.Result.Residual,
			r.Result.ResidualBand)
	}
	var aid int64
	if err := s.DB.QueryRowContext(ctx, `INSERT INTO remediation_actions (org_id, source, zone_name, title, description, owner_id, owner_name, due_at, risk,
		created_by, ot_risk_id) VALUES ($1, 'risk', $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`, org, zone, title, desc, owner, ownerName, due,
		float64(r.Result.Residual)/5, a.Username, id).Scan(&aid); err != nil {
		return 0, err
	}
	if r.Treatment == "" {
		_, _ = s.DB.ExecContext(ctx, `UPDATE ot_risks SET treatment = 'reduce' WHERE org_id = $1 AND id = $2`, org, id)
	}
	return aid, nil
}

// ---- options for the countermeasures ------------------------------------------------

// Option is something a countermeasure can be linked to.
type Option struct {
	Kind   string `json:"kind"`
	Ref    int64  `json:"ref"`
	Label  string `json:"label"`
	Detail string `json:"detail"`
	Status string `json:"status"`
}

// Options lists what a zone's (or a conduit's) countermeasures can refer
// to: the answers of the assessments whose zones refer to it and the
// organization-wide answers of the latest assessment, the zone's confirmed
// vulnerabilities, the IDS's coverage.
func (s *Store) Options(ctx context.Context, org int, zone, conduit int64, lang string) ([]Option, error) {
	zs := []int64{}
	if zone > 0 {
		zs = append(zs, zone)
	}
	if conduit > 0 {
		var a, b int64
		if err := s.DB.QueryRowContext(ctx, `SELECT zone_a, zone_b FROM ot_conduits WHERE id = $1 AND org_id = $2`, conduit, org).Scan(&a, &b); err == nil {
			zs = append(zs, a, b)
		}
	}
	out := []Option{}
	rows, err := s.DB.QueryContext(ctx, `SELECT x.id, x.framework, x.question_id, x.value, a.number, COALESCE(az.name, '')
		FROM assessment_answers x JOIN assessments a ON a.id = x.assessment_id
		LEFT JOIN assessment_zones az ON az.id = x.zone_id AND az.assessment_id = x.assessment_id
		WHERE x.org_id = $1 AND x.value IN ('yes','partial')
		AND ((x.zone_id <> 0 AND az.zone_ref = ANY($2))
			OR (x.zone_id = 0 AND x.assessment_id = (SELECT max(id) FROM assessments WHERE org_id = $1)))
		ORDER BY a.id DESC, x.framework, x.question_id LIMIT 400`, org, pq.Array(zs))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var fw, q, v, num, zname string
		if err = rows.Scan(&id, &fw, &q, &v, &num, &zname); err != nil {
			_ = rows.Close()
			return nil, err
		}
		label := q
		if f, ok := assessment.Get(fw); ok {
			if qq, ok := f.Question(q); ok {
				label = q + ", " + qq.Text.In(lang)
			}
		}
		detail := num
		if zname != "" {
			detail += ", " + zname
		}
		out = append(out, Option{Kind: CMAssessment, Ref: id, Label: label, Detail: detail, Status: v})
	}
	_ = rows.Close()
	rows, err = s.DB.QueryContext(ctx, `SELECT m.id, COALESCE(v.cve, ''), a.name, m.status,
			COALESCE((SELECT x.status FROM remediation_actions x WHERE x.ot_match_id = m.id ORDER BY x.id DESC LIMIT 1), '')
		FROM ot_vuln_matches m JOIN ot_assets a ON a.id = m.asset_id JOIN ot_advisory_vulns v ON v.id = m.vuln_id
		WHERE m.org_id = $1 AND m.status IN ('confirmed','dismissed') AND a.zone_id = ANY($2) ORDER BY m.id DESC LIMIT 200`, org, pq.Array(zs))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var cve, asset, st, act string
		if err := rows.Scan(&id, &cve, &asset, &st, &act); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if act != "" {
			st += " / " + act
		}
		out = append(out, Option{Kind: CMVulnerability, Ref: id, Label: cve + ", " + asset, Status: st})
	}
	_ = rows.Close()
	if modules.Enabled(ctx, s.DB, org, modules.OTIDS) {
		cov, err := otids.Coverage(ctx, s.DB, org, s.now())
		if err != nil {
			return nil, err
		}
		for _, c := range cov {
			for _, z := range zs {
				if c.ZoneID == z {
					st := "not_covered"
					if c.Covered {
						st = "covered"
					}
					out = append(out, Option{Kind: CMIDS, Ref: z, Label: c.ZoneName, Detail: fmt.Sprintf("%d/%d", c.Seen, c.Assets), Status: st})
				}
			}
		}
	}
	return out, nil
}
