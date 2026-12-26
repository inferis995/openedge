package snmp

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
)

// TrapRule makes an alarm of a trap: Raise is the trap that raises it, Clear
// the one that clears it. Without Clear it is an event, raised and cleared at
// once: it is in the history of the alarms, and people are told. The instance
// tells one occurrence from another (which port is down, which alarm of the
// UPS): it is the value of a variable of the trap, or the index in its OID.
type TrapRule struct {
	Name        string
	Raise       string
	Clear       string
	InstanceOID string
	ByIndex     bool
	Severity    string // info, warning, critical
	Message     string
}

const (
	snmpTraps        = ".1.3.6.1.6.3.1.1.5"
	oidSnmpTrapOID   = ".1.3.6.1.6.3.1.1.4.1.0"
	upsAlarmDescr    = upsMIB + ".1.6.2.1.2"
	sysUpTime        = ".1.3.6.1.2.1.1.3.0"
	standardSeverity = "warning"
)

var trapNames = map[string]string{
	snmpTraps + ".1": "coldStart", snmpTraps + ".2": "warmStart", snmpTraps + ".3": "linkDown", snmpTraps + ".4": "linkUp",
	snmpTraps + ".5": "authenticationFailure", upsMIB + ".2.1": "upsTrapOnBattery", upsMIB + ".2.2": "upsTrapTestCompleted",
	upsMIB + ".2.3": "upsTrapAlarmEntryAdded", upsMIB + ".2.4": "upsTrapAlarmEntryRemoved",
}

// standardTrapRules are for the traps of SNMPv2-MIB, IF-MIB and UPS-MIB.
var standardTrapRules = []TrapRule{
	{Name: "linkDown", Raise: snmpTraps + ".3", Clear: snmpTraps + ".4", InstanceOID: ifEntry + ".1", Severity: "warning", Message: "Link down"},
	{Name: "upsAlarm", Raise: upsMIB + ".2.3", Clear: upsMIB + ".2.4", InstanceOID: upsAlarmDescr, Severity: standardSeverity, Message: "UPS alarm"},
	{Name: "upsOnBattery", Raise: upsMIB + ".2.1", Severity: "warning", Message: "UPS on battery"},
	{Name: "coldStart", Raise: snmpTraps + ".1", Severity: "info", Message: "Agent restarted (cold start)"},
	{Name: "warmStart", Raise: snmpTraps + ".2", Severity: "info", Message: "Agent restarted (warm start)"},
	{Name: "authenticationFailure", Raise: snmpTraps + ".5", Severity: "warning", Message: "SNMP authentication failure"},
}

func parseTrapRules(v interface{}) ([]TrapRule, error) {
	list, ok := v.([]interface{})
	if !ok && v != nil {
		return nil, errors.New("trap_alarms is a list of rules, each with name and raise")
	}
	var out []TrapRule
	for i, item := range list {
		m, _ := item.(map[string]interface{})
		r, err := parseTrapRule(m)
		if err != nil {
			return nil, fmt.Errorf("trap_alarms, rule %d: %w", i+1, err)
		}
		out = append(out, r)
	}
	return out, nil
}

func parseTrapRule(m map[string]interface{}) (TrapRule, error) {
	c := connconfig.Reader{Map: m}
	r := TrapRule{Name: c.Text("name"), Message: strings.TrimSpace(c.Text("message")),
		Severity: cmp.Or(strings.ToLower(c.Text("severity")), standardSeverity)}
	r.Message = cmp.Or(r.Message, r.Name)
	from := strings.ToLower(c.Text("instance_from"))
	r.ByIndex = from == "index"
	oid := func(key string, dst *string) {
		if s := c.Text(key); (s != "" || key == "raise") && c.Err == nil {
			if *dst, c.Err = NormalizeOID(s); c.Err != nil {
				c.Err = fmt.Errorf("%s: %w", key, c.Err)
			}
		}
	}
	oid("raise", &r.Raise)
	oid("clear", &r.Clear)
	oid("instance_oid", &r.InstanceOID)
	switch {
	case c.Err != nil:
		return r, c.Err
	case r.Name == "" || strings.ContainsAny(r.Name, " /\t"):
		return r, errors.New("name is one word, as doorOpen: the alarm's tag is trap:doorOpen")
	case !slices.Contains([]string{"info", "warning", "critical"}, r.Severity):
		return r, fmt.Errorf("severity is info, warning or critical, not %q", r.Severity)
	case from != "" && from != "value" && from != "index":
		return r, fmt.Errorf("instance_from is value or index, not %q", from)
	}
	return r, nil
}

// Trap is a trap or an inform that was received.
type Trap struct {
	OID      string
	Name     string // "" when it is not a standard one
	Version  string
	Inform   bool
	Source   string
	At       time.Time
	Varbinds []TrapVarbind
}

// TrapVarbind is a variable of a trap, as text.
type TrapVarbind struct {
	OID   string `json:"oid"`
	Name  string `json:"name,omitempty"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

// parseTrap reads a trap. One of v1 gets the OID it has in v2c (RFC 3584).
func parseTrap(p *gosnmp.SnmpPacket) Trap {
	t := Trap{Inform: p.PDUType == gosnmp.InformRequest, Version: map[gosnmp.SnmpVersion]string{gosnmp.Version1: "1",
		gosnmp.Version2c: "2c", gosnmp.Version3: "3"}[p.Version]}
	if p.Version == gosnmp.Version1 {
		t.OID = fmt.Sprintf("%s.0.%d", dotted(p.Enterprise), p.SpecificTrap)
		if p.GenericTrap >= 0 && p.GenericTrap < 6 {
			t.OID = fmt.Sprintf("%s.%d", snmpTraps, p.GenericTrap+1)
		}
	}
	for i := range p.Variables {
		v := &p.Variables[i]
		switch oid := dotted(v.Name); oid {
		case sysUpTime:
		case oidSnmpTrapOID:
			t.OID = dotted(Text(v))
		default:
			t.Varbinds = append(t.Varbinds, TrapVarbind{OID: oid[1:], Name: NameOf(oid), Type: TypeName(v.Type), Value: Text(v)})
		}
	}
	t.Name = trapNames[t.OID]
	return t
}

// TrapAction is what a rule makes of a trap.
type TrapAction struct {
	// Key is of the alarm: "linkDown/3", "upsOnBattery".
	Key      string
	Raise    bool
	Event    bool // raised and cleared at once
	Severity string
	Message  string
}

// Match finds the first rule a trap is for.
func Match(rules []TrapRule, t *Trap) (TrapAction, bool) {
	// The v1 form of a notification of an SMIv2 MIB has one 0 more:
	// upsTrapOnBattery, .1.3.6.1.2.1.33.2.1, arrives as ….33.2.0.1.
	short := t.OID
	if i := strings.LastIndex(t.OID, ".0."); i > 0 && !strings.Contains(t.OID[i+3:], ".") {
		short = t.OID[:i] + t.OID[i+2:]
	}
	for i := range rules {
		r := &rules[i]
		raise := t.OID == r.Raise || short == r.Raise
		if !raise && (r.Clear == "" || t.OID != r.Clear && short != r.Clear) {
			continue
		}
		a := TrapAction{Key: r.Name, Raise: raise, Event: r.Clear == "", Severity: r.Severity, Message: r.Message}
		instance := r.instance(t)
		// The table of the alarms of UPS-MIB has the well-known ones by OID.
		if n, ok := strings.CutPrefix("."+instance, upsWellKnownAlarms); ok && r.InstanceOID == upsAlarmDescr {
			if known, ok := UPSAlarms[n]; ok {
				instance = known.Name
				if r.Severity == standardSeverity {
					a.Severity = known.Severity
				}
			}
		}
		if instance != "" {
			a.Key += "/" + instance
			a.Message += ": " + instance
		}
		return a, true
	}
	return TrapAction{}, false
}

func (r *TrapRule) instance(t *Trap) string {
	if r.InstanceOID == "" {
		return ""
	}
	for _, v := range t.Varbinds {
		index, ok := strings.CutPrefix("."+v.OID, r.InstanceOID)
		if !ok || (index != "" && index[0] != '.') {
			continue
		}
		if r.ByIndex {
			return strings.TrimPrefix(index, ".")
		}
		s := []rune(strings.Join(strings.FieldsFunc(v.Value, func(c rune) bool { return c <= ' ' || c == '/' }), "-"))
		return string(s[:min(len(s), 80)])
	}
	return ""
}

// Receiver receives the traps and the informs sent to the gateway's port.
type Receiver struct {
	cfg  *GatewayConfig
	conn *net.UDPConn
	lib  *gosnmp.GoSNMP
	// engine is what this receiver is called: the one who receives an inform is
	// an SNMP engine too (RFC 3411). It is the enterprise of net-snmp, and a text.
	engine   string
	sources  []netip.Prefix
	resolved time.Time
}

// Listen opens the port for the traps.
func Listen(cfg *GatewayConfig, gateway int) (*Receiver, error) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: cfg.TrapPort}) //nolint:noctx // it does not wait
	if err != nil {
		return nil, err
	}
	r := &Receiver{cfg: cfg, conn: conn, lib: &gosnmp.GoSNMP{Version: cfg.Version}, engine: "\x80\x00\x1f\x88\x04openedge-" + strconv.Itoa(gateway)}
	if cfg.Version == gosnmp.Version3 {
		r.lib.SecurityModel, r.lib.MsgFlags, r.lib.SecurityParameters = gosnmp.UserSecurityModel, cfg.SecurityLevel, cfg.user()
		users := gosnmp.NewSnmpV3SecurityParametersTable(r.lib.Logger)
		if err := users.Add(cfg.Username, cfg.user()); err != nil {
			_ = conn.Close()
			return nil, err
		}
		r.lib.SetTrapSecurityParametersTable(users)
	}
	return r, nil
}

// Run receives until ctx ends or the port fails, and closes the port. take does
// not wait: it is false when there is no room, and then an inform is not
// confirmed, so the device sends it again.
func (r *Receiver) Run(ctx context.Context, take func(Trap) bool) error {
	defer func() { _ = r.conn.Close() }()
	defer context.AfterFunc(ctx, func() { _ = r.conn.Close() })()
	for buf := make([]byte, 65535); ; {
		n, from, err := r.conn.ReadFromUDPAddrPort(buf)
		switch {
		case ctx.Err() != nil:
			return nil
		case err != nil:
			return err
		}
		bg.Guard("a trap", func() {
			source := from.Addr().Unmap()
			answer, err := r.receive(ctx, bytes.Clone(buf[:n]), source, take)
			if err != nil {
				log.Printf("a trap of %s was not taken: %v", source, err)
			}
			if answer != nil {
				if msg, err := answer.MarshalMsg(); err == nil {
					_, _ = r.conn.WriteToUDPAddrPort(msg, from)
				}
			}
		})
	}
}

// receive takes a message, and gives what is to be answered.
func (r *Receiver) receive(ctx context.Context, msg []byte, from netip.Addr, take func(Trap) bool) (*gosnmp.SnmpPacket, error) {
	if !r.allowed(ctx, from) {
		return nil, errors.New("trap_sources does not have it")
	}
	if r.cfg.Version == gosnmp.Version3 {
		if answer := r.whoAmI(msg); answer != nil {
			return answer, nil
		}
	}
	p, err := r.lib.UnmarshalTrap(msg, false)
	switch {
	case err != nil:
		return nil, err
	case p.PDUType != gosnmp.Trap && p.PDUType != gosnmp.SNMPv2Trap && p.PDUType != gosnmp.InformRequest:
		return nil, errors.New("it is not a trap")
	case p.Version != gosnmp.Version3 && r.cfg.TrapCommunity == "":
		return nil, errors.New("it is of v1 or v2c, and trap_community is not set")
	case p.Version != gosnmp.Version3 && p.Community != r.cfg.TrapCommunity:
		return nil, errors.New("it has another community")
	}
	t := parseTrap(p)
	t.Source, t.At = from.String(), time.Now()
	if !take(t) {
		return nil, errors.New("too many at once")
	}
	if !t.Inform {
		return nil, nil
	}
	p.PDUType, p.Error, p.ErrorIndex = gosnmp.GetResponse, gosnmp.NoError, 0
	return p, nil
}

// allowed says whether an address is in trap_sources. For one that is not, the
// names in there are resolved again: they can have moved.
func (r *Receiver) allowed(ctx context.Context, from netip.Addr) bool {
	in := func() bool {
		return slices.ContainsFunc(r.sources, func(n netip.Prefix) bool { return n.Contains(from) })
	}
	if in() || time.Since(r.resolved) < time.Minute {
		return in()
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	found, err := r.cfg.ResolveSources(ctx)
	if err != nil {
		log.Printf("trap_sources: %v", err)
	}
	r.sources, r.resolved = found, time.Now()
	return in()
}

// whoAmI answers the message with which a v3 device asks, before its first
// inform, which engine this is (RFC 3414, 4). It is nil for any other.
func (r *Receiver) whoAmI(msg []byte) *gosnmp.SnmpPacket {
	p, err := (&gosnmp.GoSNMP{Version: gosnmp.Version2c}).SnmpDecodePacket(msg)
	if err != nil || p.Version != gosnmp.Version3 || p.MsgFlags != gosnmp.Reportable || len(p.Variables) > 0 {
		return nil
	}
	u, ok := p.SecurityParameters.(*gosnmp.UsmSecurityParameters)
	if !ok || u.AuthoritativeEngineID != "" {
		return nil
	}
	u.AuthoritativeEngineID, p.ContextEngineID = r.engine, r.engine
	p.PDUType, p.MsgFlags = gosnmp.Report, gosnmp.NoAuthNoPriv
	p.Variables = []gosnmp.SnmpPDU{{Name: ".1.3.6.1.6.3.15.1.1.4.0", Type: gosnmp.Counter32, Value: uint32(1)}} // usmStatsUnknownEngineIDs
	return p
}
