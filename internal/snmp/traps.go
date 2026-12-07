package snmp

import (
	"fmt"
	"strings"

	"github.com/gosnmp/gosnmp"
)

// Traps and informs become alarms by rules. A rule names the trap that
// raises an alarm and, optionally, the one that clears it; a trap with no
// clearing trap is an event (raised and cleared at once: it is in the alarm
// history and notifies). The instance tells occurrences apart (which port
// went down, which UPS alarm): it comes from a varbind, by its value or the
// index of its OID. An alarm is kept on a BOOL tag of code trap:<key>, made
// the first time it is raised, true while raised.

// TrapRule maps traps to an alarm.
type TrapRule struct {
	Name         string `json:"name"`
	Raise        string `json:"raise"`                   // trap OID
	Clear        string `json:"clear,omitempty"`         // trap OID that clears it
	InstanceOID  string `json:"instance_oid,omitempty"`  // varbind (prefix) the instance comes from
	InstanceFrom string `json:"instance_from,omitempty"` // value (default) or index
	Severity     string `json:"severity,omitempty"`      // info, warning (default), critical
	Message      string `json:"message,omitempty"`
}

// Standard trap OIDs (SNMPv2-MIB snmpTraps, UPS-MIB upsTraps).
const (
	OIDSysUpTime   = ".1.3.6.1.2.1.1.3.0"
	OIDSnmpTrapOID = ".1.3.6.1.6.3.1.1.4.1.0"
	OIDColdStart   = ".1.3.6.1.6.3.1.1.5.1"
	OIDWarmStart   = ".1.3.6.1.6.3.1.1.5.2"
	OIDLinkDown    = ".1.3.6.1.6.3.1.1.5.3"
	OIDLinkUp      = ".1.3.6.1.6.3.1.1.5.4"
	OIDAuthFailure = ".1.3.6.1.6.3.1.1.5.5"

	OIDUpsTrapOnBattery         = ".1.3.6.1.2.1.33.2.1"
	OIDUpsTrapTestCompleted     = ".1.3.6.1.2.1.33.2.2"
	OIDUpsTrapAlarmEntryAdded   = ".1.3.6.1.2.1.33.2.3"
	OIDUpsTrapAlarmEntryRemoved = ".1.3.6.1.2.1.33.2.4"
	oidIfIndex                  = ".1.3.6.1.2.1.2.2.1.1"
	oidUpsAlarmDescr            = ".1.3.6.1.2.1.33.1.6.2.1.2"
)

// TrapNames name the standard traps.
var TrapNames = map[string]string{
	OIDColdStart: "coldStart", OIDWarmStart: "warmStart", OIDLinkDown: "linkDown", OIDLinkUp: "linkUp",
	OIDAuthFailure: "authenticationFailure", OIDUpsTrapOnBattery: "upsTrapOnBattery",
	OIDUpsTrapTestCompleted: "upsTrapTestCompleted", OIDUpsTrapAlarmEntryAdded: "upsTrapAlarmEntryAdded",
	OIDUpsTrapAlarmEntryRemoved: "upsTrapAlarmEntryRemoved",
}

// StandardTrapRules are on unless a gateway says standard_traps false.
func StandardTrapRules() []TrapRule {
	return []TrapRule{
		{Name: "linkDown", Raise: OIDLinkDown, Clear: OIDLinkUp, InstanceOID: oidIfIndex, Severity: "warning", Message: "Link down"},
		{Name: "upsAlarm", Raise: OIDUpsTrapAlarmEntryAdded, Clear: OIDUpsTrapAlarmEntryRemoved, InstanceOID: oidUpsAlarmDescr,
			Severity: "warning", Message: "UPS alarm"},
		{Name: "upsOnBattery", Raise: OIDUpsTrapOnBattery, Severity: "warning", Message: "UPS on battery"},
		{Name: "coldStart", Raise: OIDColdStart, Severity: "info", Message: "Agent restarted (cold start)"},
		{Name: "warmStart", Raise: OIDWarmStart, Severity: "info", Message: "Agent restarted (warm start)"},
		{Name: "authenticationFailure", Raise: OIDAuthFailure, Severity: "warning", Message: "SNMP authentication failure"},
	}
}

var validSeverity = map[string]bool{"info": true, "warning": true, "critical": true}

func parseTrapRules(v interface{}) ([]TrapRule, error) {
	list, ok := v.([]interface{})
	if !ok {
		return nil, nil
	}
	var out []TrapRule
	for i, item := range list {
		m, ok := item.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("trap_alarms[%d]: an object", i)
		}
		r := TrapRule{Name: cfgStr(m, "name"), Severity: strings.ToLower(cfgStr(m, "severity")),
			InstanceFrom: strings.ToLower(cfgStr(m, "instance_from")), Message: cfgStr(m, "message")}
		if r.Name == "" || strings.ContainsAny(r.Name, " /\t") {
			return nil, fmt.Errorf("trap_alarms[%d]: name is required, one word", i)
		}
		var err error
		if r.Raise, err = NormalizeOID(cfgStr(m, "raise")); err != nil {
			return nil, fmt.Errorf("trap_alarms[%d] raise: %w", i, err)
		}
		if s := cfgStr(m, "clear"); s != "" {
			if r.Clear, err = NormalizeOID(s); err != nil {
				return nil, fmt.Errorf("trap_alarms[%d] clear: %w", i, err)
			}
		}
		if s := cfgStr(m, "instance_oid"); s != "" {
			if r.InstanceOID, err = NormalizeOID(s); err != nil {
				return nil, fmt.Errorf("trap_alarms[%d] instance_oid: %w", i, err)
			}
		}
		if r.Severity == "" {
			r.Severity = "warning"
		}
		if !validSeverity[r.Severity] {
			return nil, fmt.Errorf("trap_alarms[%d] severity %q: info, warning or critical", i, r.Severity)
		}
		if r.InstanceFrom != "" && r.InstanceFrom != "value" && r.InstanceFrom != "index" {
			return nil, fmt.Errorf("trap_alarms[%d] instance_from %q: value or index", i, r.InstanceFrom)
		}
		out = append(out, r)
	}
	return out, nil
}

// Trap is a received trap or inform, as the driver keeps it.
type Trap struct {
	OID      string           `json:"trap_oid"`
	Name     string           `json:"trap_name"`
	Version  string           `json:"version"`
	Inform   bool             `json:"inform"`
	Source   string           `json:"source"`
	Varbinds []TrapVarbind    `json:"varbinds"`
	Raw      []gosnmp.SnmpPDU `json:"-"`
}

// TrapVarbind is one variable of a trap, as text.
type TrapVarbind struct {
	OID   string `json:"oid"`
	Name  string `json:"name,omitempty"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

// ParseTrap reads a received packet: the trap's OID (a v1 trap's generic
// and specific numbers turned into the v2 form, RFC 3584) and its varbinds
// (without sysUpTime and snmpTrapOID).
func ParseTrap(p *gosnmp.SnmpPacket) Trap {
	t := Trap{Inform: p.PDUType == gosnmp.InformRequest}
	switch p.Version {
	case gosnmp.Version1:
		t.Version = "1"
		g := p.GenericTrap
		if g >= 0 && g <= 5 {
			t.OID = fmt.Sprintf(".1.3.6.1.6.3.1.1.5.%d", g+1)
		} else {
			ent := p.Enterprise
			if !strings.HasPrefix(ent, ".") {
				ent = "." + ent
			}
			t.OID = fmt.Sprintf("%s.0.%d", ent, p.SpecificTrap)
		}
	case gosnmp.Version3:
		t.Version = "3"
	default:
		t.Version = "2c"
	}
	for _, v := range p.Variables {
		name := v.Name
		if !strings.HasPrefix(name, ".") {
			name = "." + name
		}
		if name == OIDSysUpTime {
			continue
		}
		if name == OIDSnmpTrapOID {
			if s, ok := v.Value.(string); ok {
				t.OID = s
				if !strings.HasPrefix(t.OID, ".") {
					t.OID = "." + t.OID
				}
			}
			continue
		}
		v.Name = name
		t.Raw = append(t.Raw, v)
		t.Varbinds = append(t.Varbinds, TrapVarbind{OID: strings.TrimPrefix(name, "."), Name: NameOf(name),
			Type: TypeName(v.Type), Value: Text(v)})
	}
	t.Name = TrapNames[t.OID]
	return t
}

// TrapAction is what a rule does with a trap.
type TrapAction struct {
	Rule     TrapRule
	Raise    bool   // raise (or, with Event, raise and clear at once); false: clear
	Event    bool   // the rule has no clearing trap
	Instance string // "" when the rule has no instance
	Severity string
	Message  string
}

// Key is the alarm's key: "linkDown/3", "upsOnBattery".
func (a *TrapAction) Key() string {
	if a.Instance == "" {
		return a.Rule.Name
	}
	return a.Rule.Name + "/" + a.Instance
}

// Match finds the first rule a trap raises or clears.
func Match(rules []TrapRule, t *Trap) (TrapAction, bool) {
	// A v1 trap of an SMIv2 notification arrives as enterprise.0.specific
	// (RFC 3584): upsTrapOnBattery, .1.3.6.1.2.1.33.2.1, as …33.2.0.1.
	alt := t.OID
	if i := strings.LastIndex(t.OID, ".0."); i > 0 && !strings.Contains(t.OID[i+3:], ".") {
		alt = t.OID[:i] + t.OID[i+2:]
	}
	for _, r := range rules {
		raise := t.OID == r.Raise || alt == r.Raise
		clear := r.Clear != "" && (t.OID == r.Clear || alt == r.Clear)
		if !raise && !clear {
			continue
		}
		a := TrapAction{Rule: r, Raise: raise, Event: r.Clear == "", Severity: r.Severity, Message: r.Message}
		if a.Severity == "" {
			a.Severity = "warning"
		}
		if r.InstanceOID != "" {
			a.Instance = instanceOf(&r, t.Raw)
		}
		// UPS-MIB: the alarm is a well-known one; its name is the instance
		// and its severity the one it deserves.
		if r.InstanceOID == oidUpsAlarmDescr && strings.HasPrefix("."+a.Instance, upsWellKnownAlarms) {
			n := strings.TrimPrefix("."+a.Instance, upsWellKnownAlarms)
			if w, ok := UPSAlarms[n]; ok {
				a.Instance = w.Name
				if r.Severity == "warning" {
					a.Severity = w.Severity
				}
			}
		}
		if a.Message == "" {
			a.Message = r.Name
		}
		return a, true
	}
	return TrapAction{}, false
}

func instanceOf(r *TrapRule, vars []gosnmp.SnmpPDU) string {
	for _, v := range vars {
		if v.Name != r.InstanceOID && !strings.HasPrefix(v.Name, r.InstanceOID+".") {
			continue
		}
		if r.InstanceFrom == "index" {
			return strings.TrimPrefix(strings.TrimPrefix(v.Name, r.InstanceOID), ".")
		}
		s := Text(v)
		s = strings.Map(func(c rune) rune {
			if c == ' ' || c == '/' || c == '\t' {
				return '-'
			}
			return c
		}, s)
		return s
	}
	return ""
}
