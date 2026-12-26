package engineering

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/equipment"
	"github.com/ralph/industrial-edge-middleware/internal/tagsheet"
)

// BACnet EDE (Engineering Data Exchange, the B.I.G.-EU format): the point
// list a BACnet integrator hands over, in a main CSV file plus a state-texts
// file and, sometimes, a units file. Separators are ";" or ",", the
// columns are the standard ones, the header line is a comment starting with
// "# keyname". Files are often Windows-1252: read as such when they are not
// valid UTF-8.

// EDEObject is one row of the main file.
type EDEObject struct {
	Line        int      `json:"line"`
	Key         string   `json:"keyname"`
	Device      uint32   `json:"device"`
	Name        string   `json:"object_name"`
	Type        uint16   `json:"object_type"`
	Instance    uint32   `json:"object_instance"`
	Description string   `json:"description,omitempty"`
	Default     *float64 `json:"present_value_default,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	Settable    bool     `json:"settable,omitempty"`
	COV         bool     `json:"cov,omitempty"`
	HiLimit     *float64 `json:"hi_limit,omitempty"`
	LowLimit    *float64 `json:"low_limit,omitempty"`
	StateRef    int      `json:"state_text_reference,omitempty"`
	UnitCode    *int     `json:"unit_code,omitempty"`
	Vendor      string   `json:"vendor_specific_address,omitempty"`
}

// EDE is an EDE export.
type EDE struct {
	Project    string           `json:"project,omitempty"`
	Objects    []EDEObject      `json:"objects"`
	StateTexts map[int][]string `json:"state_texts,omitempty"`
	Units      map[int]string   `json:"units,omitempty"`
}

// The standard columns, in the standard order (used when a file has no
// header line).
var edeColumns = []string{
	"keyname", "device obj.-instance", "object-name", "object-type", "object-instance",
	"description", "present-value-default", "min-present-value", "max-present-value",
	"settable", "supports cov", "hi-limit", "low-limit", "state-text-reference",
	"unit-code", "vendor-specific-address", "notification-class",
}

func edeKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(s), "#")))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// edeAliases map a folded header to its standard column.
var edeAliases = func() map[string]string {
	m := map[string]string{}
	for _, c := range edeColumns {
		m[edeKey(c)] = c
	}
	m["deviceobjinstance"] = "device obj.-instance"
	m["deviceinstance"] = "device obj.-instance"
	m["deviceobjectinstance"] = "device obj.-instance"
	m["supportscov"] = "supports cov"
	m["cov"] = "supports cov"
	m["unitcode"] = "unit-code"
	m["unit"] = "unit-code"
	m["statetextreference"] = "state-text-reference"
	m["statetextref"] = "state-text-reference"
	return m
}()

// toUTF8 reads a file as UTF-8, or as Windows-1252 (Latin-1 for what
// matters: "°") when it is not valid UTF-8.
func toUTF8(data []byte) string {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if utf8.Valid(data) {
		return string(data)
	}
	var b strings.Builder
	for _, c := range data {
		b.WriteRune(rune(c))
	}
	return b.String()
}

// csvRecords splits a file on the separator that splits its lines most: ";"
// or "," (or a tab).
func csvRecords(text string) ([][]string, error) {
	best, sep := -1, ';'
	lines := strings.Split(text, "\n")
	for _, c := range []rune{';', ',', '\t'} {
		n := 0
		for i, l := range lines {
			if i > 40 {
				break
			}
			if strings.HasPrefix(strings.TrimSpace(l), "#") && !strings.Contains(strings.ToLower(l), "keyname") &&
				!strings.Contains(strings.ToLower(l), "reference") && !strings.Contains(strings.ToLower(l), "unit") {
				continue
			}
			n += strings.Count(l, string(c))
		}
		if n > best {
			best, sep = n, c
		}
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = sep
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	var out [][]string
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		line, _ := r.FieldPos(0)
		for len(out) < line-1 {
			out = append(out, nil)
		}
		out = append(out, rec)
	}
	return out, nil
}

// ParseEDE reads an EDE export: the main file and, optionally, the state
// texts and the units. Problems are per line of the main file.
func ParseEDE(main, states, units []byte) (*EDE, []Problem) {
	e := &EDE{StateTexts: map[int][]string{}, Units: map[int]string{}}
	var problems []Problem
	recs, err := csvRecords(toUTF8(main))
	if err != nil {
		return nil, []Problem{{Code: "unreadable_file", Value: err.Error()}}
	}
	problems = append(problems, e.readMain(recs)...)
	if len(e.Objects) == 0 && len(problems) == 0 {
		problems = append(problems, Problem{Code: "no_rows"})
	}
	if len(states) > 0 {
		if err := e.readStateTexts(states); err != nil {
			problems = append(problems, Problem{Field: "state_texts", Code: "unreadable_file", Value: err.Error()})
		}
	}
	if len(units) > 0 {
		if err := e.readUnits(units); err != nil {
			problems = append(problems, Problem{Field: "units", Code: "unreadable_file", Value: err.Error()})
		}
	}
	for i := range e.Objects {
		o := &e.Objects[i]
		if o.StateRef > 0 && len(states) > 0 && e.StateTexts[o.StateRef] == nil {
			problems = append(problems, Problem{Line: o.Line, Field: "state-text-reference", Code: "unknown_state_text", Value: strconv.Itoa(o.StateRef)})
		}
	}
	return e, problems
}

// readMain reads the main file's records: the project name, the header
// line (when there is one), then one object per row.
func (e *EDE) readMain(recs [][]string) []Problem {
	var problems []Problem
	cols := map[string]int{}
	for i, c := range edeColumns {
		cols[c] = i // the standard order until a header says otherwise
	}
	for i, rec := range recs {
		if blankRecord(rec) {
			continue
		}
		first := strings.TrimSpace(rec[0])
		switch {
		case strings.EqualFold(first, "PROJECT_NAME") && len(rec) > 1:
			e.Project = strings.TrimSpace(rec[1])
		case edeKey(first) == "keyname":
			cols = edeHeader(rec)
		case strings.HasPrefix(first, "#") || isEDEMeta(first):
		default:
			o, prob := edeObject(rec, cols, i+1)
			problems = append(problems, prob...)
			if len(prob) == 0 {
				e.Objects = append(e.Objects, o)
			}
		}
	}
	return problems
}

// edeHeader maps the standard columns to their place in a header line.
func edeHeader(rec []string) map[string]int {
	cols := map[string]int{}
	for j, h := range rec {
		if c, ok := edeAliases[edeKey(h)]; ok {
			if _, dup := cols[c]; !dup {
				cols[c] = j
			}
		}
	}
	return cols
}

// isEDEMeta: the header lines of the B.I.G.-EU template.
func isEDEMeta(first string) bool {
	switch strings.ToUpper(first) {
	case "VERSION_OF_REFERENCEFILE", "TIMESTAMP_OF_LAST_CHANGE", "AUTHOR_OF_LAST_CHANGE", "VERSION_OF_LAYOUT":
		return true
	}
	return false
}

func edeObject(rec []string, cols map[string]int, line int) (EDEObject, []Problem) {
	o := EDEObject{Line: line}
	var problems []Problem
	cell := func(c string) string {
		j, ok := cols[c]
		if !ok || j >= len(rec) {
			return ""
		}
		return strings.TrimSpace(rec[j])
	}
	bad := func(field, code, value string) {
		problems = append(problems, Problem{Line: line, Field: field, Code: code, Value: value})
	}
	number := func(c string) *float64 {
		v := cell(c)
		if v == "" {
			return nil
		}
		n, ok := tagsheet.ParseNumber(v)
		if !ok {
			bad(c, "bad_number", v)
			return nil
		}
		return &n
	}
	o.Key = cell("keyname")
	o.Name = cell("object-name")
	o.Description = cell("description")
	o.Vendor = cell("vendor-specific-address")
	dev, err := strconv.ParseUint(cell("device obj.-instance"), 10, 32)
	if err != nil || dev >= bacnet.MaxInstance {
		bad("device obj.-instance", "bad_instance", cell("device obj.-instance"))
	}
	o.Device = uint32(dev)
	t, err := bacnet.ParseObjectType(cell("object-type"))
	if err != nil {
		bad("object-type", "bad_object_type", cell("object-type"))
	}
	o.Type = t
	inst, err := strconv.ParseUint(cell("object-instance"), 10, 32)
	if err != nil || inst > bacnet.MaxInstance {
		bad("object-instance", "bad_instance", cell("object-instance"))
	}
	o.Instance = uint32(inst)
	o.Default = number("present-value-default")
	o.Min = number("min-present-value")
	o.Max = number("max-present-value")
	o.HiLimit = number("hi-limit")
	o.LowLimit = number("low-limit")
	o.Settable = edeYes(cell("settable"))
	o.COV = edeYes(cell("supports cov"))
	if v := cell("state-text-reference"); v != "" {
		n, nerr := strconv.Atoi(v)
		if nerr != nil || n < 0 {
			bad("state-text-reference", "bad_number", v)
		}
		o.StateRef = n
	}
	if v := cell("unit-code"); v != "" {
		n, nerr := strconv.Atoi(v)
		if nerr != nil || n < 0 {
			bad("unit-code", "bad_number", v)
		} else {
			o.UnitCode = &n
		}
	}
	if o.Name == "" && o.Key == "" {
		bad("object-name", "required", "")
	}
	return o, problems
}

func edeYes(v string) bool {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "Y", "YES", "J", "JA", "S", "SI", "TRUE", "1", "W", "X":
		return true
	}
	return false
}

// readStateTexts: "reference; text 1; text 2; …".
func (e *EDE) readStateTexts(data []byte) error {
	recs, err := csvRecords(toUTF8(data))
	if err != nil {
		return err
	}
	for _, rec := range recs {
		if blankRecord(rec) || strings.HasPrefix(strings.TrimSpace(rec[0]), "#") {
			continue
		}
		ref, err := strconv.Atoi(strings.TrimSpace(rec[0]))
		if err != nil {
			continue // a header without "#", or a title
		}
		var texts []string
		for _, t := range rec[1:] {
			texts = append(texts, strings.TrimSpace(t))
		}
		for len(texts) > 0 && texts[len(texts)-1] == "" {
			texts = texts[:len(texts)-1]
		}
		e.StateTexts[ref] = texts
	}
	return nil
}

// readUnits: "unit-code; unit-text".
func (e *EDE) readUnits(data []byte) error {
	recs, err := csvRecords(toUTF8(data))
	if err != nil {
		return err
	}
	for _, rec := range recs {
		if len(rec) < 2 || strings.HasPrefix(strings.TrimSpace(rec[0]), "#") {
			continue
		}
		code, err := strconv.Atoi(strings.TrimSpace(rec[0]))
		if err != nil {
			continue
		}
		e.Units[code] = strings.TrimSpace(rec[1])
	}
	return nil
}

// Unit is an object's unit as a person reads it: the units file's text,
// else the BACnet engineering unit's symbol.
func (e *EDE) Unit(o *EDEObject) string {
	if o.UnitCode == nil {
		return ""
	}
	if s, ok := e.Units[*o.UnitCode]; ok {
		return s
	}
	code := int64(*o.UnitCode)
	if code < 0 || code > math.MaxUint32 {
		return ""
	}
	return bacnet.UnitSymbol(uint32(code))
}

// Labels are an object's state texts as value labels: inactive/active for
// a binary object (0 and 1), states 1…n for a multi-state one.
func (e *EDE) Labels(o *EDEObject) map[string]string {
	texts := e.StateTexts[o.StateRef]
	if o.StateRef == 0 || len(texts) == 0 {
		return nil
	}
	out := map[string]string{}
	binary := bacnet.DataTypeFor(o.Type) == "BOOL"
	for i, t := range texts {
		if t == "" {
			continue
		}
		k := i + 1
		if binary {
			if i > 1 {
				break
			}
			k = i
		}
		out[strconv.Itoa(k)] = t
	}
	return out
}

// EDEOptions shape an EDE import.
type EDEOptions struct {
	GatewayID int `json:"gateway_id"`
	// NameFrom: "object-name" (default) or "keyname".
	NameFrom string `json:"name_from,omitempty"`
	// Historize the points; left out, the new ones are and the others stay as
	// they are.
	Historize *bool `json:"historize,omitempty"`
	// Machines: one machine per device, named after the device object (or
	// "Device {n}"); with Recognize, its equipment model and the points'
	// roles are proposed from their names (internal/equipment).
	Machines  bool `json:"machines,omitempty"`
	Recognize bool `json:"recognize,omitempty"`
	// Alarms: high/low alarm definitions from hi-limit and low-limit.
	Alarms bool `json:"alarms,omitempty"`
	// Devices: only these devices (all when empty).
	Devices []uint32 `json:"devices,omitempty"`
	AreaID  int      `json:"area_id,omitempty"`
}

// Desired makes the desired state of an EDE import on one BACnet gateway.
// Objects that carry no value (devices, notification classes, schedules…)
// are not points; Skipped counts them.
func (e *EDE) Desired(opt *EDEOptions) (*Desired, int) {
	d := &Desired{Source: "ede"}
	devName := map[uint32]string{}
	for i := range e.Objects {
		if o := &e.Objects[i]; o.Type == bacnet.ObjectDevice {
			devName[o.Device] = o.Name
		}
	}
	want := map[uint32]bool{}
	for _, dv := range opt.Devices {
		want[dv] = true
	}
	machineOf := map[uint32]int{}
	skipped := 0
	for i := range e.Objects {
		o := &e.Objects[i]
		if len(want) > 0 && !want[o.Device] {
			continue
		}
		if !bacnet.HasPresentValue(o.Type) {
			skipped++
			continue
		}
		mi := -1
		if opt.Machines {
			var ok bool
			if mi, ok = machineOf[o.Device]; !ok {
				name := devName[o.Device]
				if name == "" {
					name = fmt.Sprintf("Device %d", o.Device)
				}
				d.Machines = append(d.Machines, Machine{Line: o.Line, Name: name, AreaID: opt.AreaID,
					Vars: map[string]string{"device": strconv.FormatUint(uint64(o.Device), 10)}})
				mi = len(d.Machines) - 1
				machineOf[o.Device] = mi
			}
		}
		dp := e.point(o, opt)
		dp.Machine = mi
		d.Points = append(d.Points, dp)
	}
	if opt.Machines && opt.Recognize {
		Recognize(d)
	}
	return d, skipped
}

// point is one object as a desired tag.
func (e *EDE) point(o *EDEObject, opt *EDEOptions) DPoint {
	ref := bacnet.PointRef{Device: o.Device, Object: bacnet.ObjectID{Type: o.Type, Instance: o.Instance}, Property: bacnet.PropPresentValue}
	alias := o.Name
	if (opt.NameFrom == "keyname" && o.Key != "") || alias == "" {
		alias = o.Key
	}
	row := tagsheet.Row{Line: o.Line}
	t := &row.Tag
	t.Alias, t.Code, t.DataType, t.WriteAccess = alias, ref.Code(), bacnet.DataTypeFor(o.Type), access(o.Settable)
	row.Give(tagsheet.FAlias, tagsheet.FAddress, tagsheet.FDataType, "write_access")
	if opt.Historize != nil {
		t.Historize = *opt.Historize
		row.Give("historize")
	}
	if t.EuUnit = e.Unit(o); t.EuUnit != "" {
		row.Give("eu_unit")
	}
	if t.Description = o.Description; t.Description != "" {
		row.Give("description")
	}
	if l := e.Labels(o); l != nil {
		t.ValueLabels = l
		row.Give("value_labels")
	}
	dp := DPoint{Line: o.Line, Machine: -1, GatewayID: opt.GatewayID, Row: row, Writable: o.Settable}
	if opt.Alarms && t.DataType == "REAL" {
		if o.HiLimit != nil {
			v := *o.HiLimit
			dp.Alarms = append(dp.Alarms, Alarm{Type: "high", Threshold: &v, Severity: "warning"})
		}
		if o.LowLimit != nil {
			v := *o.LowLimit
			dp.Alarms = append(dp.Alarms, Alarm{Type: "low", Threshold: &v, Severity: "warning"})
		}
	}
	return dp
}

// Recognize proposes, for each machine of a desired state, its equipment
// model and its points' roles, from their names and units (the equipment
// models' recognition). Roles already given are kept.
func Recognize(d *Desired) {
	byMachine := map[int][]int{}
	for i := range d.Points {
		if m := d.Points[i].Machine; m >= 0 {
			byMachine[m] = append(byMachine[m], i)
		}
	}
	keys := make([]int, 0, len(byMachine))
	for k := range byMachine {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	for _, mi := range keys {
		idx := byMachine[mi]
		cands := make([]equipment.Candidate, 0, len(idx))
		for _, pi := range idx {
			p := &d.Points[pi]
			t := &p.Row.Tag
			cands = append(cands, equipment.Candidate{ID: pi, Name: t.Alias, Code: t.Code, Unit: t.EuUnit,
				DataType: t.DataType, HasLabels: len(t.ValueLabels) > 0})
		}
		matches := equipment.Best(cands)
		if len(matches) == 0 || matches[0].Score <= 0 || len(matches[0].Assigned) == 0 {
			continue
		}
		best := matches[0]
		if d.Machines[mi].Type == "" {
			d.Machines[mi].Type = best.Template
		}
		for _, a := range best.Assigned {
			if p := &d.Points[a.TagID]; p.Role == "" {
				p.Role = a.Role
			}
		}
	}
}
