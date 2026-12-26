package engineering

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	hs "github.com/ralph/industrial-edge-middleware/internal/engineering/haystack"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagsheet"
)

// Haystack ids are stable and say what they name: @s.<site id>, @e.<machine
// id>, @p.<tag id>. Custom tags (prefixed oe) carry what a round trip needs:
// the point's address (oeCode), its gateway (oeGateway), its role (oeRole),
// a multi-state point's states (oeStates, "1=Off,2=On") and a machine's
// template (oeTemplate). A BACnet point also has bacnetCur ("AI3") and
// bacnetDevice.

// HSite is a site.
type HSite struct {
	ID   int
	Name string
}

// HMachine is a machine.
type HMachine struct {
	ID       int
	Name     string
	SiteID   int
	Type     string
	Template string
	Haystack []string
}

// HPoint is a tag with what places it.
type HPoint struct {
	TagID       int
	Alias       string
	Code        string
	DataType    string
	Unit        string
	Historize   bool
	Labels      map[string]string
	GatewayID   int
	Gateway     string
	Driver      string
	SiteID      int
	MachineID   int
	MachineType string
	Role        string
	Writable    bool
	Haystack    []string
}

// Inventory is what an export describes.
type Inventory struct {
	Sites    []HSite
	Machines []HMachine
	Points   []HPoint
}

func markers(d hs.Dict, ms []string) {
	for _, x := range ms {
		if !strings.HasPrefix(x, "-") {
			d[x] = hs.Marker{}
		}
	}
}

// Rows are the inventory as Haystack entities: sites, then equipment, then
// points.
func (inv *Inventory) Rows(m *Mapping) []hs.Dict {
	siteName := map[int]string{}
	var rows []hs.Dict
	for _, s := range inv.Sites {
		siteName[s.ID] = s.Name
		rows = append(rows, hs.Dict{"id": hs.Ref{ID: fmt.Sprintf("s.%d", s.ID), Dis: s.Name}, "dis": s.Name,
			"site": hs.Marker{}, "navName": s.Name})
	}
	siteRef := func(id int) hs.Value {
		if id == 0 {
			return nil
		}
		return hs.Ref{ID: fmt.Sprintf("s.%d", id), Dis: siteName[id]}
	}
	machineName := map[int]string{}
	for _, e := range inv.Machines {
		machineName[e.ID] = e.Name
		d := hs.Dict{"id": hs.Ref{ID: fmt.Sprintf("e.%d", e.ID), Dis: e.Name}, "dis": e.Name, "navName": e.Name}
		if r := siteRef(e.SiteID); r != nil {
			d["siteRef"] = r
		}
		if e.Template != "" {
			d["oeTemplate"] = e.Template
		}
		if e.Type != "" {
			d["oeType"] = e.Type
		}
		markers(d, m.EquipMarkers(e.Type, e.Haystack))
		rows = append(rows, d)
	}
	for i := range inv.Points {
		rows = append(rows, inv.Points[i].dict(m, siteRef, machineName))
	}
	return rows
}

func (p *HPoint) dict(m *Mapping, siteRef func(int) hs.Value, machineName map[int]string) hs.Dict {
	d := hs.Dict{"id": hs.Ref{ID: fmt.Sprintf("p.%d", p.TagID), Dis: p.Alias}, "dis": p.Alias, "navName": p.Alias,
		"oeCode": p.Code, "oeGateway": p.Gateway}
	switch p.DataType {
	case "BOOL":
		d["kind"] = "Bool"
	case "STRING":
		d["kind"] = "Str"
	default:
		d["kind"] = "Number"
	}
	if p.Unit != "" && d["kind"] == "Number" {
		d["unit"] = p.Unit
	}
	if p.Historize {
		d["his"] = hs.Marker{}
	} else {
		d["oeHis"] = false // a grid without his says nothing of the history
	}
	if p.Writable {
		d["writable"] = hs.Marker{}
	}
	if r := siteRef(p.SiteID); r != nil {
		d["siteRef"] = r
	}
	if p.MachineID != 0 {
		d["equipRef"] = hs.Ref{ID: fmt.Sprintf("e.%d", p.MachineID), Dis: machineName[p.MachineID]}
	}
	if p.Role != "" {
		d["oeRole"] = p.Role
	}
	if len(p.Labels) > 0 {
		if p.DataType == "BOOL" {
			d["enum"] = p.Labels["0"] + "," + p.Labels["1"]
		}
		d["oeStates"] = encodeStates(p.Labels)
	}
	if strings.EqualFold(p.Driver, "BACNET_IP") {
		if ref, err := bacnet.ParsePointRef(p.Code); err == nil {
			d["bacnetCur"] = fmt.Sprintf("%s%d", bacnet.ObjectTypeAbbrev(ref.Object.Type), ref.Object.Instance)
			if ref.Device != bacnet.NoDevice {
				d["bacnetDevice"] = hs.Number{Val: float64(ref.Device)}
			}
		}
	}
	markers(d, m.PointMarkers(p.MachineType, p.Role, p.Writable, p.Haystack))
	return d
}

func encodeStates(l map[string]string) string {
	keys := make([]string, 0, len(l))
	for k := range l {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, _ := strconv.Atoi(keys[i])
		b, _ := strconv.Atoi(keys[j])
		return a < b
	})
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+strings.ReplaceAll(l[k], ",", " "))
	}
	return strings.Join(parts, ",")
}

func decodeStates(s string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(part, "=")
		if ok && strings.TrimSpace(k) != "" {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

// HaystackOptions shape a grid import.
type HaystackOptions struct {
	GatewayID int `json:"gateway_id"`
	AreaID    int `json:"area_id,omitempty"`
	// AddressTag names the tag that holds a point's address when it has
	// neither oeCode nor bacnetCur.
	AddressTag string `json:"address_tag,omitempty"`
	// Device is the BACnet device of points whose bacnetCur has no
	// bacnetDevice.
	Device uint32 `json:"device,omitempty"`
}

// structural tags are read into fields, not kept as markers.
var structural = map[string]bool{
	"id": true, "dis": true, "navName": true, "equipRef": true, "siteRef": true, "kind": true, "unit": true,
	"his": true, "writable": true, "point": true, "equip": true, "site": true, "enum": true,
	"oeCode": true, "oeGateway": true, "oeHis": true, "oeRole": true, "oeStates": true, "oeTemplate": true, "oeType": true,
	"bacnetCur": true, "bacnetDevice": true, "curVal": true, "curStatus": true, "writeVal": true, "mod": true,
}

var bacnetCurRe = regexp.MustCompile(`^([A-Za-z]+)[:]?(\d+)$`)

// HaystackDesired reads a grid's equipment and points as a desired state on
// one gateway. Sites are not created (their machines go in the chosen area).
func HaystackDesired(g *hs.Grid, m *Mapping, gw *Gateway, opt *HaystackOptions) *Desired {
	d := &Desired{Source: "haystack"}
	machineOf := map[string]int{}
	for i, r := range g.Rows {
		if !r.Has("equip") {
			continue
		}
		name := firstStr(r, "navName", "dis")
		id := refID(r["id"])
		if name == "" {
			name = id
		}
		ms := rowMarkers(r)
		mach := Machine{Line: i + 1, Name: name, AreaID: opt.AreaID, Type: r.Str("oeType"), Template: r.Str("oeTemplate")}
		if mach.Type == "" {
			mach.Type = m.ModelFor(ms)
		}
		mach.Haystack = extras(ms, m.EquipMarkers(mach.Type, nil))
		d.Machines = append(d.Machines, mach)
		if id != "" {
			machineOf[id] = len(d.Machines) - 1
		}
	}
	for i, r := range g.Rows {
		if r.Has("point") {
			d.Points = append(d.Points, haystackPoint(r, i+1, d, machineOf, m, gw, opt))
		}
	}
	if len(d.Points) == 0 && len(d.Machines) == 0 {
		d.Problems = append(d.Problems, Problem{Code: "no_rows"})
	}
	return d
}

// haystackPoint reads one point row.
func haystackPoint(r hs.Dict, line int, d *Desired, machineOf map[string]int, m *Mapping, gw *Gateway, opt *HaystackOptions) DPoint {
	dp := DPoint{Line: line, Machine: -1, GatewayID: opt.GatewayID}
	prob := func(field, code, value string) {
		dp.Problems = append(dp.Problems, Problem{Line: line, Field: field, Code: code, Value: value})
	}
	if ref := refID(r["equipRef"]); ref != "" {
		if mi, ok := machineOf[ref]; ok {
			dp.Machine = mi
		} else {
			prob("equipRef", "unknown_equip", ref)
		}
	}
	model := ""
	if dp.Machine >= 0 {
		model = d.Machines[dp.Machine].Type
	}
	ms := rowMarkers(r)
	dp.Role = r.Str("oeRole")
	if dp.Role == "" {
		dp.Role = m.RoleFor(model, ms)
	}
	dp.Writable = r.Has("writable")
	alias := firstStr(r, "navName", "dis")
	if alias == "" {
		alias = refID(r["id"])
	}
	row := tagsheet.Row{Line: line}
	t := &row.Tag
	t.Alias, t.WriteAccess = alias, access(dp.Writable)
	t.DataType, dp.Kind = kindType(r.Str("kind"))
	if t.Code = haystackAddress(r, gw, opt); t.Code == "" {
		prob("code", "no_address", "")
	}
	row.Give(tagsheet.FAlias, tagsheet.FAddress, tagsheet.FDataType, "write_access")
	if kept := haystackHistory(r); kept != nil {
		t.Historize = *kept
		row.Give("historize")
	}
	if t.EuUnit = r.Str("unit"); t.EuUnit != "" {
		row.Give("eu_unit")
	}
	if l := haystackStates(r, t); l != nil {
		t.ValueLabels = l
		row.Give("value_labels")
	}
	dp.Row = row
	dp.Haystack = extras(ms, m.PointMarkers(model, dp.Role, dp.Writable, nil))
	return dp
}

// haystackHistory is what a point says of its history: his is a marker, which
// can be there or not, and not there it says nothing; oeHis says no.
func haystackHistory(r hs.Dict) *bool {
	if said, ok := r["oeHis"].(bool); ok {
		return &said
	}
	if !r.Has("his") {
		return nil
	}
	yes := true
	return &yes
}

// kindType is the data type of a new tag for a Haystack kind, and what the
// kind says of one that exists.
func kindType(kind string) (string, valueKind) {
	switch kind {
	case "Bool":
		return "BOOL", 0
	case "Str":
		return "STRING", 0
	case "":
		return "REAL", kindNotGiven
	}
	return "REAL", kindNumber
}

// haystackStates are a point's value labels: oeStates, or a Bool's enum
// (false,true). A numeric point with states is multi-state (DINT).
func haystackStates(r hs.Dict, t *models.Tag) models.ValueLabels {
	if s := r.Str("oeStates"); s != "" {
		if t.DataType == "REAL" {
			t.DataType = "DINT"
		}
		return decodeStates(s)
	}
	if e := r.Str("enum"); e != "" && t.DataType == "BOOL" {
		if parts := strings.SplitN(e, ",", 2); len(parts) == 2 {
			return models.ValueLabels{"0": strings.TrimSpace(parts[0]), "1": strings.TrimSpace(parts[1])}
		}
	}
	return nil
}

func haystackAddress(r hs.Dict, gw *Gateway, opt *HaystackOptions) string {
	if c := r.Str("oeCode"); c != "" {
		return c
	}
	if cur := r.Str("bacnetCur"); cur != "" {
		if mm := bacnetCurRe.FindStringSubmatch(strings.TrimSpace(cur)); mm != nil {
			dev := opt.Device
			if n, ok := r["bacnetDevice"].(hs.Number); ok {
				dev = uint32(n.Val)
			}
			if dev == 0 && gw != nil && gw.DefaultDevice != bacnet.NoDevice {
				dev = gw.DefaultDevice
			}
			if dev != 0 {
				return fmt.Sprintf("%d/%s:%s", dev, strings.ToUpper(mm[1]), mm[2])
			}
			return fmt.Sprintf("%s:%s", strings.ToUpper(mm[1]), mm[2])
		}
	}
	if opt.AddressTag != "" {
		switch v := r[opt.AddressTag].(type) {
		case string:
			return v
		case hs.Number:
			return strconv.FormatFloat(v.Val, 'f', -1, 64)
		}
	}
	return ""
}

func firstStr(d hs.Dict, names ...string) string {
	for _, n := range names {
		if s := strings.TrimSpace(d.Str(n)); s != "" {
			return s
		}
	}
	return ""
}

func refID(v hs.Value) string {
	if r, ok := v.(hs.Ref); ok {
		return r.ID
	}
	return ""
}

func rowMarkers(d hs.Dict) map[string]bool {
	out := map[string]bool{}
	for k, v := range d {
		if _, ok := v.(hs.Marker); ok {
			out[k] = true
		}
	}
	return out
}

// access is who may write a point: a point no source says is commanded is
// read-only until someone says otherwise.
func access(writable bool) string {
	if writable {
		return models.WriteAccessOperate
	}
	return models.WriteAccessNone
}

// extras are the markers of a row beyond those the mapping gives (and the
// structural ones), and "-name" for those the mapping gives that the row
// lacks: a point's or machine's own markers; nil for none.
func extras(have map[string]bool, mapped []string) []string {
	var out []string
	for k := range have {
		if structural[k] || containsStr(mapped, k) {
			continue
		}
		out = append(out, k)
	}
	for _, k := range mapped {
		if !have[k] && !structural[k] {
			out = append(out, "-"+k)
		}
	}
	sort.Strings(out)
	return out
}
