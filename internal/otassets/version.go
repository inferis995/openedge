package otassets

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Versions as vendors write them: "V2.9.4", "4.5 SP2 HF1", "2.8.0.1",
// "FW 3.1", "V13 Update 2", "R21.11". A version is split into segments at
// every dot, space, dash, underscore and at every change between digits and
// letters; numbers compare as numbers, words as words, and a missing
// segment is lower than any present one (2.9 < 2.9.1). "SP", "HF", "Update",
// "Upd" and "Patch" are words like the others: V4.5 SP2 > V4.5 SP1 > V4.5.

type segment struct {
	num   int
	word  string
	isNum bool
}

// ParseVersion splits a version into segments ("" for nothing usable).
//
//nolint:gocyclo // one case per kind of character
func ParseVersion(s string) []segment {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.TrimPrefix(s, "firmware")
	s = strings.TrimPrefix(strings.TrimSpace(s), "fw")
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "v") && len(s) > 1 && unicode.IsDigit(rune(s[1])) {
		s = s[1:]
	}
	if strings.HasPrefix(s, "r") && len(s) > 1 && unicode.IsDigit(rune(s[1])) {
		s = s[1:]
	}
	var out []segment
	cur := strings.Builder{}
	curNum := false
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		t := cur.String()
		if curNum {
			n, err := strconv.Atoi(strings.TrimLeft(t, "0"))
			if err != nil {
				n = 0
			}
			out = append(out, segment{num: n, isNum: true})
		} else {
			out = append(out, segment{word: t})
		}
		cur.Reset()
	}
	for _, r := range s {
		switch {
		case unicode.IsDigit(r):
			if cur.Len() > 0 && !curNum {
				flush()
			}
			curNum = true
			cur.WriteRune(r)
		case unicode.IsLetter(r):
			if cur.Len() > 0 && curNum {
				flush()
			}
			curNum = false
			cur.WriteRune(r)
		default:
			flush()
		}
	}
	flush()
	// "v" before a number inside (e.g. "sp2 v3") is noise.
	clean := out[:0]
	for _, sg := range out {
		if !sg.isNum && (sg.word == "v" || sg.word == "version" || sg.word == "ver") {
			continue
		}
		clean = append(clean, sg)
	}
	return clean
}

// CompareVersions answers -1, 0 or 1. ok is false when either is not a
// version (no digit at all).
func CompareVersions(a, b string) (int, bool) {
	pa, pb := ParseVersion(a), ParseVersion(b)
	if !hasNumber(pa) || !hasNumber(pb) {
		return 0, false
	}
	for i := 0; i < len(pa) || i < len(pb); i++ {
		if i >= len(pa) {
			return -1, true
		}
		if i >= len(pb) {
			return 1, true
		}
		x, y := pa[i], pb[i]
		switch {
		case x.isNum && y.isNum:
			if x.num != y.num {
				return sign(x.num - y.num), true
			}
		case x.isNum != y.isNum:
			// 2.9.1 against 2.9 SP1: a number is a later release than a
			// service pack word of the same base.
			if x.isNum {
				return 1, true
			}
			return -1, true
		default:
			if x.word != y.word {
				if x.word < y.word {
					return -1, true
				}
				return 1, true
			}
		}
	}
	return 0, true
}

func hasNumber(p []segment) bool {
	for _, s := range p {
		if s.isNum {
			return true
		}
	}
	return false
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

// Constraint is one comparator and version of a range.
type Constraint struct {
	Op      string `json:"op"` // <, <=, >, >=, =, !=
	Version string `json:"version"`
}

// Range is a version range: All, or constraints read the way the "vers"
// specification reads them.
type Range struct {
	All         bool         `json:"all,omitempty"`
	Constraints []Constraint `json:"constraints,omitempty"`
	// Text is the range as the advisory wrote it.
	Text string `json:"text"`
}

var (
	reCmp     = regexp.MustCompile(`(<=|>=|!=|<|>|=)\s*(v?\d[0-9a-z._\-]*(?:\s+(?:sp|hf|update|upd|patch|sr)\s*\d+)*)`)
	reBetween = regexp.MustCompile(`(?i)\b(v?\d[\w.]*)\s*(?:-|to|bis|–)\s*(v?\d[\w.]*)\b`)
	reBefore  = regexp.MustCompile(`(?i)\b(?:before|prior to|older than|earlier than|below|versions? prior to)\s+(v?\d[\w. ]*?)\s*$`)
	reAfter   = regexp.MustCompile(`(?i)\b(v?\d[\w.]*)\s+(?:and later|or later|and above|and newer|or newer|\+)`)
	reAll     = regexp.MustCompile(`(?i)^\s*(all|all versions|any|\*|vers:all/\*)\s*$`)
)

// ParseRange reads a version range: "vers:generic/>=2.0|<3.2.1",
// "vers:intdot/<4.5", "<V3.2", "<= 2.9 SP1", "All versions < V3.0",
// "V2.0 - V2.5", "before V3.2", "V1.1 and later", "all versions". ok is
// false when nothing in it is a range (a single version: an exact one).
func ParseRange(s string) (Range, bool) {
	r := Range{Text: strings.TrimSpace(s)}
	t := strings.TrimSpace(s)
	if reAll.MatchString(t) {
		r.All = true
		return r, true
	}
	if strings.HasPrefix(strings.ToLower(t), "vers:") {
		rest := t[5:]
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			rest = rest[i+1:]
		}
		if strings.TrimSpace(rest) == "*" {
			r.All = true
			return r, true
		}
		for _, part := range strings.Split(rest, "|") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			op := "="
			for _, cand := range []string{"<=", ">=", "!=", "<", ">", "="} {
				if strings.HasPrefix(part, cand) {
					op = cand
					part = strings.TrimSpace(part[len(cand):])
					break
				}
			}
			r.Constraints = append(r.Constraints, Constraint{Op: op, Version: part})
		}
		return r, len(r.Constraints) > 0
	}
	low := strings.ToLower(t)
	low = strings.TrimSpace(strings.TrimPrefix(low, "all versions"))
	low = strings.TrimSpace(strings.TrimPrefix(low, "versions"))
	low = strings.TrimSpace(strings.TrimPrefix(low, "version"))
	if m := reBetween.FindStringSubmatch(low); m != nil && !strings.ContainsAny(low, "<>") {
		r.Constraints = []Constraint{{">=", m[1]}, {"<=", m[2]}}
		return r, true
	}
	if m := reBefore.FindStringSubmatch(low); m != nil {
		r.Constraints = []Constraint{{"<", strings.TrimSpace(m[1])}}
		return r, true
	}
	if m := reAfter.FindStringSubmatch(low); m != nil {
		r.Constraints = []Constraint{{">=", m[1]}}
		return r, true
	}
	for _, m := range reCmp.FindAllStringSubmatch(low, -1) {
		r.Constraints = append(r.Constraints, Constraint{Op: m[1], Version: strings.TrimSpace(m[2])})
	}
	return r, len(r.Constraints) > 0
}

// Contains reports whether a version is in the range; ok is false when
// the version cannot be compared with the range's.
//
// The constraints are read as the "vers" specification reads them: an
// equal or a not-equal decides on its own; the others, sorted by version,
// make intervals — a first "<" or "<=", a last ">" or ">=", and each ">"
// or ">=" followed by a "<" or "<=".
//
//nolint:gocyclo // the vers algorithm, case by case
func (r *Range) Contains(v string) (bool, bool) {
	if r.All {
		return true, true
	}
	if !hasNumber(ParseVersion(v)) {
		return false, false
	}
	var rest []Constraint
	for _, c := range r.Constraints {
		cmp, ok := CompareVersions(v, c.Version)
		if !ok {
			return false, false
		}
		switch c.Op {
		case "=":
			if cmp == 0 {
				return true, true
			}
		case "!=":
			if cmp == 0 {
				return false, true
			}
		default:
			rest = append(rest, c)
		}
	}
	if len(rest) == 0 {
		return false, true
	}
	sortConstraints(rest)
	sat := func(c Constraint) bool {
		cmp, _ := CompareVersions(v, c.Version)
		switch c.Op {
		case "<":
			return cmp < 0
		case "<=":
			return cmp <= 0
		case ">":
			return cmp > 0
		case ">=":
			return cmp >= 0
		}
		return false
	}
	isLess := func(op string) bool { return op == "<" || op == "<=" }
	if len(rest) == 1 {
		return sat(rest[0]), true
	}
	if isLess(rest[0].Op) && sat(rest[0]) {
		return true, true
	}
	if last := rest[len(rest)-1]; !isLess(last.Op) && sat(last) {
		return true, true
	}
	for i := 0; i+1 < len(rest); i++ {
		a, b := rest[i], rest[i+1]
		if !isLess(a.Op) && isLess(b.Op) && sat(a) && sat(b) {
			return true, true
		}
	}
	return false, true
}

func sortConstraints(cs []Constraint) {
	for i := 1; i < len(cs); i++ {
		for j := i; j > 0; j-- {
			if c, _ := CompareVersions(cs[j].Version, cs[j-1].Version); c < 0 {
				cs[j], cs[j-1] = cs[j-1], cs[j]
			} else {
				break
			}
		}
	}
}
