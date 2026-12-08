package assessment

import (
	"encoding/json"
	"strings"
	"testing"
)

func ptr(i int) *int { return &i }

// A small framework: two domains, weights 4 and 1 / 2.
func miniFramework() *Framework {
	q := func(id, dom string, w int, ans, effort string) Question {
		return Question{ID: id, Domain: dom, Weight: w, Answer: ans, Effort: effort, Cost: ClassLow,
			Text: Text{It: id, En: id}, Remediation: Text{It: "fix " + id, En: "fix " + id}}
	}
	return &Framework{Key: "mini", Version: "2026.1", Name: Text{It: "Mini", En: "Mini"},
		Domains: []Domain{{Key: "a", Name: Text{It: "A", En: "A"}}, {Key: "b", Name: Text{It: "B", En: "B"}}},
		Questions: []Question{
			q("A1", "a", 4, AnswerYNP, ClassLow), q("A2", "a", 1, AnswerYNP, ClassHigh),
			q("B1", "b", 2, AnswerMaturity, ClassMedium), q("B2", "b", 2, AnswerYNP, ClassLow),
		}}
}

func ans(fw, id string, zone int64, v string, m *int) *Answer {
	return &Answer{Framework: fw, QuestionID: id, ZoneID: zone, Value: v, Maturity: m}
}

func amap(as ...*Answer) map[string]*Answer {
	out := map[string]*Answer{}
	for _, a := range as {
		out[a.Key()] = a
	}
	return out
}

//nolint:gocyclo // one check per formula
func TestScoreFormulas(t *testing.T) {
	f := miniFramework()
	r := Score([]*Framework{f}, nil, amap(
		ans("mini", "A1", 0, ValuePartial, nil), // 4 × 0.5
		ans("mini", "A2", 0, ValueNo, nil),      // 1 × 0
		ans("mini", "B1", 0, ValueYes, ptr(3)),  // maturity question: 3/5
		ans("mini", "B2", 0, ValueNA, nil),      // left out
	))
	fs := r.Frameworks[0]
	// Domain a: (4·0.5 + 1·0) / 5 = 40 %; maturity (4·2.5 + 1·0)/5 = 2.
	if c := *fs.Domains[0].Compliance; c != 40 {
		t.Errorf("domain a compliance %v, want 40", c)
	}
	if m := *fs.Domains[0].Maturity; m != 2 {
		t.Errorf("domain a maturity %v, want 2", m)
	}
	// Domain b: B1 only (B2 not applicable): 60 %, maturity 3.
	if c := *fs.Domains[1].Compliance; c != 60 || *fs.Domains[1].Maturity != 3 || fs.Domains[1].NA != 1 {
		t.Errorf("domain b %+v", fs.Domains[1].Tally)
	}
	// Overall: (2 + 0 + 2·0.6) / 7 = 45.7 %.
	if c := *r.Overall.Compliance; c != 45.7 {
		t.Errorf("overall %v, want 45.7", c)
	}
	if r.Overall.Coverage != 100 || r.Unanswered != 0 {
		t.Errorf("coverage %v unanswered %d", r.Overall.Coverage, r.Unanswered)
	}
	// Gaps by risk = weight × gap: A1 4×0.5=2, B1 2×0.4=0.8, A2 1×1=1.
	var ids []string
	for _, g := range r.Gaps {
		ids = append(ids, g.QuestionID)
	}
	if strings.Join(ids, ",") != "A1,A2,B1" {
		t.Errorf("gap order %v", ids)
	}
	if r.Gaps[0].Risk != 2 || r.Gaps[0].Level != "medium" || r.Gaps[0].Horizon != HorizonQuickWin || r.Gaps[0].EffortDays != 1 {
		t.Errorf("first gap %+v", r.Gaps[0])
	}
	if r.Gaps[1].Horizon != Horizon12Months || r.Gaps[1].EffortDays != 25 {
		t.Errorf("A2 %+v", r.Gaps[1])
	}
	if r.Roadmap[0].Gaps != 1 || r.Roadmap[1].Gaps != 1 || r.Roadmap[2].Gaps != 1 || r.EffortDays != 1+25+3.2 {
		t.Errorf("roadmap %+v effort %v", r.Roadmap, r.EffortDays)
	}
}

func TestScoreUnansweredAndSkipped(t *testing.T) {
	f := miniFramework()
	a := ans("mini", "A1", 0, ValueYes, nil)
	s := ans("mini", "A2", 0, ValueNo, nil)
	s.Skipped = true
	m := ans("mini", "B1", 0, ValueYes, nil) // maturity question without a level
	r := Score([]*Framework{f}, nil, amap(a, s, m))
	if *r.Overall.Compliance != 100 || r.Overall.Answered != 1 || r.Unanswered != 3 || len(r.Gaps) != 0 {
		t.Errorf("%+v unanswered %d gaps %d", r.Overall, r.Unanswered, len(r.Gaps))
	}
	if r.Overall.Coverage != 25 {
		t.Errorf("coverage %v", r.Overall.Coverage)
	}
	empty := Score([]*Framework{f}, nil, nil)
	if empty.Overall.Compliance != nil || empty.Frameworks[0].Domains[0].Compliance != nil {
		t.Error("no answer must give no figure, not 0 %")
	}
}

// SL-A per FR and zone: the highest level whose requirements up to it are
// all met, capped at the target.
func TestSecurityLevelAchieved(t *testing.T) {
	iec, ok := Get("iec62443_3_3")
	if !ok {
		t.Fatal("no IEC catalog")
	}
	zones := []Zone{{ID: 1, Name: "Cella robot", SLT: 2}, {ID: 2, Name: "Rete controllo", SLT: 3}}
	answers := map[string]*Answer{}
	// Zone 1: everything yes → SL-A = SL-T = 2 for every FR.
	// Zone 2: everything yes, except SR 5.1 RE 2 (SL 3) partial and SR 1.1 (SL 1) no.
	for _, it := range Items([]*Framework{iec}, zones) {
		v := ValueYes
		if it.Zone.ID == 2 && it.Q.ID == "SR5.1-RE2" {
			v = ValuePartial
		}
		if it.Zone.ID == 2 && it.Q.ID == "SR1.1" {
			v = ValueNo
		}
		a := ans(iec.Key, it.Q.ID, it.Zone.ID, v, nil)
		answers[a.Key()] = a
	}
	r := Score([]*Framework{iec}, zones, answers)
	fs := r.Frameworks[0]
	if len(fs.Zones) != 2 {
		t.Fatalf("zones %d", len(fs.Zones))
	}
	lvl := func(z int, fr string) int {
		for _, l := range fs.Zones[z].FRs {
			if l.FR == fr {
				return l.SLA
			}
		}
		return -1
	}
	for _, fr := range []string{"FR1", "FR2", "FR3", "FR4", "FR5", "FR6", "FR7"} {
		if lvl(0, fr) != 2 {
			t.Errorf("zone 1 %s SL-A %d, want 2", fr, lvl(0, fr))
		}
	}
	if lvl(1, "FR1") != 0 || lvl(1, "FR5") != 2 || lvl(1, "FR3") != 3 {
		t.Errorf("zone 2 FR1 %d (want 0) FR5 %d (want 2) FR3 %d (want 3)", lvl(1, "FR1"), lvl(1, "FR5"), lvl(1, "FR3"))
	}
	// Zone 1 asks only SL ≤ 2: fewer questions than zone 2.
	if fs.Zones[0].Applicable >= fs.Zones[1].Applicable {
		t.Errorf("SL-T 2 zone has %d questions, SL-T 3 zone %d", fs.Zones[0].Applicable, fs.Zones[1].Applicable)
	}
	for _, g := range r.Gaps {
		if g.Zone != "Rete controllo" {
			t.Errorf("gap in the wrong zone: %+v", g)
		}
	}
	if len(r.Gaps) != 2 || r.Gaps[0].QuestionID != "SR1.1" {
		t.Errorf("gaps %+v", r.Gaps)
	}
}

func TestCompare(t *testing.T) {
	f := miniFramework()
	prevA := amap(ans("mini", "A1", 0, ValueNo, nil), ans("mini", "A2", 0, ValueYes, nil))
	curA := amap(ans("mini", "A1", 0, ValueYes, nil), ans("mini", "A2", 0, ValuePartial, nil))
	prev := Score([]*Framework{f}, nil, prevA)
	cur := Score([]*Framework{f}, nil, curA)
	d := Compare(prev, cur, Views([]*Framework{f}, nil, prevA), Views([]*Framework{f}, nil, curA))
	if *d.Before != 20 || *d.After != 90 || *d.Change != 70 {
		t.Errorf("overall %v → %v (%v)", *d.Before, *d.After, *d.Change)
	}
	if len(d.Improved) != 1 || d.Improved[0].QuestionID != "A1" || len(d.Worsened) != 1 || d.Worsened[0].Change != -0.5 {
		t.Errorf("improved %+v worsened %+v", d.Improved, d.Worsened)
	}
	if d.GapsBefore != 1 || d.GapsAfter != 1 {
		t.Errorf("gaps %d → %d", d.GapsBefore, d.GapsAfter)
	}
}

func TestSnapshotHashChain(t *testing.T) {
	f := miniFramework()
	mk := func(id int64, prev string, value string) StoredSnapshot {
		c := &SnapshotContent{OrgID: 1, AssessmentID: id, Number: "ASM", Answers: []Answer{
			*ans("mini", "B2", 0, value, nil), *ans("mini", "A1", 0, ValueYes, nil)},
			Frameworks: []FrameworkRef{{Key: f.Key, Version: f.Version, SHA256: CatalogHash(f)}}, PrevHash: prev}
		raw, err := c.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		return StoredSnapshot{ID: id, AssessmentID: id, Content: raw, PrevHash: prev, Hash: HashOf(prev, raw)}
	}
	s1 := mk(1, GenesisHash, ValueNo)
	s2 := mk(2, s1.Hash, ValueYes)
	if b := VerifyChain([]StoredSnapshot{s1, s2}); b != nil {
		t.Fatalf("a good chain breaks: %+v", b)
	}
	// The same content gives the same bytes and hash, whatever the order
	// the answers came in.
	again := mk(1, GenesisHash, ValueNo)
	if again.Hash != s1.Hash || len(s1.Hash) != 64 {
		t.Error("the hash is not deterministic")
	}
	var parsed SnapshotContent
	_ = json.Unmarshal(s1.Content, &parsed)
	if parsed.Answers[0].QuestionID != "A1" || parsed.Format != SnapshotFormat {
		t.Errorf("canonical order/format: %+v", parsed.Answers)
	}
	// An answer changed in the stored bytes.
	bad := s2
	bad.Content = []byte(strings.Replace(string(s2.Content), `"value":"yes"`, `"value":"no"`, 1))
	if b := VerifyChain([]StoredSnapshot{s1, bad}); b == nil || b.Kind != "hash_mismatch" || b.SnapshotID != 2 {
		t.Errorf("tampered content: %+v", b)
	}
	// A snapshot removed from the middle.
	s3 := mk(3, s2.Hash, ValueNA)
	if b := VerifyChain([]StoredSnapshot{s1, s3}); b == nil || b.Kind != "link_mismatch" || b.SnapshotID != 3 {
		t.Errorf("removed snapshot: %+v", b)
	}
	// Re-hashed after the change, but the next link still names the old hash.
	rehashed := bad
	rehashed.Hash = HashOf(bad.PrevHash, bad.Content)
	if b := VerifyChain([]StoredSnapshot{s1, rehashed, s3}); b == nil || b.SnapshotID != 3 {
		t.Errorf("re-hashed snapshot: %+v", b)
	}
}
