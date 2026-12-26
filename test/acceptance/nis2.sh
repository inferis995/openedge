# NIS2 incidents and the SIEM export (docs/modules/NIS2_INCIDENTS.md, docs/modules/SIEM.md),
# read by run.sh after the assessment section: its helpers (api, aapi, rapi,
# check, json, psqlq…), the acceptance organization (2) with its operator,
# the rival, the consultant of the assessment section (CONS_ID, CONS_TOKEN),
# the test SMTP relay (mail in $WORK/mail) and the Compliance pack's audit
# chain.
#
# A user of organization 2 becomes a security officer and contact of its
# incident team and sets the organization's identity. The operator opens an
# incident from an alarm of the console (once: asking again finds it; the
# rival cannot); its awareness 23 h 10 min ago puts the early warning 50
# minutes away: the officer gets one e-mail warning (the 1 h threshold, not
# also the 6 h one). The deadlines (24 h, 72 h from awareness, the final
# report provisional), the significance decision, the drafts in Italian and
# English with what is missing and the PDF; the MCP server reads a draft but
# cannot record a submission; the officer records it with its protocol: the
# snapshot's hash is in the audit trail, the report cannot change, its PDF
# carries the protocol, a change behind the database's back is found. The
# consultant assigned as assessor sees no incident until it is in the team,
# and then only reads. A drill stays out of the KPIs. The SIEM: a syslog TCP
# listener receives a failed sign-in, a write to a PLC and an incident change
# in CEF; an HTTP sink down takes them once it is back, with no duplicate;
# the test button; another organization reaches none of it; switched off,
# the module answers 403.

echo "== Sicurezza OT: NIS2 incidents and SIEM export"
n2q() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "$1"; }
iso() { python3 -c "import datetime; print((datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(minutes=$1)).strftime('%Y-%m-%dT%H:%M:%SZ'))"; }
n2pdf() { # n2pdf FILE WORD…: the words the PDF's text lacks
	"$BACNET_PY" -c "
import sys, pypdf
t = ' '.join(p.extract_text() for p in pypdf.PdfReader(sys.argv[1]).pages)
print(' '.join(w for w in sys.argv[2:] if w not in t))" "$@" 2> /dev/null
}

check "the catalog: nis2_incidents and siem_export in the Sicurezza OT pack" "ot_security ['/api/incidents'] ot_security ['/api/siem']" \
	"$(api GET /modules/catalog > /dev/null; python3 -c "
import json; m = {x['key']: x for x in json.load(open('$WORK/last.json'))['modules']}
print(m['nis2_incidents']['pack'], m['nis2_incidents']['api_prefixes'], m['siem_export']['pack'], m['siem_export']['api_prefixes'])")"

# ── The incident team and the organization's identity ────────────────────
REF_PASS='Referente-Pass-2026!'
api POST /users "{\"username\":\"referente\",\"password\":\"$REF_PASS\",\"role\":\"user\",\"org_id\":2,\"full_name\":\"Rita Referente\"}" > /dev/null
REF_ID=$(n2q "SELECT id FROM users WHERE username = 'referente'")
n2q "UPDATE users SET email = 'referente@acceptance.test' WHERE id = $REF_ID" > /dev/null
REF_TOKEN=$(curl -s -X POST "$API/auth/login" -H 'Content-Type: application/json' \
	-d "{\"username\":\"referente\",\"password\":\"$REF_PASS\"}" | python3 -c 'import sys,json; print(json.load(sys.stdin)["token"])')
fapi() { # as the security officer of organization 2
	curl -s -o "$WORK/last.json" -w '%{http_code}' -X "$1" "$API$2" -H "Authorization: Bearer $REF_TOKEN" \
		-H 'Content-Type: application/json' -H 'X-Organization-ID: 2' ${3:+-d "$3"}
}
check "a user is not a manager before it is in the team" "200 False" "$(fapi GET /incidents/me) $(json '["manager"]')"
check "the operator cannot change the team" 403 "$(aapi PUT "/incidents/team/$REF_ID" '{"officer":true,"contact":true}')"
check "the administrator makes it security officer and contact" 200 "$(api PUT "/incidents/team/$REF_ID" '{"officer":true,"contact":true}')"
check "now it manages" True "$(fapi GET /incidents/me > /dev/null; json '["manager"]')"
check "the officer sets the identity the notifications carry and warnings at 6 h and 1 h by e-mail" "200 important IT-NIS-ACC-0001" \
	"$(fapi PUT /incidents/settings '{"legal_name":"Acceptance S.p.A.","entity_type":"important","sector":"Fabbricazione","acn_code":"IT-NIS-ACC-0001",
		"contact_name":"Rita Referente","contact_email":"sicurezza@acceptance.test",
		"csirt_name":"Rita Referente","csirt_email":"csirt@acceptance.test","csirt_phone":"+39 081 0000000","alert_hours":[6,1],"alert_channels":["email"]}') \
$(json '["entity_type"]') $(json '["acn_code"]')"
check "the operator cannot" 403 "$(aapi PUT /incidents/settings '{"acn_code":"x"}')"

# ── From an alarm of the console ─────────────────────────────────────────
ALARM=$(n2q "SELECT e.id FROM alarm_events e JOIN tags t ON t.id = e.tag_id JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
	JOIN sites s ON s.id = a.site_id WHERE s.org_id = 2 ORDER BY e.id DESC LIMIT 1")
ALARM_TAG=$(n2q "SELECT t.alias FROM alarm_events e JOIN tags t ON t.id = e.tag_id WHERE e.id = $ALARM ORDER BY e.trigger_time DESC LIMIT 1")
check "the operator opens an incident from an alarm: the alarm's context carried" "201 alarm $ALARM_TAG $ALARM open" \
	"$(aapi POST /incidents/from-alarm "{\"alarm_event_id\":$ALARM}") $(json '["source"]') $(json '["source_ref"]["tag"]') $(json '["alarm_event_id"]') $(json '["status"]')"
INC=$(json '["id"]')
INC_NUM=$(json '["number"]')
check "asking again finds it" "200 $INC" "$(aapi POST /incidents/from-alarm "{\"alarm_event_id\":$ALARM}") $(json '["id"]')"
check "the rival cannot open one from our alarm" 404 "$(rapi POST /incidents/from-alarm "{\"alarm_event_id\":$ALARM}")"
check "the operator reports but does not manage" 403 "$(aapi PUT "/incidents/$INC" '{"severity":"critical"}')"

# ── Deadlines and the warning at the threshold ───────────────────────────
DET=$(iso -1400)
AWARE=$(iso -1390)
check "aware 23 h 10 min ago: early warning in 50 minutes, notification at awareness + 72 h, final provisional" "200 early_warning True True True" \
	"$(fapi PUT "/incidents/$INC" "{\"detected_at\":\"$DET\",\"aware_at\":\"$AWARE\",\"severity\":\"high\"}") $(python3 -c "
import json, datetime
x = json.load(open('$WORK/last.json'))
p = lambda s: datetime.datetime.fromisoformat(s.replace('Z', '+00:00'))
d = {d['stage']: d for d in x['deadlines']}
aw = p(x['aware_at'])
print(x['next_deadline']['stage'], 2700 < x['next_deadline']['remaining_seconds'] <= 3000,
      p(d['notification']['due_at']) - aw == datetime.timedelta(hours=72), d['final']['provisional'])")"
n2mail() { # the warnings about the incident: count, recipients, subjects
	python3 -c "
import email, email.header, glob, sys
from email import policy
found = []
for f in sorted(glob.glob('$WORK/mail/*.eml')):
    m = email.message_from_binary_file(open(f, 'rb'), policy=policy.default)
    if '$INC_NUM' in str(m['Subject']):
        found.append((str(m['To']), str(m['Subject'])))
print(len(found), ' '.join(sorted({t for t, _ in found})), ' | '.join(s for _, s in found))"
}
for _ in $(seq 30); do [ "$(n2mail | cut -d' ' -f1)" -ge 1 ] && break; sleep 1; done
sleep 4
check "one e-mail warning to the officer: the 1 h threshold, not also the 6 h one" "1 referente@acceptance.test True" \
	"$(n2mail | python3 -c "import sys; n, to, rest = sys.stdin.read().split(' ', 2); print(n, to, 'entro 1 h' in rest and 'Pre-notifica' in rest)")"
check "the warning is in the timeline" 1 "$(n2q "SELECT count(*) FROM incident_timeline WHERE incident_id = $INC AND kind = 'alert'")"

# ── Significance, drafts, PDF ────────────────────────────────────────────
check "the officer decides: significant, with the helper's suggestion recorded" "200 True significant" \
	"$(fapi PUT "/incidents/$INC/significance" '{"answers":{"op_disruption":"yes","financial_loss":"unknown"},"significant":true,"rationale":"linea ferma"}') \
$(json '["significant"]') $(json '["significance"]["suggestion"]["verdict"]')"
check "the early warning's draft says what is missing" "False ['malicious', 'cross_border']" \
	"$(fapi GET "/incidents/$INC/drafts/early_warning?lang=it" > /dev/null; python3 -c "
import json; d = json.load(open('$WORK/last.json')); print(d['complete'], [m for m in d['missing'] if m != 'title'])")"
fapi PUT "/incidents/$INC" '{"description":"Scrittura non autorizzata sul PLC della linea 2","impact":{"malicious":"yes","cross_border":false,"services_disrupted":"Linea 2 ferma","geographic_spread":"local"},
	"iocs":[{"type":"ip","value":"203.0.113.77","note":"origine"}]}' > /dev/null
check "complete now, in Italian with the entity's identity, and in English" "True IT-NIS-ACC-0001 Pre-notifica (preallarme) Early warning" \
	"$(fapi GET "/incidents/$INC/drafts/early_warning?lang=it" > /dev/null; json '["complete"]') $(python3 -c "
import json; d = json.load(open('$WORK/last.json')); print([f['value'] for f in d['entity'] if f['key'] == 'acn_code'][0], d['stage_name'])") \
$(fapi GET "/incidents/$INC/drafts/early_warning?lang=en" > /dev/null; json '["stage_name"]')"
curl -s -o "$WORK/n2-notif.pdf" "$API/incidents/$INC/drafts/notification/report.pdf?lang=it" -H "Authorization: Bearer $REF_TOKEN" -H 'X-Organization-ID: 2'
check "the notification's PDF: the stage, the number, the entity, the IoC" "" \
	"$(n2pdf "$WORK/n2-notif.pdf" "Notifica dell" "$INC_NUM" "IT-NIS-ACC-0001" "203.0.113.77" "Acceptance S.p.A.")"

# ── MCP: reads, never records ─────────────────────────────────────────────
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"get_incident_draft\",\"arguments\":{\"incident_id\":$INC,\"stage\":\"notification\",\"lang\":\"en\"}}}" \
	"{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"tools/call\",\"params\":{\"name\":\"assess_incident_significance\",\"arguments\":{\"incident_id\":$INC,\"answers\":{\"op_disruption\":\"yes\"},\"significant\":false}}}" \
	'{"jsonrpc":"2.0","id":4,"method":"tools/list","params":{}}' \
	| OPENEDGE_TOKEN=$REF_TOKEN OPENEDGE_ORG_ID=2 timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-n2.out" 2> "$WORK/mcp-n2.log"
check "MCP: the draft in English; an agent's 'not significant' dropped; ten tools, none records or signs" "Incident notification True 10 0" \
	"$(python3 -c "
import json, re
raw = open('$WORK/mcp-n2.out').read()
msgs = {}
for at in [x.start() for x in re.finditer(r'\{\"jsonrpc\"', raw)]:
    m = json.JSONDecoder().raw_decode(raw[at:])[0]
    msgs[m.get('id')] = m
d = json.loads(msgs[2]['result']['content'][0]['text'])
s = json.loads(msgs[3]['result']['content'][0]['text'])
names = [t['name'] for t in msgs[4]['result']['tools'] if 'incident' in t['name'] or 'siem' in t['name']]
print(d['stage_name'], s['significant'], len(names), len([n for n in names if 'submit' in n or n.startswith('sign') or 'record' in n]))" 2> /dev/null)"
check "a submission marked as coming from the MCP server is refused" 403 \
	"$(curl -s -o /dev/null -w '%{http_code}' -X POST "$API/incidents/$INC/reports" -H "Authorization: Bearer $REF_TOKEN" -H 'X-Organization-ID: 2' \
		-H 'X-OpenEdge-Client: mcp' -H 'Content-Type: application/json' -d '{"stage":"early_warning","protocol":"x"}')"

# ── The submission, recorded and frozen ──────────────────────────────────
check "the operator cannot record a submission" 403 "$(aapi POST "/incidents/$INC/reports" '{"stage":"early_warning"}')"
SENT=$(iso -2)
check "the officer records the early warning it submitted, with its protocol: in the audit chain" "201 CSIRT-ACC-0042 True" \
	"$(fapi POST "/incidents/$INC/reports" "{\"stage\":\"early_warning\",\"language\":\"it\",\"submitted_at\":\"$SENT\",\"protocol\":\"CSIRT-ACC-0042\",\"channel\":\"acn_portal\"}") \
$(json '["protocol"]') $(python3 -c "import json; r = json.load(open('$WORK/last.json')); print(r['audit_seq'] is not None and len(r['audit_hash']) == 64)")"
REP=$(json '["id"]')
REP_HASH=$(json '["sha256"]')
check "the snapshot gives its hash and the audit trail names it" "True True" \
	"$(fapi GET "/incidents/$INC/reports/$REP" > /dev/null; json '["valid"]') $(json '["in_audit"]')"
check "the audit record carries the hash" "$REP_HASH" "$(n2q "SELECT details->>'sha256' FROM audit_logs WHERE org_id = 2 AND action = 'incident.report.submit' ORDER BY id DESC LIMIT 1")"
check "the early warning met; next, the notification" "met notification" \
	"$(fapi GET "/incidents/$INC" > /dev/null; python3 -c "
import json; x = json.load(open('$WORK/last.json')); print([d['state'] for d in x['deadlines'] if d['stage'] == 'early_warning'][0], x['next_deadline']['stage'])")"
check "a report cannot change" 1 "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -c "UPDATE incident_reports SET protocol = 'x' WHERE id = $REP" 2>&1 | grep -c 'append-only')"
check "awareness cannot move after a report; the incident cannot be deleted" "409 409" \
	"$(fapi PUT "/incidents/$INC" "{\"aware_at\":\"$DET\"}") $(api DELETE "/incidents/$INC")"
curl -s -o "$WORK/n2-sent.pdf" "$API/incidents/$INC/reports/$REP/report.pdf" -H "Authorization: Bearer $REF_TOKEN" -H 'X-Organization-ID: 2'
check "the PDF of what was sent: the stage and the protocol" "" "$(n2pdf "$WORK/n2-sent.pdf" "CSIRT-ACC-0042" "Pre-notifica" "$INC_NUM")"
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qc "ALTER TABLE incident_reports DISABLE TRIGGER incident_reports_append_only;
	UPDATE incident_reports SET content = replace(content, 'CSIRT-ACC-0042', 'CSIRT-ACC-9999') WHERE id = $REP;
	ALTER TABLE incident_reports ENABLE TRIGGER incident_reports_append_only" > /dev/null 2>&1
check "a snapshot changed behind the database's back is found" False "$(fapi GET "/incidents/$INC/reports/$REP" > /dev/null; json '["valid"]')"

# ── Actions, CLI, drill, KPIs ────────────────────────────────────────────
OP_ID=$(n2q "SELECT id FROM users WHERE username = 'operatore'")
check "a containment action given to the operator, who closes it" "201 200 done" \
	"$(fapi POST "/incidents/$INC/actions" "{\"phase\":\"containment\",\"title\":\"Isolare la stazione di ingegneria\",\"owner_id\":$OP_ID}") \
$(aapi PUT "/incidents/$INC/actions/$(json '["id"]')" '{"status":"done"}') $(json '["status"]')"
check "not among the assessment's remediation actions" 0 "$(api GET /assessments/actions > /dev/null; python3 -c "
import json; print(len([a for a in json.load(open('$WORK/last.json')) if a['source'] == 'incident']))")"
OPENEDGE_TOKEN=$REF_TOKEN OPENEDGE_ORG_ID=2 "$WORK/cli" incidents deadlines "$INC" > "$WORK/n2-cli.log" 2>&1
check "CLI: the deadlines of the incident" "1 1" "$(grep -c '^early_warning .* met ' "$WORK/n2-cli.log") $(grep -c '^notification .* pending ' "$WORK/n2-cli.log")"
check "a drill" "201 True" "$(fapi POST /incidents '{"title":"Esercitazione ransomware","drill":true,"category":"malicious-code","severity":"critical"}') $(json '["drill"]')"
check "KPIs: the drill left out, the early warning met, time to it counted" "1 1 1 1" \
	"$(fapi GET /incidents/kpis > /dev/null; python3 -c "
import json; k = json.load(open('$WORK/last.json'))
print(k['total'], k['drills'], k['deadlines']['early_warning']['met'], k['time_to_notify']['early_warning']['n'])")"

# ── The consultant (assessor) and another organization ──────────────────
api POST /assessments/assignments "{\"user_id\":$CONS_ID}" > /dev/null
ccapi() { curl -s -o "$WORK/last.json" -w '%{http_code}' -X "$1" "$API$2" -H "Authorization: Bearer $CONS_TOKEN" \
	-H 'Content-Type: application/json' -H 'X-Organization-ID: 2' ${3:+-d "$3"}; }
check "the assessor assigned to organization 2 sees no incident" "200 403" "$(ccapi GET /assessments) $(ccapi GET /incidents)"
check "in the team without officer: it reads, it does not manage" "200 200 403" \
	"$(fapi PUT "/incidents/team/$CONS_ID" '{"officer":false,"contact":false}') $(ccapi GET "/incidents/$INC") $(ccapi PUT "/incidents/$INC" '{"severity":"low"}')"
api DELETE "/incidents/team/$CONS_ID" > /dev/null
api DELETE "/assessments/assignments/$CONS_ID" > /dev/null
check "the rival: our incident not found, none listed, our report not found" "404 200 0 404" \
	"$(rapi GET "/incidents/$INC") $(rapi GET /incidents) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))") $(rapi GET "/incidents/$INC/reports/$REP")"

# ── SIEM export ──────────────────────────────────────────────────────────
python3 -I test/acceptance/siemsink.py syslog 18071 "$WORK/siem-syslog.txt" > "$WORK/siem-syslog.log" 2>&1 &
PIDS+=($!)
touch "$WORK/siem-down"
python3 -I test/acceptance/siemsink.py http 18072 "$WORK/siem-http.txt" "$WORK/siem-down" > "$WORK/siem-http.log" 2>&1 &
PIDS+=($!)
sleep 1
check "a user of the organization cannot configure the SIEM" 403 "$(fapi GET /siem/destinations)"
check "the administrator adds a syslog TCP destination in CEF for sign-ins, commands and incidents" "201 idle" \
	"$(api POST /siem/destinations '{"name":"SOC syslog","transport":"syslog_tcp","host":"127.0.0.1","port":18071,"format":"cef","categories":["auth","command","incident"]}') $(json '["status"]["state"]')"
SYS_DEST=$(json '["id"]')
check "and an HTTPS-style JSON lines sink (down for now), with a credential kept secret" "201 True" \
	"$(api POST /siem/destinations '{"name":"Webhook","transport":"https","url":"http://127.0.0.1:18072/ingest","format":"json_lines","auth_header":"X-Token","auth_value":"s3cret"}') \
$(json '["has_auth"]')"
HTTP_DEST=$(json '["id"]')
check "the credential is never answered back" 0 "$(grep -c s3cret "$WORK/last.json")"
check "a destination the outbound policy refuses is not saved" 400 \
	"$(api POST /siem/destinations '{"name":"meta","transport":"https","url":"http://169.254.169.254/latest","format":"json_lines"}')"
# A failed sign-in, a write to a PLC, an incident change.
curl -s -o /dev/null -X POST "$API/auth/login" -H 'Content-Type: application/json' -d '{"username":"operatore","password":"wrong-password"}'
write 1 51 > /dev/null
fapi PUT "/incidents/$INC" '{"severity":"critical","note":"propagazione alla linea 3"}' > /dev/null
for _ in $(seq 30); do [ "$(grep -c 'incident.update' "$WORK/siem-syslog.txt" 2> /dev/null)" -ge 1 ] && break; sleep 1; done
check "syslog: the failed sign-in, the write and the incident change arrive in CEF" "1 1 1" \
	"$(grep -c 'CEF:0|OpenEdge|OpenEdge|.*|login|login_failed by operatore' "$WORK/siem-syslog.txt") $(grep -c '|tag.write|' "$WORK/siem-syslog.txt" | sed 's/^[1-9][0-9]*$/1/') \
$(grep -c "|incident.update|.*|10|" "$WORK/siem-syslog.txt")"
check "configuration changes filtered out by category" 0 "$(grep -c 'siem.destination.create' "$WORK/siem-syslog.txt")"
for _ in $(seq 20); do api GET "/siem/destinations/$HTTP_DEST" > /dev/null; N2F=$(json '["status"]["consecutive_failures"]' 2> /dev/null); [ "${N2F:-0}" -ge 1 ] && break; sleep 1; done
check "the HTTP sink down: the events wait, the error shown" "True True True" \
	"$(api GET "/siem/destinations/$HTTP_DEST" > /dev/null; python3 -c "
import json; s = json.load(open('$WORK/last.json'))['status']; print(s['state'] in ('retrying', 'failing'), s['queued'] > 0, '503' in s['last_error'])")"
QUEUED=$(json '["status"]["queued"]')
rm -f "$WORK/siem-down"
check "back up: sent now, without waiting for the backoff" 200 "$(api POST "/siem/destinations/$HTTP_DEST/retry")"
for _ in $(seq 20); do [ "$(api GET "/siem/destinations/$HTTP_DEST" > /dev/null; json '["status"]["queued"]')" = 0 ] && break; sleep 1; done
check "every event once, with its uid" "True True" "$(python3 -c "
import json
ids = [json.loads(l)['event']['id'] for l in open('$WORK/siem-http.txt')]
print(len(ids) >= $QUEUED, len(ids) == len(set(ids)))")"
check "the health: ok, nothing queued" "ok 0" "$(api GET "/siem/destinations/$HTTP_DEST" > /dev/null; json '["status"]["state"]') $(json '["status"]["queued"]')"
check "the test button" "200 True" "$(api POST "/siem/destinations/$SYS_DEST/test") $(json '["ok"]')"
check "the rival sees none of our destinations, and cannot reach one" "200 0 404" \
	"$(rapi GET /siem/destinations) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))") $(rapi GET "/siem/destinations/$SYS_DEST")"
OPENEDGE_TOKEN=$TOKEN OPENEDGE_ORG_ID=2 "$WORK/cli" siem destinations > "$WORK/n2-siem-cli.log" 2>&1
check "CLI: the destinations with their state" 2 "$(grep -c ' ok \| idle ' "$WORK/n2-siem-cli.log")"

# ── Switched off ─────────────────────────────────────────────────────────
api PUT "/organizations/$RIVAL/modules" '{"disable":["nis2_incidents","siem_export"]}' > /dev/null
check "switched off for the rival: 403 module_disabled on both" "403 module_disabled 403" \
	"$(rapi GET /incidents) $(json '["code"]') $(rapi GET /siem/destinations)"
check "organization 2 keeps them" "200 200" "$(fapi GET /incidents) $(api GET /siem/destinations)"
api PUT "/organizations/$RIVAL/modules" '{"enable":["nis2_incidents","siem_export"]}' > /dev/null
api DELETE "/siem/destinations/$SYS_DEST" > /dev/null
api DELETE "/siem/destinations/$HTTP_DEST" > /dev/null
