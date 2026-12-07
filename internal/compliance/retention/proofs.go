package retention

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/signer"
)

// Integrity proofs of the stored history: once a day has settled, the
// aggregates of each tag of a group for that day (rows, min, max, first and
// last time, and the SHA-256 of its rows in time order) are hashed into one
// digest and signed. Recomputing later and comparing says whether, and for
// which tag, the history of that day changed.

// ProofFormat names the signed statement of a proof.
const ProofFormat = "openedge-history-proof-v1"

// TagDay is one tag's aggregates over one day.
type TagDay struct {
	Rows    int64   `json:"rows"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
	First   string  `json:"first"`
	Last    string  `json:"last"`
	RowsSHA string  `json:"rows_sha256"`
}

// DayDigest is the digest of a group's day: one canonical line per tag, in
// tag order.
func DayDigest(perTag map[int]TagDay) string {
	ids := make([]int, 0, len(perTag))
	for id := range perTag {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	var b strings.Builder
	b.WriteString(ProofFormat + "\n")
	for _, id := range ids {
		d := perTag[id]
		fmt.Fprintf(&b, "tag=%d rows=%d min=%s max=%s first=%s last=%s sha256=%s\n", id, d.Rows,
			strconv.FormatFloat(d.Min, 'g', -1, 64), strconv.FormatFloat(d.Max, 'g', -1, 64), d.First, d.Last, d.RowsSHA)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// statement is what a proof's signature covers.
func statement(org int, group, day, digest string) []byte {
	return []byte(fmt.Sprintf("%s|org=%d|group=%s|day=%s|digest=%s", ProofFormat, org, group, day, digest))
}

// dayAggregates reads the aggregates of tags over [from, to).
func dayAggregates(ctx context.Context, db *sql.DB, tags []int, from, to time.Time) (map[int]TagDay, error) {
	out := map[int]TagDay{}
	if len(tags) == 0 {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT tag_id, count(*), COALESCE(min(value), 0), COALESCE(max(value), 0),
			to_char(min(time) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
			to_char(max(time) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
			encode(sha256(convert_to(string_agg(
				to_char(time AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US') || '=' || COALESCE(value::text, 'null'),
				';' ORDER BY time, value), 'UTF8')), 'hex')
		FROM tag_history WHERE tag_id = ANY($1) AND time >= $2 AND time < $3 GROUP BY tag_id`, pq.Array(tags), from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var d TagDay
		if err := rows.Scan(&id, &d.Rows, &d.Min, &d.Max, &d.First, &d.Last, &d.RowsSHA); err != nil {
			return nil, err
		}
		out[id] = d
	}
	return out, rows.Err()
}

// ProofGroup is a set of tags proven together.
type ProofGroup struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Tags []int  `json:"tag_ids"`
}

// ProofGroups are an organization's tag groups, or "all" (every tag that
// keeps history) when it defined none.
func (s *Store) ProofGroups(ctx context.Context, org int) ([]ProofGroup, error) {
	groups, err := s.Groups(ctx, org)
	if err != nil {
		return nil, err
	}
	var out []ProofGroup
	for _, g := range groups {
		out = append(out, ProofGroup{Key: "group:" + strconv.Itoa(g.ID), Name: g.Name, Tags: g.TagIDs})
	}
	if len(out) > 0 {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT t.id FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
		JOIN sites si ON si.id = a.site_id WHERE si.org_id = $1 AND COALESCE(t.historize, true) ORDER BY t.id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	all := ProofGroup{Key: "all", Name: "all", Tags: []int{}}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		all.Tags = append(all.Tags, id)
	}
	return []ProofGroup{all}, rows.Err()
}

// Proof is a stored integrity proof.
type Proof struct {
	ID         int64          `json:"id"`
	OrgID      int            `json:"org_id"`
	GroupKey   string         `json:"group_key"`
	Day        string         `json:"day"`
	Tags       int            `json:"tags"`
	Rows       int64          `json:"rows"`
	Digest     string         `json:"digest"`
	PerTag     map[int]TagDay `json:"per_tag,omitempty"`
	Signature  string         `json:"signature"`
	ComputedAt time.Time      `json:"computed_at"`
}

// ComputeProof proves one group's day (UTC) and stores it; a day already
// proven is not proven again (that would hide a change).
func (s *Store) ComputeProof(ctx context.Context, org int, g *ProofGroup, day time.Time) (*Proof, bool, error) {
	from := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	agg, err := dayAggregates(ctx, s.DB, g.Tags, from, from.AddDate(0, 0, 1))
	if err != nil {
		return nil, false, err
	}
	p := &Proof{OrgID: org, GroupKey: g.Key, Day: from.Format("2006-01-02"), Tags: len(agg), PerTag: agg, Digest: DayDigest(agg)}
	for _, d := range agg {
		p.Rows += d.Rows
	}
	if p.Signature, err = signer.Sign(statement(org, g.Key, p.Day, p.Digest)); err != nil {
		return nil, false, err
	}
	raw, _ := json.Marshal(agg)
	err = s.DB.QueryRowContext(ctx, `INSERT INTO history_integrity_proofs (org_id, group_key, day, tags, rows, digest, per_tag, signature)
		VALUES ($1, $2, $3::date, $4, $5, $6, $7, $8) ON CONFLICT (org_id, group_key, day) DO NOTHING RETURNING id, computed_at`,
		org, g.Key, p.Day, p.Tags, p.Rows, p.Digest, raw, p.Signature).Scan(&p.ID, &p.ComputedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return p, true, nil
}

// Proofs lists an organization's proofs, newest day first.
func (s *Store) Proofs(ctx context.Context, org int, limit int) ([]Proof, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, org_id, group_key, to_char(day, 'YYYY-MM-DD'), tags, rows, digest, signature, computed_at
		FROM history_integrity_proofs WHERE org_id = $1 ORDER BY day DESC, group_key LIMIT $2`, org, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Proof{}
	for rows.Next() {
		var p Proof
		if err := rows.Scan(&p.ID, &p.OrgID, &p.GroupKey, &p.Day, &p.Tags, &p.Rows, &p.Digest, &p.Signature, &p.ComputedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ProofCheck is a stored proof compared with the history as it is now.
type ProofCheck struct {
	ProofID        int64    `json:"proof_id"`
	GroupKey       string   `json:"group_key"`
	Day            string   `json:"day"`
	OK             bool     `json:"ok"`
	SignatureValid bool     `json:"signature_valid"`
	Digest         string   `json:"digest"`
	Current        string   `json:"current_digest"`
	ChangedTags    []int    `json:"changed_tags"`
	Details        []string `json:"details,omitempty"`
}

// VerifyProof recomputes a proof's day and compares it tag by tag.
func (s *Store) VerifyProof(ctx context.Context, org int, id int64) (*ProofCheck, error) {
	var p Proof
	var raw []byte
	err := s.DB.QueryRowContext(ctx, `SELECT id, group_key, to_char(day, 'YYYY-MM-DD'), digest, per_tag, signature
		FROM history_integrity_proofs WHERE id = $1 AND org_id = $2`, id, org).Scan(&p.ID, &p.GroupKey, &p.Day, &p.Digest, &raw, &p.Signature)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(raw, &p.PerTag); err != nil {
		return nil, err
	}
	c := &ProofCheck{ProofID: p.ID, GroupKey: p.GroupKey, Day: p.Day, Digest: p.Digest, ChangedTags: []int{}}
	c.SignatureValid = signer.Verify(signer.PublicKey(), statement(org, p.GroupKey, p.Day, p.Digest), p.Signature)
	tags := make([]int, 0, len(p.PerTag))
	for id := range p.PerTag {
		tags = append(tags, id)
	}
	// The group's current tags too: rows that appeared for a tag that had
	// none that day are a change as well.
	if groups, gerr := s.ProofGroups(ctx, org); gerr == nil {
		for _, g := range groups {
			if g.Key == p.GroupKey {
				tags = append(tags, g.Tags...)
			}
		}
	}
	day, _ := time.Parse("2006-01-02", p.Day)
	now, err := dayAggregates(ctx, s.DB, uniqInts(tags), day, day.AddDate(0, 0, 1))
	if err != nil {
		return nil, err
	}
	c.Current = DayDigest(now)
	seen := map[int]bool{}
	for id, was := range p.PerTag {
		seen[id] = true
		is, ok := now[id]
		switch {
		case !ok:
			c.ChangedTags = append(c.ChangedTags, id)
			c.Details = append(c.Details, fmt.Sprintf("tag %d: its %d rows are gone", id, was.Rows))
		case is != was:
			c.ChangedTags = append(c.ChangedTags, id)
			c.Details = append(c.Details, fmt.Sprintf("tag %d: %d rows then, %d now; content %s", id, was.Rows, is.Rows,
				map[bool]string{true: "changed", false: "added to"}[is.Rows <= was.Rows]))
		}
	}
	for id, is := range now {
		if !seen[id] {
			c.ChangedTags = append(c.ChangedTags, id)
			c.Details = append(c.Details, fmt.Sprintf("tag %d: %d rows that were not there", id, is.Rows))
		}
	}
	sort.Ints(c.ChangedTags)
	c.OK = c.SignatureValid && len(c.ChangedTags) == 0 && c.Current == c.Digest
	return c, nil
}

func uniqInts(xs []int) []int {
	seen := map[int]bool{}
	out := []int{}
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
