// Package siem streams OpenEdge's security events to a SIEM
// (docs/modules/SIEM.md): the audit trail (sign-ins and failures, lockouts,
// permission and configuration changes, writes to the plant, electronic
// signatures, incident changes), the alarms and, later, the OT findings.
//
// The database queues each event for every destination that wants it, in
// the transaction that wrote it (internal/db/siem.go); this package
// formats the queued events (RFC 5424, CEF, LEEF, JSON, Splunk HEC,
// Elastic bulk) and delivers them over syslog UDP/TCP/TLS or HTTPS, at
// least once, one sender per destination across every server sharing the
// database.
package siem

import (
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Event is a queued security event.
type Event struct {
	QueueID  int64
	UID      string
	OrgID    *int
	OrgName  string
	Category string
	Severity int
	Time     time.Time
	Payload  map[string]interface{}
}

// Categories of events (docs/modules/SIEM.md).
var Categories = []string{"auth", "access", "config", "command", "esign", "alarm", "incident", "export", "audit", "security", "ot_finding"}

func (e *Event) str(k string) string {
	switch v := e.Payload[k].(type) {
	case string:
		return v
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		raw, _ := json.Marshal(v)
		return string(raw)
	}
}

// Name is the event's name: login_failed, tag.write, alarm.active and so on.
func (e *Event) Name() string {
	if n := e.str("event"); n != "" {
		return n
	}
	if n := e.str("action"); n != "" {
		return n
	}
	return e.Category
}

// Action is the action recorded (the audit action).
func (e *Event) Action() string {
	if a := e.str("action"); a != "" {
		return a
	}
	return e.Name()
}

// Outcome is success or failure.
func (e *Event) Outcome() string {
	if o := e.str("outcome"); o != "" {
		return o
	}
	return "success"
}

// User is who acted.
func (e *Event) User() string { return e.str("username") }

// UserID is the user's id, "" when none.
func (e *Event) UserID() string { return e.str("user_id") }

// SourceIP is the address the action came from, when it is an address.
func (e *Event) SourceIP() string {
	ip := strings.TrimSpace(e.str("src_ip"))
	if ip == "" || ip == "0.0.0.0" || net.ParseIP(ip) == nil {
		return ""
	}
	return ip
}

// Details is the event's details as compact JSON ("" when none).
func (e *Event) Details() string {
	v, ok := e.Payload["details"]
	if !ok || v == nil {
		return ""
	}
	raw, _ := json.Marshal(v)
	if string(raw) == "{}" || string(raw) == "null" {
		return ""
	}
	return string(raw)
}

// Message is the event in one line of words.
func (e *Event) Message() string {
	var b strings.Builder
	b.WriteString(e.Name())
	if e.Category == "alarm" {
		if t := e.str("tag"); t != "" {
			b.WriteString(" " + t)
		}
		if s := e.str("alarm_severity"); s != "" {
			b.WriteString(" (" + s + ")")
		}
		if m := e.str("message"); m != "" {
			b.WriteString(": " + m)
		}
	}
	if u := e.User(); u != "" {
		b.WriteString(" by " + u)
	}
	if ip := e.SourceIP(); ip != "" {
		b.WriteString(" from " + ip)
	}
	if e.Outcome() == "failure" {
		b.WriteString(" [failure]")
	}
	if e.OrgName != "" {
		b.WriteString(" — " + e.OrgName)
	}
	return b.String()
}

// SeverityLabel names a 0–10 severity.
func SeverityLabel(s int) string {
	switch {
	case s >= 9:
		return "critical"
	case s >= 7:
		return "high"
	case s >= 4:
		return "medium"
	default:
		return "low"
	}
}

// SyslogSeverity maps 0–10 to the RFC 5424 severity (0 emergency … 7
// debug).
func SyslogSeverity(s int) int {
	switch {
	case s >= 9:
		return 2 // critical
	case s >= 8:
		return 3 // error
	case s >= 6:
		return 4 // warning
	case s >= 4:
		return 5 // notice
	case s >= 2:
		return 6 // informational
	default:
		return 7 // debug
	}
}

// Options shape the formats.
type Options struct {
	Hostname string
	AppName  string
	Version  string
	// Facility of RFC 5424 (1–23; 0, the kernel's, is not used): 13 "log
	// audit" by default.
	Facility int
	// SDID is the structured-data id; "openedge@32473" by default (32473
	// is the documentation enterprise number of RFC 5612: put your own).
	SDID string
	// BOM: start an RFC 5424 MSG with the UTF-8 byte order mark, as the
	// RFC asks of a UTF-8 message.
	BOM bool
	// Elastic and Splunk.
	Index      string
	SourceType string
}

func (o *Options) defaults() {
	if o.AppName == "" {
		o.AppName = "openedge"
	}
	if o.Hostname == "" {
		o.Hostname = "-"
	}
	if o.Version == "" {
		o.Version = "1"
	}
	if o.Facility <= 0 || o.Facility > 23 {
		o.Facility = 13
	}
	if o.SDID == "" {
		o.SDID = "openedge@32473"
	}
	if o.Index == "" {
		o.Index = "openedge-security"
	}
	if o.SourceType == "" {
		o.SourceType = "openedge:security"
	}
}

// ---- RFC 5424 ---------------------------------------------------------------

// printable keeps the printable US-ASCII of an RFC 5424 header field (no
// spaces), at most max characters; "-" when nothing is left.
func printable(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if r > 32 && r < 127 {
			b.WriteRune(r)
		}
		if b.Len() >= max {
			break
		}
	}
	if b.Len() == 0 {
		return "-"
	}
	return b.String()
}

// sdEscape escapes a PARAM-VALUE: '"', '\' and ']' take a backslash
// (RFC 5424 §6.3.3).
func sdEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `]`, `\]`)
	return r.Replace(toValidUTF8(s))
}

func toValidUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "�")
}

// sdName keeps the characters an SD-NAME may hold: printable US-ASCII but
// '=', ' ', ']' and '"', at most 32.
func sdName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r > 32 && r < 127 && r != '=' && r != ']' && r != '"' {
			b.WriteRune(r)
		}
		if b.Len() >= 32 {
			break
		}
	}
	return b.String()
}

// pri is the PRI value of an event.
func pri(o *Options, sev int) int { return o.Facility*8 + SyslogSeverity(sev) }

func header(e *Event, o *Options, msgid string) string {
	ts := e.Time.UTC().Format("2006-01-02T15:04:05.000000Z07:00")
	return fmt.Sprintf("<%d>1 %s %s %s - %s", pri(o, e.Severity), ts, printable(o.Hostname, 255), printable(o.AppName, 48), printable(msgid, 32))
}

// structured is the event's structured data element.
func structured(e *Event, o *Options) string {
	params := [][2]string{{"uid", e.UID}, {"category", e.Category}, {"severity", strconv.Itoa(e.Severity)},
		{"event", e.Name()}, {"action", e.Action()}, {"outcome", e.Outcome()}}
	if e.OrgID != nil {
		params = append(params, [2]string{"org_id", strconv.Itoa(*e.OrgID)})
	}
	if e.OrgName != "" {
		params = append(params, [2]string{"org", e.OrgName})
	}
	if u := e.User(); u != "" {
		params = append(params, [2]string{"user", u})
	}
	if ip := e.SourceIP(); ip != "" {
		params = append(params, [2]string{"src", ip})
	}
	if h := e.str("audit_hash"); h != "" {
		params = append(params, [2]string{"audit_hash", h})
	}
	var b strings.Builder
	b.WriteString("[" + sdName(o.SDID))
	for _, p := range params {
		b.WriteString(" " + sdName(p[0]) + `="` + sdEscape(p[1]) + `"`)
	}
	b.WriteString("]")
	return b.String()
}

// RFC5424 is the event as an RFC 5424 message: header, structured data
// with the event's fields, the message in words (and the details as JSON).
func RFC5424(e *Event, opt *Options) string {
	o := *opt
	o.defaults()
	msg := e.Message()
	if d := e.Details(); d != "" {
		msg += " " + d
	}
	bom := ""
	if o.BOM {
		bom = "\ufeff"
	}
	return header(e, &o, e.Category) + " " + structured(e, &o) + " " + bom + toValidUTF8(msg)
}

// InSyslog wraps a body (CEF, LEEF, JSON) in an RFC 5424 header with no
// structured data, the way SIEMs ingest them over syslog.
func InSyslog(e *Event, opt *Options, body string) string {
	o := *opt
	o.defaults()
	return header(e, &o, e.Category) + " - " + body
}

// ---- CEF --------------------------------------------------------------------

// cefHeader escapes a CEF header field: '\' and '|' take a backslash; a
// line break becomes a space.
func cefHeader(s string) string {
	s = strings.NewReplacer(`\`, `\\`, `|`, `\|`, "\r\n", " ", "\n", " ", "\r", " ").Replace(toValidUTF8(s))
	return s
}

// cefValue escapes a CEF extension value: '\' and '=' take a backslash;
// line breaks are written as \n and \r.
func cefValue(s string) string {
	return strings.NewReplacer(`\`, `\\`, `=`, `\=`, "\r\n", `\n`, "\n", `\n`, "\r", `\r`).Replace(toValidUTF8(s))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// CEF is the event in ArcSight Common Event Format (version 0): vendor
// OpenEdge, the event's action as the signature id, its severity 0–10, and
// standard extension keys (docs/modules/SIEM.md, field mapping).
func CEF(e *Event, opt *Options) string {
	o := *opt
	o.defaults()
	h := []string{"CEF:0", "OpenEdge", "OpenEdge", cefHeader(o.Version), cefHeader(truncate(e.Action(), 1023)), cefHeader(truncate(e.Message(), 512)),
		strconv.Itoa(clamp(e.Severity, 0, 10))}
	ext := [][2]string{
		{"rt", strconv.FormatInt(e.Time.UnixMilli(), 10)},
		{"cat", e.Category},
		{"act", e.Name()},
		{"outcome", e.Outcome()},
		{"externalId", e.UID},
		{"dvchost", o.Hostname},
	}
	if u := e.User(); u != "" {
		ext = append(ext, [2]string{"suser", u})
	}
	if id := e.UserID(); id != "" {
		ext = append(ext, [2]string{"suid", id})
	}
	if ip := e.SourceIP(); ip != "" {
		ext = append(ext, [2]string{"src", ip})
	}
	if ua := e.str("user_agent"); ua != "" {
		ext = append(ext, [2]string{"requestClientApplication", truncate(ua, 1023)})
	}
	if e.OrgID != nil {
		ext = append(ext, [2]string{"cs1Label", "orgId"}, [2]string{"cs1", strconv.Itoa(*e.OrgID)})
	}
	if e.OrgName != "" {
		ext = append(ext, [2]string{"cs2Label", "orgName"}, [2]string{"cs2", e.OrgName})
	}
	if d := e.Details(); d != "" {
		ext = append(ext, [2]string{"cs3Label", "details"}, [2]string{"cs3", truncate(d, 4000)})
	}
	if h := e.str("audit_hash"); h != "" {
		ext = append(ext, [2]string{"cs4Label", "auditHash"}, [2]string{"cs4", h})
	}
	if e.Category == "alarm" {
		ext = append(ext, [2]string{"cs5Label", "tag"}, [2]string{"cs5", e.str("tag")})
	}
	ext = append(ext, [2]string{"msg", truncate(e.Message(), 1023)})
	parts := make([]string, 0, len(ext))
	for _, kv := range ext {
		if kv[1] == "" || kv[1] == "-" {
			continue
		}
		parts = append(parts, kv[0]+"="+cefValue(kv[1]))
	}
	return strings.Join(h, "|") + "|" + strings.Join(parts, " ")
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ---- LEEF ---------------------------------------------------------------------

// LEEFDelimiter separates LEEF 2.0 attributes (declared in the header).
const LEEFDelimiter = '^'

// leefHeader escapes a LEEF header field like CEF's.
func leefHeader(s string) string { return cefHeader(s) }

// leefValue escapes an attribute value: '\' and the delimiter take a
// backslash; line breaks and tabs are written as \n, \r and \t.
func leefValue(s string) string {
	return strings.NewReplacer(`\`, `\\`, string(LEEFDelimiter), `\`+string(LEEFDelimiter), "\r\n", `\n`, "\n", `\n`, "\r", `\r`, "\t", `\t`).
		Replace(toValidUTF8(s))
}

// LEEF is the event in IBM QRadar's Log Event Extended Format 2.0, with
// '^' as the declared delimiter and QRadar's predefined keys where one
// fits (devTime, cat, sev, usrName, src).
func LEEF(e *Event, opt *Options) string {
	o := *opt
	o.defaults()
	h := "LEEF:2.0|OpenEdge|OpenEdge|" + leefHeader(o.Version) + "|" + leefHeader(truncate(e.Action(), 255)) + "|" + string(LEEFDelimiter) + "|"
	attrs := [][2]string{
		{"devTime", e.Time.UTC().Format("2006-01-02T15:04:05.000Z")},
		{"devTimeFormat", "yyyy-MM-dd'T'HH:mm:ss.SSSX"},
		{"cat", e.Category},
		{"sev", strconv.Itoa(clamp(e.Severity, 1, 10))},
		{"eventName", e.Name()},
		{"outcome", e.Outcome()},
		{"externalId", e.UID},
	}
	if u := e.User(); u != "" {
		attrs = append(attrs, [2]string{"usrName", u})
	}
	if ip := e.SourceIP(); ip != "" {
		attrs = append(attrs, [2]string{"src", ip})
	}
	if e.OrgID != nil {
		attrs = append(attrs, [2]string{"orgId", strconv.Itoa(*e.OrgID)})
	}
	if e.OrgName != "" {
		attrs = append(attrs, [2]string{"orgName", e.OrgName})
	}
	if e.Category == "alarm" {
		attrs = append(attrs, [2]string{"resource", e.str("tag")})
	}
	if d := e.Details(); d != "" {
		attrs = append(attrs, [2]string{"details", truncate(d, 4000)})
	}
	attrs = append(attrs, [2]string{"msg", truncate(e.Message(), 1023)})
	parts := make([]string, 0, len(attrs))
	for _, kv := range attrs {
		if kv[1] == "" {
			continue
		}
		parts = append(parts, kv[0]+"="+leefValue(kv[1]))
	}
	return h + strings.Join(parts, string(LEEFDelimiter))
}

// ---- JSON (ECS-style) -------------------------------------------------------

var ecsCategory = map[string]string{"auth": "authentication", "access": "iam", "config": "configuration", "incident": "intrusion_detection"}

// Document is the event as a JSON object, with Elastic Common Schema
// field names where one fits and the rest under "openedge" (docs/modules/SIEM.md).
func Document(e *Event, opt *Options) map[string]interface{} {
	o := *opt
	o.defaults()
	ev := map[string]interface{}{"id": e.UID, "kind": "event", "action": e.Name(), "outcome": e.Outcome(), "severity": e.Severity,
		"created": e.Time.UTC().Format(time.RFC3339Nano), "dataset": "openedge." + e.Category, "module": "openedge"}
	if c, ok := ecsCategory[e.Category]; ok {
		ev["category"] = []string{c}
	}
	doc := map[string]interface{}{
		"@timestamp": e.Time.UTC().Format(time.RFC3339Nano),
		"message":    e.Message(),
		"event":      ev,
		"observer":   map[string]interface{}{"vendor": "OpenEdge", "product": "OpenEdge", "version": o.Version, "hostname": o.Hostname},
		"log":        map[string]interface{}{"level": SeverityLabel(e.Severity)},
	}
	if u := e.User(); u != "" {
		user := map[string]interface{}{"name": u}
		if id := e.UserID(); id != "" {
			user["id"] = id
		}
		doc["user"] = user
	}
	if ip := e.SourceIP(); ip != "" {
		doc["source"] = map[string]interface{}{"ip": ip}
	}
	if ua := e.str("user_agent"); ua != "" {
		doc["user_agent"] = map[string]interface{}{"original": ua}
	}
	if e.OrgID != nil {
		org := map[string]interface{}{"id": strconv.Itoa(*e.OrgID)}
		if e.OrgName != "" {
			org["name"] = e.OrgName
		}
		doc["organization"] = org
	}
	oe := map[string]interface{}{"category": e.Category, "severity_label": SeverityLabel(e.Severity), "source": e.str("source"), "action": e.Action()}
	keys := make([]string, 0, len(e.Payload))
	for k := range e.Payload {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch k {
		case "source", "event", "action", "outcome", "username", "user_id", "src_ip", "user_agent":
			continue
		}
		oe[k] = e.Payload[k]
	}
	doc["openedge"] = oe
	return doc
}

// JSON is the document in one line.
func JSON(e *Event, opt *Options) string {
	raw, _ := json.Marshal(Document(e, opt))
	return string(raw)
}

// HEC is the event as a Splunk HTTP Event Collector event.
func HEC(e *Event, opt *Options) string {
	o := *opt
	o.defaults()
	m := map[string]interface{}{"time": float64(e.Time.UnixMilli()) / 1000, "host": o.Hostname, "source": "openedge",
		"sourcetype": o.SourceType, "event": Document(e, &o)}
	if o.Index != "" && o.Index != "openedge-security" {
		m["index"] = o.Index
	}
	raw, _ := json.Marshal(m)
	return string(raw)
}

// Bulk is the event as the two lines of an Elastic/OpenSearch bulk
// request: a create with the event's uid as the document id (a resent
// event is refused as a conflict, not stored twice), then the document.
func Bulk(e *Event, opt *Options) string {
	o := *opt
	o.defaults()
	meta, _ := json.Marshal(map[string]interface{}{"create": map[string]interface{}{"_index": o.Index, "_id": e.UID}})
	return string(meta) + "\n" + JSON(e, &o)
}

// Format renders an event in a destination's format (the syslog body for
// a syslog transport).
func Format(format string, e *Event, o *Options, syslog bool) string {
	switch format {
	case "rfc5424":
		return RFC5424(e, o)
	case "cef":
		if syslog {
			return InSyslog(e, o, CEF(e, o))
		}
		return CEF(e, o)
	case "leef":
		if syslog {
			return InSyslog(e, o, LEEF(e, o))
		}
		return LEEF(e, o)
	case "splunk_hec":
		return HEC(e, o)
	case "elastic_bulk":
		return Bulk(e, o)
	default: // json, json_lines
		if syslog {
			return InSyslog(e, o, JSON(e, o))
		}
		return JSON(e, o)
	}
}
