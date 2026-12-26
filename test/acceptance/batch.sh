# ISA-88 batch control (docs/modules/BATCH.md), read by run.sh after the Compliance
# pack: its helpers (api, rapi, check, json, current, wait_for, pub, totp,
# sig, qapi, psqlq…) and its plant (the Modbus PLC of plcsim behind gateway
# 1, organization 2, the QA manager with MFA).
#
# plcsim's reactor (holding registers 120–124: temperature setpoint,
# agitator speed, heating command, temperature, done) is a unit of the
# equipment class Reattore. A master recipe — formula with limits,
# materials, a unit procedure of two operations with a confirmation, a
# heating completed on the unit's done flag, an agitation alongside it, a
# hold timed on a formula parameter that waits for the temperature, a
# discharge — is written as a draft, compared, submitted and approved with
# the QA manager's signature (the author refused by the two-person rule).
# A batch runs end to end on the reactor: the formula's values downloaded
# and read back from the PLC, the operator's confirmation with a pH out of
# limits (a deviation), materials against lots (the wrong article and a lot
# in quarantine refused), a hold that writes the safe value and stops the
# timer, the restart, completion, the order following, the genealogy from
# the milk to the batch's lot, the release refused with deviations open and
# signed once they are closed, the record's chain verified and its PDF. A
# second batch on the busy unit waits; with the reactor refusing its
# setpoint it holds with a critical deviation and is aborted (the abort
# value written); its record altered behind the database's back is found.
# The namespace carries _batch and _events/batch; CLI and MCP; the module
# off for the rival (403, CLI, MCP) and nothing of ours visible with it on.

echo "== Batch (ISA-88): recipes, execution, electronic batch record"
unit() { curl -s -X "${2:-GET}" "http://127.0.0.1:18099/unit${1:+?$1}" | python3 -c "import sys,json; s=json.load(sys.stdin); print(s['$3'] if '$3' else s)"; }
unit_is() { [ "$(unit '' GET "$1")" = "$2" ] && echo 1; }
bstate() { api GET "/batches/$1" > /dev/null; python3 -c "
import json; b = json.load(open('$WORK/last.json'))
print(b['status'], ' '.join(p['key'] + '=' + p['state'] for p in b['phases']))"; }
bstatus() { api GET "/batches/$1" > /dev/null; json '["status"]'; }
status_is() { [ "$(bstatus "$1")" = "$2" ] && echo 1; }
# A batch's order moves after it, once the unit has answered the last values.
order_status() { api GET "/production-orders/$1" > /dev/null; json '["order"]["status"]'; }
order_is() { [ "$(order_status "$1")" = "$2" ] && echo 1; }
phase_is() { api GET "/batches/$1" > /dev/null; python3 -c "
import json; b = json.load(open('$WORK/last.json')); print(int(any(p['key'] == '$2' and p['state'] == '$3' for p in b['phases'])))"; }
waiting() { api GET "/batches/$1" > /dev/null; python3 -c "
import json; b = json.load(open('$WORK/last.json')); print(int(any(p['key'] == '$2' and p['waiting'] for p in b['phases'])))"; }
next_totp_step() { sleep "$(python3 -c 'import time; print(31 - int(time.time()) % 30)')"; }

# The reactor's tags and the machine.
for spec in "40121|rx_sp|INT" "40122|rx_speed|INT" "40123|rx_cmd|INT" "40124|rx_pv|INT" "40125|rx_done|INT"; do
	IFS='|' read -r code alias dt <<< "$spec"
	api POST /tags "{\"gateway_id\":1,\"code\":\"$code\",\"alias\":\"$alias\",\"data_type\":\"$dt\",\"historize\":true}" > /dev/null
done
rtid() { psqlq "SELECT id FROM tags WHERE alias = '$1' AND gateway_id = 1"; }
T_SP=$(rtid rx_sp); T_SPEED=$(rtid rx_speed); T_CMD=$(rtid rx_cmd); T_PV=$(rtid rx_pv); T_DONE=$(rtid rx_done)
api POST /forecast/assets "{\"name\":\"Reattore 1\",\"line\":\"Linea Batch\",\"equipment_type\":\"reactor\",\"state_tag_id\":null,\"tag_ids\":[$T_SP,$T_SPEED,$T_CMD,$T_PV,$T_DONE]}" > /dev/null
RX=$(json '["id"]')
pub -t sys/command/reload/1 -m '{}'
sleep 3
api PUT "/uns/machines/$RX/state" '{"state":"idle"}' > /dev/null
RX_TOPIC=uns/2/plant/line/linea-batch/reattore-1
timeout 400 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -v -t "$RX_TOPIC/_events/batch" -t "$RX_TOPIC/_batch" \
	> "$WORK/batch-uns.txt" 2> /dev/null &
BATCH_SUB=$!
cur_is() { [ "$(current "$1")" = "$2" ] && echo 1; }
wait_for 20 cur_is "$T_PV" 20
check "the reactor's temperature is read from the PLC" 20 "$(current "$T_PV")"

# The QA manager approves recipes and releases records.
api PUT "/users/$QA_ID/permissions" '{"can_write_tags":true,"can_view_audit":true,"can_manage_recipes":true}' > /dev/null

check "the module: batch in the Produzione pack, needing orders and traceability" "production ['production_orders', 'traceability']" \
	"$(api GET /modules/catalog > /dev/null; python3 -c "
import json; m = next(x for x in json.load(open('$WORK/last.json'))['modules'] if x['key'] == 'batch'); print(m['pack'], m['requires'])")"
check "an equipment class Reattore, the reactor its unit with a tag per key" "201 1" \
	"$(api POST /batch-equipment/classes "{\"name\":\"Reattore\",\"tag_keys\":[\"sp\",\"speed\",\"cmd\",\"pv\",\"done\"],\"units\":[{\"asset_id\":$RX,\"tags\":{\"sp\":$T_SP,\"speed\":$T_SPEED,\"cmd\":$T_CMD,\"pv\":$T_PV,\"done\":$T_DONE}}]}") $(json '["units"].__len__()')"
CLS=$(json '["id"]')
check "another organization's tag in a unit: refused" 400 \
	"$(api POST /batch-equipment/classes "{\"name\":\"Spia\",\"tag_keys\":[\"sp\"],\"units\":[{\"asset_id\":$RX,\"tags\":{\"sp\":$RPOINT}}]}")"

cat > "$WORK/batch-proc.json" <<EOF
{"formula": [
  {"key": "temp", "name": "Temperatura", "unit": "°C", "type": "number", "default": "60", "min": 40, "max": 80},
  {"key": "velocita", "name": "Velocità agitatore", "unit": "rpm", "type": "number", "default": "120", "min": 50, "max": 300},
  {"key": "mant_s", "name": "Mantenimento", "unit": "s", "type": "number", "default": "4", "min": 1, "max": 600}],
 "materials": [
  {"key": "latte", "name": "Latte", "article": "ART-LATTE", "direction": "input", "quantity": 100, "uom": "kg", "phase": "carico", "tolerance_pct": 5},
  {"key": "yogurt", "name": "Yogurt", "article": "ART-YOG", "direction": "output", "quantity": 95, "uom": "kg"}],
 "unit_procedures": [{"key": "reattore", "name": "Fermentazione", "equipment_class_id": $CLS, "operations": [
  {"key": "prep", "name": "Preparazione", "phases": [
    {"key": "carico", "name": "Carico latte", "complete": {"mode": "confirm", "prompt": "Carica il latte e misura il pH"},
     "record": [{"key": "ph", "name": "pH", "min": 6, "max": 8, "required": true}]},
    {"key": "riscaldo", "name": "Riscaldamento", "parameters": [{"tag": "sp", "value": "=temp"}, {"tag": "cmd", "value": "1"}],
     "complete": {"mode": "tag", "condition": {"tag": "done", "op": "==", "value": "1"}}, "timeout_s": 120,
     "on_hold": [{"tag": "cmd", "value": "0"}], "on_restart": [{"tag": "cmd", "value": "1"}], "on_abort": [{"tag": "cmd", "value": "0"}]},
    {"key": "agitazione", "name": "Agitazione", "parallel": true, "parameters": [{"tag": "speed", "value": "=velocita"}],
     "complete": {"mode": "timer", "seconds": 1}}]},
  {"key": "mant", "name": "Mantenimento", "phases": [
    {"key": "mantenimento", "name": "Mantenimento in temperatura", "condition": {"tag": "pv", "op": ">=", "value": "=temp"},
     "complete": {"mode": "timer", "seconds_param": "mant_s"},
     "on_hold": [{"tag": "cmd", "value": "0"}], "on_restart": [{"tag": "cmd", "value": "1"}]},
    {"key": "scarico", "name": "Scarico", "parameters": [{"tag": "cmd", "value": "0"}],
     "complete": {"mode": "confirm", "prompt": "Scarica nel serbatoio"}}]}]}]}
EOF
check "a master recipe, its first version a draft (incomplete: it says why)" "201 draft True" \
	"$(api POST /batch-recipes '{"code":"YOG-01","name":"Yogurt intero","product":"ART-YOG","batch_size":100,"uom":"kg"}') $(json '["version"]["status"]') $(json '["version"]["problems"].__len__() > 0')"
RCP=$(json '["recipe"]["id"]')
check "an incomplete draft cannot go to review" "400 recipe_invalid" \
	"$(api POST "/batch-recipes/$RCP/versions/1/actions" '{"action":"submit"}') $(json '["code"]')"
check "the procedure saved: nothing left to complete" "200 0" \
	"$(api PUT "/batch-recipes/$RCP/versions/1" "{\"procedure\":$(cat "$WORK/batch-proc.json")}") $(json '["problems"].__len__()')"
check "submitted for review" "200 review" "$(api POST "/batch-recipes/$RCP/versions/1/actions" '{"action":"submit"}') $(json '["status"]')"
check "approval without a signature: 428, two-person rule on" "428 signature_required True" \
	"$(api POST "/batch-recipes/$RCP/versions/1/actions" '{"action":"approve"}') $(json '["code"]') $(json '["two_person"]')"
check "the author signing their own approval: refused (two-person rule)" "403 signature_two_person" \
	"$(api POST "/batch-recipes/$RCP/versions/1/actions" "{\"action\":\"approve\",\"signature\":$(sig "$ADMIN_PASS" '' approved)}") $(json '["code"]')"
next_totp_step
check "the QA manager approves with password and TOTP: the version is approved, signed" "200 approved qa True" \
	"$(qapi POST "/batch-recipes/$RCP/versions/1/actions" "{\"action\":\"approve\",\"comment\":\"conforme\",\"signature\":$(sig 'Qualita-Pass-2026!' "$(totp $QA_SECRET)" approved)}") $(json '["status"]') $(json '["approved_by"]') $(json '["signature_id"] > 0')"
check "the signature: batch_recipe.approve, linked to the version's content hash" "batch_recipe.approve True" \
	"$(api GET "/compliance/signatures?record_type=batch_recipe_version" > /dev/null; python3 -c "
import json; s = json.load(open('$WORK/last.json'))[0]; print(s['action'], len(s['record_hash']) == 64)")"
check "an approved version is locked" "409 version_locked" "$(api PUT "/batch-recipes/$RCP/versions/1" '{"notes":"x"}') $(json '["code"]')"
check "version 2 from 1: a draft with a wider limit, compared with 1" "201 200 procedure.formula.temp.max 80 90" \
	"$(api POST "/batch-recipes/$RCP/versions" '{}') $(api PUT "/batch-recipes/$RCP/versions/2" "{\"procedure\":$(sed 's/"max": 80/"max": 90/' "$WORK/batch-proc.json")}") $(api GET "/batch-recipes/$RCP/compare?a=1&b=2" > /dev/null; python3 -c "
import json; c = json.load(open('$WORK/last.json'))['changes'][0]; print(c['path'], c['from'], c['to'])")"

# Lots in the warehouse: the milk, a lot in quarantine, sugar.
api POST /traceability/lots '{"code":"LATTE-01","item":"ART-LATTE","kind":"raw","quantity":500,"uom":"kg"}' > /dev/null
api POST /traceability/lots '{"code":"LATTE-Q","item":"ART-LATTE","kind":"raw","status":"quarantine"}' > /dev/null
api POST /traceability/lots '{"code":"ZUCCHERO-01","item":"ART-ZUCCHERO","kind":"raw"}' > /dev/null

check "a batch with a formula value beyond its limit: refused" "400 parameter_out_of_limits" \
	"$(api POST /batches "{\"recipe_id\":$RCP,\"parameters\":{\"temp\":\"95\"}}") $(json '["code"]')"
check "batch B-ACC-1 of v1: the reactor chosen (the class's only unit), its order made, idle" "201 idle 1 B-ACC-1 5" \
	"$(api POST /batches "{\"recipe_id\":$RCP,\"code\":\"B-ACC-1\",\"size\":200,\"parameters\":{\"temp\":\"70\",\"mant_s\":\"8\"}}") $(json '["status"]') $(json '["version"]') $(json '["order_code"]') $(json '["phases"].__len__()')"
B1=$(json '["id"]')
O1=$(json '["order_id"]')
check "materials scaled to 200 kg" "200.0 190.0" "$(json '["materials"][0]["planned"]+0.0') $(json '["materials"][1]["planned"]+0.0')"
api POST /batches "{\"recipe_id\":$RCP,\"code\":\"B-ACC-2\"}" > /dev/null
B2=$(json '["id"]')

check "B-ACC-1 started: the first phase waits for the operator, the order runs" "200 running running" \
	"$(api POST "/batches/$B1/commands" '{"command":"start"}') $(json '["status"]') $(api GET "/production-orders/$O1" > /dev/null; json '["order"]["status"]')"
wait_for 10 waiting "$B1" carico
check "the second batch cannot start on the busy reactor" "409 unit_busy" \
	"$(api POST "/batches/$B2/commands" '{"command":"start"}') $(json '["code"]')"
check "a command the state does not allow: refused" "409 batch_transition" "$(api POST "/batches/$B1/commands" '{"command":"restart"}') $(json '["code"]')"
check "the wrong article and a lot in quarantine: refused" "409 wrong_material 409 lot_not_available" \
	"$(api POST "/batches/$B1/materials" '{"material":"latte","lot_code":"ZUCCHERO-01","quantity":10}') $(json '["code"]') $(api POST "/batches/$B1/materials" '{"material":"latte","lot_code":"LATTE-Q","quantity":10}') $(json '["code"]')"
check "200 kg of milk from LATTE-01, linked to the order" "200 200.0" \
	"$(api POST "/batches/$B1/materials" '{"material":"latte","lot_code":"LATTE-01","quantity":200}') $(json '["materials"][0]["actual"]+0.0')"
check "the operator confirms the load with pH 9.1: a deviation" "200 1" \
	"$(qapi POST "/batches/$B1/phases/carico/confirm" '{"values":{"ph":"9.1"},"comment":"latte acido"}') $(json '["open_deviations"]')"
wait_for 10 unit_is sp 70
wait_for 10 unit_is speed 120
check "heating and agitation start together, the formula's values reach the PLC (read back)" "70 120 1" \
	"$(unit '' GET sp) $(unit '' GET speed) $(unit '' GET cmd)"
wait_for 20 phase_is "$B1" riscaldo complete
check "the heating completes on the reactor's done flag" 1 "$(phase_is "$B1" riscaldo complete)"
wait_for 15 phase_is "$B1" mantenimento running
check "the hold waits for the temperature, then its timer runs" "running" "$(bstatus "$B1")"
sleep 2
check "held: the timed phase held, the heating command written to 0" "200 held 1" \
	"$(api POST "/batches/$B1/commands" '{"command":"hold","reason":"controllo valvola"}') $(json '["status"]') $(wait_for 10 unit_is cmd 0 && echo 1)"
check "while held the phase does not count" "held mantenimento=held" \
	"$(sleep 9; bstate "$B1" | python3 -c "import sys; w = sys.stdin.read().split(); print(w[0], next(x for x in w if x.startswith('mantenimento')))")"
check "restarted: the heating on again" "200 running 1" \
	"$(api POST "/batches/$B1/commands" '{"command":"restart"}') $(json '["status"]') $(wait_for 10 unit_is cmd 1 && echo 1)"
wait_for 20 waiting "$B1" scarico
check "the hold timer ran out after the restart; the discharge switched the heating off and waits" "1 0" \
	"$(waiting "$B1" scarico) $(unit '' GET cmd)"
qapi POST "/batches/$B1/phases/scarico/confirm" '{}' > /dev/null
wait_for 10 status_is "$B1" complete
check "B-ACC-1 complete, every phase complete, its order completed" "complete 5 completed" \
	"$(bstatus "$B1") $(api GET "/batches/$B1" > /dev/null; python3 -c "import json; print(sum(p['state']=='complete' for p in json.load(open('$WORK/last.json'))['phases']))") $(wait_for 10 order_is "$O1" completed; order_status "$O1")"
check "the batch's own lot of yogurt, 188 kg" "200 B-ACC-1-yogurt" \
	"$(api POST "/batches/$B1/materials" '{"material":"yogurt","quantity":188}') $(json '["materials"][1]["records"][0]["lot_code"]')"
LATTE=$(psqlq "SELECT id FROM lots WHERE code = 'LATTE-01' AND org_id = 2")
check "genealogy: from the milk forward to the batch's order and its yogurt lot" "B-ACC-1 B-ACC-1-yogurt" \
	"$(api GET "/traceability/lots/$LATTE/trace?direction=forward" > /dev/null; python3 -c "
import json; n = json.load(open('$WORK/last.json'))['nodes']
print(' '.join(sorted(x['order']['code'] for x in n if x['type']=='order')), ' '.join(sorted(x['lot']['code'] for x in n if x['type']=='lot' and x['lot']['code'] != 'LATTE-01')))")"
check "and back from the record: the batches of the milk lot" "B-ACC-1 input" \
	"$(api GET "/batches/lots/$LATTE" > /dev/null; json '[0]["code"]') $(json '[0]["direction"]')"

check "the release refused while a deviation is open" "409 open_deviations" "$(qapi POST "/batches/$B1/release" '{}') $(json '["code"]')"
DEV=$(api GET "/batches/$B1" > /dev/null; json '["deviations"][0]["id"]')
check "the deviation closed with its resolution" "200 closed" \
	"$(qapi POST "/batches/$B1/deviations/$DEV/close" '{"resolution":"latte declassato, prodotto conforme dopo analisi"}') $(json '["status"]')"
check "release without a signature: 428 (two-person rule: who started it cannot release it)" "428 signature_required" \
	"$(api POST "/batches/$B1/release" '{}') $(json '["code"]')"
check "who started the batch signing its release: refused" "403 signature_two_person" \
	"$(api POST "/batches/$B1/release" "{\"signature\":$(sig "$ADMIN_PASS" '' released)}") $(json '["code"]')"
next_totp_step
check "the QA manager releases the record, signed" "200 qa True" \
	"$(qapi POST "/batches/$B1/release" "{\"comment\":\"riesaminato\",\"signature\":$(sig 'Qualita-Pass-2026!' "$(totp $QA_SECRET)" released)}") $(json '["released_by"]') $(json '["release_signature_id"] > 0')"
check "a released record takes nothing more" "409 batch_released" "$(api POST "/batches/$B1/comments" '{"text":"dopo"}') $(json '["code"]')"

check "the record: every kind of event, the chain intact" "True True" \
	"$(api GET "/batches/$B1/record" > /dev/null; python3 -c "
import json; d = json.load(open('$WORK/last.json')); k = {e['kind'] for e in d['events']}
need = {'created','command','phase','download','write','confirm','deviation','deviation_closed','material','state','order','release'}
print(need <= k, d['verification']['ok'] and d['verification']['events'] == len(d['events']))")"
check "each event is in the organization's audit chain" True \
	"$(python3 -c "print($(psqlq "SELECT count(*) FROM audit_logs WHERE org_id = 2 AND action LIKE 'batch.%' AND details->>'batch_id' = '$B1'") == $(api GET "/batches/$B1/record" > /dev/null; json '["events"].__len__()'))")"
check "the record is append-only" 1 \
	"$(psqlq "UPDATE batch_events SET by_user = 'eve' WHERE batch_id = $B1" 2>&1 | grep -c 'append-only')"
curl -s -o "$WORK/batch-record.pdf" "$API/batches/$B1/report.pdf?lang=it" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2'
check "the batch record PDF: identity, formula, phases, lots, deviation, signatures, the chain" "True True True True True True" \
	"$("$BACNET_PY" -c "
import pypdf; t = ' '.join(p.extract_text() for p in pypdf.PdfReader('$WORK/batch-record.pdf').pages)
print('B-ACC-1' in t, 'Temperatura' in t, 'Riscaldamento' in t, 'LATTE-01' in t, 'pH' in t and '9.1' in t, 'batch.release' in t and 'integra' in t)")"

# Batch 2: the reactor refuses its setpoint; aborted.
curl -s -X POST 'http://127.0.0.1:18099/unit?refuse=1' > /dev/null
check "B-ACC-2 starts once the reactor is free" "200 running" "$(api POST "/batches/$B2/commands" '{"command":"start"}') $(json '["status"]')"
wait_for 10 waiting "$B2" carico
qapi POST "/batches/$B2/phases/carico/confirm" '{"values":{"ph":"6.8"}}' > /dev/null
wait_for 20 status_is "$B2" held
check "the setpoint refused by the PLC: the batch holds with a critical deviation" "held critical True" \
	"$(bstatus "$B2") $(json '["deviations"][0]["severity"]') $(python3 -c "import json; print('Riscaldamento' in json.load(open('$WORK/last.json'))['deviations'][0]['description'])")"
curl -s -X POST 'http://127.0.0.1:18099/unit?refuse=0' > /dev/null
api POST "/batches/$B2/commands" '{"command":"restart"}' > /dev/null
wait_for 10 unit_is cmd 1
O2=$(api GET "/batches/$B2" > /dev/null; json '["order_id"]')
check "aborted: the abort value written, the batch aborted, its order paused" "200 aborted 0 paused" \
	"$(api POST "/batches/$B2/commands" '{"command":"abort","reason":"contaminazione"}') $(wait_for 10 status_is "$B2" aborted > /dev/null; bstatus "$B2") $(wait_for 10 unit_is cmd 0 > /dev/null; unit '' GET cmd) $(wait_for 10 order_is "$O2" paused; order_status "$O2")"
psqlq "ALTER TABLE batch_events DISABLE TRIGGER batch_events_append_only; UPDATE batch_events SET data = jsonb_set(data, '{values,ph}', '\"7.2\"') WHERE batch_id = $B2 AND kind = 'confirm'; ALTER TABLE batch_events ENABLE TRIGGER batch_events_append_only" > /dev/null
SEQ=$(psqlq "SELECT seq FROM batch_events WHERE batch_id = $B2 AND kind = 'confirm'")
check "a record altered behind the database's back: found at its event" "False $SEQ" \
	"$(api GET "/batches/$B2/record" > /dev/null; json '["verification"]["ok"]') $(json '["verification"]["broken_at"]')"
"$WORK/cli" batch record "$B2" > "$WORK/cli-batch-record.log" 2>&1
check "CLI: openedge batch record says so (exit 3)" "3 1" "$? $(grep -c 'NOT intact' "$WORK/cli-batch-record.log")"

# The namespace, CLI, MCP.
kill "$BATCH_SUB" 2> /dev/null
check "the namespace: the batch's state and each phase on the reactor's _events/batch" "True True True" \
	"$(python3 -c "
import json
ev = [json.loads(l.split(' ', 1)[1]) for l in open('$WORK/batch-uns.txt') if '/_events/batch ' in l]
st = [json.loads(l.split(' ', 1)[1]) for l in open('$WORK/batch-uns.txt') if l.startswith('$RX_TOPIC/_batch ')]
print(any(e.get('phase', {}).get('key') == 'riscaldo' and e['phase']['state'] == 'complete' for e in ev),
      any(e['event'] == 'command' and e['status'] == 'held' for e in ev),
      any(s.get('code') == 'B-ACC-1' and s['status'] == 'running' and len(s['phases']) == 5 for s in st))")"
check "CLI: openedge batch list and show" "1 1" \
	"$("$WORK/cli" batch list 2>&1 | grep -c 'B-ACC-1 .*complete') $("$WORK/cli" batch show "$B1" 2>&1 | grep -c 'Riscaldamento .*riscaldo')"
check "CLI: openedge batch recipes diff" 1 "$("$WORK/cli" batch recipes diff "$RCP" 1 2 2>&1 | grep -c 'formula.temp.max: 80 → 90')"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/list"}' \
	'{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_batches","arguments":{"status":"complete"}}}' \
	"{\"jsonrpc\":\"2.0\",\"id\":4,\"method\":\"tools/call\",\"params\":{\"name\":\"get_batch_record\",\"arguments\":{\"batch_id\":$B1}}}" \
	"{\"jsonrpc\":\"2.0\",\"id\":5,\"method\":\"tools/call\",\"params\":{\"name\":\"set_batch_recipe_status\",\"arguments\":{\"recipe_id\":$RCP,\"version\":2,\"action\":\"submit\"}}}" \
	"{\"jsonrpc\":\"2.0\",\"id\":6,\"method\":\"tools/call\",\"params\":{\"name\":\"set_batch_recipe_status\",\"arguments\":{\"recipe_id\":$RCP,\"version\":2,\"action\":\"approve\",\"signature\":{\"password\":\"Qualita-Pass-2026!\",\"meaning\":\"approved\"}}}}" \
	| OPENEDGE_TOKEN=$TOKEN OPENEDGE_ORG_ID=2 timeout 30 "$WORK/cli" mcp --mode tools > "$WORK/mcp-batch.out" 2> "$WORK/mcp-batch.log"
check "MCP: 13 batch tools, the batches, the record intact, a review submitted, an approval it cannot sign" "13 True True review True" \
	"$(python3 -c "
import json, re
out = {}
for line in open('$WORK/mcp-batch.out', 'rb').read().splitlines():
    if line.strip().startswith(b'{'):
        msg = json.loads(line); out[msg.get('id')] = msg
tools = [t['name'] for t in out[2]['result']['tools']]
txt = lambda i: out[i]['result']['content'][0]['text']
print(sum(1 for t in tools if 'batch' in t), 'B-ACC-1' in txt(3), json.loads(txt(4))['verification']['ok'],
      json.loads(txt(5))['status'], 'signature_required' in txt(6))")"

# Another organization.
check "the global admin switches batches off for the rival" "200 True" \
	"$(api PUT "/organizations/$RIVAL/modules" '{"disable":["batch"]}') $(json '["disabled"].__contains__("batch")')"
check "rival, module off: batches, recipes, equipment refused" "403 403 403 module_disabled" \
	"$(rapi GET /batches) $(rapi GET /batch-recipes) $(rapi GET /batch-equipment/classes) $(json '["code"]')"
OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL "$WORK/cli" batch list > "$WORK/cli-batch-off.log" 2>&1
check "CLI: openedge batch says the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/cli-batch-off.log" | awk '{print ($1>0)}')"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_batches","arguments":{}}}' \
	| OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-batch-off.out" 2> /dev/null
check "MCP: list_batches says the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/mcp-batch-off.out" | awk '{print ($1>0)}')"
check "switched back on" 200 "$(api PUT "/organizations/$RIVAL/modules" '{"enable":["batch"]}')"
check "rival: none of our batches, recipes, classes; ours not found by id" "0 0 0 404 404 404 404" \
	"$(rapi GET /batches > /dev/null; json '.__len__()') $(rapi GET /batch-recipes > /dev/null; json '.__len__()') $(rapi GET /batch-equipment/classes > /dev/null; json '.__len__()') $(rapi GET "/batches/$B1") $(rapi GET "/batches/$B1/record") $(rapi GET "/batch-recipes/$RCP") $(rapi GET "/batches/$B1/report.pdf")"
check "rival: cannot command, confirm or run ours" "404 404 400" \
	"$(rapi POST "/batches/$B2/commands" '{"command":"start"}') $(rapi POST "/batches/$B1/phases/carico/confirm" '{}') $(rapi POST /batches "{\"recipe_id\":$RCP}")"
check "rival: cannot make our machine or tag a unit of its class" 400 \
	"$(rapi POST /batch-equipment/classes "{\"name\":\"Spia\",\"tag_keys\":[\"sp\"],\"units\":[{\"asset_id\":$RX,\"tags\":{\"sp\":$T_SP}}]}")"
