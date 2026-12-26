# An account limited to an area (docs/getting-started/ROLES_AND_ONBOARDING.md),
# read by run.sh: its helpers (api, check, json…). Two areas of the same site
# with a gateway, tags and a machine each, and an administrator of the
# organization limited to the first: what it reads, what it writes, and the
# ways a request can name the other area without saying so.

echo "== An account limited to an area: what it sees, what it is refused, however the area next door is named"
made() { json '["id"]'; }
api POST /sites '{"name":"Stabilimento Due","org_id":2}' > /dev/null
PSS=$(made)
api POST /areas "{\"name\":\"Reparto A\",\"site_id\":$PSS}" > /dev/null
PSA=$(made)
api POST /areas "{\"name\":\"Reparto B\",\"site_id\":$PSS}" > /dev/null
PSB=$(made)
ps_gateway() { api POST /gateways "{\"name\":\"$1\",\"area_id\":$2,\"driver_type\":\"MODBUS_TCP\",\"scan_rate_ms\":1000,\"enabled\":false,\"connection_config\":{\"transport\":\"tcp\",\"ip_address\":\"127.0.0.1\",\"port\":15020,\"slave_id\":1}}" > /dev/null; made; }
ps_tag() { api POST /tags "{\"gateway_id\":$1,\"code\":\"$2\",\"alias\":\"$3\",\"data_type\":\"$4\",\"historize\":true}" > /dev/null; made; }
ps_machine() { api POST /forecast/assets "{\"name\":\"$1\",\"line\":\"Linea PS\",\"area_id\":$2,\"state_tag_id\":null,\"tag_ids\":[$3]}" > /dev/null; made; }
PGA=$(ps_gateway "GW A" "$PSA")
PGB=$(ps_gateway "GW B" "$PSB")
PTA=$(ps_tag "$PGA" 40001 ps_a_temp INT)
PTB=$(ps_tag "$PGB" 40001 ps_b_temp INT)
PRUNA=$(ps_tag "$PGA" 00001 ps_a_run BOOL)
PRUNB=$(ps_tag "$PGB" 00001 ps_b_run BOOL)
PMA=$(ps_machine "Macchina A" "$PSA" "$PTA,$PRUNA")
PMB=$(ps_machine "Macchina B" "$PSB" "$PTB,$PRUNB")
api POST /users "{\"username\":\"capo-reparto\",\"password\":\"Reparto-Pass-2026!\",\"role\":\"admin\",\"org_id\":2,\"full_name\":\"Capo Reparto A\",\"area_ids\":[$PSA]}" > /dev/null
PSU=$(made)
PSTOKEN=$(curl -s -X POST "$API/auth/login" -H 'Content-Type: application/json' \
	-d '{"username":"capo-reparto","password":"Reparto-Pass-2026!"}' | python3 -c 'import sys,json; print(json.load(sys.stdin)["token"])')
papi() { # as the administrator limited to area A; a 4th argument is the Content-Type
	curl -s -o "$WORK/last.json" -w '%{http_code}' -X "$1" "$API$2" -H "Authorization: Bearer $PSTOKEN" \
		-H "Content-Type: ${4:-application/json}" -H 'X-Organization-ID: 2' ${3:+--data-binary "$3"}
}
names() { python3 -c "import json; d=json.load(open('$WORK/last.json')); d=d if isinstance(d, list) else d.get('data') or d.get('items') or d.get('assets') or []; print(sorted(x.get('$1') for x in d))"; }
hex() { printf '0x%x' "$1"; }

check "its areas, gateways and tags are those of area A" "200 ['Reparto A'] 200 ['GW A'] 200 ['ps_a_run', 'ps_a_temp']" \
	"$(papi GET /areas) $(names name) $(papi GET /gateways) $(names name) $(papi GET /tags) $(names alias)"
check "its machines too" "200 ['Macchina A']" "$(papi GET /forecast/assets) $(names name)"
check "the tag, the gateway, the area and the machine next door are not found" "404 404 404 404" \
	"$(papi GET "/tags/$PTB") $(papi GET "/gateways/$PGB") $(papi GET "/areas/$PSB") $(papi GET "/forecast/assets/$PMB")"
check "nor written, changed or deleted" "404 404 404" \
	"$(papi POST "/tags/$PTB/write" '{"value":1}') $(papi PUT "/tags/$PTB" "{\"gateway_id\":$PGA,\"code\":\"40001\",\"alias\":\"mio\",\"data_type\":\"INT\"}") $(papi DELETE "/areas/$PSB")"
check "a tag on the gateway next door is refused, on its own is made" "403 plant_scope 201" \
	"$(papi POST /tags "{\"gateway_id\":$PGB,\"code\":\"40002\",\"alias\":\"ps_b_2\",\"data_type\":\"INT\"}") $(json '["code"]') $(papi POST /tags "{\"gateway_id\":$PGA,\"code\":\"40002\",\"alias\":\"ps_a_2\",\"data_type\":\"INT\"}")"
check "what is about the whole organization is refused" "403 403 403" "$(papi GET /audit/logs) $(papi GET /users) $(papi POST /sites '{"name":"x"}')"

# The number of the area written as PostgreSQL reads it and Go does not.
check "an area, a gateway and a site by a number in base 16: 400, for everybody" "400 400 400 400 400 400" \
	"$(papi GET "/areas/$(hex "$PSB")") $(papi DELETE "/areas/$(hex "$PSB")") $(papi DELETE "/gateways/$(hex "$PGB")") $(api DELETE "/areas/$(hex "$PSB")") $(api DELETE "/gateways/$(hex "$PGB")") $(api DELETE "/sites/$(hex "$PSS")")"
check "nothing was deleted" "200 200 200" "$(api GET "/areas/$PSB") $(api GET "/gateways/$PGB") $(api GET "/sites/$PSS")"
# The body called something it is not: the handler reads JSON whatever the type.
PS_NEW="{\"gateway_id\":$PGB,\"code\":\"40003\",\"alias\":\"ps_b_3\",\"data_type\":\"INT\"}"
check "a body called a form, or parts of something: 400" "400 400 403" \
	"$(papi POST /tags "$PS_NEW" 'multipart/form-data') $(papi POST /tags "$PS_NEW" 'multipart/mixed; boundary=x') $(papi POST /tags "$PS_NEW" 'text/plain')"
check "no tag came of it" 0 "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM tags WHERE alias = 'ps_b_3'")"

# By a word and a number: the levels of the forecasts' settings.
ps_profile() { papi PUT /forecast/profiles "{\"scope\":\"$1\",\"scope_id\":$2,\"settings\":{\"enabled\":false}}"; }
check "forecast settings: its own area is set; the area next door is not found; the site and the organization are refused" "200 404 403 403" \
	"$(ps_profile area "$PSA") $(ps_profile area "$PSB") $(ps_profile site "$PSS") $(ps_profile org 2)"
api PUT /forecast/profiles "{\"scope\":\"area\",\"scope_id\":$PSB,\"settings\":{\"enabled\":false}}" > /dev/null
check "nor read, one by one or in the list" "404 200 False True" \
	"$(papi GET "/forecast/profiles?scope=area&scope_id=$PSB") $(papi GET /forecast/profiles/custom) $(python3 -c "
import json; s = {(p['scope'], p['scope_id']) for p in json.load(open('$WORK/last.json'))['profiles']}
print(('area', $PSB) in s, ('area', $PSA) in s)")"

# Questions about the weeks ahead.
ps_question() { api POST /forecast/questions "{\"name\":\"$1\",\"kind\":\"reach\",\"tag_id\":$2,\"target\":90}" > /dev/null; made; }
PQA=$(ps_question "Quando arriva A" "$PTA")
PQB=$(ps_question "Quando arriva B" "$PTB")
check "of the saved questions it reads those about its own tags" "200 ['Quando arriva A']" "$(papi GET /forecast/questions) $(names name)"
check "it asks about its own tag, not about the one next door" "200 404 403" \
	"$(papi GET "/forecast/questions/preview?kind=reach&tag_id=$PTA&target=90") $(papi GET "/forecast/questions/preview?kind=reach&tag_id=$PTB&target=90") $(papi POST /forecast/questions "{\"kind\":\"reach\",\"tag_id\":$PTB,\"target\":90}")"
check "nor changes or deletes the question of the area next door" "404 404 200" \
	"$(papi PUT "/forecast/questions/$PQB" "{\"kind\":\"reach\",\"tag_id\":$PTA,\"target\":90}") $(papi DELETE "/forecast/questions/$PQB") $(papi DELETE "/forecast/questions/$PQA")"
api DELETE "/forecast/questions/$PQB" > /dev/null

# Through something else that names it.
api POST /automation/scenes "{\"name\":\"Notte B\",\"steps\":[{\"tag_id\":$PRUNB,\"value\":0}]}" > /dev/null
PSCENE=$(made)
check "a schedule that activates a scene of the area next door is refused" "403 plant_scope" \
	"$(papi POST /automation/schedules "{\"name\":\"Notte\",\"enabled\":true,\"site_id\":$PSS,\"tag_ids\":[],\"scene_id\":$PSCENE,\"value_type\":\"bool\",\"events\":[]}") $(json '["code"]')"
check "the scene is not in its list, nor activated" "200 False 404" \
	"$(papi GET /automation/scenes) $(python3 -c "import json; print($PSCENE in [s['id'] for s in json.load(open('$WORK/last.json'))])") $(papi POST "/automation/scenes/$PSCENE/activate")"
check "a stop detector on the machine next door is refused, on its own is made" "403 200" \
	"$(papi PUT /downtime/detectors "{\"asset_id\":$PMB,\"source\":\"run_tag\",\"run_tag_id\":$PRUNA,\"min_seconds\":60}") $(papi PUT /downtime/detectors "{\"asset_id\":$PMA,\"source\":\"run_tag\",\"run_tag_id\":$PRUNA,\"min_seconds\":60}")"
ps_interlock() { papi POST /interlocks "{\"name\":\"$1\",\"target_tag_id\":$PTA,\"safe_value\":0,\"permissives\":[{\"name\":\"p\",\"expression\":\"$2\"}],\"trips\":[],\"enabled\":false}"; }
check "an interlock whose condition reads the area next door by name: no such tag; its own is found" "400 201" \
	"$(ps_interlock 'PS B' 'ps_b_temp > 1') $(ps_interlock 'PS A' 'ps_a_temp > 1')"
check "a favorite machine by its path: next door is not found" "404 201" \
	"$(papi POST /favorites '{"kind":"machine","path":"stabilimento-due/reparto-b/linea-ps/macchina-b"}') $(papi POST /favorites '{"kind":"machine","path":"stabilimento-due/reparto-a/linea-ps/macchina-a"}')"

# Records by their type and number.
api POST /custom-fields/definitions '{"entity":"machine","key":"ps_matricola","label":"Matricola PS","type":"text"}' > /dev/null
PS_FIELD=$(made)
check "a machine's own fields: next door is not found, read or written" "200 404 404" \
	"$(papi PUT "/custom-fields/values/machine/$PMA" '{"custom":{"ps_matricola":"A-1"}}') $(papi GET "/custom-fields/values/machine/$PMB") $(papi PUT "/custom-fields/values/machine/$PMB" '{"custom":{"ps_matricola":"B-1"}}')"
check "the machines a link can point at are its own; the file of all of them is refused; so is changing the fields" "200 ['Macchina A'] 403 403" \
	"$(papi GET '/custom-fields/lookup?entity=machine&q=Macchina') $(names label) $(papi GET /custom-fields/export/machine) $(papi DELETE "/custom-fields/definitions/$PS_FIELD")"
api DELETE "/custom-fields/definitions/$PS_FIELD" > /dev/null

# Booked resources: a booking names its resource by a code, and switches it on.
ps_resource() { api POST /resources "{\"code\":\"$1\",\"site_id\":$PSS,\"command_tag_id\":$2,\"enabled\":false}" > /dev/null; made; }
PRA=$(ps_resource PS-A "$PRUNA")
PRB=$(ps_resource PS-B "$PRUNB")
ps_booking() { echo "{\"external_id\":\"$1\",\"resource\":\"$2\",\"start\":\"2027-01-11T09:00:00Z\"}"; }
api POST /resources/bookings "$(ps_booking PS-1 PS-B)" > /dev/null
PRBOOK=$(made)
check "the resources to book are its own; next door is not found, by hand or its plan" "200 ['PS-A'] 200 404 404" \
	"$(papi GET /resources) $(python3 -c "import json; print([r['code'] for r in json.load(open('$WORK/last.json')) if r['code'].startswith('PS-')])") $(papi PUT "/resources/$PRA/mode" '{"mode":"auto"}') $(papi PUT "/resources/$PRB/mode" '{"mode":"on"}') $(papi GET "/resources/$PRB/plan")"
check "the bookings next door are not in its list, nor made, changed or moved there; its own are made" "200 [] 403 403 403 201 403" \
	"$(papi GET '/resources/bookings?resource=ps-b&from=2027-01-01&to=2027-02-01') $(cat "$WORK/last.json") $(papi POST /resources/bookings "$(ps_booking PS-2 ' ps-b')") $(papi PUT "/resources/bookings/$PRBOOK" '{"cancelled":true}') $(papi POST /resources/bookings "$(ps_booking PS-1 PS-A)") $(papi POST /resources/bookings "$(ps_booking PS-3 PS-A)") $(papi PUT "/resources/bookings/$(made)" '{"resource":"PS-B"}')"
check "what the resources cost and saved is the organization's" "403 403 403" \
	"$(papi GET /resources/charges) $(papi GET /resources/savings) $(papi GET /resources/connectors)"
api DELETE "/resources/$PRA" > /dev/null
api DELETE "/resources/$PRB" > /dev/null

# Alarms by their number, inside the targets of an action; and the figures.
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -q > /dev/null << SQL
INSERT INTO alarm_events (tag_id, alarm_type, value_at_trigger, severity, status, message) VALUES
	($PTA, 'HIGH', 95, 'warning', 'ACTIVE', 'A alta'), ($PTB, 'HIGH', 95, 'warning', 'ACTIVE', 'B alta');
SQL
ps_event() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT max(id) FROM alarm_events WHERE tag_id = $1"; }
PEA=$(ps_event "$PTA")
PEB=$(ps_event "$PTB")
check "the alarm next door: not in its list, not acknowledged alone, in a list or as a target" "200 False 404 403 403" \
	"$(papi GET /alarms/active) $(python3 -c "import json; d=json.load(open('$WORK/last.json')); d=d if isinstance(d, list) else d.get('data') or d.get('alarms') or []; print($PEB in [a['id'] for a in d])") $(papi POST "/alarms/$PEB/ack" '{}') $(papi POST /alarms/ack "{\"ids\":[$PEA,$PEB]}") $(papi POST /alarms/shelve "{\"targets\":[{\"event_id\":$PEB}],\"minutes\":5,\"reason\":\"x\"}")"
api GET "/alarms/kpi" > /dev/null
PS_SHELVED=$(json '["shelved_count"]')
check "shelving next door counts in the organization's figures, not in its own" "200 $((PS_SHELVED + 1)) 0" \
	"$(api POST /alarms/shelve "{\"targets\":[{\"event_id\":$PEB}],\"minutes\":5,\"reason\":\"prova\"}") $(api GET /alarms/kpi > /dev/null; json '["shelved_count"]') $(papi GET /alarms/kpi > /dev/null; json '["shelved_count"]')"

# The area cannot be taken away from under the account.
check "deleting the only area of an account is refused: it would see everything" 409 "$(api DELETE "/areas/$PSA")"
check "with the limit lifted it sees the area next door" "200 200 True" \
	"$(api PUT "/users/$PSU" "{\"username\":\"capo-reparto\",\"role\":\"admin\",\"org_id\":2,\"full_name\":\"Capo Reparto\",\"area_ids\":[]}") $(papi GET "/areas/$PSB") $(papi GET /tags > /dev/null; python3 -c "import json; d=json.load(open('$WORK/last.json')); d=d if isinstance(d, list) else d.get('data') or []; print('ps_b_temp' in [t['alias'] for t in d])")"
