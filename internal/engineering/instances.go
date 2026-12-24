package engineering

import (
	"sort"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagsheet"
)

// Instance is one equipment instance to make from a template: a row of the
// instance sheet, or one step of a range.
type Instance struct {
	Line        int               `json:"line"`
	N           int               `json:"n"`
	Name        string            `json:"name"`
	Gateway     string            `json:"gateway,omitempty"` // id or name
	Site        string            `json:"site,omitempty"`
	Area        string            `json:"area,omitempty"` // id or name
	LineName    string            `json:"line_name,omitempty"`
	Description string            `json:"description,omitempty"`
	Vars        map[string]string `json:"vars,omitempty"`
}

// The columns of an instance sheet that are not variables, with the names
// people give them.
var reserved = map[string][]string{
	"name":        {"name", "nome", "instance", "istanza", "equipment", "apparecchiatura", "unit", "unita"},
	"gateway":     {"gateway", "gw"},
	"site":        {"site", "sito", "edificio", "building"},
	"area":        {"area", "zona", "piano", "floor"},
	"line":        {"line", "linea"},
	"description": {"description", "descrizione", "desc"},
}

// fold lower-cases a title and drops accents; spaces, dots and hyphens become
// underscores, so a column "Device ID" is the variable {device_id}.
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(strings.TrimSpace(s))) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case r == ' ' || r == '-' || r == '.' || r == '/':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func reservedField(title string) string {
	k := fold(title)
	for f, names := range reserved {
		for _, n := range names {
			if k == n {
				return f
			}
		}
	}
	return ""
}

// ParseInstances reads an instance sheet: a header row naming the columns
// (name is required; gateway, site, area, line and description are optional;
// every other column is a variable the template's patterns can use), then one
// row per instance.
func ParseInstances(data []byte) ([]Instance, []Problem) {
	records, err := tagsheet.ReadRecords(data)
	if err != nil {
		return nil, []Problem{{Code: "unreadable_file", Value: err.Error()}}
	}
	head := -1
	for i, r := range records {
		if !blankRecord(r) {
			head = i
			break
		}
	}
	if head < 0 {
		return nil, []Problem{{Code: "no_rows"}}
	}
	cols, hasName, problems := instanceColumns(records[head], head+1)
	if !hasName {
		problems = append(problems, Problem{Field: "name", Code: "missing_column"})
		return nil, problems
	}
	var out []Instance
	for i := head + 1; i < len(records); i++ {
		rec := records[i]
		if blankRecord(rec) {
			continue
		}
		if len(out) >= MaxInstances {
			problems = append(problems, Problem{Line: i + 1, Code: "too_many_rows", Value: strconv.Itoa(MaxInstances)})
			break
		}
		in := Instance{Line: i + 1, N: len(out) + 1, Vars: map[string]string{}}
		for j, c := range cols {
			if c != "" && j < len(rec) {
				in.set(c, strings.TrimSpace(rec[j]))
			}
		}
		out = append(out, in)
	}
	if len(out) == 0 && len(problems) == 0 {
		problems = append(problems, Problem{Code: "no_rows"})
	}
	return out, problems
}

// instanceColumns reads the header: "@field" for a reserved column, the
// variable's name for the others, "" for a column to ignore.
func instanceColumns(header []string, line int) ([]string, bool, []Problem) {
	cols := make([]string, len(header))
	hasName := false
	var problems []Problem
	seen := map[string]bool{}
	for j, title := range header {
		if f := reservedField(title); f != "" {
			cols[j] = "@" + f
			hasName = hasName || f == "name"
			continue
		}
		k := fold(title)
		switch {
		case k == "":
		case !varRe.MatchString(k):
			problems = append(problems, Problem{Line: line, Field: title, Code: "bad_column"})
		case seen[k]:
			problems = append(problems, Problem{Line: line, Field: title, Code: "duplicate_column"})
		default:
			seen[k] = true
			cols[j] = k
		}
	}
	return cols, hasName, problems
}

func (in *Instance) set(col, v string) {
	switch col {
	case "@name":
		in.Name = v
	case "@gateway":
		in.Gateway = v
	case "@site":
		in.Site = v
	case "@area":
		in.Area = v
	case "@line":
		in.LineName = v
	case "@description":
		in.Description = v
	default:
		in.Vars[col] = v
	}
}

func blankRecord(r []string) bool {
	for _, c := range r {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// Range makes instances from a counter: n from From to To by Step, the name
// and each variable a pattern of n ("AHU{n:03}", "{n+1000}").
type Range struct {
	From    int               `json:"from"`
	To      int               `json:"to"`
	Step    int               `json:"step,omitempty"`
	Name    string            `json:"name"`
	Vars    map[string]string `json:"vars,omitempty"`
	Gateway string            `json:"gateway,omitempty"`
	Area    string            `json:"area,omitempty"`
	Line    string            `json:"line,omitempty"`
}

// Instances expands the range.
func (r *Range) Instances() ([]Instance, []Problem) {
	step := r.Step
	if step == 0 {
		step = 1
	}
	if step < 0 || r.To < r.From {
		return nil, []Problem{{Field: "range", Code: "bad_range"}}
	}
	if (r.To-r.From)/step+1 > MaxInstances {
		return nil, []Problem{{Field: "range", Code: "too_many_rows", Value: strconv.Itoa(MaxInstances)}}
	}
	if strings.TrimSpace(r.Name) == "" {
		return nil, []Problem{{Field: "name", Code: "required"}}
	}
	var out []Instance
	var problems []Problem
	keys := make([]string, 0, len(r.Vars))
	for k := range r.Vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for n := r.From; n <= r.To; n += step {
		base := map[string]string{"n": strconv.Itoa(n)}
		in := Instance{Line: len(out) + 1, N: n, Gateway: r.Gateway, Area: r.Area, Vars: map[string]string{}}
		var err error
		if in.Name, err = Expand(r.Name, base); err != nil {
			problems = append(problems, Problem{Line: in.Line, Field: "name", Code: errCode(err), Value: err.Error()})
		}
		if r.Line != "" {
			if in.LineName, err = Expand(r.Line, base); err != nil {
				problems = append(problems, Problem{Line: in.Line, Field: "line", Code: errCode(err), Value: err.Error()})
			}
		}
		for _, k := range keys {
			v, verr := Expand(r.Vars[k], base)
			if verr != nil {
				problems = append(problems, Problem{Line: in.Line, Field: k, Code: errCode(verr), Value: verr.Error()})
			}
			in.Vars[fold(k)] = v
		}
		out = append(out, in)
	}
	return out, problems
}

func errCode(err error) string {
	if e, ok := err.(*ExpandError); ok {
		return e.Code
	}
	return "bad_placeholder"
}

// Defaults apply to instances that do not say.
type Defaults struct {
	GatewayID int `json:"gateway_id,omitempty"`
	AreaID    int `json:"area_id,omitempty"`
}

// resolve finds a gateway or an area by id or by name (case-insensitive),
// within a site when the instance names one; the code says why not.
func resolve[T any](m map[int]*T, ref, site, kind string, names func(*T) (string, string)) (*T, string) {
	ref = strings.TrimSpace(ref)
	if id, err := strconv.Atoi(ref); err == nil {
		if x := m[id]; x != nil {
			return x, ""
		}
		return nil, "unknown_" + kind
	}
	var found *T
	for _, x := range m {
		name, siteName := names(x)
		if !strings.EqualFold(name, ref) || (site != "" && !strings.EqualFold(siteName, site)) {
			continue
		}
		if found != nil {
			return nil, "ambiguous_" + kind
		}
		found = x
	}
	if found == nil {
		return nil, "unknown_" + kind
	}
	return found, ""
}

func (s *Snapshot) resolveGateway(ref, site string) (*Gateway, string) {
	return resolve(s.Gateways, ref, site, "gateway", func(g *Gateway) (string, string) { return g.Name, g.SiteName })
}

func (s *Snapshot) resolveArea(ref, site string) (*Area, string) {
	return resolve(s.Areas, ref, site, "area", func(a *Area) (string, string) { return a.Name, a.SiteName })
}

// Build makes the desired state of a template instantiated on instances.
func Build(t *Template, instances []Instance, snap *Snapshot, def Defaults) *Desired {
	d := &Desired{Source: "template", Template: t.Key}
	for i := range instances {
		in := &instances[i]
		vars := map[string]string{}
		for k, v := range in.Vars {
			vars[k] = v
		}
		vars["name"] = in.Name
		vars["n"] = strconv.Itoa(in.N)
		m := Machine{Line: in.Line, Type: t.Equipment, Template: t.Key, Description: in.Description, Vars: in.Vars, Haystack: nil}
		mprob := func(field, code, value string) {
			m.Problems = append(m.Problems, Problem{Line: in.Line, Field: field, Code: code, Value: value})
		}
		if strings.TrimSpace(in.Name) == "" {
			mprob("name", "required", "")
		}
		name, err := Expand(t.MachineName, vars)
		if err != nil {
			mprob("name", errCode(err), err.Error())
		}
		m.Name = name
		if t.Line != "" || in.LineName != "" {
			m.LineName = in.LineName
			if m.LineName == "" {
				if m.LineName, err = Expand(t.Line, vars); err != nil {
					mprob("line", errCode(err), err.Error())
				}
			}
		}
		gw := snap.place(t, in, def, &m, mprob)
		d.Machines = append(d.Machines, m)
		mi := len(d.Machines) - 1
		gwID := 0
		if gw != nil {
			gwID = gw.ID
		}
		for j := range t.Points {
			if dp, keep := instancePoint(&t.Points[j], vars, in.Line, mi, gwID); keep {
				d.Points = append(d.Points, dp)
			}
		}
	}
	return d
}

// place finds an instance's gateway (the row's, else the default) and area
// (the row's, else the default, else the gateway's).
func (s *Snapshot) place(t *Template, in *Instance, def Defaults, m *Machine, mprob func(field, code, value string)) *Gateway {
	var gw *Gateway
	switch {
	case in.Gateway != "":
		var code string
		if gw, code = s.resolveGateway(in.Gateway, in.Site); code != "" {
			mprob("gateway", code, in.Gateway)
		}
	case def.GatewayID != 0:
		if gw = s.Gateways[def.GatewayID]; gw == nil {
			mprob("gateway", "unknown_gateway", strconv.Itoa(def.GatewayID))
		}
	default:
		mprob("gateway", "required", "")
	}
	if gw != nil && t.Protocol != "" && !strings.EqualFold(gw.Driver, t.Protocol) {
		mprob("gateway", "protocol_mismatch", gw.Driver+" ≠ "+t.Protocol)
	}
	switch {
	case in.Area != "":
		a, code := s.resolveArea(in.Area, in.Site)
		if code != "" {
			mprob("area", code, in.Area)
		} else {
			m.AreaID = a.ID
		}
	case def.AreaID != 0:
		m.AreaID = def.AreaID
	case gw != nil:
		m.AreaID = gw.AreaID
	}
	return gw
}

// instancePoint expands one point of a template for one instance; keep is
// false for an optional point whose variables the instance leaves empty.
func instancePoint(p *Point, vars map[string]string, line, machine, gw int) (DPoint, bool) {
	dp := DPoint{Line: line, Machine: machine, Role: p.Role, GatewayID: gw, Writable: p.Writable,
		Alarms: p.Alarms, States: p.States, Haystack: p.Haystack}
	prob := func(field, code, value string) {
		dp.Problems = append(dp.Problems, Problem{Line: line, Field: field, Code: code, Value: value})
	}
	for _, pat := range []string{p.Name, p.Address, p.JSONPath} {
		for _, v := range Placeholders(pat) {
			if strings.TrimSpace(vars[v]) == "" {
				if p.Optional {
					return dp, false
				}
				prob(p.Role, "missing_value", v)
			}
		}
	}
	r := tagsheet.Row{Line: line, DataType: p.DataType}
	var err error
	if r.Alias, err = Expand(p.Name, vars); err != nil {
		prob("alias", errCode(err), err.Error())
	}
	if r.Address, err = Expand(p.Address, vars); err != nil {
		prob("address", errCode(err), err.Error())
	}
	if p.JSONPath != "" {
		jp, jerr := Expand(p.JSONPath, vars)
		if jerr != nil {
			prob("json_path", errCode(jerr), jerr.Error())
		}
		r.JSONPath = &jp
	}
	hist := true
	if p.Historize != nil {
		hist = *p.Historize
	}
	r.Historize = &hist
	db := p.Deadband
	r.Deadband = &db
	r.MinIntervalMs = p.MinIntervalMs
	r.MaxIntervalS = models.OptionalInt{Set: p.MaxIntervalS != nil, Value: p.MaxIntervalS}
	if p.HistorizeMode != "" {
		mode := p.HistorizeMode
		r.Mode = &mode
	}
	if p.TrendLine != "" {
		line := p.TrendLine
		r.TrendLine = &line
	}
	unit := p.Unit
	r.Unit = &unit
	if p.Decimals != nil {
		dec := *p.Decimals
		r.Decimals = &dec
	}
	scaling := p.Scaling != nil
	r.Scaling = &scaling
	if p.Scaling != nil {
		s := *p.Scaling
		r.RawMin, r.RawMax, r.EuMin, r.EuMax = &s.RawMin, &s.RawMax, &s.EuMin, &s.EuMax
		clamp := true
		if s.Clamp != nil {
			clamp = *s.Clamp
		}
		r.Clamp = &clamp
	}
	dp.Row = r
	return dp, true
}

// MissingVariables lists the variables a template needs that no instance
// gives.
func MissingVariables(t *Template, instances []Instance) []string {
	have := map[string]bool{}
	for i := range instances {
		for k := range instances[i].Vars {
			have[k] = true
		}
	}
	var out []string
	for _, v := range t.Variables() {
		if !have[v] {
			out = append(out, v)
		}
	}
	return out
}
