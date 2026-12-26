# Non-conformities and CAPA (docs/modules/QUALITY_NC.md) and operator labor time
# (docs/modules/LABOR.md), read by run.sh after the Compliance pack: its helpers
# (api, aapi, rapi, check, json, wait_for, psqlq, sig, totp, qapi…), the
# MES plant (Cella 1, the "Diametro" characteristic $CH) and the QA manager
# with MFA.
#
# Quality: an SPC subgroup out of control opens an NC by itself (one per
# cause, the next one an occurrence), naming a lot puts the lot in
# quarantine; the disposition (scrap 40, rework 10) waits for its approval,
# refused without an electronic signature (Compliance pack) and signed by
# the QA manager re-entering password and TOTP: the scrap leaves the lot,
# the rework holds it in quarantine until the NC closes and releases it; a
# CAPA from the NC through 5 Whys, Ishikawa, a corrective action done by an
# operator with its evidence, the effectiveness check and a signed closing,
# and its 8D report as a PDF through the report registry; a lot put in
# quarantine by hand opens its NC once; an overdue NC reminds its owner by
# email and escalates; the NC on the namespace; the KPIs (cost of poor
# quality to the cent); an operator reports but does not approve.
#
# Labor: two operators clocked on one operation (crew on the machine), a
# badge at a shared panel, the end of the shift warning the operator by
# email and stopping the entry by itself, a correction refused to an
# operator and made by an administrator with its reason (append-only,
# audited), the efficiency against the routing's standard worked out from
# the entries, the labor hours on the ERP confirmation, an operator seeing
# only their own time and no cost; the CLI and MCP; another organization
# reaching none of it and the modules switched off.

echo "== Quality: non-conformities, CAPA; operator labor"
nc_id_where() { psqlq "SELECT id FROM quality_nc WHERE org_id = 2 AND $1 ORDER BY id DESC LIMIT 1"; }
qmails() { # qmails SUBJECT-PART ADDRESS: emails whose subject has the part, to the address
	python3 -c "
import email, email.header, glob
n = 0
for p in sorted(glob.glob('$WORK/mail/*.eml')):
    m = email.message_from_binary_file(open(p, 'rb'))
    s = str(email.header.make_header(email.header.decode_header(m['Subject'] or '')))
    if '$1' in s and '$2' in (m['X-Envelope-To'] or ''):
        n += 1
print(n)"
}

check "the catalog: quality_nc in Qualità, labor in Produzione needing the orders" "quality ['production_orders'] production" \
	"$(api GET /modules/catalog > /dev/null; python3 -c "
import json; m = {x['key']: x for x in json.load(open('$WORK/last.json'))['modules']}
print(m['quality_nc']['pack'], m['labor']['requires'], m['labor']['pack'])")"

NC_SUB_TOPIC='uns/2/+/+/+/+/_events/+'
timeout 120 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -v -t "$NC_SUB_TOPIC" > "$WORK/ql-uns.txt" 2> /dev/null &
QL_SUB=$!
sleep 1

# ── SPC → NC → disposition → lot → CAPA → 8D ────────────────────────────
OLD_SPC=$(nc_id_where "source = 'spc' AND characteristic_id = $CH AND status = 'open'")
check "the SPC violation of the MES section opened its NC by itself" "spc Diametro" \
	"$(api GET "/nc/$OLD_SPC" > /dev/null; json '["source"]') $(json '["characteristic"]')"
check "an SPC signal without quantity or lot closes after its investigation" "200 closed" \
	"$(api POST "/nc/$OLD_SPC/actions" '{"action":"close","note":"stampo pulito"}') $(json '["status"]')"
check "the defect catalog (example)" 200 "$(api POST /nc/defects/seed)"
check "a lot of raw material" 201 "$(api POST /traceability/lots '{"code":"L-ACC-200","item":"ART-42","quantity":200,"uom":"pz","supplier":"Fonderia Sud"}')"
LOT=$(json '["id"]')
check "a subgroup out of control on that lot" "201 True" \
	"$(api POST "/quality/characteristics/$CH/samples" "{\"values\":[10.4,10.45,10.5],\"lot_id\":$LOT}") $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))['violations']) > 0)")"
NC=$(nc_id_where "source = 'spc' AND lot_id = $LOT")
check "a new NC, on the lot, the machine and the article; the lot in quarantine" "spc L-ACC-200 Cella 1 ART-42 quarantine" \
	"$(api GET "/nc/$NC" > /dev/null; json '["source"]') $(json '["lot_code"]') $(json '["asset"]') $(json '["article"]') $(json '["lot_status"]')"
api POST "/quality/characteristics/$CH/samples" "{\"values\":[10.4,10.45,10.5],\"lot_id\":$LOT}" > /dev/null
check "the same cause again: no second NC, one more occurrence; the lot's own NC not opened twice" "1 2 1" \
	"$(psqlq "SELECT count(*) FROM quality_nc WHERE org_id = 2 AND source = 'spc' AND status = 'open'") $(api GET "/nc/$NC" > /dev/null; json '["occurrences"]') $(psqlq "SELECT count(*) FROM quality_nc WHERE lot_id = $LOT")"
check "what it affects: 50 pieces at 4 €, the defect" 200 \
	"$(api PUT "/nc/$NC" '{"qty_affected":50,"unit_cost":4,"defects":[{"code":"DIM","qty":50}]}')"
check "a disposition not adding up is refused" 400 "$(api PUT "/nc/$NC/disposition" '{"lines":[{"decision":"scrap","qty":40}]}')"
check "proposed: scrap 40, rework 10 (25 €)" "200 disposition 185" \
	"$(api PUT "/nc/$NC/disposition" '{"lines":[{"decision":"scrap","qty":40},{"decision":"rework","qty":10,"cost":25}],"note":"40 da scartare"}') $(json '["status"]') $(json '["cost"]["total"]')"
check "approved without a signature: 428 signature_required (Compliance pack on)" "428 signature_required nc.disposition" \
	"$(api POST "/nc/$NC/actions" '{"action":"approve"}') $(json '["code"]') $(json '["action"]')"
check "an operator does not approve" 403 "$(aapi POST "/nc/$NC/actions" '{"action":"approve"}')"
QA_ID=${QA_ID:-$(psqlq "SELECT id FROM users WHERE username = 'qa'")}
psqlq "UPDATE users SET email = 'qa@acceptance.test' WHERE id = $QA_ID" > /dev/null
check "the QA manager made a quality manager" 201 "$(api POST /nc/managers "{\"user_id\":$QA_ID}")"
sleep "$(python3 -c 'import time; print(31 - int(time.time()) % 30)')" # a TOTP code is used once
check "approved with the QA manager's signature (password and TOTP)" "200 approved" \
	"$(qapi POST "/nc/$NC/actions" "{\"action\":\"approve\",\"signature\":$(sig 'Qualita-Pass-2026!' "$(totp $QA_SECRET)" approved)}") $(json '["status"]')"
check "the scrap left the lot, the rework holds it in quarantine" "160 quarantine" \
	"$(psqlq "SELECT quantity::int || ' ' || status FROM lots WHERE id = $LOT")"
check "the signature: Giulia Ferri, approved, on the NC's disposition" "1 approved" \
	"$(psqlq "SELECT count(*), max(meaning) FROM esign_signatures WHERE org_id = 2 AND action = 'nc.disposition' AND record_id = '$NC'" | tr '|' ' ')"
check "closed: the rework done, the lot released" "200 closed released" \
	"$(api POST "/nc/$NC/actions" '{"action":"close","note":"10 rilavorati e controllati"}') $(json '["status"]') $(psqlq "SELECT status FROM lots WHERE id = $LOT")"
audited "org_id = 2 AND action = 'quality.nc.approve'"
check "audited: the disposition approved with its signature, the lot's effect" "1" \
	"$(psqlq "SELECT count(*) FROM audit_logs WHERE org_id = 2 AND action = 'quality.nc.approve' AND details->>'signature_id' IS NOT NULL AND details->'lot_effect'->>'status_after' = 'quarantine'")"
check "the NC on the namespace: opened, occurrence, approved" "True True True" \
	"$(python3 -c "
import json
ev = [json.loads(l.split(' ', 1)[1]) for l in open('$WORK/ql-uns.txt') if '/_events/nc ' in l]
ev = [e for e in ev if e.get('nc_id') == $NC]
print(any(e['event'] == 'create' for e in ev), any(e['event'] == 'occurrence' for e in ev), any(e['event'] == 'approve' for e in ev))")"

check "a CAPA from the NC" 201 "$(api POST /capa "{\"title\":\"Bave sul diametro\",\"nc_ids\":[$NC],\"problem\":\"Diametro oltre i limiti di controllo su L-ACC-200\",\"team\":[\"Giulia Ferri\",\"Op\"]}")"
CAPA=$(json '["id"]')
check "no plan without a root cause" 400 "$(api POST "/capa/$CAPA/transition" '{"action":"plan"}')"
check "5 Whys, Ishikawa, root cause" 200 "$(api PUT "/capa/$CAPA" '{"whys":[{"question":"Perché il diametro cresce?","answer":"Stampo usurato"},{"question":"Perché usurato?","answer":"Nessun piano di sostituzione"}],"ishikawa":{"machine":["Stampo usurato"],"method":["Nessun piano di sostituzione"]},"root_cause":"Stampo usurato oltre le 50000 battute","containment":"Lotto in quarantena, 100% controllato"}')"
check "analyze, plan" "200 200 actions" \
	"$(api POST "/capa/$CAPA/transition" '{"action":"analyze"}') $(api POST "/capa/$CAPA/transition" '{"action":"plan"}') $(json '["status"]')"
OP_ID=$(psqlq "SELECT id FROM users WHERE username = 'operatore'")
check "a corrective action for the operator" 201 "$(api POST "/capa/$CAPA/actions" "{\"kind\":\"corrective\",\"description\":\"Sostituire lo stampo e pianificare il cambio ogni 50000 battute\",\"owner_id\":$OP_ID}")"
ACT=$(json '["id"]')
check "verify refused while it is open" 400 "$(api POST "/capa/$CAPA/transition" '{"action":"verify"}')"
check "the operator does it, with the evidence" "200 done" \
	"$(aapi PUT "/capa/$CAPA/actions/$ACT" '{"status":"done","evidence":"Stampo S-12 montato, piano CMMS creato"}') $(json '["status"]')"
check "effectiveness after 0 days, effective" "200 200 effective" \
	"$(api PUT "/capa/$CAPA" '{"effectiveness_days":0}' > /dev/null; api POST "/capa/$CAPA/transition" '{"action":"verify"}') $(api POST "/capa/$CAPA/transition" '{"action":"effectiveness","result":"effective","notes":"Cpk 1,6 nelle ultime 50 misure"}') $(json '["effectiveness_result"]')"
check "closing asks for a signature" "428 signature_required" "$(api POST "/capa/$CAPA/transition" '{"action":"close"}') $(json '["code"]')"
check "closed with the administrator's signature" "200 closed" \
	"$(api POST "/capa/$CAPA/transition" "{\"action\":\"close\",\"signature\":$(sig "$ADMIN_PASS" '' approved)}") $(json '["status"]')"
curl -s -o "$WORK/8d.pdf" "$API/capa/$CAPA/8d.pdf" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2'
check "the 8D report (PDF, report registry): the eight disciplines, the NC, the root cause, the action and its evidence" "True True True True True" \
	"$("$BACNET_PY" -c "
import pypdf; t = ' '.join(p.extract_text() for p in pypdf.PdfReader('$WORK/8d.pdf').pages)
print('D1' in t and 'D8' in t, 'L-ACC-200' in t, 'Stampo usurato' in t, 'Sostituire lo stampo' in t, 'Stampo S-12' in t)" 2>&1)"
audited "org_id = 2 AND action = 'report.generate' AND details->>'capa_id' = '$CAPA'"
check "the report's generation is audited with its hash" 1 \
	"$(psqlq "SELECT count(*) FROM audit_logs WHERE org_id = 2 AND action = 'report.generate' AND details->>'capa_id' = '$CAPA' AND length(details->>'sha256') = 64")"

# A lot put in quarantine by hand opens its NC, once.
api POST /traceability/lots '{"code":"L-ACC-300","item":"ART-7","quantity":30,"supplier":"Fonderia Sud"}' > /dev/null
LOT2=$(json '["id"]')
api PUT "/traceability/lots/$LOT2" '{"code":"L-ACC-300","item":"ART-7","quantity":30,"supplier":"Fonderia Sud","status":"quarantine"}' > /dev/null
api PUT "/traceability/lots/$LOT2" '{"code":"L-ACC-300","item":"ART-7","quantity":30,"supplier":"Fonderia Sud","status":"quarantine","notes":"controllo"}' > /dev/null
check "a lot in quarantine opens its NC (30 pieces), once" "1 lot_quarantine 30" \
	"$(psqlq "SELECT count(*), max(source), max(qty_affected)::int FROM quality_nc WHERE lot_id = $LOT2" | tr '|' ' ')"

# An operator reports; an overdue NC reminds its owner and escalates.
check "an operator reports an NC from the panel" "201 operator" \
	"$(aapi POST /nc "{\"title\":\"Bava sul bordo\",\"asset_id\":$CELL,\"defects\":[{\"code\":\"BAV\",\"qty\":3}]}") $(json '["source"]')"
NC3=$(json '["id"]')
check "the owner and a due date in the past (an administrator assigns)" 200 \
	"$(api POST "/nc/$NC3/actions" "{\"action\":\"assign\",\"owner_id\":$OP_ID,\"due_at\":\"$(date -u -d '-2 days' +%Y-%m-%dT%H:%M:%SZ)\"}")"
api PUT /nc/settings '{"auto_spc":true,"auto_sample_failed":true,"auto_lot_quarantine":true,"quarantine_on_open":true,"auto_severity":"major","due_days":{"minor":30,"major":14,"critical":3},"escalate_after_days":1,"two_person":false,"effectiveness_days":30,"currency":"EUR","attachment_max_kb":5120}' > /dev/null
# The due job ticks every 2 s; on a loaded runner the mail can take longer.
wait_for 60 qmails "Scaduta: " operatore@acceptance.test
check "the owner reminded by email, once" 1 "$(sleep 3; qmails 'Scaduta: ' operatore@acceptance.test)"
escalated() { psqlq "SELECT count(*) FROM quality_nc_events WHERE nc_id = $NC3 AND action = 'escalated'"; }
wait_for 10 escalated
wait_for 10 qmails 'Escalation: ' qa@acceptance.test
check "escalated to the quality managers (the QA manager by email), once" "1 1" "$(escalated) $(qmails 'Escalation: ' qa@acceptance.test)"
api PUT /nc/settings '{"auto_spc":true,"auto_sample_failed":true,"auto_lot_quarantine":true,"quarantine_on_open":true,"auto_severity":"major","due_days":{"minor":30,"major":14,"critical":3},"escalate_after_days":3,"two_person":false,"effectiveness_days":30,"currency":"EUR","attachment_max_kb":5120}' > /dev/null
printf '\x89PNG\r\n\x1a\n%0100d' 0 > "$WORK/nc-photo.png"
check "a photo on the NC (any member)" "201 image/png" \
	"$(curl -s -o "$WORK/last.json" -w '%{http_code}' -X POST "$API/nc/$NC3/attachments" -H "Authorization: Bearer $USER_TOKEN" -H 'X-Organization-ID: 2' -F "file=@$WORK/nc-photo.png") $(json '["content_type"]')"

check "the KPIs: the cost of poor quality to the cent, the Pareto by defect" "185 DIM True" \
	"$(api GET /nc/kpis > /dev/null; json '["copq"]["total"]') $(api GET '/nc/pareto?group_by=defect&metric=qty' > /dev/null; json '["bars"][0]["key"]') $(python3 -c "import json; b=json.load(open('$WORK/last.json'))['bars']; print(abs(b[-1]['cumulative'] - 100) < 1e-6)")"

# ── Labor ───────────────────────────────────────────────────────────────
api POST /tags '{"gateway_id":1,"code":"40121","alias":"banco_marcia","data_type":"INT","historize":true}' > /dev/null
T_BENCH=$(json '["id"]')
pub -t sys/command/reload/1 -m '{}'
BENCH=$(psqlq "INSERT INTO assets (org_id, name, line, area_id) SELECT 2, 'Banco 3', 'Linea MES', area_id FROM gateways WHERE id = 1 RETURNING id" | head -1)
psqlq "INSERT INTO asset_tags (asset_id, tag_id) VALUES ($BENCH, $T_BENCH)" > /dev/null
sleep 2
api PUT "/uns/machines/$BENCH/state" '{"state":"idle"}' > /dev/null
check "an order with one operation on Banco 3: setup 10 min, 60 s a piece" 201 \
	"$(api POST /production-orders "{\"code\":\"OP-LAB-1\",\"item\":\"ART-42\",\"quantity\":10,\"asset_id\":$BENCH,\"routing\":[{\"step\":10,\"operation\":\"Montaggio\",\"asset_id\":$BENCH,\"setup_s\":600,\"run_s\":60}],\"custom\":{\"commessa\":\"C-2026-401\"}}")"
cp "$WORK/last.json" "$WORK/ql-order.json"
LORD=$(json '["id"]')
api POST "/production-orders/$LORD/actions" '{"action":"release"}' > /dev/null
api GET "/production-orders/$LORD/operations" > /dev/null
LOP=$(json '[0]["id"]')
api POST "/production-orders/$LORD/operations/$LOP/actions" '{"action":"start"}' > /dev/null
check "an ERP connector whose confirmations carry the labor hours" 201 "$(api POST /erp/connectors \
	'{"name":"Gestionale ore","kind":"csv","config":{"delimiter":";","confirm_on":"completed"},"mapping":{"confirmations":{"code":"OdP","good":"Buoni","labor_hours":"OreLavoro","labor_operators":"Addetti"}}}')"
LERP=$(json '["id"]')
# The order as if it had come from that ERP: its confirmation goes back there.
psqlq "UPDATE production_orders SET source = 'erp', connector_id = $LERP WHERE id = $LORD" > /dev/null
check "production needs an operation or an order" 400 "$(aapi POST /labor/clock '{"action":"in","activity":"production"}')"
check "the operator clocks in on the operation (from the panel)" "200 Montaggio Banco 3" \
	"$(aapi POST /labor/clock "{\"action\":\"in\",\"operation_id\":$LOP,\"source\":\"panel\"}") $(json '["started"][0]["operation_name"]') $(json '["started"][0]["asset"]')"
check "the platform's administrator, of no organization, does not clock" 400 \
	"$(api POST /labor/clock "{\"action\":\"in\",\"operation_id\":$LOP}")"
check "the quality manager too: two operators on one operation" "200 2" \
	"$(qapi POST /labor/clock "{\"action\":\"in\",\"operation_id\":$LOP}") $(api GET "/labor/current?asset_id=$BENCH" > /dev/null; python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
check "a badge holder without a login (rate 30 €/h)" 201 "$(api POST /labor/operators '{"name":"Mario Badge","badge":"B-0042","hourly_rate":30}')"
check "clocked in by badge at the shared panel" "200 Mario Badge" \
	"$(aapi POST /labor/clock "{\"action\":\"in\",\"badge\":\"B-0042\",\"operation_id\":$LOP,\"source\":\"badge\"}") $(json '["operator"]["name"]')"
check "the scan of a badge says who, nothing more" "200 operator Mario Badge" \
	"$(aapi GET '/labor/scan?code=OE:B:B-0042') $(json '["kind"]') $(json '["label"]')"
sleep 3
api POST "/production-orders/$LORD/operations/$LOP/quantities" '{"good":10}' > /dev/null
check "all three clock out" "200 200 200" \
	"$(aapi POST /labor/clock '{"action":"out"}') $(qapi POST /labor/clock '{"action":"out"}') $(aapi POST /labor/clock '{"action":"out","badge":"B-0042"}')"
check "efficiency: standard (600 + 60 × 10) s against the time credited to the operation" "1200 True True" \
	"$(api GET "/labor/efficiency?order_id=$LORD" > /dev/null; python3 -c "
import json, subprocess
e = json.load(open('$WORK/last.json'))['operations'][0]
print('%g' % e['standard_s'], e['operators'] == 3, abs(e['efficiency'] - e['standard_s'] / e['actual_s'] * 100) < 1e-6)")"
CREDITED=$(psqlq "SELECT round(sum(allocated_s)::numeric, 3) FROM labor_entries WHERE operation_id = $LOP AND NOT voided")
check "the actual time is the sum of the entries' credited time" "$CREDITED" \
	"$(api GET "/labor/efficiency?order_id=$LORD" > /dev/null; python3 -c "import json; print('%.3f' % json.load(open('$WORK/last.json'))['operations'][0]['actual_s'])")"
check "the operator sees only their own entries, without cost" "200 Op False" \
	"$(aapi GET /labor/entries > /dev/null; aapi GET /labor/entries) $(python3 -c "import json; print(' '.join(sorted({e['operator'] for e in json.load(open('$WORK/last.json'))})))") $(python3 -c "import json; print(any('cost' in e for e in json.load(open('$WORK/last.json'))))")"
QA_ENTRY=$(psqlq "SELECT e.id FROM labor_entries e JOIN labor_operators o ON o.id = e.operator_id JOIN users u ON u.id = o.user_id WHERE u.username = 'qa' AND e.operation_id = $LOP")
check "someone else's entry is not found for the operator" 404 "$(aapi GET "/labor/entries/$QA_ENTRY")"
check "the administrator sees everyone's, with the badge holder's cost" "True True" \
	"$(api GET "/labor/entries?order_id=$LORD" > /dev/null; python3 -c "
import json; l = json.load(open('$WORK/last.json'))
print(len({e['operator'] for e in l}) == 3, any(e['operator'] == 'Mario Badge' and e['cost'] >= 0 for e in l))")"
OPE_ENTRY=$(psqlq "SELECT e.id FROM labor_entries e JOIN labor_operators o ON o.id = e.operator_id JOIN users u ON u.id = o.user_id WHERE u.username = 'operatore' AND e.operation_id = $LOP")
check "the operator cannot correct, not even their own" 403 \
	"$(aapi PUT "/labor/entries/$OPE_ENTRY" '{"reason":"ho finito dopo","end_at":"2030-01-01T00:00:00Z"}')"
check "a correction needs its reason" 400 "$(api PUT "/labor/entries/$OPE_ENTRY" '{"reason":"x"}')"
check "corrected by the administrator with a reason: started 30 minutes earlier" "200 1800 True" \
	"$(api GET "/labor/entries/$OPE_ENTRY" > /dev/null; E=$(json '["entry"]["end_at"]'); api PUT "/labor/entries/$OPE_ENTRY" "{\"reason\":\"timbratura di entrata dimenticata\",\"start_at\":\"$(python3 -c "import datetime as d; print((d.datetime.fromisoformat('$E'.replace('Z', '+00:00')) - d.timedelta(minutes=30)).isoformat())")\"}") $(python3 -c "import json; print(round(json.load(open('$WORK/last.json'))['elapsed_s']))") $(json '["corrected"]')"
audited "org_id = 2 AND action = 'labor.entry.correct' AND details->>'entry_id' = '$OPE_ENTRY'"
check "the correction kept with its reason, before and after; audited" "1 timbratura di entrata dimenticata 1" \
	"$(psqlq "SELECT count(*), max(reason) FROM labor_entry_changes WHERE entry_id = $OPE_ENTRY AND before IS NOT NULL AND after IS NOT NULL" | tr '|' ' ') $(psqlq "SELECT count(*) FROM audit_logs WHERE org_id = 2 AND action = 'labor.entry.correct' AND details->>'entry_id' = '$OPE_ENTRY'")"
check "the record of corrections is append-only" 1 \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -c "UPDATE labor_entry_changes SET reason = 'riscritta'" 2>&1 | grep -c 'append-only')"

# The end of the shift: the entry warns its operator, then stops by itself.
aapi POST /labor/clock '{"action":"in","activity":"cleaning","asset_id":'"$BENCH"'}' > /dev/null
SE=$(json '["started"][0]["id"]')
psqlq "UPDATE labor_entries SET shift_end = now() + interval '4 seconds' WHERE id = $SE" > /dev/null
stopped() { psqlq "SELECT count(*) FROM labor_entries WHERE id = $SE AND end_at IS NOT NULL AND auto_stopped"; }
wait_for 20 stopped
check "the shift's end: stopped by itself, at the shift's end" "1 shift_end True" \
	"$(stopped) $(psqlq "SELECT stop_reason FROM labor_entries WHERE id = $SE") $(psqlq "SELECT abs(extract(epoch FROM end_at - shift_end)) < 1 FROM labor_entries WHERE id = $SE" | sed 's/t/True/;s/f/False/')"
wait_for 10 qmails 'Fine turno' operatore@acceptance.test
check "the operator warned before, by email" 1 "$(qmails 'Fine turno' operatore@acceptance.test | awk '{print ($1>0)}')"

check "the operation completed: the order completed, no clocking on it any more" "200 400" \
	"$(api POST "/production-orders/$LORD/operations/$LOP/actions" '{"action":"complete"}') $(aapi POST /labor/clock "{\"action\":\"in\",\"operation_id\":$LOP}")"
curl -s -o "$WORK/lab-conf.csv" "$API/erp/connectors/$LERP/export.csv" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2'
check "the ERP confirmation carries the labor hours and operators" "True True" \
	"$(python3 -c "
import csv
rows = list(csv.DictReader(open('$WORK/lab-conf.csv', encoding='utf-8-sig'), delimiter=';'))
r = [x for x in rows if x.get('OdP') == 'OP-LAB-1']
print(len(r) == 1 and float(r[0]['OreLavoro'].replace(',', '.')) > 0.4, r[0]['Addetti'] == '3' if r else False)")"
check "labor on the namespace: the clockings and the operation's labor, by operator id" "True True" \
	"$(python3 -c "
import json
ev = [json.loads(l.split(' ', 1)[1]) for l in open('$WORK/ql-uns.txt') if '/_events/labor ' in l]
print(any(e['event'] == 'clock_in' and e.get('operation') == 'Montaggio' for e in ev), all('operator' not in e and e.get('operator_id') for e in ev))")"
curl -s -o "$WORK/lab.csv" "$API/labor/entries.csv?order_id=$LORD" -H "Authorization: Bearer $USER_TOKEN" -H 'X-Organization-ID: 2'
check "the operator's CSV: their own lines, no cost column" "True False" \
	"$(python3 -c "
import csv; rows = list(csv.reader(open('$WORK/lab.csv', encoding='utf-8-sig'), delimiter=';'))
print(all(r[1] == 'Op' for r in rows[1:]) and len(rows) > 1, 'costo' in rows[0])")"

# ── CLI, MCP ────────────────────────────────────────────────────────────
OPENEDGE_TOKEN=$TOKEN OPENEDGE_ORG_ID=2 "$WORK/cli" nc list --status closed > "$WORK/cli-nc.log" 2>&1
OPENEDGE_TOKEN=$TOKEN OPENEDGE_ORG_ID=2 "$WORK/cli" labor efficiency --order "$LORD" > "$WORK/cli-lab.log" 2>&1
check "CLI: openedge nc list, openedge labor efficiency" "1 1" \
	"$(grep -c "$(psqlq "SELECT number FROM quality_nc WHERE id = $NC")" "$WORK/cli-nc.log" | awk '{print ($1>0)}') $(grep -c 'Montaggio' "$WORK/cli-lab.log" | awk '{print ($1>0)}')"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/list"}' \
	"{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"tools/call\",\"params\":{\"name\":\"list_nonconformities\",\"arguments\":{\"nc_id\":$NC}}}" \
	"{\"jsonrpc\":\"2.0\",\"id\":4,\"method\":\"tools/call\",\"params\":{\"name\":\"get_labor_efficiency\",\"arguments\":{\"order_id\":$LORD}}}" \
	"{\"jsonrpc\":\"2.0\",\"id\":5,\"method\":\"tools/call\",\"params\":{\"name\":\"act_on_nonconformity\",\"arguments\":{\"nc_id\":$NC3,\"action\":\"cancel\",\"note\":\"prova\"}}}" \
	| OPENEDGE_TOKEN=$TOKEN OPENEDGE_ORG_ID=2 timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-ql.out" 2> /dev/null
check "MCP: the quality and labor tools, an NC read, the efficiency, an NC moved" "True True True True" \
	"$(python3 -c "
import json, re
out = {}
for line in open('$WORK/mcp-ql.out', 'rb').read().splitlines():
    if line.strip().startswith(b'{'):
        msg = json.loads(line); out[msg.get('id')] = msg
tools = {t['name'] for t in out[2]['result']['tools']}
print({'list_nonconformities', 'create_capa', 'labor_clock', 'get_labor_efficiency'} <= tools, 'L-ACC-200' in out[3]['result']['content'][0]['text'],
      'Montaggio' in out[4]['result']['content'][0]['text'], '\"cancelled\"' in out[5]['result']['content'][0]['text'])")"

# ── Another organization, the modules off ───────────────────────────────
check "org B: our NCs, CAPA and entries are not found" "404 404 404" \
	"$(rapi GET "/nc/$NC") $(rapi GET "/capa/$CAPA") $(rapi GET "/labor/entries/$OPE_ENTRY")"
check "org B: lists none of ours" "0 0 0" \
	"$(rapi GET /nc > /dev/null; python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))") $(rapi GET /capa > /dev/null; python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))") $(rapi GET /labor/entries > /dev/null; python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
check "org B: cannot clock on our operation, our lot is not its NC's" "400 400" \
	"$(rapi POST /labor/clock "{\"action\":\"in\",\"operation_id\":$LOP}") $(rapi POST /nc "{\"title\":\"spia\",\"lot_id\":$LOT}")"
check "org B: asking for org A by header is refused" 403 \
	"$(curl -s -o /dev/null -w '%{http_code}' "$API/nc" -H "Authorization: Bearer $RTOKEN" -H 'X-Organization-ID: 2')"
check "the global admin switches both modules off for org B" "200 True" \
	"$(api PUT "/organizations/$RIVAL/modules" '{"disable":["quality_nc","labor"]}') $(python3 -c "import json; d=json.load(open('$WORK/last.json'))['disabled']; print('quality_nc' in d and 'labor' in d)")"
check "org B: 403 module_disabled on the API" "403 module_disabled 403 403" \
	"$(rapi GET /nc) $(json '["code"]') $(rapi GET /capa) $(rapi POST /labor/clock '{"action":"in"}')"
OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL "$WORK/cli" nc list > "$WORK/cli-nc-off.log" 2>&1
check "CLI: openedge nc says the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/cli-nc-off.log")"
api PUT "/organizations/$RIVAL/modules" '{"enable":["quality_nc","labor"]}' > /dev/null
check "org A keeps its pages and API" "200 200" "$(api GET /nc) $(api GET /labor/entries)"
kill "$QL_SUB" 2> /dev/null
