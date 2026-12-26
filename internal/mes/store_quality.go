package mes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/mes/spc"
)

// Characteristic is a quality characteristic under statistical control.
type Characteristic struct {
	ID            int         `json:"id"`
	Name          string      `json:"name"`
	Description   string      `json:"description"`
	AssetID       *int        `json:"asset_id,omitempty"`
	AssetName     string      `json:"asset_name,omitempty"`
	Chart         string      `json:"chart"`
	SubgroupSize  int         `json:"subgroup_size"`
	Sampling      string      `json:"sampling"` // manual | auto
	TagID         *int        `json:"tag_id,omitempty"`
	SizeTagID     *int        `json:"size_tag_id,omitempty"`
	IntervalS     int         `json:"interval_s"`
	LSL           *float64    `json:"lsl,omitempty"`
	USL           *float64    `json:"usl,omitempty"`
	Target        *float64    `json:"target,omitempty"`
	Unit          string      `json:"unit"`
	Decimals      int         `json:"decimals"`
	BaselineFrom  *time.Time  `json:"baseline_from,omitempty"`
	BaselineTo    *time.Time  `json:"baseline_to,omitempty"`
	Limits        *spc.Limits `json:"limits,omitempty"`
	Rules         []int       `json:"rules"`
	RuleSet       string      `json:"rule_set,omitempty"`
	AlarmSeverity string      `json:"alarm_severity"`
	AlarmEventID  *int        `json:"alarm_event_id,omitempty"`
	Enabled       bool        `json:"enabled"`
	LastSampledAt *time.Time  `json:"last_sampled_at,omitempty"`
	OrgID         int         `json:"-"`
}

const charCols = `c.id, c.org_id, c.name, c.description, c.asset_id, COALESCE(a.name, ''), c.chart, c.subgroup_size, c.sampling,
	c.tag_id, c.size_tag_id, c.interval_s, c.lsl, c.usl, c.target, c.unit, c.decimals, c.baseline_from, c.baseline_to,
	c.limits, c.rules, c.rule_set, c.alarm_severity, c.alarm_event_id, c.enabled, c.last_sampled_at`

const charFrom = ` FROM quality_characteristics c LEFT JOIN assets a ON a.id = c.asset_id `

func scanChar(sc interface{ Scan(...interface{}) error }) (*Characteristic, error) {
	var c Characteristic
	var asset, tag, size, alarm sql.NullInt64
	var lsl, usl, target sql.NullFloat64
	var bf, bt, last sql.NullTime
	var limits []byte
	var rules pq.Int64Array
	if err := sc.Scan(&c.ID, &c.OrgID, &c.Name, &c.Description, &asset, &c.AssetName, &c.Chart, &c.SubgroupSize, &c.Sampling,
		&tag, &size, &c.IntervalS, &lsl, &usl, &target, &c.Unit, &c.Decimals, &bf, &bt, &limits, &rules, &c.RuleSet,
		&c.AlarmSeverity, &alarm, &c.Enabled, &last); err != nil {
		return nil, err
	}
	c.AssetID, c.TagID, c.SizeTagID, c.AlarmEventID = intPtr(asset), intPtr(tag), intPtr(size), intPtr(alarm)
	c.LSL, c.USL, c.Target = floatPtr(lsl), floatPtr(usl), floatPtr(target)
	c.BaselineFrom, c.BaselineTo, c.LastSampledAt = timePtr(bf), timePtr(bt), timePtr(last)
	if len(limits) > 0 && string(limits) != "null" {
		var l spc.Limits
		if json.Unmarshal(limits, &l) == nil {
			c.Limits = &l
		}
	}
	c.Rules = []int{}
	for _, r := range rules {
		c.Rules = append(c.Rules, int(r))
	}
	return &c, nil
}

// ListCharacteristics lists an organization's characteristics (org 0:
// everybody's, for the runtime).
func (s *Store) ListCharacteristics(ctx context.Context, org int) ([]Characteristic, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+charCols+charFrom+` WHERE ($1 = 0 OR c.org_id = $1) ORDER BY c.name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Characteristic{}
	for rows.Next() {
		c, err := scanChar(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// GetCharacteristic reads one characteristic.
func (s *Store) GetCharacteristic(ctx context.Context, org, id int) (*Characteristic, error) {
	c, err := scanChar(s.DB.QueryRowContext(ctx, `SELECT `+charCols+charFrom+` WHERE c.id = $1 AND c.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

func (s *Store) checkChar(ctx context.Context, org int, c *Characteristic) error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 120 {
		return invalid("name: 1 to 120 characters")
	}
	if err := checkChartSize(c); err != nil {
		return err
	}
	if c.AssetID != nil && *c.AssetID > 0 {
		if err := s.assetOf(ctx, org, *c.AssetID); err != nil {
			return err
		}
	} else {
		c.AssetID = nil
	}
	for _, t := range []**int{&c.TagID, &c.SizeTagID} {
		if *t == nil || **t <= 0 {
			*t = nil
			continue
		}
		if err := s.tagOf(ctx, org, **t); err != nil {
			return err
		}
	}
	if err := checkSampling(c); err != nil {
		return err
	}
	if c.LSL != nil && c.USL != nil && *c.USL <= *c.LSL {
		return invalid("usl must be above lsl")
	}
	return checkRules(c)
}

// checkChartSize checks the chart and its subgroup size.
func checkChartSize(c *Characteristic) error {
	if !spc.ValidChart(c.Chart) {
		return invalid("chart: %s", strings.Join(spc.Charts, ", "))
	}
	switch c.Chart {
	case spc.IMR:
		c.SubgroupSize = 1
	case spc.XbarR, spc.XbarS:
		if c.SubgroupSize < 2 || c.SubgroupSize > spc.MaxSubgroup {
			return invalid("subgroup_size: 2 to 25 values for %s", c.Chart)
		}
	default:
		if c.SubgroupSize < 0 {
			return invalid("subgroup_size: the units in a sample (0: given with each sample)")
		}
	}
	return nil
}

// checkSampling checks how the subgroups are taken.
func checkSampling(c *Characteristic) error {
	if c.Sampling == "" {
		c.Sampling = "manual"
	}
	if c.Sampling != "manual" && c.Sampling != "auto" {
		return invalid("sampling: manual or auto")
	}
	if c.Sampling != "auto" {
		return nil
	}
	if c.TagID == nil {
		return invalid("automatic sampling reads a tag: tag_id")
	}
	if (c.Chart == spc.P || c.Chart == spc.NP) && c.SizeTagID == nil && c.SubgroupSize <= 0 {
		return invalid("automatic %s sampling counts defectives on tag_id out of a total counter (size_tag_id)", c.Chart)
	}
	if c.IntervalS < 1 {
		return invalid("interval_s: how often a subgroup is taken, in seconds")
	}
	return nil
}

// checkRules checks the rules, the alarm severity and the decimals.
func checkRules(c *Characteristic) error {
	if len(c.Rules) == 0 {
		c.Rules = spc.AllRules
	}
	for _, r := range c.Rules {
		if r < 1 || r > 8 {
			return invalid("rules: Nelson rule numbers 1 to 8")
		}
	}
	if c.RuleSet == "" {
		c.RuleSet = spc.RuleSetNelson
	}
	if c.RuleSet != spc.RuleSetNelson && c.RuleSet != spc.RuleSetWesternElectric {
		return invalid("rule_set: nelson or western_electric")
	}
	if c.AlarmSeverity == "" {
		c.AlarmSeverity = "warning"
	}
	if c.AlarmSeverity != "info" && c.AlarmSeverity != "warning" && c.AlarmSeverity != "critical" {
		return invalid("alarm_severity: info, warning or critical")
	}
	if c.Decimals < 0 || c.Decimals > 6 {
		return invalid("decimals: 0 to 6")
	}
	return nil
}

// SaveCharacteristic creates (id 0) or changes a characteristic. Changing
// the chart or the subgroup size drops the limits: they described another
// chart.
func (s *Store) SaveCharacteristic(ctx context.Context, org, id int, c *Characteristic) (*Characteristic, error) {
	if err := s.checkChar(ctx, org, c); err != nil {
		return nil, err
	}
	rules := make(pq.Int64Array, len(c.Rules))
	for i, r := range c.Rules {
		rules[i] = int64(r)
	}
	var err error
	if id == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO quality_characteristics (org_id, name, description, asset_id, chart, subgroup_size,
			sampling, tag_id, size_tag_id, interval_s, lsl, usl, target, unit, decimals, rules, alarm_severity, enabled, rule_set)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19) RETURNING id`,
			org, c.Name, c.Description, nullInt(c.AssetID), c.Chart, c.SubgroupSize, c.Sampling, nullInt(c.TagID),
			nullInt(c.SizeTagID), c.IntervalS, c.LSL, c.USL, c.Target, c.Unit, c.Decimals, rules, c.AlarmSeverity, c.Enabled,
			c.RuleSet).Scan(&id)
	} else {
		var res sql.Result
		res, err = s.DB.ExecContext(ctx, `UPDATE quality_characteristics SET name=$3, description=$4, asset_id=$5,
			limits = CASE WHEN chart <> $6 OR subgroup_size <> $7 THEN NULL ELSE limits END,
			chart=$6, subgroup_size=$7, sampling=$8, tag_id=$9, size_tag_id=$10, interval_s=$11, lsl=$12, usl=$13, target=$14,
			unit=$15, decimals=$16, rules=$17, alarm_severity=$18, enabled=$19, rule_set=$20, updated_at=NOW()
			WHERE id = $1 AND org_id = $2`, id, org, c.Name, c.Description, nullInt(c.AssetID), c.Chart, c.SubgroupSize,
			c.Sampling, nullInt(c.TagID), nullInt(c.SizeTagID), c.IntervalS, c.LSL, c.USL, c.Target, c.Unit, c.Decimals,
			rules, c.AlarmSeverity, c.Enabled, c.RuleSet)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if pqUnique(err) {
			return nil, invalid("a characteristic named %q exists already", c.Name)
		}
		return nil, err
	}
	s.kick()
	return s.GetCharacteristic(ctx, org, id)
}

// DeleteCharacteristic deletes a characteristic and its samples.
func (s *Store) DeleteCharacteristic(ctx context.Context, org, id int) error {
	c, err := s.GetCharacteristic(ctx, org, id)
	if err != nil {
		return err
	}
	if c.AlarmEventID != nil && c.TagID != nil && s.Hooks.SPCAlarm != nil {
		_, _ = s.Hooks.SPCAlarm(ctx, org, *c.TagID, false, *c.AlarmEventID, c.AlarmSeverity, "", 0, s.now())
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM quality_characteristics WHERE id = $1 AND org_id = $2`, id, org); err != nil {
		return err
	}
	s.kick()
	return nil
}

// Sample is one subgroup.
type Sample struct {
	ID         int64     `json:"id"`
	TakenAt    time.Time `json:"taken_at"`
	Values     []float64 `json:"values,omitempty"`
	SampleSize int       `json:"sample_size,omitempty"`
	Defects    float64   `json:"defects,omitempty"`
	OrderID    *int64    `json:"order_id,omitempty"`
	LotID      *int64    `json:"lot_id,omitempty"`
	Source     string    `json:"source"`
	By         string    `json:"by,omitempty"`
	Violations []int     `json:"violations"`
	Note       string    `json:"note,omitempty"`
	// Custom are the sample's custom fields (every value stored; a
	// handler keeps those the caller sees).
	Custom map[string]interface{} `json:"custom,omitempty"`
}

func (smp *Sample) subgroup() spc.Subgroup {
	return spc.Subgroup{Values: smp.Values, Size: float64(smp.SampleSize), Count: smp.Defects}
}

// SampleInput is a subgroup to record.
type SampleInput struct {
	Values     []float64  `json:"values"`
	SampleSize int        `json:"sample_size"`
	Defects    float64    `json:"defects"`
	TakenAt    *time.Time `json:"taken_at"`
	OrderID    *int64     `json:"order_id"`
	LotID      *int64     `json:"lot_id"`
	Note       string     `json:"note"`
	// Custom are the sample's custom fields; Actor who gives them (an
	// automatic sample gets the defaults).
	Custom map[string]interface{} `json:"custom"`
	Actor  customfields.Actor     `json:"-"`
	// Slot is an automatic sample's sampling slot (the taking time over the
	// interval): one sample per characteristic and slot is stored, whichever
	// core-api takes it first (high availability, several instances).
	Slot *int64 `json:"-"`
}

// ErrSlotTaken is an automatic sample whose slot another core-api already
// stored: nothing to do.
var ErrSlotTaken = errors.New("the sampling slot is taken")

// SampleSlot is the sampling slot of an automatic sample taken at a time:
// slots are aligned on the epoch, so every core-api agrees on them.
func SampleSlot(at time.Time, intervalS int) int64 {
	if intervalS <= 0 {
		return 0
	}
	return at.Unix() / int64(intervalS)
}

// SampleResult is a recorded subgroup with the rules it broke.
type SampleResult struct {
	Sample     Sample   `json:"sample"`
	Violations []int    `json:"violations"`
	Messages   []string `json:"messages,omitempty"`
	AlarmID    *int     `json:"alarm_event_id,omitempty"`
}

// AddSample records a subgroup and judges it against the limits: a broken
// rule raises the characteristic's alarm (ISA-18.2, through the alarm
// workflow); a subgroup that breaks none clears it.
func (s *Store) AddSample(ctx context.Context, org, id int, in *SampleInput, source, by string) (*SampleResult, error) {
	c, err := s.GetCharacteristic(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if err = checkSample(c, in); err != nil {
		return nil, err
	}
	if err = s.sampleRefs(ctx, org, c, in); err != nil {
		return nil, err
	}
	custom, err := s.cf().Check(ctx, org, customfields.QualitySample, customfields.Write{Actor: actorOr(in.Actor), Creating: true,
		Automatic: source == "auto", Input: in.Custom})
	if err != nil {
		return nil, err
	}
	at := s.now()
	if in.TakenAt != nil && !in.TakenAt.IsZero() {
		at = *in.TakenAt
	}
	vals := pq.Float64Array(in.Values)
	if vals == nil {
		vals = pq.Float64Array{}
	}
	var sid int64
	// An automatic sample carries its slot: the unique (characteristic,
	// slot) keeps the first and drops the others, so two core-api sampling
	// the same values store one subgroup per slot (and judge it once).
	if err = s.DB.QueryRowContext(ctx, `INSERT INTO quality_samples (org_id, characteristic_id, taken_at, vals, sample_size, defects,
		order_id, lot_id, source, by_user, note, slot, custom) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		ON CONFLICT (characteristic_id, slot) WHERE slot IS NOT NULL DO NOTHING RETURNING id`,
		org, id, at, vals, in.SampleSize, in.Defects, in.OrderID, in.LotID, source, by, in.Note, in.Slot, customfields.Encode(custom)).Scan(&sid); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrSlotTaken
		}
		return nil, err
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE quality_characteristics SET last_sampled_at = GREATEST(COALESCE(last_sampled_at, $2), $2) WHERE id = $1`, id, at)
	res := &SampleResult{Sample: Sample{ID: sid, TakenAt: at, Values: in.Values, SampleSize: in.SampleSize, Defects: in.Defects,
		OrderID: in.OrderID, LotID: in.LotID, Source: source, By: by, Note: in.Note, Violations: []int{}, Custom: custom}, Violations: []int{}}
	if s.Hooks.SampleRecorded != nil {
		defer func() { s.Hooks.SampleRecorded(ctx, org, c, res) }()
	}
	if c.Limits == nil {
		return res, nil
	}
	broken, value, ok, err := s.judge(ctx, org, c, sid, at)
	if err != nil || !ok {
		return res, err
	}
	res.Violations = broken
	res.Sample.Violations = broken
	if len(broken) > 0 {
		arr := make(pq.Int64Array, len(broken))
		for i, r := range broken {
			arr[i] = int64(r)
			res.Messages = append(res.Messages, fmt.Sprintf("rule %d: %s", r, spc.RuleNames[r]))
		}
		_, _ = s.DB.ExecContext(ctx, `UPDATE quality_samples SET violations = $2 WHERE id = $1`, sid, arr)
	}
	res.AlarmID = s.spcAlarm(ctx, org, c, broken, value, at)
	return res, nil
}

// sampleRefs checks the order and the lot a sample names (the machine's
// active order when it names none).
func (s *Store) sampleRefs(ctx context.Context, org int, c *Characteristic, in *SampleInput) error {
	if in.OrderID != nil {
		if _, err := s.GetOrder(ctx, org, *in.OrderID); err != nil {
			return invalid("order %d is not an order of this organization", *in.OrderID)
		}
	} else if c.AssetID != nil {
		if o, _ := s.ActiveOrderOn(ctx, org, *c.AssetID); o != nil {
			in.OrderID = &o.ID
		}
	}
	if in.LotID != nil {
		if _, err := s.GetLot(ctx, org, *in.LotID); err != nil {
			return invalid("lot %d is not a lot of this organization", *in.LotID)
		}
	}
	return nil
}

// judge applies the run rules to the subgroup sid among the recent ones and
// answers the rules it breaks and its plotted value (ok false when it is not
// among them).
func (s *Store) judge(ctx context.Context, org int, c *Characteristic, sid int64, at time.Time) ([]int, float64, bool, error) {
	recent, err := s.samples(ctx, org, c.ID, time.Time{}, at, 40)
	if err != nil {
		return nil, 0, false, err
	}
	subs := make([]spc.Subgroup, len(recent))
	idx := -1
	for i := range recent {
		subs[i] = recent[i].subgroup()
		if recent[i].ID == sid {
			idx = i
		}
	}
	if idx < 0 {
		return nil, 0, false, nil
	}
	pts := spc.Points(c.Limits, subs)
	z := make([]float64, len(pts))
	for i := range pts {
		z[i] = pts[i].Z
	}
	broken := spc.Check(z, c.Rules, c.RuleSet)[idx]
	// The dispersion chart out of its limits counts as rule 1 too.
	if p := pts[idx]; dispersionOut(&p, c.Limits) && !hasInt(broken, 1) && hasInt(c.Rules, 1) {
		broken = append([]int{1}, broken...)
	}
	if broken == nil {
		broken = []int{}
	}
	return broken, pts[idx].Value, true, nil
}

func dispersionOut(p *spc.Point, l *spc.Limits) bool {
	return p.Disp != nil && l.DispUCL > 0 && (*p.Disp > l.DispUCL || *p.Disp < l.DispLCL)
}

func hasInt(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

// spcAlarm raises or clears a characteristic's alarm after a subgroup.
func (s *Store) spcAlarm(ctx context.Context, org int, c *Characteristic, broken []int, value float64, at time.Time) *int {
	if c.TagID == nil || s.Hooks.SPCAlarm == nil {
		return nil
	}
	if len(broken) > 0 && c.AlarmEventID == nil {
		var parts []string
		for _, r := range broken {
			parts = append(parts, fmt.Sprintf("%s (regola %d)", spc.RuleNamesIt[r], r))
		}
		msg := fmt.Sprintf("SPC %s: fuori controllo statistico, %s", c.Name, strings.Join(parts, ", "))
		id, err := s.Hooks.SPCAlarm(ctx, org, *c.TagID, true, 0, c.AlarmSeverity, msg, value, at)
		if err != nil || id <= 0 {
			return nil
		}
		_, _ = s.DB.ExecContext(ctx, `UPDATE quality_characteristics SET alarm_event_id = $2 WHERE id = $1`, c.ID, id)
		return &id
	}
	if len(broken) == 0 && c.AlarmEventID != nil {
		_, _ = s.Hooks.SPCAlarm(ctx, org, *c.TagID, false, *c.AlarmEventID, c.AlarmSeverity,
			fmt.Sprintf("SPC %s: di nuovo in controllo statistico", c.Name), value, at)
		_, _ = s.DB.ExecContext(ctx, `UPDATE quality_characteristics SET alarm_event_id = NULL WHERE id = $1`, c.ID)
		return nil
	}
	return c.AlarmEventID
}

func checkSample(c *Characteristic, in *SampleInput) error {
	for _, v := range in.Values {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return invalid("values must be numbers")
		}
	}
	switch c.Chart {
	case spc.XbarR, spc.XbarS:
		if len(in.Values) != c.SubgroupSize {
			return invalid("a subgroup of %s has %d values", c.Name, c.SubgroupSize)
		}
	case spc.IMR:
		if len(in.Values) != 1 {
			return invalid("an individual is one value")
		}
	case spc.P, spc.NP:
		if in.SampleSize <= 0 {
			in.SampleSize = c.SubgroupSize
		}
		if in.SampleSize <= 0 {
			return invalid("sample_size: the units inspected")
		}
		if in.Defects < 0 || in.Defects > float64(in.SampleSize) {
			return invalid("defects: the defective units, 0 to sample_size")
		}
		in.Values = nil
	case spc.C:
		if in.Defects < 0 {
			return invalid("defects: zero or more")
		}
		in.Values = nil
	}
	if len(in.Note) > 500 {
		return invalid("note: at most 500 characters")
	}
	return nil
}

// samples reads a characteristic's subgroups in time order: in [from, to]
// (zero from: the beginning), the last limit of them.
func (s *Store) samples(ctx context.Context, org, id int, from, to time.Time, limit int) ([]Sample, error) {
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	var f interface{}
	if !from.IsZero() {
		f = from
	}
	var t interface{}
	if !to.IsZero() {
		t = to
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT * FROM (
		SELECT id, taken_at, vals, sample_size, defects, order_id, lot_id, source, by_user, violations, note, custom
		FROM quality_samples WHERE characteristic_id = $1 AND org_id = $2
		AND ($3::timestamptz IS NULL OR taken_at >= $3) AND ($4::timestamptz IS NULL OR taken_at <= $4)
		ORDER BY taken_at DESC, id DESC LIMIT $5) x ORDER BY taken_at, id`, id, org, f, t, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Sample{}
	for rows.Next() {
		var smp Sample
		var vals pq.Float64Array
		var viol pq.Int64Array
		var order, lot sql.NullInt64
		var custom []byte
		if err := rows.Scan(&smp.ID, &smp.TakenAt, &vals, &smp.SampleSize, &smp.Defects, &order, &lot, &smp.Source, &smp.By, &viol, &smp.Note, &custom); err != nil {
			return nil, err
		}
		smp.Custom = customfields.Decode(custom)
		smp.Values = vals
		if order.Valid {
			v := order.Int64
			smp.OrderID = &v
		}
		if lot.Valid {
			v := lot.Int64
			smp.LotID = &v
		}
		smp.Violations = []int{}
		for _, r := range viol {
			smp.Violations = append(smp.Violations, int(r))
		}
		out = append(out, smp)
	}
	return out, rows.Err()
}

// SetBaseline computes the control limits from the subgroups of a window
// and keeps them: the samples after it are judged against them.
func (s *Store) SetBaseline(ctx context.Context, org, id int, from, to time.Time) (*Characteristic, error) {
	c, err := s.GetCharacteristic(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if !to.After(from) {
		return nil, invalid("the baseline window needs from before to")
	}
	base, err := s.samples(ctx, org, id, from, to, 5000)
	if err != nil {
		return nil, err
	}
	subs := make([]spc.Subgroup, len(base))
	for i := range base {
		subs[i] = base[i].subgroup()
	}
	l, err := spc.Compute(c.Chart, c.SubgroupSize, subs)
	if err != nil {
		return nil, invalid("%v (%d subgroups in the window)", err, len(subs))
	}
	doc, _ := json.Marshal(l)
	if _, err := s.DB.ExecContext(ctx, `UPDATE quality_characteristics SET limits = $3, baseline_from = $4, baseline_to = $5, updated_at = NOW()
		WHERE id = $1 AND org_id = $2`, id, org, doc, from, to); err != nil {
		return nil, err
	}
	return s.GetCharacteristic(ctx, org, id)
}

// ChartPoint is one subgroup on the chart.
type ChartPoint struct {
	spc.Point
	SampleID   int64     `json:"sample_id"`
	TakenAt    time.Time `json:"taken_at"`
	Values     []float64 `json:"values,omitempty"`
	Violations []int     `json:"violations"`
	// Source, By and Note are who took the sample and why; Custom its
	// custom fields (those the caller sees).
	Source string                 `json:"source,omitempty"`
	By     string                 `json:"by,omitempty"`
	Note   string                 `json:"note,omitempty"`
	Custom map[string]interface{} `json:"custom,omitempty"`
}

// ChartData is a characteristic's control chart over a period.
type ChartData struct {
	Characteristic *Characteristic `json:"characteristic"`
	Limits         *spc.Limits     `json:"limits,omitempty"`
	// Trial: no baseline yet; the limits are computed from the points shown.
	Trial      bool            `json:"trial"`
	Points     []ChartPoint    `json:"points"`
	Capability *spc.Capability `json:"capability,omitempty"`
	RuleNames  map[int]string  `json:"rule_names"`
}

// Chart plots a characteristic over a period with its limits, the rules
// broken and the capability.
func (s *Store) Chart(ctx context.Context, org, id int, from, to time.Time, limit int) (*ChartData, error) {
	c, err := s.GetCharacteristic(ctx, org, id)
	if err != nil {
		return nil, err
	}
	smps, err := s.samples(ctx, org, id, from, to, limit)
	if err != nil {
		return nil, err
	}
	out := &ChartData{Characteristic: c, Limits: c.Limits, Points: []ChartPoint{}, RuleNames: spc.RuleNames}
	subs := make([]spc.Subgroup, len(smps))
	for i := range smps {
		subs[i] = smps[i].subgroup()
	}
	if out.Limits == nil && len(subs) >= 2 {
		if l, err := spc.Compute(c.Chart, c.SubgroupSize, subs); err == nil {
			out.Limits, out.Trial = &l, true
		}
	}
	if out.Limits == nil {
		return out, nil
	}
	pts := spc.Points(out.Limits, subs)
	z := make([]float64, len(pts))
	for i := range pts {
		z[i] = pts[i].Z
	}
	rules := spc.Check(z, c.Rules, c.RuleSet)
	var all []float64
	for i := range pts {
		v := rules[i]
		if v == nil {
			v = []int{}
		}
		out.Points = append(out.Points, ChartPoint{Point: pts[i], SampleID: smps[i].ID, TakenAt: smps[i].TakenAt,
			Values: smps[i].Values, Violations: v, Source: smps[i].Source, By: smps[i].By, Note: smps[i].Note, Custom: smps[i].Custom})
		all = append(all, smps[i].Values...)
	}
	if spc.Variables(c.Chart) && len(all) > 1 {
		cp := spc.CapabilityOf(all, out.Limits.SigmaWithin, c.LSL, c.USL)
		out.Capability = &cp
	}
	return out, nil
}
