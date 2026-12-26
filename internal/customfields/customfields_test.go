package customfields

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/csvsafe"
)

func def(t *testing.T, d Definition) Definition { //nolint:gocritic // hugeParam: a literal per case, normalized in a copy
	t.Helper()
	if d.Entity == "" {
		d.Entity = ProductionOrder
	}
	if err := d.Normalize(); err != nil {
		t.Fatalf("%s: %v", d.Key, err)
	}
	return d
}

func codes(err error) map[string]string {
	out := map[string]string{}
	var fe Errors
	if errors.As(err, &fe) {
		for _, e := range fe {
			out[e.Key] = e.Code
		}
	}
	return out
}

type fakeResolver map[string]int64

func (f fakeResolver) Resolve(entity, ref string) (int64, bool) {
	id, ok := f[entity+":"+ref]
	return id, ok
}

func TestNormalizeRefusesBadDefinitions(t *testing.T) {
	for name, d := range map[string]Definition{
		"bad key":         {Key: "Colore", Label: "Colore", Type: TypeText},
		"key with dash":   {Key: "colore-x", Label: "Colore", Type: TypeText},
		"no label":        {Key: "colore", Type: TypeText},
		"unknown type":    {Key: "colore", Label: "Colore", Type: "color"},
		"choice no opts":  {Key: "colore", Label: "Colore", Type: TypeChoice},
		"dup options":     {Key: "colore", Label: "Colore", Type: TypeChoice, Options: []Option{{Value: "a"}, {Value: "A"}}},
		"bad color":       {Key: "colore", Label: "Colore", Type: TypeChoice, Options: []Option{{Value: "a", Color: "red"}}},
		"bad regex":       {Key: "codice", Label: "Codice", Type: TypeText, Regex: "([a-z"},
		"min over max":    {Key: "peso", Label: "Peso", Type: TypeNumber, Min: f64(10), Max: f64(1)},
		"bad link":        {Key: "rif", Label: "Rif", Type: TypeLink, LinkEntity: "downtime_event"},
		"bad role":        {Key: "x", Label: "X", Type: TypeText, VisibleRoles: []string{"operator"}},
		"edit not seen":   {Key: "x", Label: "X", Type: TypeText, VisibleRoles: []string{"admin"}, EditableRoles: []string{"user"}},
		"bad state":       {Key: "x", Label: "X", Type: TypeText, LockedStates: []string{"archived"}},
		"bad default":     {Key: "x", Label: "X", Type: TypeInteger, Default: json.RawMessage(`"tre"`)},
		"default too big": {Key: "x", Label: "X", Type: TypeNumber, Max: f64(5), Default: json.RawMessage(`7`)},
		"link default":    {Key: "x", Label: "X", Type: TypeLink, LinkEntity: Lot, Default: json.RawMessage(`3`)},
		"unknown entity":  {Entity: "invoice", Key: "x", Label: "X", Type: TypeText},
		"decimals":        {Key: "x", Label: "X", Type: TypeNumber, Decimals: intp(9)},
	} {
		d := d
		if d.Entity == "" {
			d.Entity = ProductionOrder
		}
		if err := d.Normalize(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestNormalizeKeepsWhatAppliesAndSlugsOptions(t *testing.T) {
	d := def(t, Definition{Key: "colore", Label: " Colore ", Type: TypeChoice, Unit: "kg", Regex: "x", Min: f64(1),
		Options: []Option{{Label: "Rosso Fuoco"}, {Label: "Blu", Color: "#2563eb"}}})
	if d.Label != "Colore" || d.Unit != "" || d.Regex != "" || d.Min != nil {
		t.Fatalf("not normalized: %+v", d)
	}
	if d.Options[0].Value != "rosso_fuoco" || d.Options[1].Value != "blu" {
		t.Fatalf("option values: %+v", d.Options)
	}
	n := def(t, Definition{Key: "peso", Label: "Peso", Type: TypeNumber, Decimals: intp(2), Default: json.RawMessage(`"1,239"`)})
	if string(n.Default) != "1.24" {
		t.Fatalf("default stored as %s, want 1.24", n.Default)
	}
}

func TestEveryTypeCoercesAndRefuses(t *testing.T) {
	res := fakeResolver{"lot:L-1": 7, "lot:7": 7}
	for _, c := range []struct {
		d    Definition
		in   interface{}
		want interface{}
		code string
	}{
		{Definition{Type: TypeText}, "  ciao  ", "ciao", ""},
		{Definition{Type: TypeText}, "riga\nnuova", "riga nuova", ""},
		{Definition{Type: TypeText}, 42.0, "42", ""},
		{Definition{Type: TypeText, Max: f64(3)}, "quattro", nil, CodeMax},
		{Definition{Type: TypeText, Min: f64(3)}, "ab", nil, CodeMin},
		{Definition{Type: TypeText, Regex: `[A-Z]{2}-\d{3}`}, "AB-123", "AB-123", ""},
		{Definition{Type: TypeText, Regex: `[A-Z]{2}-\d{3}`}, "AB-1234", nil, CodeRegex},
		{Definition{Type: TypeText}, strings.Repeat("x", MaxTextLen+1), nil, CodeTooLong},
		{Definition{Type: TypeLongText}, "a\r\nb", "a\nb", ""},
		{Definition{Type: TypeNumber, Decimals: intp(1)}, "1.234,56", 1234.6, ""},
		{Definition{Type: TypeNumber}, 2.5, 2.5, ""},
		{Definition{Type: TypeNumber}, "abc", nil, CodeType},
		{Definition{Type: TypeNumber, Min: f64(0)}, -1.0, nil, CodeMin},
		{Definition{Type: TypeNumber, Max: f64(100)}, "101", nil, CodeMax},
		{Definition{Type: TypeInteger}, "12", int64(12), ""},
		{Definition{Type: TypeInteger}, 1.5, nil, CodeType},
		{Definition{Type: TypeBoolean}, "sì", true, ""},
		{Definition{Type: TypeBoolean}, "NO", false, ""},
		{Definition{Type: TypeBoolean}, false, false, ""},
		{Definition{Type: TypeBoolean}, "forse", nil, CodeType},
		{Definition{Type: TypeDate}, "31/12/2026", "2026-12-31", ""},
		{Definition{Type: TypeDate}, "2026-02-30", nil, CodeType},
		{Definition{Type: TypeDateTime}, "2026-03-01T09:30:00+01:00", "2026-03-01T08:30:00Z", ""},
		{Definition{Type: TypeDateTime}, "01/03/2026 08:30", "2026-03-01T08:30:00Z", ""},
		{Definition{Type: TypeDateTime}, "ieri", nil, CodeType},
		{Definition{Type: TypeChoice, Options: []Option{{Value: "rosso", Label: "Rosso", LabelEn: "Red"}}}, "Red", "rosso", ""},
		{Definition{Type: TypeChoice, Options: []Option{{Value: "rosso"}}}, "verde", nil, CodeOption},
		{Definition{Type: TypeMultiChoice, Options: []Option{{Value: "a"}, {Value: "b"}, {Value: "c"}}}, "c|a", []interface{}{"a", "c"}, ""},
		{Definition{Type: TypeMultiChoice, Options: []Option{{Value: "a"}, {Value: "b"}}}, []interface{}{"b", "b"}, []interface{}{"b"}, ""},
		{Definition{Type: TypeMultiChoice, Max: f64(1), Options: []Option{{Value: "a"}, {Value: "b"}}}, "a,b", nil, CodeMax},
		{Definition{Type: TypeMultiChoice, Options: []Option{{Value: "a"}}}, []interface{}{"z"}, nil, CodeOption},
		{Definition{Type: TypeLink, LinkEntity: Lot}, "L-1", int64(7), ""},
		{Definition{Type: TypeLink, LinkEntity: Lot}, 7.0, int64(7), ""},
		{Definition{Type: TypeLink, LinkEntity: Lot}, map[string]interface{}{"id": 7.0, "label": "L-1"}, int64(7), ""},
		{Definition{Type: TypeLink, LinkEntity: Lot}, "L-9", nil, CodeLink},
		{Definition{Type: TypeURL}, "https://example.com/disegno.pdf", "https://example.com/disegno.pdf", ""},
		{Definition{Type: TypeURL}, "ftp://example.com", nil, CodeType},
		{Definition{Type: TypeURL}, "javascript:alert(1)", nil, CodeType},
		{Definition{Type: TypeEmail}, "qualita@example.com", "qualita@example.com", ""},
		{Definition{Type: TypeEmail}, "Mario <m@example.com>", nil, CodeType},
		{Definition{Type: TypeEmail}, "m@localhost", nil, CodeType},
	} {
		d := c.d
		d.Key, d.Label, d.Entity = "f", "F", ProductionOrder
		if d.Type == TypeChoice || d.Type == TypeMultiChoice || d.Type == TypeLink {
			if err := d.Normalize(); err != nil {
				t.Fatalf("%s: %v", d.Type, err)
			}
		}
		got, fe := d.coerce(c.in, res)
		if c.code != "" {
			if fe == nil || fe.Code != c.code {
				t.Errorf("%s %v: got %v %+v, want error %s", d.Type, c.in, got, fe, c.code)
			}
			continue
		}
		if fe != nil {
			t.Errorf("%s %v: %+v", d.Type, c.in, fe)
			continue
		}
		if !same(got, c.want) {
			t.Errorf("%s %v: got %#v, want %#v", d.Type, c.in, got, c.want)
		}
	}
}

func TestApplyRequiredDefaultsUnknownAndClear(t *testing.T) {
	defs := []Definition{
		def(t, Definition{Key: "commessa", Label: "Commessa", Type: TypeText, Required: true}),
		def(t, Definition{Key: "cavita", Label: "Cavità", Type: TypeInteger, Default: json.RawMessage(`4`)}),
		def(t, Definition{Key: "note", Label: "Note", Type: TypeText}),
	}
	admin := Actor{Role: RoleAdmin}
	// Creating without the required field.
	_, err := Apply(defs, Write{Actor: admin, Creating: true, Input: map[string]interface{}{"note": "x"}}, nil)
	if codes(err)["commessa"] != CodeRequired {
		t.Fatalf("required not asked: %v", err)
	}
	// With it: the default fills cavita.
	out, err := Apply(defs, Write{Actor: admin, Creating: true, Input: map[string]interface{}{"commessa": "C-1"}}, nil)
	if err != nil || out["commessa"] != "C-1" || !same(out["cavita"], 4) {
		t.Fatalf("create: %v %v", out, err)
	}
	// An automatic record gets the defaults, nobody is asked the rest.
	out, err = Apply(defs, Write{Actor: admin, Creating: true, Automatic: true}, nil)
	if err != nil || !same(out["cavita"], 4) || out["commessa"] != nil {
		t.Fatalf("automatic: %v %v", out, err)
	}
	// Unknown keys are refused.
	_, err = Apply(defs, Write{Actor: admin, Input: map[string]interface{}{"colore": "rosso"}}, nil)
	if codes(err)["colore"] != CodeUnknown {
		t.Fatalf("unknown accepted: %v", err)
	}
	// Clearing: null and "" clear a field, not a required one.
	cur := map[string]interface{}{"commessa": "C-1", "note": "x", "vecchio": "kept"}
	out, err = Apply(defs, Write{Actor: admin, Current: cur, Input: map[string]interface{}{"note": nil}}, nil)
	if err != nil || out["note"] != nil || out["commessa"] != "C-1" {
		t.Fatalf("clear: %v %v", out, err)
	}
	// The values of a deleted field (no definition) stay, recoverable.
	if out["vecchio"] != "kept" {
		t.Fatalf("a deleted field's value was dropped: %v", out)
	}
	_, err = Apply(defs, Write{Actor: admin, Current: cur, Input: map[string]interface{}{"commessa": ""}}, nil)
	if codes(err)["commessa"] != CodeRequired {
		t.Fatalf("required cleared: %v", err)
	}
	// A required field added after a record exists is not asked of an
	// unrelated change.
	if _, err = Apply(defs, Write{Actor: admin, Current: map[string]interface{}{}, Input: map[string]interface{}{"note": "y"}}, nil); err != nil {
		t.Fatalf("unrelated change refused: %v", err)
	}
}

func TestApplyRolesAndLocks(t *testing.T) {
	defs := []Definition{
		def(t, Definition{Key: "costo", Label: "Costo", Type: TypeNumber, VisibleRoles: []string{RoleAdmin}}),
		def(t, Definition{Key: "lotto_cliente", Label: "Lotto cliente", Type: TypeText}),
		def(t, Definition{Key: "nota_op", Label: "Nota operatore", Type: TypeText, EditableRoles: []string{RoleAdmin, RoleUser}}),
		def(t, Definition{Key: "batch", Label: "Batch record", Type: TypeText, LockedStates: []string{"completed", "closed"}}),
	}
	user, admin := Actor{Role: RoleUser}, Actor{Role: RoleAdmin}
	// Visibility: a user does not see the admins' field.
	vis := Visible(defs, RoleUser, map[string]interface{}{"costo": 12.0, "lotto_cliente": "X"})
	if _, ok := vis["costo"]; ok || vis["lotto_cliente"] != "X" {
		t.Fatalf("user sees %v", vis)
	}
	if len(Visible(defs, RoleAdmin, map[string]interface{}{"costo": 12.0})) != 1 {
		t.Fatal("admin does not see the admins' field")
	}
	// A user cannot write a field of an order (the administrators'
	// records) unless the field says operators may.
	_, err := Apply(defs, Write{Actor: user, Input: map[string]interface{}{"lotto_cliente": "Y"}}, nil)
	if codes(err)["lotto_cliente"] != CodeReadOnly {
		t.Fatalf("user wrote an admin field: %v", err)
	}
	if _, err = Apply(defs, Write{Actor: user, Input: map[string]interface{}{"nota_op": "ok"}}, nil); err != nil {
		t.Fatalf("user could not write an operator field: %v", err)
	}
	_, err = Apply(defs, Write{Actor: user, Input: map[string]interface{}{"costo": 3}}, nil)
	if codes(err)["costo"] != CodeReadOnly {
		t.Fatalf("user wrote a field it does not see: %v", err)
	}
	// Sending back the same value is not a change.
	if _, err = Apply(defs, Write{Actor: user, Current: map[string]interface{}{"lotto_cliente": "Y"},
		Input: map[string]interface{}{"lotto_cliente": "Y"}}, nil); err != nil {
		t.Fatalf("unchanged value refused: %v", err)
	}
	// On a lot (members write lots) the same field is the user's.
	lotDef := def(t, Definition{Entity: Lot, Key: "fornitore_lotto", Label: "Lotto fornitore", Type: TypeText})
	if _, err = Apply([]Definition{lotDef}, Write{Actor: user, Input: map[string]interface{}{"fornitore_lotto": "F1"}}, nil); err != nil {
		t.Fatalf("user could not write a lot field: %v", err)
	}
	// Locked after a state, for everybody.
	_, err = Apply(defs, Write{Actor: admin, State: "completed", Current: map[string]interface{}{"batch": "BR-1"},
		Input: map[string]interface{}{"batch": "BR-2"}}, nil)
	if codes(err)["batch"] != CodeLocked {
		t.Fatalf("locked field changed: %v", err)
	}
	if _, err = Apply(defs, Write{Actor: admin, State: "running", Input: map[string]interface{}{"batch": "BR-2"}}, nil); err != nil {
		t.Fatalf("unlocked field refused: %v", err)
	}
}

func TestEditableByDefaults(t *testing.T) {
	order := def(t, Definition{Key: "a", Label: "A", Type: TypeText})
	if order.EditableBy(RoleUser) || !order.EditableBy(RoleAdmin) {
		t.Fatal("an order's field is the administrators' by default")
	}
	ws := def(t, Definition{Entity: WorkOrder, Key: "a", Label: "A", Type: TypeText})
	if !ws.EditableBy(RoleUser) {
		t.Fatal("a work order's field is the technicians' by default")
	}
	hidden := def(t, Definition{Entity: WorkOrder, Key: "b", Label: "B", Type: TypeText, VisibleRoles: []string{RoleAdmin}})
	if hidden.EditableBy(RoleUser) || hidden.Public() {
		t.Fatal("a field hidden from users is theirs to edit, or public")
	}
}

func TestPublicValues(t *testing.T) {
	defs := []Definition{
		def(t, Definition{Key: "colore", Label: "Colore", Type: TypeText}),
		def(t, Definition{Key: "margine", Label: "Margine", Type: TypeNumber, VisibleRoles: []string{RoleAdmin}}),
	}
	out := PublicValues(defs, map[string]interface{}{"colore": "rosso", "margine": 0.3, "cancellato": "x"})
	if len(out) != 1 || out["colore"] != "rosso" {
		t.Fatalf("public: %v", out)
	}
}

func TestBuildFiltersSortAndSearch(t *testing.T) {
	defs := []Definition{
		def(t, Definition{Key: "colore", Label: "Colore", Type: TypeChoice, Options: []Option{{Value: "rosso", Label: "Rosso"}, {Value: "blu"}}}),
		def(t, Definition{Key: "peso", Label: "Peso", Type: TypeNumber}),
		def(t, Definition{Key: "cliente", Label: "Cliente", Type: TypeText}),
		def(t, Definition{Key: "scadenza", Label: "Scadenza", Type: TypeDate}),
		def(t, Definition{Key: "costo", Label: "Costo", Type: TypeNumber, VisibleRoles: []string{RoleAdmin}}),
	}
	v := url.Values{"cf.colore": {"Rosso|blu"}, "cf.peso.min": {"10,5"}, "cf.scadenza.max": {"2026-12-31"}, "sort": {"-cf.peso"}}
	c, err := Build(defs, RoleUser, ProductionOrder, "o", "$1", 6, ParseQuery(v, "acme"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"o.custom @> $", "v.num >= $", "v.txt <= $", "DESC NULLS LAST", "OR o.custom @>"} {
		if !strings.Contains(c.Where+c.Order, want) {
			t.Errorf("missing %q in %s / %s", want, c.Where, c.Order)
		}
	}
	if !strings.Contains(c.Search, "v.txt ILIKE") || !strings.HasPrefix(c.Where, " AND ") {
		t.Errorf("search %q where %q", c.Search, c.Where)
	}
	// The placeholders continue the list's own: $6 onwards, one per argument.
	if !strings.Contains(c.Where, "$6") || strings.Contains(c.Where+c.Order+c.Search, "$5") {
		t.Errorf("placeholders: %s", c.Where)
	}
	for _, a := range c.Args {
		if s, ok := a.(string); ok && strings.Contains(s, "acme") && s != "%acme%" {
			t.Errorf("search argument %q", s)
		}
	}
	// A user cannot filter on a field it does not see; nobody on an unknown one.
	if _, err := Build(defs, RoleUser, ProductionOrder, "o", "$1", 2, ParseQuery(url.Values{"cf.costo.min": {"1"}}, "")); err == nil {
		t.Error("user filtered on an admin field")
	}
	if _, err := Build(defs, RoleAdmin, ProductionOrder, "o", "$1", 2, ParseQuery(url.Values{"cf.costo.min": {"1"}}, "")); err != nil {
		t.Errorf("admin: %v", err)
	}
	for _, bad := range []url.Values{{"cf.nessuno": {"x"}}, {"cf.peso.min": {"tanto"}}, {"cf.colore": {"verde"}}, {"cf.cliente.min": {"1"}}} {
		if _, err := Build(defs, RoleAdmin, ProductionOrder, "o", "$1", 2, ParseQuery(bad, "")); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	// LIKE wildcards in the search are literal.
	c, _ = Build(defs, RoleAdmin, ProductionOrder, "o", "$1", 2, ParseQuery(url.Values{}, "50%_x"))
	if c.Args[len(c.Args)-1] != `%50\%\_x%` {
		t.Errorf("escaped search %v", c.Args)
	}
}

func TestPresetsAreValid(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range Presets {
		if p.Name.It == "" || p.Name.En == "" || p.Description.It == "" || p.Description.En == "" || len(p.Fields) == 0 {
			t.Errorf("preset %s: names, descriptions and fields", p.Key)
		}
		if seen[p.Key] {
			t.Errorf("preset %s twice", p.Key)
		}
		seen[p.Key] = true
		keys := map[string]bool{}
		for _, f := range p.Fields {
			d := f
			if err := d.Normalize(); err != nil {
				t.Errorf("preset %s field %s: %v", p.Key, f.Key, err)
			}
			if f.LabelEn == "" {
				t.Errorf("preset %s field %s: no English label", p.Key, f.Key)
			}
			if keys[f.Entity+f.Key] {
				t.Errorf("preset %s: %s.%s twice", p.Key, f.Entity, f.Key)
			}
			keys[f.Entity+f.Key] = true
		}
	}
	for _, want := range []string{"food", "automotive", "plastics", "pharma"} {
		if !seen[want] {
			t.Errorf("no %s preset", want)
		}
	}
}

func TestFormatAndRawText(t *testing.T) {
	num := def(t, Definition{Key: "peso", Label: "Peso", Type: TypeNumber, Unit: "kg", Decimals: intp(2)})
	if got := num.Format(1234.5, "it", nil, true); got != "1.234,50 kg" {
		t.Errorf("it: %q", got)
	}
	if got := num.Format(1234.5, "en", nil, false); got != "1,234.50" {
		t.Errorf("en: %q", got)
	}
	ch := def(t, Definition{Key: "c", Label: "C", Type: TypeMultiChoice, Options: []Option{{Value: "a", Label: "Alfa", LabelEn: "Alpha"}, {Value: "b", Label: "Beta"}}})
	if got := ch.Format([]interface{}{"a", "b"}, "en", nil, false); got != "Alpha | Beta" {
		t.Errorf("multi: %q", got)
	}
	date := def(t, Definition{Key: "d", Label: "D", Type: TypeDate})
	if got := date.Format("2026-03-01", "it", nil, false); got != "01/03/2026" {
		t.Errorf("date: %q", got)
	}
	link := def(t, Definition{Key: "l", Label: "L", Type: TypeLink, LinkEntity: Lot})
	if got := link.Format(7.0, "it", map[int64]string{7: "L-7"}, false); got != "L-7" {
		t.Errorf("link: %q", got)
	}
	if RawText([]interface{}{"a", "b"}) != "a|b" || RawText(2.5) != "2.5" || RawText(true) != "true" {
		t.Error("raw text")
	}
	if csvsafe.Cell("=SUM(A1)") != "'=SUM(A1)" || csvsafe.Cell("-12,5") != "-12,5" {
		t.Error("safe cell")
	}
}

func TestMatchColumn(t *testing.T) {
	defs := []Definition{def(t, Definition{Key: "colore", Label: "Colore", LabelEn: "Color", Type: TypeText})}
	for _, h := range []string{"colore", "Colore", "COLOR", "custom.colore"} {
		if matchColumn(defs, h) == nil {
			t.Errorf("%q not matched", h)
		}
	}
	if matchColumn(defs, "peso") != nil {
		t.Error("peso matched")
	}
}

func TestEntitiesRegistry(t *testing.T) {
	for _, e := range Entities() {
		if e.Table == "" || e.LabelColumn == "" || e.TimeColumn == "" || e.Name.It == "" || e.Name.En == "" {
			t.Errorf("%s: incomplete", e.Key)
		}
		if e.StateColumn != "" && len(e.States) == 0 {
			t.Errorf("%s: a state column without states", e.Key)
		}
	}
	for _, k := range []string{ProductionOrder, Lot, Machine, Article} {
		if e := Lookup(k); e == nil || !e.Linkable {
			t.Errorf("%s is not a link target", k)
		}
	}
}
