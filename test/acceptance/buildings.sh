# Advanced buildings (docs/modules/BUILDINGS.md, docs/modules/AIRPORT.md, docs/modules/CMMS.md),
# read by run.sh after the MES: its helpers (api, rapi, aapi, check, json,
# pub, wait_for…) and its plant.
#
# bldsim.py is a BACnet device (BACpypes3) holding an air handling unit run
# by a model, two gates with their bridge HVAC, PCA and 400 Hz, an AGL
# circuit and a BHS line. Through a second BACnet gateway the run checks:
#
#   - FDD: the unit's rules, scaled down in time, stay quiet through a normal
#     operation window, then each of five injected faults (simultaneous
#     heating and cooling, fan outside its schedule, filter clogged, damper
#     stuck, supply sensor flatlined) is detected by its rule, with its cost,
#     its ISA-18.2 alarm (type fdd) and its events on the namespace, and
#     clears when the fault is removed;
#   - CMMS: a fault opens a work order that the technician (an operator,
#     not an administrator) takes from the mobile API: started, checklist,
#     labor, a photo (one too large refused), completed with notes;
#   - Airport: a synthetic day of flights (an arrival and departure turned on
#     one gate, a delayed arrival and a cancelled departure on the other)
#     pre-conditions each gate within the lead time and shuts it down after,
#     through BACnet writes at the gateway's priority, audited; a manual
#     override; PCA and 400 Hz billed to the right flights and airlines; an
#     AGL fault as an alarm; the KPIs;
#   - the reports, CLI and MCP; modules off (403, "switched off") and another
#     organization kept out.

echo "== Advanced buildings: FDD, CMMS, airport"
"$BACNET_PY" -I test/acceptance/bldsim.py --address 127.0.0.1:47811 --instance 3001 --control 18085 > "$WORK/bldsim.log" 2>&1 &
PIDS+=($!)
bsim() { curl -s "http://127.0.0.1:18085/$1" > /dev/null; }
bstate2() { curl -s http://127.0.0.1:18085/state | python3 -c "import sys,json; s=json.load(sys.stdin); print($1)"; }
api POST /gateways '{"name":"BMS2","area_id":1,"driver_type":"BACNET_IP","scan_rate_ms":1000,"enabled":true,"connection_config":{"local_ip":"127.0.0.1","local_port":47812,"discovery_targets":["127.0.0.1:47811"],"cov_enabled":false,"network_mode":"bridge","writes_enabled":true,"write_priority":10}}' > /dev/null
BMS2=$(json '["id"]')
env "${COMMON[@]}" MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" \
	GATEWAY_ID="$BMS2" ORG_ID=2 SPOOL_DIR="$WORK/spool-bms2" "$WORK/driver-bacnet" > "$WORK/driver-bacnet2.log" 2>&1 &
PIDS+=($!)
sleep 4
api POST "/gateways/$BMS2/bacnet/discover" '{}' > /dev/null
for _ in $(seq 60); do
	api GET "/gateways/$BMS2/bacnet/devices" > /dev/null
	[ "$(python3 -c "import json; d=json.load(open('$WORK/last.json')); print((d.get('discovery') or {}).get('status', ''))")" == done ] && break
	sleep 1
done
check "the building and apron controller imported" 200 "$(api POST "/gateways/$BMS2/bacnet/import" '{"devices":[3001]}')"
t2() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM tags WHERE gateway_id = $BMS2 AND code = '3001/$1'"; }
T_TSU=$(t2 AI:1); T_TOA=$(t2 AI:2); T_TRA=$(t2 AI:3); T_TMI=$(t2 AI:4); T_DP=$(t2 AI:5); T_FB=$(t2 AI:6)
T_SP=$(t2 AV:1); T_HV=$(t2 AV:2); T_CV=$(t2 AV:3); T_DMP=$(t2 AV:4); T_FAN=$(t2 BI:1); T_OCC=$(t2 BV:1)
cur_set() { [ "$(current "$1")" != None ] && echo 1; }
wait_for 30 cur_set "$T_TSU"
check "the unit's points read" True "$(python3 -c "print(abs(float('$(current "$T_TSU")') - 18) < 1 and '$(current "$T_FAN")' == 'True')")"

# A machine for the unit: its faults and work orders go on its node.
api POST /forecast/assets "{\"name\":\"UTA 02\",\"line\":\"Edifici\",\"equipment_type\":\"ahu\",\"state_tag_id\":null,\"tag_ids\":[$T_TSU,$T_FAN,$T_DP,$T_HV]}" > /dev/null
UTA=$(json '["id"]')
pub -t "sys/command/reload/$BMS2" -m '{}'
api PUT "/uns/machines/$UTA/state" '{"state":"running"}' > /dev/null
NODE=uns/2/plant/line/edifici/uta-02
timeout 400 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -v \
	-t "$NODE/_events/fault" -t "$NODE/_events/workorder" -t "$NODE/_faults" > "$WORK/bld-uns.txt" 2> /dev/null &
BLD_SUB=$!

echo "== FDD: the rules quiet in normal operation, five faults detected"
check "the FDD templates and the rule library" "True True" \
	"$(api GET /fdd/templates > /dev/null; python3 -c "import json; print(any(t['id']=='ahu' and len(t['rules'])>=10 for t in json.load(open('$WORK/last.json'))))") \
$(api GET /fdd/rules > /dev/null; python3 -c "import json; print(len(json.load(open('$WORK/last.json'))) >= 18)")"
api POST /fdd/match "{\"gateway_id\":$BMS2,\"prefix\":\"3001/\",\"template\":\"ahu\"}" > /dev/null
check "the unit's points recognized in their roles" "$T_TSU $T_HV $T_DP $T_TMI" \
	"$(python3 -c "import json; r={a['role']: a['tag_id'] for a in json.load(open('$WORK/last.json'))['match']['assigned']}; print(r.get('supply_temp'), r.get('heating_valve'), r.get('filter_dp'), r.get('mixed_temp'))")"
api PUT /fdd/settings '{"price_eur_kwh":0.25,"currency":"EUR","learning_enabled":false,"learning_days":14}' > /dev/null
# Persistence 4 s and windows of 20 s instead of minutes: the run is scaled
# down in time, the conditions are the library's.
RULES=$(python3 -c "
import json
keys = ['ahu_heating_valve_no_effect','ahu_cooling_valve_no_effect','simultaneous_heat_cool','ahu_economizer_fault','damper_stuck',
        'fan_outside_schedule','ahu_supply_temp_deviation','ahu_filter_dp_high','ahu_sensor_flatline','sensor_out_of_range',
        'setpoint_override_unoccupied']
r = {k: {'for_s': 4} for k in keys}
for k in ('ahu_heating_valve_no_effect', 'ahu_cooling_valve_no_effect', 'ahu_sensor_flatline'):
    r[k]['params'] = {'window_s': 20}
print(json.dumps(r))")
check "the unit watched: every AHU rule running in the rules engine" "201 11" \
	"$(api POST /fdd/equipment "{\"name\":\"UTA 02\",\"template\":\"ahu\",\"asset_id\":$UTA,\"nominal_kw\":40,\"fan_kw\":5,\"learning\":false,\"roles\":{\"supply_fan\":$T_FAN,\"supply_temp\":$T_TSU,\"supply_temp_sp\":$T_SP,\"return_temp\":$T_TRA,\"outdoor_temp\":$T_TOA,\"mixed_temp\":$T_TMI,\"heating_valve\":$T_HV,\"cooling_valve\":$T_CV,\"outdoor_damper\":$T_DMP,\"outdoor_damper_fb\":$T_FB,\"filter_dp\":$T_DP,\"occupancy\":$T_OCC},\"rules\":$RULES}") \
$(python3 -c "import json; print(sum(1 for r in json.load(open('$WORK/last.json'))['rules'] if r['status']=='ok'))")"
EQ=$(json '["id"]')
check "an FDD rule cannot be changed through the rules API" 409 \
	"$(api DELETE "/rules/$(python3 -c "import json; print(next(r['automation_rule_id'] for r in json.load(open('$WORK/last.json'))['rules'] if r['automation_rule_id']))")")"
check "nobody else may make an fdd action" 400 "$(api POST /rules "{\"name\":\"x\",\"condition\":\"t$T_TSU > 100\",\"actions\":[{\"type\":\"fdd\"}]}")"
check "rival: a unit on our tags refused" 400 \
	"$(rapi POST /fdd/equipment "{\"name\":\"Spia\",\"template\":\"ahu\",\"roles\":{\"supply_temp\":$T_TSU}}")"
faults_of() { # faults_of STATUS -> the rule keys of the unit's faults
	api GET "/fdd/faults?equipment_id=$EQ${1:+&status=$1}" > /dev/null
	python3 -c "import json; print(' '.join(sorted(f['rule_key'] for f in json.load(open('$WORK/last.json'))['faults'])))"
}
# Normal operation: 45 seconds (ten times the persistence) and nothing.
sleep 45
check "normal operation window: no fault at all (no false positive)" "" "$(faults_of)"
has_fault() { [ "$(faults_of active | tr ' ' '\n' | grep -cx "$1")" = 1 ] && echo 1; }
no_active() { [ -z "$(faults_of active)" ] && echo 1; }
declare -A INJECTED=([simheat]=simultaneous_heat_cool [fannight]=fan_outside_schedule [filter]=ahu_filter_dp_high \
	[damper]=damper_stuck [flatline]=ahu_sensor_flatline)
for fault in simheat fannight filter damper flatline; do
	rule=${INJECTED[$fault]}
	bsim "fault?name=$fault&on=1"
	wait_for 60 has_fault "$rule"
	check "fault $fault injected: $rule detected, and only it" "$rule" "$(faults_of active)"
	bsim "fault?name=$fault&on=0"
	wait_for 40 no_active
	check "fault $fault removed: the fault clears" "" "$(faults_of active)"
done
check "all five faults detected, nothing else ever raised" \
	"ahu_filter_dp_high ahu_sensor_flatline damper_stuck fan_outside_schedule simultaneous_heat_cool" "$(faults_of)"
api GET "/fdd/faults?equipment_id=$EQ" > /dev/null
# The price is the Energia tariff when the organization has one (the full
# run configured it earlier), else the configured 0.25 EUR/kWh.
check "each with its wasted power, hourly cost at its price, action and evidence" "12 13 True True True" \
	"$(python3 -c "
import json; f={x['rule_key']: x for x in json.load(open('$WORK/last.json'))['faults']}
s=f['simultaneous_heat_cool']; n=f['fan_outside_schedule']
priced=all(abs(x['cost_per_hour']-x['waste_kw']*x['price_eur_kwh'])<0.01 and (x['price_source']=='energy' or x['price_eur_kwh']==0.25) for x in (s, n))
print('%g %g' % (s['waste_kw'], n['waste_kw']), priced, s['price_source'] in ('configured','energy') and s['action_it']!='', len(s['evidence']['tags'])==3 and s['evidence']['from'] <= s['started_at'])")"
FILTER_FAULT=$(python3 -c "import json; print(next(x['id'] for x in json.load(open('$WORK/last.json'))['faults'] if x['rule_key']=='ahu_filter_dp_high'))")
check "the faults were ISA-18.2 alarms of type fdd, raised and cleared" "5 5" \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*), count(clear_time) FROM alarm_events WHERE alarm_type = 'fdd' AND tag_id IN ($T_FAN, $T_DMP, $T_HV, $T_DP)" | tr '|' ' ')"
check "namespace: …/uta-02/_events/fault opened and cleared five times" "5 5" \
	"$(grep '_events/fault ' "$WORK/bld-uns.txt" | cut -d' ' -f2- | python3 -c "
import sys,json; e=[json.loads(l)['event'] for l in sys.stdin]; print(e.count('opened'), e.count('cleared'))")"
check "namespace: …/uta-02/_faults retained, nothing active now" 0 \
	"$(timeout 5 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -C 1 -t "$NODE/_faults" 2> /dev/null | python3 -c 'import sys,json; print(json.load(sys.stdin)["count"])')"
check "replay of the unit's rules over its history" 200 "$(api POST "/fdd/equipment/$EQ/replay" '{"hours":1}')"

echo "== CMMS: the fault's work order, done by the technician from the phone"
api PUT /cmms/settings '{"labor_rate":40,"currency":"EUR","photo_max_kb":64}' > /dev/null
check "the unit is an asset of the registry" 201 \
	"$(api POST /cmms/assets "{\"code\":\"UTA-02\",\"name\":\"UTA 02\",\"equipment_id\":$EQ,\"machine_id\":$UTA,\"criticality\":4}")"
ASSET=$(json '["id"]')
api POST /cmms/parts '{"code":"FLT-F7","name":"Filtro F7 592x592","stock":3,"min_stock":1,"unit_cost":42}' > /dev/null
PART=$(json '["id"]')
check "the filter fault opens its work order: the asset, priority from the severity, the action as checklist" "201 $ASSET high 2 fdd" \
	"$(api POST "/fdd/faults/$FILTER_FAULT/work-order" '{"assignee":"operatore"}') $(json '["asset_id"]') $(json '["priority"]') \
$(json '["checklist"].__len__()') $(json '["source"]')"
WO=$(json '["id"]')
check "a second one for the same fault: 409 with the first" "409 $WO" "$(api POST "/fdd/faults/$FILTER_FAULT/work-order" '{}') $(json '["work_order_id"]')"
check "the fault points at its work order" "$WO" "$(api GET "/fdd/faults/$FILTER_FAULT" > /dev/null; json '["work_order_id"]')"
tapi() { # as the technician (an operator) from the phone
	curl -s -o "$WORK/last.json" -w '%{http_code}' -X "$1" "$API$2" -H "Authorization: Bearer $USER_TOKEN" \
		-H 'Content-Type: application/json' -H 'X-Organization-ID: 2' ${3:+-d "$3"}
}
check "the technician receives it (mine)" "200 $WO assigned" "$(tapi GET '/cmms/work-orders?mine=1') $(json '[0]["id"]') $(json '[0]["status"]')"
check "the technician cannot delete it" 403 "$(tapi DELETE "/cmms/work-orders/$WO")"
check "started" "200 in_progress" "$(tapi POST "/cmms/work-orders/$WO/actions" '{"action":"start"}') $(json '["status"]')"
check "not completed while the checklist is open" 409 "$(tapi POST "/cmms/work-orders/$WO/actions" '{"action":"complete"}')"
tapi GET "/cmms/work-orders/$WO" > /dev/null
for item in $(python3 -c "import json; print(' '.join(str(c['id']) for c in json.load(open('$WORK/last.json'))['checklist']))"); do
	tapi PUT "/cmms/work-orders/$WO/checklist/$item" '{"done":true,"note":"ok"}' > /dev/null
done
check "the filter used: it leaves the stock" "200 42.0" "$(tapi POST "/cmms/work-orders/$WO/parts" "{\"part_id\":$PART,\"qty\":1}") $(json '["parts_cost"]+0.0')"
check "an hour and a half of work" "200 60.0" "$(tapi POST "/cmms/work-orders/$WO/labor" '{"hours":1.5,"note":"sostituzione"}') $(json '["labor_cost"]+0.0')"
python3 -c "import sys; sys.stdout.buffer.write(b'\xff\xd8\xff\xe0' + b'\x00' * 2000)" > "$WORK/foto.jpg"
python3 -c "import sys; sys.stdout.buffer.write(b'\xff\xd8\xff\xe0' + b'\x00' * 70000)" > "$WORK/foto-grande.jpg"
photo() { curl -s -o "$WORK/last.json" -w '%{http_code}' -X POST "$API/cmms/work-orders/$WO/photos" -H "Authorization: Bearer $USER_TOKEN" \
	-H 'X-Organization-ID: 2' -F "photo=@$1;type=image/jpeg"; }
check "a photo from the phone, kept on the server" "201 image/jpeg 2004" "$(photo "$WORK/foto.jpg") $(json '["content_type"]') $(json '["size"]')"
PHOTO=$(json '["id"]')
check "a photo over the limit refused" 413 "$(photo "$WORK/foto-grande.jpg")"
check "completed with the notes" "200 completed" \
	"$(tapi POST "/cmms/work-orders/$WO/actions" '{"action":"complete","notes":"filtro sostituito, dp 110 Pa"}') $(json '["status"]')"
api GET "/cmms/work-orders/$WO" > /dev/null
check "the work order: notes, costs, the photo, its history" "filtro sostituito, dp 110 Pa 102.0 1 3" \
	"$(json '["notes"]') $(json '["total_cost"]+0.0') $(json '["photo_list"].__len__()') $(json '["events"].__len__()')"
check "the photo downloads" 200 "$(curl -s -o /dev/null -w '%{http_code}' "$API/cmms/work-orders/$WO/photos/$PHOTO" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2')"
check "the stock went down" 2.0 "$(api GET /cmms/parts > /dev/null; json '[0]["stock"]+0.0')"
# Compliance: the audit trail holds the technician's steps (the routes
# without an audit record of their own, through the router's middleware),
# the photo by its size, never its bytes.
psqlq_b() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "$1"; }
check "audit trail: the checklist and the labor by route, the photo without its bytes" "True True True" \
	"$(psqlq_b "SELECT count(*) FILTER (WHERE action = 'cmms.work-orders.checklist.update') >= 2, count(*) FILTER (WHERE action = 'cmms.work-orders.labor.create') = 1,
		bool_and(length(details::text) < 300) FILTER (WHERE action = 'cmms.work_order.photo') FROM audit_logs WHERE org_id = 2 AND (details->'params'->>'id' = '$WO' OR details->>'work_order_id' = '$WO')" | tr '|' ' ' | sed 's/t/True/g; s/f/False/g')"
# Closing a work order may need a signature (workorder.close), the two-person
# rule keeping it from whoever completed it.
check "Compliance: closing work orders needs a signature" 200 \
	"$(api PUT /compliance/signature-actions/workorder.close '{"required":true,"two_person":true}')"
check "closed without one: 428, the work order is the record" "428 signature_required cmms_work_order $WO" \
	"$(api POST "/cmms/work-orders/$WO/actions" '{"action":"close"}') $(json '["code"]') $(json '["record_type"]') $(json '["record_id"]')"
check "the technician who completed it cannot sign it" "403 signature_two_person" \
	"$(tapi POST "/cmms/work-orders/$WO/actions" "{\"action\":\"close\",\"signature\":{\"password\":\"Operatore-Pass-2026!\",\"meaning\":\"verified\"}}") $(json '["code"]')"
check "closed by the supervisor with a signature" "200 closed" \
	"$(api POST "/cmms/work-orders/$WO/actions" "{\"action\":\"close\",\"signature\":{\"password\":\"$ADMIN_PASS\",\"meaning\":\"verified\",\"reason\":\"lavoro verificato\"}}") $(json '["status"]')"
check "the signature: workorder.close, verified, current" "workorder.close verified True" \
	"$(api GET "/compliance/signatures?record_type=cmms_work_order&record_id=$WO" > /dev/null; python3 -c "
import json; d=json.load(open('$WORK/last.json')); s=(d['signatures'] if isinstance(d, dict) else d)[0]; print(s['action'], s['meaning'], s.get('current', True))")"
api PUT /compliance/signature-actions/workorder.close '{"required":false}' > /dev/null
check "namespace: …/uta-02/_events/workorder from creation to closing" "close complete create start" \
	"$(grep '_events/workorder ' "$WORK/bld-uns.txt" | cut -d' ' -f2- | python3 -c "import sys,json; print(' '.join(sorted(set(json.loads(l)['event'] for l in sys.stdin))))")"
check "an alarm opens a work order too" "201 alarm" \
	"$(api POST /cmms/work-orders "{\"source\":\"alarm\",\"source_ref\":$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM alarm_events WHERE alarm_type = 'fdd' ORDER BY id LIMIT 1")}") $(json '["source"]')"
# The asset's run hours counter: a point the simulator moves by hand here.
check "a run-hours plan (condition based) on the asset's counter" 201 \
	"$(api PUT "/cmms/assets/$ASSET" "{\"code\":\"UTA-02\",\"name\":\"UTA 02\",\"equipment_id\":$EQ,\"machine_id\":$UTA,\"criticality\":4,\"run_hours_tag_id\":$(t2 AI:21)}" > /dev/null
api POST /cmms/plans "{\"asset_id\":$ASSET,\"title\":\"Controllo ogni 50 unità\",\"kind\":\"run_hours\",\"interval_value\":50,\"checklist\":[\"Cinghie\"]}")"
PLAN=$(json '["id"]')
sleep 5
bsim "set?type=analog-input&instance=21&value=100"
plan_wo() { api GET "/cmms/work-orders?source=condition" > /dev/null; python3 -c "import json; print(sum(1 for w in json.load(open('$WORK/last.json')) if w.get('plan_id') == $PLAN))"; }
wait_for 30 plan_wo
bsim "set?type=analog-input&instance=21&value=0"
check "the counter past its interval: one work order, preventive" "1 preventive" "$(plan_wo) $(json '[0]["kind"]')"
api GET "/cmms/kpis?from=$(date -u -d '-1 hour' +%Y-%m-%dT%H:%M:%SZ)" > /dev/null
check "KPIs: the repair in MTTR, the backlog" "1 True 2" \
	"$(json '["reliability"][0]["failures"]') $(python3 -c "import json; k=json.load(open('$WORK/last.json')); print(k['reliability'][0]['mttr_hours'] is not None)") $(json '["backlog"]["open"]')"

echo "== Airport: a synthetic day of flights drives the gates' HVAC"
api PUT /airport/settings '{"timezone":"Europe/Rome","lead_min":0.25,"lag_min":0.1,"arrival_dwell_min":0.2,"boarding_min":0.2,"merge_gap_min":0,"price_eur_kwh":0.2,"pca_rate_per_hour":30,"gpu_rate_per_hour":20,"currency":"EUR"}' > /dev/null
check "gate G1 (release when done) and G2 (written off)" "201 201" \
	"$(api POST /airport/gates "{\"code\":\"G1\",\"hvac_tag_id\":$(t2 BV:11),\"hvac_on_value\":1,\"off_mode\":\"release\",\"hvac_kw\":30,\"pca_run_tag_id\":$(t2 BI:11),\"pca_power_tag_id\":$(t2 AI:21),\"gpu_run_tag_id\":$(t2 BI:21),\"gpu_power_tag_id\":$(t2 AI:31),\"avail_tag_id\":$(t2 BI:31)}") \
$(api POST /airport/gates "{\"code\":\"G2\",\"hvac_tag_id\":$(t2 BV:12),\"hvac_on_value\":1,\"hvac_off_value\":0,\"off_mode\":\"write\",\"hvac_kw\":30,\"pca_run_tag_id\":$(t2 BI:12),\"pca_power_tag_id\":$(t2 AI:22),\"gpu_run_tag_id\":$(t2 BI:22),\"gpu_power_tag_id\":$(t2 AI:32),\"avail_tag_id\":$(t2 BI:32)}")"
G2=$(json '["id"]')
api GET /airport/gates > /dev/null
G1=$(python3 -c "import json; print(next(g['id'] for g in json.load(open('$WORK/last.json')) if g['code']=='G1'))")
# Both off before the day starts (the executor writes the state it wants).
gate_state() { api GET /airport/gates > /dev/null; python3 -c "import json; print(next(g['hvac_state'] for g in json.load(open('$WORK/last.json')) if g['code']=='$1'))"; }
is_off() { [ "$(gate_state "$1")" = off ] && echo 1; }
wait_for 20 is_off G1
wait_for 20 is_off G2
T0=$(( $(date +%s) + 30 ))
iso() { python3 -c "import datetime; print(datetime.datetime.fromtimestamp($1, datetime.timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ'))"; }
api POST /airport/connectors '{"name":"AODB","kind":"csv","config":{"delimiter":";"},"mapping":{"flight":"Volo","direction":"AD","scheduled":"Prevista","estimated":"Stimata","gate":"Gate","passengers":"Pax","status":"Stato"}}' > /dev/null
AODB=$(json '["id"]')
plan_csv() { # the day: AZ100 lands on G1 at T0, AZ101 leaves G1 at T0+40, FR200 on G2 at T0+10 (then estimated at T0+30), XX1 cancelled
	printf 'Volo;AD;Prevista;Stimata;Gate;Pax;Stato\n'
	printf 'AZ100;A;%s;;G1;150;\n' "$(iso "$T0")"
	printf 'AZ101;D;%s;;G1;160;\n' "$(iso $((T0 + 40)))"
	printf 'FR200;A;%s;%s;G2;180;\n' "$(iso $((T0 + 10)))" "${1:-}"
	printf 'XX1;D;%s;;G2;90;CNL\n' "$(iso $((T0 - 5)))"
}
plan_csv > "$WORK/aodb1.csv"
plan_csv "$(iso $((T0 + 30)))" > "$WORK/aodb2.csv"
aodb() { curl -s -o "$WORK/last.json" -w '%{http_code}' -X POST "$API/airport/connectors/$AODB/import" -H "Authorization: Bearer $TOKEN" \
	-H 'X-Organization-ID: 2' -H 'Content-Type: text/csv' --data-binary "@$1"; }
check "the AODB plan imported" "200 4" "$(aodb "$WORK/aodb1.csv") $(json '["created"]')"
check "the same plan again changes nothing (idempotent)" "200 0 4" "$(aodb "$WORK/aodb1.csv") $(json '["created"]') $(json '["unchanged"]')"
check "FR200 delayed by 20 s: one flight updated" "200 1" "$(aodb "$WORK/aodb2.csv") $(json '["updated"]')"
check "rival: our flights are not on its board" "200 0" \
	"$(rapi GET /airport/flights) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
# The windows: G1 [T0-15, T0+46] (the turn), G2 [T0+15, T0+48] (the delay).
api GET "/airport/gates/$G1/plan" > /dev/null
check "G1's window covers the turn, from the lead time" "1 $((T0 - 15)) $((T0 + 46))" \
	"$(python3 -c "
import json, datetime
w = json.load(open('$WORK/last.json'))['windows']
ts = lambda s: int(datetime.datetime.fromisoformat(s.replace('Z', '+00:00')).timestamp())
w = [x for x in w if ts(x['end']) > $T0 - 600]
print(len(w), ts(w[0]['start']), ts(w[0]['end']))")"
# The PCA on G1 during the turn, the 400 Hz on G2 after FR200 lands.
while [ "$(date +%s)" -lt $((T0 + 2)) ]; do sleep 0.5; done
bsim "set?type=binary-input&instance=11&value=active"; bsim "set?type=analog-input&instance=21&value=50"
while [ "$(date +%s)" -lt $((T0 + 20)) ]; do sleep 0.5; done
bsim "set?type=binary-input&instance=11&value=inactive"; bsim "set?type=analog-input&instance=21&value=0"
while [ "$(date +%s)" -lt $((T0 + 32)) ]; do sleep 0.5; done
bsim "set?type=binary-input&instance=22&value=active"; bsim "set?type=analog-input&instance=32&value=30"
check "G1's bridge HVAC on at priority 10 during its turn" "active active" "$(bstate2 's["gates"]["G1"]["priority"].get("10"), s["gates"]["G1"]["present_value"]')"
while [ "$(date +%s)" -lt $((T0 + 42)) ]; do sleep 0.5; done
bsim "set?type=binary-input&instance=22&value=inactive"; bsim "set?type=analog-input&instance=32&value=0"
while [ "$(date +%s)" -lt $((T0 + 52)) ]; do sleep 0.5; done
check "G1 released after the departure: back to its relinquish default" "{} inactive" \
	"$(bstate2 's["gates"]["G1"]["priority"], s["gates"]["G1"]["present_value"]')"
check "G2 written off after its delayed arrival" "inactive inactive" "$(bstate2 's["gates"]["G2"]["priority"].get("10"), s["gates"]["G2"]["present_value"]')"
api GET "/airport/actions?from=$(iso $((T0 - 60)))" > /dev/null
check "each gate on within the lead time (±3 s) and off after its window" "True True True True" \
	"$(python3 -c "
import json, datetime
a = json.load(open('$WORK/last.json'))
ts = lambda s: datetime.datetime.fromisoformat(s.replace('Z', '+00:00')).timestamp()
def first(g, act): return next(ts(x['at']) for x in a if x['gate'] == g and x['action'] == act and x['ok'] and ts(x['at']) > $T0 - 20)
g1on, g1off, g2on, g2off = first('G1','on'), first('G1','off'), first('G2','on'), first('G2','off')
print($T0 - 16 <= g1on <= $T0 - 12, $T0 + 46 <= g1off <= $T0 + 49, $T0 + 14 <= g2on <= $T0 + 18, $T0 + 48 <= g2off <= $T0 + 51)")"
check "G2 not started for the delayed arrival's old time, nor for the cancelled flight" 0 \
	"$(python3 -c "
import json, datetime
a = json.load(open('$WORK/last.json'))
ts = lambda s: datetime.datetime.fromisoformat(s.replace('Z', '+00:00')).timestamp()
print(sum(1 for x in a if x['gate'] == 'G2' and x['action'] == 'on' and $T0 - 20 < ts(x['at']) < $T0 + 13))")"
check "the writes audited as the airport's, at the gateway" "True True" \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FILTER (WHERE action = 'tag.write') >= 2, count(*) FILTER (WHERE action = 'tag.release') >= 1
		FROM audit_logs WHERE username = 'airport:org-2' AND success" | tr '|' ' ' | sed 's/t/True/g; s/f/False/g')"
check "manual override: G2 on by hand for 4 s" "200 on" \
	"$(api PUT "/airport/gates/$G2/mode" "{\"mode\":\"on\",\"until\":\"$(iso $(($(date +%s) + 4)))\"}") $(json '["mode"]')"
is_on() { [ "$(gate_state "$1")" = on ] && echo 1; }
wait_for 10 is_on G2
check "the override reached the device" active "$(bstate2 's["gates"]["G2"]["present_value"]')"
wait_for 15 is_off G2
check "the override expired: back to the flights, off" "inactive auto" "$(bstate2 's["gates"]["G2"]["present_value"]') $(api GET /airport/gates > /dev/null; python3 -c "import json; print(next(g['mode'] for g in json.load(open('$WORK/last.json')) if g['code']=='G2'))")"
check "rival: our gate's override refused" 404 "$(rapi PUT "/airport/gates/$G2/mode" '{"mode":"on"}')"
# Compliance: G2's HVAC tag among the GxP tags (signed writes). Nobody signs
# the flight-driven commands: a gate on such a tag is refused, a command to
# it refused and audited, the device left alone.
G2TAG=$(t2 BV:12)
check "Compliance: G2's HVAC tag needs signed writes" 200 \
	"$(api PUT /compliance/signature-actions/tag.write "{\"required\":true,\"tag_ids\":[$G2TAG]}")"
check "a gate on a tag with signed writes refused" 400 "$(api POST /airport/gates "{\"code\":\"G9\",\"hvac_tag_id\":$G2TAG,\"hvac_on_value\":1}")"
api PUT "/airport/gates/$G2/mode" "{\"mode\":\"on\",\"until\":\"$(iso $(($(date +%s) + 3)))\"}" > /dev/null
refused_g2() { [ "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM audit_logs WHERE username = 'airport:org-2' AND action = 'tag.write'
	AND NOT success AND details->>'tag_id' = '$G2TAG' AND details->>'error' LIKE '%electronic signature%'")" -ge 1 ] && echo 1; }
wait_for 10 refused_g2
check "the override's command refused and audited, the device untouched" "1 inactive" "$(refused_g2) $(bstate2 's["gates"]["G2"]["present_value"]')"
check "the gate's log shows the refused command" True \
	"$(api GET "/airport/actions?from=$(iso $(($(date +%s) - 30)))" > /dev/null; python3 -c "
import json; print(any(x['gate'] == 'G2' and not x['ok'] and 'electronic signature' in x['detail'] for x in json.load(open('$WORK/last.json'))))")"
api PUT /compliance/signature-actions/tag.write '{"required":false}' > /dev/null
api PUT "/airport/gates/$G2/mode" '{"mode":"auto"}' > /dev/null
sleep 3
api GET "/airport/chargeback?from=$(iso $((T0 - 120)))&to=$(iso $((T0 + 120)))" > /dev/null
check "PCA billed to AZ101 (the turn's departure), 400 Hz to FR200" "AZ101 pca FR200 gpu" \
	"$(python3 -c "import json; s=json.load(open('$WORK/last.json'))['sessions']; print(' '.join(x['flight'] + ' ' + x['kind'] for x in s))")"
check "the bill per airline: about 18 s at 50 kW and 10 s at 30 kW" "AZ True FR True" \
	"$(python3 -c "
import json; b={x['airline']: x for x in json.load(open('$WORK/last.json'))['by_airline']}
print('AZ', 0.18 < b['AZ']['pca_kwh'] < 0.32, 'FR', 0.05 < b['FR']['gpu_kwh'] < 0.13)")"
api GET "/airport/savings?from=$(iso $((T0 - 120)))&to=$(iso $((T0 + 120)))" > /dev/null
check "the savings come from the commands sent" "commands commands" "$(json '["gates"][0]["basis"]') $(json '["gates"][1]["basis"]')"
api GET "/airport/kpis?from=$(iso $((T0 - 120)))&to=$(iso $((T0 + 120)))" > /dev/null
check "KPIs: the movements and passengers of the day (the cancelled flight left out)" "3 490 100.0" \
	"$(json '["movements"]') $(json '["passengers"]') $(json '["availability_mean"]+0.0')"
# AGL: a circuit fault is an alarm; nothing is ever commanded.
check "an AGL circuit with its fault state" 201 \
	"$(api POST /airport/systems "{\"kind\":\"agl\",\"name\":\"RWY 16\",\"state_tag_id\":$(t2 MSV:10),\"fault_values\":[3],\"state_texts\":{\"1\":\"In servizio\",\"3\":\"Guasto circuito\"},\"severity\":\"critical\"}")"
agl_alarm() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT status FROM alarm_events WHERE alarm_type = 'agl' ORDER BY id DESC LIMIT 1"; }
bsim "set?type=multi-state-value&instance=10&value=3"
agl_is() { [ "$(agl_alarm)" = "$1" ] && echo 1; }
wait_for 20 agl_is ACTIVE
check "the AGL fault is an ISA-18.2 alarm" "ACTIVE critical" "$(agl_alarm) $(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT severity FROM alarm_events WHERE alarm_type = 'agl' ORDER BY id DESC LIMIT 1")"
bsim "set?type=multi-state-value&instance=10&value=1"
wait_for 20 agl_is CLEARED
check "back in service, the alarm clears" CLEARED "$(agl_alarm)"

echo "== Advanced buildings: reports, CLI, MCP, modules off"
api GET /reports/meta > /dev/null
cp "$WORK/last.json" "$WORK/meta.json"
for tpl in fdd-faults-by-cost airport-monthly cmms-monthly; do
	python3 -c "
import json, datetime
d = json.load(open('$WORK/meta.json'))['shipped_templates']['$tpl']
# The last day up to now, not 'today': near midnight in the report's zone
# the data written minutes ago belongs to the day that has just ended.
now = datetime.datetime.now(datetime.timezone.utc)
iso = lambda t: t.strftime('%Y-%m-%dT%H:%M:%SZ')
period = {'kind': 'custom', 'from': iso(now - datetime.timedelta(days=1)), 'to': iso(now + datetime.timedelta(minutes=5))}
print(json.dumps({'definition': d, 'period': period, 'format': 'pdf'}))" > "$WORK/bld-$tpl.json"
	curl -s -o "$WORK/bld-$tpl.pdf" -X POST "$API/reports/preview" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2' \
		-H 'Content-Type: application/json' --data-binary "@$WORK/bld-$tpl.json"
done
pdftext() { "$BACNET_PY" -c "import pypdf; print(' '.join(p.extract_text() for p in pypdf.PdfReader('$WORK/bld-$1.pdf').pages))" 2> /dev/null; }
check "report: the faults by cost, the filter among them" True "$(pdftext fdd-faults-by-cost | python3 -c "import sys; t=sys.stdin.read(); print('UTA 02' in t and 'Filtro intasato' in t)")"
check "report: the airport month, AZ and FR billed" True "$(pdftext airport-monthly | python3 -c "import sys; t=sys.stdin.read(); print('AZ' in t and 'FR' in t and 'G1' in t)")"
check "report: the maintenance month, the asset's reliability" True "$(pdftext cmms-monthly | python3 -c "import sys; t=sys.stdin.read(); print('UTA 02' in t)")"
check "CLI: openedge fdd faults" 1 "$("$WORK/cli" fdd faults 2>&1 | grep -c 'Filtro intasato')"
check "CLI: openedge cmms work-orders" 1 "$("$WORK/cli" cmms work-orders 2>&1 | grep -c 'FDD: Filtro intasato')"
check "CLI: openedge airport flights" 1 "$("$WORK/cli" airport flights --from "$(iso $((T0 - 120)))" 2>&1 | grep -c '^FR200 ')"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_fdd_faults","arguments":{"equipment_id":'"$EQ"'}}}' \
	'{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_airport_chargeback","arguments":{"from":"'"$(iso $((T0 - 120)))"'"}}}' \
	| timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-bld.out" 2> "$WORK/mcp-bld.log"
check "MCP: list_fdd_faults and get_airport_chargeback" "1 1" \
	"$(grep '"id":2' "$WORK/mcp-bld.out" | grep -c 'damper_stuck') $(grep '"id":3' "$WORK/mcp-bld.out" | grep -c 'AZ101')"
check "rival: our fault, work order and gate plan are not found" "404 404 404" \
	"$(rapi GET "/fdd/faults/$FILTER_FAULT") $(rapi GET "/cmms/work-orders/$WO") $(rapi GET "/airport/gates/$G1/plan")"
check "the global admin switches fdd, airport and cmms off for the rival" "200 ['cmms', 'fdd', 'engineering', 'airport']" \
	"$(api PUT "/organizations/$RIVAL/modules" '{"disable":["fdd","airport","cmms"]}') $(json '["disabled"]')"
check "rival: the three APIs answer 403 module_disabled" "403 module_disabled 403 403" \
	"$(rapi GET /fdd/faults) $(json '["code"]') $(rapi GET /airport/flights) $(rapi GET /cmms/work-orders)"
OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL "$WORK/cli" fdd faults > "$WORK/cli-bld-off.log" 2>&1
check "CLI: openedge fdd says the module is switched off, once" 1 "$(grep -c 'is switched off for this organization' "$WORK/cli-bld-off.log")"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_work_orders","arguments":{}}}' \
	| OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-bld-off.out" 2> /dev/null
check "MCP: list_work_orders says the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/mcp-bld-off.out")"
check "our organization keeps the three" "200 200 200" "$(aapi GET /fdd/faults) $(aapi GET /airport/flights) $(aapi GET /cmms/work-orders)"
api PUT "/organizations/$RIVAL/modules" '{"enable":["fdd","airport","cmms"]}' > /dev/null
kill "$BLD_SUB" 2> /dev/null
