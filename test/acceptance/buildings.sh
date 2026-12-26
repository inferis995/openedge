# Advanced buildings (docs/modules/BUILDINGS.md, docs/modules/RESOURCES.md, docs/modules/CMMS.md),
# read by run.sh after the MES: its helpers (api, rapi, aapi, check, json,
# pub, wait_for…) and its plant.
#
# bldsim.py is a BACnet device (BACpypes3) holding an air handling unit run
# by a model, two bays that are booked with their climate command and their
# air and power supplies, a lighting circuit and a conveyor line. Through a
# second BACnet gateway the run checks:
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
#   - Resources: the bookings read from another system's CSV (two one after
#     the other in one bay, a late one and a cancelled one in the other)
#     prepare each bay within the lead time and shut it down after, through
#     BACnet writes at the gateway's priority, audited; an override by hand;
#     air and power charged to the right bookings and customers; savings and
#     KPIs; bookings by hand and pushed with an API key;
#   - special systems: a fault of a system of the kind "other" (the lighting
#     circuit) as an alarm;
#   - the reports, CLI and MCP; modules off (403, "switched off") and another
#     organization kept out.

echo "== Advanced buildings: FDD, CMMS, resources"
"$BACNET_PY" -I test/acceptance/bldsim.py --address 127.0.0.1:47811 --instance 3001 --control 18085 > "$WORK/bldsim.log" 2>&1 &
PIDS+=($!)
bsim() { curl -s "http://127.0.0.1:18085/$1" > /dev/null; }
bstate2() { curl -s http://127.0.0.1:18085/state | python3 -c "import sys,json; s=json.load(sys.stdin); print($1)"; }
api POST /gateways '{"name":"BMS2","area_id":1,"driver_type":"BACNET_IP","scan_rate_ms":1000,"enabled":true,"connection_config":{"local_ip":"127.0.0.1","local_port":47812,"discovery_targets":["127.0.0.1:47811"],"cov_enabled":false,"network_mode":"bridge","writes_enabled":true,"write_priority":10}}' > /dev/null
BMS2=$(json '["id"]')
env "${COMMON[@]}" $(driver_env "$BMS2") MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" \
	GATEWAY_ID="$BMS2" ORG_ID=2 SPOOL_DIR="$WORK/spool-bms2" "$WORK/driver-bacnet" > "$WORK/driver-bacnet2.log" 2>&1 &
PIDS+=($!)
sleep 4
api POST "/gateways/$BMS2/bacnet/discover" '{}' > /dev/null
for _ in $(seq 60); do
	api GET "/gateways/$BMS2/bacnet/devices" > /dev/null
	[ "$(python3 -c "import json; d=json.load(open('$WORK/last.json')); print((d.get('discovery') or {}).get('status', ''))")" == done ] && break
	sleep 1
done
check "the building's controller imported" 200 "$(api POST "/gateways/$BMS2/bacnet/import" '{"devices":[3001]}')"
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

echo "== Resources: the bookings prepare two bays, charge their services and give them back"
check "an operator cannot change the settings" 403 "$(aapi PUT /resources/settings '{"timezone":"Europe/Rome"}')"
check "the settings: 15 s before a booking, 6 s after" "200 0.25 0.1" \
	"$(api PUT /resources/settings '{"timezone":"Europe/Rome","lead_min":0.25,"lag_min":0.1,"default_min":60,"merge_gap_min":0,"price_kwh":0.2,"currency":"EUR"}') $(json '["lead_min"]') $(json '["lag_min"]')"
# Rates high enough that seconds of use cost euros.
check "a service charged by the hour, its energy at the organization's price" "201 ARIA None" \
	"$(api POST /resources/services '{"code":"aria","name":"Aria climatizzata","rate_per_hour":360}') $(json '["code"]') $(json '["price_kwh"]')"
S_AIR=$(json '["id"]')
check "a service charged by its energy, at a price of its own" "201 CORRENTE 10" \
	"$(api POST /resources/services '{"code":"corrente","name":"Corrente","price_kwh":10}') $(json '["code"]') $(json '["price_kwh"]')"
S_PWR=$(json '["id"]')
bay() { # bay NUMBER OFF_MODE: a bay with its points, open all day (the fixed hours it would keep without bookings)
	echo "{\"code\":\"BAIA$1\",\"name\":\"Baia di carico $1\",\"kind\":\"baia\",\"site_id\":1,\"command_tag_id\":$(t2 "BV:1$1"),\"on_value\":1,\"off_value\":0,
		\"off_mode\":\"$2\",\"power_kw\":30,\"fixed_start\":\"00:00\",\"fixed_end\":\"00:00\",\"avail_tag_id\":$(t2 "BI:3$1"),\"services\":[
		{\"service_id\":$S_AIR,\"run_tag_id\":$(t2 "BI:1$1"),\"power_tag_id\":$(t2 "AI:2$1")},
		{\"service_id\":$S_PWR,\"run_tag_id\":$(t2 "BI:2$1"),\"power_tag_id\":$(t2 "AI:3$1")}]}"
}
check "BAIA1, released when done" "201 ARIA CORRENTE" "$(api POST /resources "$(bay 1 release)") $(json '["services"][0]["code"]') $(json '["services"][1]["code"]')"
BAY1=$(json '["id"]')
check "BAIA2, written off" 201 "$(api POST /resources "$(bay 2 write)")"
BAY2=$(json '["id"]')
check "with no days given, its fixed hours are every day's" "[0, 1, 2, 3, 4, 5, 6]" "$(json '["fixed_days"]')"
check "a second resource on BAIA1's point refused, whose it is told" "400 True" \
	"$(api POST /resources "{\"code\":\"BAIA9\",\"command_tag_id\":$(t2 BV:11)}") $(python3 -c "import json; print('BAIA1' in json.load(open('$WORK/last.json'))['error'])")"
# Both off before the day starts (the executor writes the state it wants).
bay_get() { # bay_get CODE EXPRESSION: of the resource (x) as the list shows it
	api GET /resources > /dev/null
	python3 -c "import json; x = next(r for r in json.load(open('$WORK/last.json')) if r['code'] == '$1'); print($2)"
}
bay_is() { [ "$(bay_get "$1" 'x["state"]')" = "$2" ] && echo 1; }
wait_for 20 bay_is BAIA1 off
wait_for 20 bay_is BAIA2 off
check "a connector for the yard's CSV, with its own columns" 201 \
	"$(api POST /resources/connectors '{"name":"Piazzale","kind":"csv","config":{"delimiter":";"},"mapping":{"external_id":"Pratica","resource":"Banchina","customer":"Cliente","start":"Inizio","end":"Fine","estimated_start":"Stimato","people":"Persone","status":"Stato"}}')"
CONN=$(json '["id"]')
T0=$(( $(date +%s) + 30 ))
iso() { python3 -c "import datetime; print(datetime.datetime.fromtimestamp($1, datetime.timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ'))"; }
until_t0() { while [ "$(date +%s)" -lt $((T0 + $1)) ]; do sleep 0.5; done; }
# TS reads the times of the JSON answers.
TS='import json, datetime; ts = lambda s: datetime.datetime.fromisoformat(s.replace("Z", "+00:00")).timestamp()'
yard_csv() { # the day: P100 and P101 one after the other in BAIA1, P200 in BAIA2 (then estimated 20 s late), P300 cancelled
	printf 'Pratica;Banchina;Cliente;Inizio;Fine;Stimato;Persone;Stato\n'
	printf 'P100;baia1;Rossi Trasporti;%s;%s;;4;\n' "$(iso "$T0")" "$(iso $((T0 + 18)))"
	printf 'P101;baia1;Bianchi Freddo;%s;%s;;6;\n' "$(iso $((T0 + 22)))" "$(iso $((T0 + 40)))"
	printf 'P200;baia2;Verdi Logistica;%s;%s;%s;8;\n' "$(iso $((T0 + 10)))" "$(iso $((T0 + 22)))" "${1:-}"
	printf 'P300;baia2;Rossi Trasporti;%s;%s;;3;ANNULLATA\n' "$(iso $((T0 - 5)))" "$(iso $((T0 + 10)))"
}
yard_csv > "$WORK/yard1.csv"
yard_csv "$(iso $((T0 + 30)))" > "$WORK/yard2.csv"
yard() { curl -s -o "$WORK/last.json" -w '%{http_code}' -X POST "$API/resources/connectors/$CONN/import" -H "Authorization: Bearer $TOKEN" \
	-H 'X-Organization-ID: 2' -H 'Content-Type: text/csv' --data-binary "@$1"; }
check "the bookings imported" "200 4 0" "$(yard "$WORK/yard1.csv") $(json '["created"]') $(json '["errors"]')"
check "the same file again changes nothing (idempotent)" "200 0 4" "$(yard "$WORK/yard1.csv") $(json '["created"]') $(json '["unchanged"]')"
check "P200 estimated 20 s late: one booking updated" "200 1 3" "$(yard "$WORK/yard2.csv") $(json '["updated"]') $(json '["unchanged"]')"
tr ';' ',' < "$WORK/yard1.csv" > "$WORK/yard-comma.csv"
check "the file with another separator refused, the columns it has told" "400 True" \
	"$(yard "$WORK/yard-comma.csv") $(python3 -c "import json; e = json.load(open('$WORK/last.json'))['error']; print('no column \"Pratica\"' in e and 'Pratica,Banchina' in e)")"
check "rival: neither our resources nor our bookings are on its pages" "200 [] 200 [] 200 []" \
	"$(rapi GET /resources) $(json '') $(rapi GET /resources/bookings) $(json '') $(rapi GET /resources/customers) $(json '')"
check "the customers to choose from, the last to book first" "200 ['Verdi Logistica', 'Bianchi Freddo', 'Rossi Trasporti']" \
	"$(aapi GET /resources/customers) $(json '')"
check "the bookings of a resource and a customer" "200 ['P100'] connector:Piazzale" \
	"$(api GET '/resources/bookings?resource=baia1&customer=rossi%20trasporti') $(python3 -c "import json; print([b['external_id'] for b in json.load(open('$WORK/last.json'))])") $(json '[0]["source"]')"
P100=$(json '[0]["id"]')
# The windows: BAIA1 [T0-15, T0+46] (both its bookings), BAIA2 [T0+15, T0+48]
# (as late as it is estimated: its end moves with its start).
api GET "/resources/$BAY1/plan" > /dev/null
check "BAIA1's one window covers its two bookings, from the lead time to the lag" "1 2 $((T0 - 15)) $((T0 + 46))" \
	"$(python3 -c "$TS
w = json.load(open('$WORK/last.json'))['windows']
print(len(w), len(w[0]['bookings']), int(ts(w[0]['start'])), int(ts(w[0]['end'])))")"
api GET "/resources/$BAY2/plan" > /dev/null
check "BAIA2's follows the estimate, the cancelled booking told but not counted" "$((T0 + 15)) $((T0 + 48)) ['P300', 'P200'] 1" \
	"$(python3 -c "$TS
p = json.load(open('$WORK/last.json')); w = p['windows'][0]
print(int(ts(w['start'])), int(ts(w['end'])), [b['external_id'] for b in p['bookings']], len(w['bookings']))")"
# The air at BAIA1 from P100 into P101 (it is P101's from halfway between the
# two, T0+20), the power at BAIA2 once P200 is there.
until_t0 2
bsim "set?type=binary-input&instance=11&value=active"; bsim "set?type=analog-input&instance=21&value=50"
until_t0 30
bsim "set?type=binary-input&instance=11&value=inactive"; bsim "set?type=analog-input&instance=21&value=0"
until_t0 32
bsim "set?type=binary-input&instance=22&value=active"; bsim "set?type=analog-input&instance=32&value=30"
check "BAIA1's climate on at priority 10 during its bookings" "active active" "$(bstate2 's["bays"]["BAY1"]["priority"].get("10"), s["bays"]["BAY1"]["present_value"]')"
check "BAIA1 is on: not deleted with its climate running" 400 "$(api DELETE "/resources/$BAY1")"
until_t0 42
bsim "set?type=binary-input&instance=22&value=inactive"; bsim "set?type=analog-input&instance=32&value=0"
until_t0 52
check "BAIA1 released after them: back to its relinquish default" "{} inactive" \
	"$(bstate2 's["bays"]["BAY1"]["priority"], s["bays"]["BAY1"]["present_value"]')"
check "BAIA2 written off after its late booking" "inactive inactive" "$(bstate2 's["bays"]["BAY2"]["priority"].get("10"), s["bays"]["BAY2"]["present_value"]')"
api GET "/resources/actions?from=$(iso $((T0 - 60)))" > /dev/null
check "each bay on within the lead time (±3 s) and off after its window" "True True True True" \
	"$(python3 -c "$TS
a = json.load(open('$WORK/last.json'))
def first(r, act): return next(ts(x['at']) for x in a if x['resource'] == r and x['action'] == act and x['ok'] and ts(x['at']) > $T0 - 20)
on1, off1, on2, off2 = first('BAIA1','on'), first('BAIA1','off'), first('BAIA2','on'), first('BAIA2','off')
print($T0 - 16 <= on1 <= $T0 - 12, $T0 + 46 <= off1 <= $T0 + 49, $T0 + 14 <= on2 <= $T0 + 18, $T0 + 48 <= off2 <= $T0 + 51)")"
check "BAIA2 not started for the late booking's old time, nor for the cancelled one" 0 \
	"$(python3 -c "$TS
a = json.load(open('$WORK/last.json'))
print(sum(1 for x in a if x['resource'] == 'BAIA2' and x['action'] == 'on' and $T0 - 20 < ts(x['at']) < $T0 + 13))")"
check "the command names the booking that called for it" "booking $P100" \
	"$(python3 -c "import json; x = next(x for x in json.load(open('$WORK/last.json')) if x['resource'] == 'BAIA1' and x['action'] == 'on'); print(x['reason'], x['booking_id'])")"
check "the writes audited as the module's, at the gateway" "True True" \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FILTER (WHERE action = 'tag.write') >= 2, count(*) FILTER (WHERE action = 'tag.release') >= 1
		FROM audit_logs WHERE username = 'resources:org-2' AND success" | tr '|' ' ' | sed 's/t/True/g; s/f/False/g')"
check "BAIA2 on by hand for 4 s, by an operator" "200 on operatore" \
	"$(aapi PUT "/resources/$BAY2/mode" "{\"mode\":\"on\",\"until\":\"$(iso $(($(date +%s) + 4)))\"}") $(json '["mode"]') $(json '["mode_by"]')"
wait_for 10 bay_is BAIA2 on
check "the override reached the device" active "$(bstate2 's["bays"]["BAY2"]["present_value"]')"
wait_for 15 bay_is BAIA2 off
check "the override expired: back to the bookings, off" "inactive auto" "$(bstate2 's["bays"]["BAY2"]["present_value"]') $(bay_get BAIA2 'x["mode"]')"
check "rival: our bay's override refused" 404 "$(rapi PUT "/resources/$BAY2/mode" '{"mode":"on"}')"
# Compliance: BAIA2's command tag among the GxP tags (signed writes). Nobody
# signs the commands sent for the bookings: a resource on such a tag is
# refused, a command to it refused and audited, the device left alone.
BAY2TAG=$(t2 BV:12)
check "Compliance: BAIA2's command tag needs signed writes" 200 \
	"$(api PUT /compliance/signature-actions/tag.write "{\"required\":true,\"tag_ids\":[$BAY2TAG]}")"
check "a resource on a tag with signed writes refused" 400 "$(api POST /resources "{\"code\":\"BAIA9\",\"command_tag_id\":$BAY2TAG}")"
api PUT "/resources/$BAY2/mode" "{\"mode\":\"on\",\"until\":\"$(iso $(($(date +%s) + 4)))\"}" > /dev/null
refused_bay2() { # the refused commands in the resource's log and how often they were tried
	api GET "/resources/actions?resource_id=$BAY2&from=$(iso $(($(date +%s) - 30)))" > /dev/null
	python3 -c "
import json; f = [x for x in json.load(open('$WORK/last.json')) if not x['ok'] and 'electronic signature' in x['detail']]
print(len(f), sum(x['attempts'] for x in f) >= 2)"
}
refused_again() { [ "$(refused_bay2)" = "1 True" ] && echo 1; }
wait_for 10 refused_again
check "the override's command refused, tried again: one line in the resource's log" "1 True" "$(refused_bay2)"
check "one in the audit log too, the device untouched" "1 inactive" \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM audit_logs WHERE username = 'resources:org-2' AND action = 'tag.write'
		AND NOT success AND details->>'tag_id' = '$BAY2TAG' AND details->>'error' LIKE '%electronic signature%'") $(bstate2 's["bays"]["BAY2"]["present_value"]')"
api PUT "/resources/$BAY2/mode" '{"mode":"auto"}' > /dev/null
api PUT /compliance/signature-actions/tag.write '{"required":false}' > /dev/null
sleep 3
PERIOD="from=$(iso $((T0 - 120)))&to=$(iso $((T0 + 120)))"
api GET "/resources/charges?$PERIOD" > /dev/null
check "the air split between P100 and P101, the power charged to P200" "ARIA P100 ARIA P101 CORRENTE P200" \
	"$(python3 -c "import json; print(' '.join(x['service'] + ' ' + x['booking'] for x in json.load(open('$WORK/last.json'))['sessions']))")"
check "per customer and service: about 18 s and 10 s at 50 kW, 10 s at 30 kW" "['ARIA'] True ['ARIA'] True ['CORRENTE'] True 3" \
	"$(python3 -c "
import json; b = {c['customer']: c for c in json.load(open('$WORK/last.json'))['by_customer']}
for who, low, high in (('Rossi Trasporti', 0.18, 0.32), ('Bianchi Freddo', 0.08, 0.22), ('Verdi Logistica', 0.05, 0.13)):
	print([l['service'] for l in b[who]['lines']], low < b[who]['kwh'] < high, end=' ')
print(len(b))")"
check "each at its rates: the hours and the energy of the air, the energy of the power; the total adds up" "True True True True" \
	"$(python3 -c "$TS
d = json.load(open('$WORK/last.json')); b = {c['customer']: c for c in d['by_customer']}
air, power, s = b['Rossi Trasporti'], b['Verdi Logistica'], d['sessions'][0]
near = lambda x, y: abs(x - y) < 0.011
print(near(air['time_cost'], (ts(s['end']) - ts(s['start'])) / 3600 * 360), near(air['energy_cost'], air['kwh'] * d['price_kwh']),
      power['time_cost'] == 0 and near(power['energy_cost'], power['kwh'] * 10), abs(d['total'] - sum(c['total'] for c in b.values())) < 0.02)")"
api GET "/resources/savings?$PERIOD" > /dev/null
check "the savings: what the commands ran (about 61 s, and 33 s and the override) against all day" "commands commands True True True" \
	"$(python3 -c "
import json; d = json.load(open('$WORK/last.json')); a, b = d['resources']
print(a['basis'], b['basis'], 0.015 <= a['run_hours'] <= 0.019, 0.008 <= b['run_hours'] <= 0.014,
      all(x['saved_hours'] > 0 and abs(x['saved_kwh'] - 30 * x['saved_hours']) < 0.02 for x in (a, b)))")"
api GET "/resources/kpis?$PERIOD" > /dev/null
check "KPIs: the day's bookings and people (the cancelled one apart), the bays available, 36 s and 12 s booked of 240" "3 1 18 100.0 15.0 5.0" \
	"$(json '["bookings"]') $(json '["cancelled"]') $(json '["people"]') $(json '["availability_mean"]+0.0') $(json '["utilization"]["BAIA1"]+0.0') $(json '["utilization"]["BAIA2"]+0.0')"

# By hand, two hours ahead: any member of the organization books.
check "a booking by hand: new, nothing else in its time" "201 True [] manual" \
	"$(aapi POST /resources/bookings "{\"resource\":\"baia1\",\"title\":\"Carico urgente\",\"customer\":\"Rossi Trasporti\",\"start\":\"$(iso $((T0 + 7200)))\",\"end\":\"$(iso $((T0 + 9000)))\"}") $(json '["new"]') $(json '["overlaps"]') $(json '["source"]')"
check "BAIA1's next window is its, the lead time before" "off $((T0 + 7185))" \
	"$(bay_get BAIA1 'x["desired"]') $(python3 -c "$TS
print(next(int(ts(r['next']['start'])) for r in json.load(open('$WORK/last.json')) if r['code'] == 'BAIA1'))")"
check "another in the same time: saved, the overlap told" "201 ['Carico urgente']" \
	"$(aapi POST /resources/bookings "{\"resource\":\"BAIA1\",\"title\":\"Scarico\",\"customer\":\"Verdi Logistica\",\"people\":2,\"start\":\"$(iso $((T0 + 8100)))\",\"end\":\"$(iso $((T0 + 9900)))\"}") $(python3 -c "import json; print([b['title'] for b in json.load(open('$WORK/last.json'))['overlaps']])")"
HAND=$(json '["id"]')
check "changed by its id: null empties a field, the others stay" "200 $HAND False  3 Scarico $((T0 + 8100))" \
	"$(aapi PUT "/resources/bookings/$HAND" '{"customer":null,"people":3}') $(json '["id"]') $(json '["new"]') $(json '["customer"]') $(json '["people"]') $(json '["title"]') $(python3 -c "$TS
print(int(ts(json.load(open('$WORK/last.json'))['start'])))")"
check "a field nobody knows refused" 400 "$(aapi PUT "/resources/bookings/$HAND" '{"color":"rosso"}')"
check "rival: our booking is not found" 404 "$(rapi PUT "/resources/bookings/$HAND" '{"cancelled":true}')"
check "cancelled: it overlaps nothing any more" "200 True []" "$(aapi PUT "/resources/bookings/$HAND" '{"cancelled":true}') $(json '["cancelled"]') $(json '["overlaps"]')"

# The system that keeps the bookings sends them with an organization's API key.
ingest() { # ingest KEY PATH BODY (or @FILE)
	curl -s -o "$WORK/last.json" -w '%{http_code}' -X POST "$API/resources/ingest/$2" ${1:+-H "X-API-Key: $1"} --data-binary "$3"
}
check "an API key for the bookings' system, one of the rival's" "201 201" \
	"$(api POST /organizations/2/api-keys '{"name":"Piazzale","scopes":["resources"]}'; json '["key"]' > "$WORK/res-key") $(rapi POST "/organizations/$RIVAL/api-keys" '{"name":"Rival","scopes":["resources"]}')"
RES_KEY=$(cat "$WORK/res-key"); RIVAL_KEY=$(json '["key"]')
PUSHED="[{\"external_id\":\"YMS-1\",\"resource\":\"BAIA2\",\"customer\":\"Verdi Logistica\",\"start\":\"$(iso $((T0 + 10800)))\",\"end\":\"$(iso $((T0 + 12600)))\"},{\"external_id\":\"YMS-2\",\"resource\":\"BAIA2\",\"start\":\"$(iso $((T0 + 14400)))\"}]"
check "two bookings pushed with the key, then the same ones" "200 2 200 2" \
	"$(ingest "$RES_KEY" bookings "$PUSHED") $(json '["created"]') $(ingest "$RES_KEY" bookings "$PUSHED") $(json '["unchanged"]')"
check "a booking of a resource nobody has: saved, its code told" "200 1 ['BAIA7']" \
	"$(ingest "$RES_KEY" bookings "[{\"external_id\":\"YMS-3\",\"resource\":\"baia7\",\"start\":\"$(iso $((T0 + 14400)))\"}]") $(json '["created"]') $(json '["unknown_resources"]')"
check "without the key, or with a wrong one: refused" "401 401" "$(ingest '' bookings "$PUSHED") $(ingest oe_00000000_0 bookings "$PUSHED")"
check "the yard's own file pushed, read with the connector's columns" "200 4 0" \
	"$(ingest "$RES_KEY" "connectors/$CONN" "@$WORK/yard2.csv") $(json '["unchanged"]') $(json '["errors"]')"
check "the rival's key does not reach our connector" 404 "$(ingest "$RIVAL_KEY" "connectors/$CONN" "@$WORK/yard2.csv")"

echo "== Special systems: a system of another kind, its fault an alarm"
api POST /special-systems/systems '{"kind":"other","name":"Impianti di piazzale","site_id":1,"enabled":true}' > /dev/null
SYS=$(json '["id"]')
T_LIGHT=$(t2 MSV:10)
check "a lighting circuit and a conveyor among its points" "200 200" \
	"$(api POST /special-systems/points "{\"system_id\":$SYS,\"kind\":\"device\",\"name\":\"Luci C1\",\"tag_id\":$T_LIGHT,\"state_map\":[{\"match\":\"1\",\"state\":\"normal\",\"text\":\"In servizio\"},{\"match\":\"3\",\"state\":\"fault\",\"text\":\"Guasto circuito\"}]}") \
$(api POST /special-systems/points "{\"system_id\":$SYS,\"kind\":\"device\",\"name\":\"Nastro L1\",\"tag_id\":$(t2 MSV:11),\"state_map\":[{\"match\":\"1\",\"state\":\"normal\",\"text\":\"In marcia\"},{\"match\":\"3\",\"state\":\"fault\",\"text\":\"Inceppamento\"}]}")"
sys_states() { api GET "/special-systems/points?system_id=$SYS" > /dev/null; python3 -c "import json; print(' '.join(p['state'] for p in json.load(open('$WORK/last.json'))))"; }
sys_is() { [ "$(sys_states)" = "$1" ] && echo 1; }
wait_for 20 sys_is "normal normal"
bsim "set?type=multi-state-value&instance=10&value=3"
wait_for 20 sys_is "fault normal"
sys_alarm() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT status, severity, message LIKE '%Luci C1%Guasto circuito%' FROM alarm_events WHERE alarm_type = 'special_other' AND tag_id = $T_LIGHT" | tr '|' ' '; }
check "the circuit's fault is an ISA-18.2 alarm, the conveyor keeps running" "fault normal ACTIVE low t" "$(sys_states) $(sys_alarm)"
bsim "set?type=multi-state-value&instance=10&value=1"
wait_for 20 sys_is "normal normal"
check "back in service, the alarm clears" "normal normal CLEARED low t" "$(sys_states) $(sys_alarm)"

echo "== Advanced buildings: reports, CLI, MCP, modules off"
api GET /reports/meta > /dev/null
cp "$WORK/last.json" "$WORK/meta.json"
for tpl in fdd-faults-by-cost resources-monthly cmms-monthly; do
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
# The rows of the table (a cell too long for its column is cut).
check "report: the resources' month, each customer charged for the service used" True \
	"$(pdftext resources-monthly | python3 -c "
import re, sys; t = ' '.join(sys.stdin.read().split())
print(all(re.search(p, t) for p in ('Rossi Trasporti Aria clim[^ ]* 1 ', 'Bianchi Freddo Aria clim[^ ]* 1 ', 'Verdi Logistica Corrente 1 ', 'BAIA1 .*BAIA2 ')))")"
check "report: the maintenance month, the asset's reliability" True "$(pdftext cmms-monthly | python3 -c "import sys; t=sys.stdin.read(); print('UTA 02' in t)")"
check "CLI: openedge fdd faults" 1 "$("$WORK/cli" fdd faults 2>&1 | grep -c 'Filtro intasato')"
check "CLI: openedge cmms work-orders" 1 "$("$WORK/cli" cmms work-orders 2>&1 | grep -c 'FDD: Filtro intasato')"
check "CLI: openedge resources list" 2 "$("$WORK/cli" resources list 2>&1 | grep -cE '^[0-9]+ +BAIA[12] ')"
check "CLI: openedge resources bookings list, of one resource" "1 0" \
	"$("$WORK/cli" resources bookings list --resource baia2 --from "$(iso $((T0 - 120)))" > "$WORK/cli-res.log" 2>&1; grep -c 'P200' "$WORK/cli-res.log") $(grep -c 'P100' "$WORK/cli-res.log")"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_fdd_faults","arguments":{"equipment_id":'"$EQ"'}}}' \
	'{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_bookings","arguments":{"resource":"BAIA1","from":"'"$(iso $((T0 - 120)))"'"}}}' \
	'{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_resource_charges","arguments":{"from":"'"$(iso $((T0 - 120)))"'"}}}' \
	| timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-bld.out" 2> "$WORK/mcp-bld.log"
check "MCP: list_fdd_faults, list_bookings and get_resource_charges" "1 1 1" \
	"$(grep '"id":2' "$WORK/mcp-bld.out" | grep -c 'damper_stuck') $(grep '"id":3' "$WORK/mcp-bld.out" | grep -c 'P101') $(grep '"id":4' "$WORK/mcp-bld.out" | grep -c 'Rossi Trasporti')"
check "rival: our fault, work order and resource's plan are not found" "404 404 404" \
	"$(rapi GET "/fdd/faults/$FILTER_FAULT") $(rapi GET "/cmms/work-orders/$WO") $(rapi GET "/resources/$BAY1/plan")"
check "the global admin switches fdd, resources and cmms off for the rival" "200 ['cmms', 'fdd', 'engineering', 'resources']" \
	"$(api PUT "/organizations/$RIVAL/modules" '{"disable":["fdd","resources","cmms"]}') $(json '["disabled"]')"
check "rival: the three APIs answer 403 module_disabled, its API key too" "403 module_disabled 403 module_disabled 403 403" \
	"$(rapi GET /fdd/faults) $(json '["code"]') $(rapi GET /resources/bookings) $(json '["code"]') $(rapi GET /cmms/work-orders) $(ingest "$RIVAL_KEY" bookings '[]')"
OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL "$WORK/cli" fdd faults > "$WORK/cli-bld-off.log" 2>&1
check "CLI: openedge fdd says the module is switched off, once" 1 "$(grep -c 'is switched off for this organization' "$WORK/cli-bld-off.log")"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_work_orders","arguments":{}}}' \
	| OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-bld-off.out" 2> /dev/null
check "MCP: list_work_orders says the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/mcp-bld-off.out")"
check "our organization keeps the three" "200 200 200" "$(aapi GET /fdd/faults) $(aapi GET /resources/bookings) $(aapi GET /cmms/work-orders)"
api PUT "/organizations/$RIVAL/modules" '{"enable":["fdd","resources","cmms"]}' > /dev/null
kill "$BLD_SUB" 2> /dev/null
