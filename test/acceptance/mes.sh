# The MES-lite (docs/modules/MES.md), read by run.sh after everything else: its
# helpers (api, rapi, check, json, pub, wait_for…) and its plant.
#
# A line behind the Modbus PLC (plcsim: piece counter 40101, scrap counter
# 40102, run state 40103) runs three orders with stops and scrap, as a
# script drives it. The run checks each order's quantities (across a counter
# reset and a pause), its quality and availability, the stops detected from
# the run state (a micro-stop left out) and their Pareto by reason, an order
# imported from a CSV of the ERP, closed and confirmed back once; an order
# imported from SAP (sapmock.py, OData v2 with CSRF) with a three-operation
# routing run step by step, each operation confirmed once; connectors and
# webhooks refused on loopback and the metadata service; planned time less
# the union of a maintenance window and an overlapping planned stop; two
# core-api storing one SPC sample per slot; the lot
# genealogy across two orders with process values, an SPC rule raising an
# ISA-18.2 alarm, the current order on the namespace, the reports, the CLI
# and MCP; and another organization: 403 with the modules off, nothing of
# ours with them on.

echo "== MES: production orders, downtime, SPC, traceability, ERP"
line() { curl -s -X POST "http://127.0.0.1:18099/line?$1" > /dev/null; }
order_field() { api GET "/production-orders/$1" > /dev/null; json "$2"; }
# The line runs from the start: no stop before the first order.
line "run=1&reset=1&add=500&scrap=20"
for spec in "40101|mes_pezzi|INT" "40102|mes_scarti|INT" "40103|mes_marcia|INT" "40111|mes_diametro|REAL"; do
	IFS='|' read -r code alias dt <<< "$spec"
	api POST /tags "{\"gateway_id\":1,\"code\":\"$code\",\"alias\":\"$alias\",\"data_type\":\"$dt\",\"historize\":true}" > /dev/null
done
tid_of() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM tags WHERE alias = '$1' AND gateway_id = 1"; }
T_PCS=$(tid_of mes_pezzi)
T_SCR=$(tid_of mes_scarti)
T_RUN=$(tid_of mes_marcia)
T_DIA=$(tid_of mes_diametro)
api POST /forecast/assets "{\"name\":\"Cella 1\",\"line\":\"Linea MES\",\"equipment_type\":\"press\",\"state_tag_id\":null,\"tag_ids\":[$T_PCS,$T_SCR,$T_RUN,$T_DIA]}" > /dev/null
CELL=$(json '["id"]')
pub -t sys/command/reload/1 -m '{}'
sleep 3
# A state set through the API makes core-api place the new machine at once.
api PUT "/uns/machines/$CELL/state" '{"state":"idle"}' > /dev/null
ORDER_TOPIC=uns/2/plant/line/linea-mes/cella-1/_order
timeout 200 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -v \
	-t "$ORDER_TOPIC" -t 'uns/2/plant/line/linea-mes/cella-1/_events/order' > "$WORK/mes-uns.txt" 2> /dev/null &
MES_SUB=$!
cur_is() { [ "$(current "$1")" = "$2" ] && echo 1; }
wait_for 20 cur_is "$T_PCS" 520
check "the counters are read from the PLC" "520 20" "$(current "$T_PCS") $(current "$T_SCR")"

check "the default reason tree" 201 "$(api POST /downtime/reasons/seed)"
api GET /downtime/reasons > /dev/null
R_BRK=$(python3 -c "import json; print(next(r['id'] for r in json.load(open('$WORK/last.json'))['reasons'] if r['code']=='BRK.MEC'))")
R_SET=$(python3 -c "import json; print(next(r['id'] for r in json.load(open('$WORK/last.json'))['reasons'] if r['code']=='SET'))")
check "stops of Cella 1 detected from its run state, 3 s at least" 200 \
	"$(api PUT /downtime/detectors "{\"asset_id\":$CELL,\"source\":\"run_tag\",\"run_tag_id\":$T_RUN,\"min_seconds\":3}")"
check "a run tag of another organization refused" 400 \
	"$(api PUT /downtime/detectors "{\"asset_id\":$CELL,\"source\":\"run_tag\",\"run_tag_id\":$RPOINT,\"min_seconds\":3}")"

# The ERP sends the third order as a CSV; the same file twice imports it once.
check "an ERP connector (CSV, Italian columns)" 201 "$(api POST /erp/connectors \
	'{"name":"Gestionale","kind":"csv","config":{"delimiter":";"},"mapping":{"orders":{"code":"OdP","item":"Articolo","quantity":"Qta","machine":"Macchina"},"confirmations":{"code":"OdP","good":"Buoni","scrap":"Scarti"}}}')"
ERP=$(json '["id"]')
printf 'OdP;Articolo;Qta;Macchina\nOP-C;ART-C;30;Cella 1\nOP-X;ART-X;5;Macchina inesistente\n' > "$WORK/mes-orders.csv"
erp_import() { curl -s -o "$WORK/last.json" -w '%{http_code}' -X POST "$API/erp/connectors/$ERP/import" -H "Authorization: Bearer $TOKEN" \
	-H 'X-Organization-ID: 2' -H 'Content-Type: text/csv' --data-binary "@$WORK/mes-orders.csv"; }
check "CSV import: one order created, the unknown machine reported" "200 1 1" "$(erp_import) $(json '["created"]') $(json '["errors"]')"
check "the same CSV again: nothing new (idempotent)" "200 0 1" "$(erp_import) $(json '["created"]') $(json '["skipped"]')"

mk_order() { api POST /production-orders "{\"code\":\"$1\",\"item\":\"$2\",\"quantity\":$3,\"asset_id\":$CELL,\"total_tag_id\":$T_PCS,\"scrap_tag_id\":$T_SCR,\"ideal_cycle_s\":0.5}" > /dev/null; json '["id"]'; }
OA=$(mk_order OP-A ART-A 50)
OB=$(mk_order OP-B ART-B 30)
api GET '/production-orders?q=OP-C' > /dev/null
OC=$(json '[0]["id"]')
check "the imported order on its machine" "planned Cella 1 erp:Gestionale" "$(order_field "$OC" '["order"]["status"]') $(json '["order"]["asset_name"]') $(json '["order"]["source"]')"
api PUT "/production-orders/$OC" "{\"total_tag_id\":$T_PCS,\"scrap_tag_id\":$T_SCR,\"ideal_cycle_s\":0.5}" > /dev/null
act() { api POST "/production-orders/$1/actions" "{\"action\":\"$2\"}"; }
settle() { sleep 1.6; } # two scans of the driver

# Order A: 20 pieces + 2 scrap, a 6 s breakdown, a 1 s micro-stop, 10
# pieces, the PLC restarts (counters to zero), 8 pieces.
check "order A started" 200 "$(act "$OA" start)"
check "a second order cannot start on the same machine" 409 "$(act "$OB" start)"
settle; line "run=1"; settle
line "add=20"; settle; line "scrap=2"; settle
line "run=0"; sleep 6; line "run=1"; settle
line "run=0"; sleep 1; line "run=1"; settle
line "add=10"; settle; line "reset=1"; settle; line "add=8"; settle
check "order A completed" 200 "$(act "$OA" complete)"
check "order A: 38 good, 2 scrap across the counter reset" "38.0 2.0" \
	"$(order_field "$OA" '["order"]["good_qty"]+0.0') $(json '["order"]["scrap_qty"]+0.0')"
check "order A: quality 95%" 95.0 "$(json '["oee"]["quality"]+0.0')"
check "order A: one stop (the micro-stop is not one), 5 to 9 s" "1 True" \
	"$(python3 -c "import json; d=json.load(open('$WORK/last.json'))['downtime']; print(len(d), all(5 <= x['seconds'] <= 9 for x in d))")"
DT_A=$(json '["downtime"][0]["id"]')
# The expected availability is worked out here from what the platform
# recorded — the order's start and completion and the stop's own start and
# end (the run tag's timestamps) — not from the script's sleeps: how long the
# order ran depends on how fast the runner is, the stop on the driver's scans.
check "order A: availability = (run time - the stop) / run time, from the recorded times" True \
	"$(python3 -c "
import json
from datetime import datetime
d = json.load(open('$WORK/last.json'))
t = lambda s: datetime.fromisoformat(s.replace('Z', '+00:00')).timestamp()
start, end = t(d['order']['started_at']), t(d['order']['completed_at'])
down = sum(max(0.0, min(t(x['end_at']), end) - max(t(x['start_at']), start)) for x in d['downtime'])
want = 100 * (end - start - down) / (end - start)
print(down >= 5 and abs(d['oee']['availability'] - want) < 0.05 and abs(d['active_seconds'] - (end - start)) < 0.05)")"
check "order A: the process values of its run are attached" True \
	"$(python3 -c "import json; p={x['alias']: x for x in json.load(open('$WORK/last.json'))['process_values']}; print(p['mes_pezzi']['samples'] > 0 and p['mes_pezzi']['max'] >= 532)")"
check "the operator justifies the stop: mechanical breakdown" "200 Guasto meccanico" \
	"$(api PUT "/downtime/events/$DT_A/justify" "{\"reason_id\":$R_BRK,\"comment\":\"cuscinetto\"}") $(json '["reason_name"]')"

# Order B: 15 + 3 scrap, a 5 s changeover (planned), 12 pieces, paused (5
# pieces then are not the order's), resumed, 3 pieces.
check "order B started" 200 "$(act "$OB" start)"
settle
line "add=15"; settle; line "scrap=3"; settle
line "run=0"; sleep 5; line "run=1"; settle
line "add=12"; settle
check "order B paused" 200 "$(act "$OB" pause)"
settle; line "add=5"; settle
check "order B resumed" 200 "$(act "$OB" resume)"
settle; line "add=3"; settle
check "order B completed" 200 "$(act "$OB" complete)"
check "order B: 30 good, 3 scrap (the pieces made while paused are not its)" "30.0 3.0" \
	"$(order_field "$OB" '["order"]["good_qty"]+0.0') $(json '["order"]["scrap_qty"]+0.0')"
check "order B: quality 30/33" 90.91 "$(python3 -c "import json; print(round(json.load(open('$WORK/last.json'))['oee']['quality'], 2))")"
DT_B=$(json '["downtime"][0]["id"]')
check "the changeover is justified as planned" "200 planned" \
	"$(api PUT "/downtime/events/$DT_B/justify" "{\"reason_id\":$R_SET}") $(json '["category"]')"
check "order B: a planned stop is not an availability loss" 100.0 "$(order_field "$OB" '["oee"]["availability"]+0.0')"

# Order C (from the ERP): 25 + 1 scrap, a 5 s stop nobody justifies, 4 pieces.
check "order C released and started" "200 200" "$(act "$OC" release) $(act "$OC" start)"
settle
line "add=25"; settle; line "scrap=1"; settle
line "run=0"; sleep 5; line "run=1"; settle
line "add=4"; settle
check "order C completed and closed" "200 200" "$(act "$OC" complete) $(act "$OC" close)"
check "order C: 29 good, 1 scrap" "29.0 1.0" "$(order_field "$OC" '["order"]["good_qty"]+0.0') $(json '["order"]["scrap_qty"]+0.0')"
check "manual scrap on a closed order refused" 400 "$(api POST "/production-orders/$OC/quantities" '{"scrap":1}')"

PFROM=$(date -u -d '-1 hour' +%Y-%m-%dT%H:%M:%SZ)
PTO=$(date -u -d '+1 minute' +%Y-%m-%dT%H:%M:%SZ)
check "Pareto: 3 stops, 1 to justify; breakdown, changeover, unjustified, one each" "3 1 1 1 1" \
	"$(api GET "/downtime/pareto?from=$PFROM&to=$PTO&asset_id=$CELL" > /dev/null; python3 -c "
import json; p = json.load(open('$WORK/last.json')); b = {x['label'] or x['key']: x['count'] for x in p['bars']}
print(p['stops'], p['unjustified_stops'], b.get('Guasto meccanico'), b.get('Cambio formato / setup'), b.get('unjustified'))")"
check "Pareto by category: unplanned stops first" True \
	"$(api GET "/downtime/pareto?from=$PFROM&to=$PTO&group_by=category" > /dev/null; python3 -c "import json; print(json.load(open('$WORK/last.json'))['bars'][0]['key'] in ('unplanned','unjustified'))")"
check "MTBF/MTTR: two failures (the breakdown and the unjustified stop)" 2 \
	"$(api GET "/downtime/reliability?from=$PFROM&to=$PTO&asset_id=$CELL" > /dev/null; json '["failures"]')"
check "the confirmation of the closed order, exported once" "200 OP-C;OP-C;ART-C;closed;29;1" \
	"$(curl -s -o "$WORK/mes-conf.csv" -w '%{http_code}' "$API/erp/connectors/$ERP/export.csv?mark=true" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2') $(sed -n 2p "$WORK/mes-conf.csv" | cut -d';' -f1-6)"
check "exported again: nothing left" 1 "$(curl -s "$API/erp/connectors/$ERP/export.csv?mark=true" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2' | wc -l)"

# The genealogy: steel into A, A makes the semi-finished lot, B uses it and
# makes the finished one.
# $5: a lot nobody received is made only when asked.
link() { api POST /traceability/links "{\"kind\":\"$1\",\"order_id\":$2,\"lot_code\":\"$3\",\"quantity\":$4,\"create_lot\":${5:-false}}"; }
check "a code nobody received is not consumed by mistake" "400 lot_not_found" "$(link consumed "$OA" ACC-2026-0I 120) $(json '["code"]')"
{
link consumed "$OA" ACC-2026-01 120 true
link produced "$OA" SEMI-01 38
link consumed "$OB" SEMI-01 30
link produced "$OB" FIN-01 30
link consumed "$OC" ACC-2026-02 50 true
} > /dev/null
check "more than the lot has left is refused" "409 lot_quantity" "$(link consumed "$OC" SEMI-01 9) $(json '["code"]')"
lot_of() { api GET "/traceability/lots?q=$1" > /dev/null; json '[0]["id"]'; }
L_RAW=$(lot_of ACC-2026-01)
L_FIN=$(lot_of FIN-01)
check "a lot made while it is consumed holds an unknown quantity" "0.0" "$(api GET "/traceability/lots?q=ACC-2026-01" > /dev/null; json '[0]["quantity"]+0.0')"
check "a change of a lot keeps what it does not name" "200 ACC-2026-01 raw available 500.0" \
	"$(api PUT "/traceability/lots/$L_RAW" '{"quantity":500,"seen_status":"available"}') $(json '["code"]') $(json '["kind"]') $(json '["status"]') $(json '["quantity"]+0.0')"
check "changed on a state it no longer has: refused" "409 lot_moved" \
	"$(api PUT "/traceability/lots/$L_RAW" '{"quantity":1,"seen_status":"quarantine"}') $(json '["code"]')"
check "forward from the steel: the semi-finished and the finished lot, orders A and B" "ACC-2026-01 FIN-01 SEMI-01 | OP-A OP-B" \
	"$(api GET "/traceability/lots/$L_RAW/trace?direction=forward" > /dev/null; python3 -c "
import json; n = json.load(open('$WORK/last.json'))['nodes']
print(' '.join(sorted(x['lot']['code'] for x in n if x['type']=='lot')), '|', ' '.join(sorted(x['order']['code'] for x in n if x['type']=='order')))")"
check "backward from the finished lot: back to the steel, not to the other steel" "ACC-2026-01 FIN-01 SEMI-01" \
	"$(api GET "/traceability/lots/$L_FIN/trace?direction=backward" > /dev/null; python3 -c "
import json; n = json.load(open('$WORK/last.json'))['nodes']; print(' '.join(sorted(x['lot']['code'] for x in n if x['type']=='lot')))")"
check "each order of the trace carries its process values" True \
	"$(python3 -c "import json; n = json.load(open('$WORK/last.json'))['nodes']; print(all(any(p['alias']=='mes_pezzi' and p['samples'] > 0 for p in x['process_values']) for x in n if x['type']=='order'))")"

# SPC: a baseline in control, then a subgroup out of it.
check "a characteristic: X̄-R of 3, the diameter's tag" 201 "$(api POST /quality/characteristics \
	"{\"name\":\"Diametro\",\"chart\":\"xbar_r\",\"subgroup_size\":3,\"tag_id\":$T_DIA,\"asset_id\":$CELL,\"lsl\":9.5,\"usl\":10.5,\"alarm_severity\":\"warning\"}")"
CH=$(json '["id"]')
for v in "10.01,9.98,10.02" "9.99,10.03,10.00" "10.02,9.97,10.01" "10.00,10.01,9.98" "9.98,10.02,10.00" "10.03,9.99,10.01" \
	"10.00,9.97,10.02" "9.99,10.01,10.00" "10.02,10.00,9.98" "10.01,9.99,10.03" "9.97,10.00,10.01" "10.00,10.02,9.99"; do
	api POST "/quality/characteristics/$CH/samples" "{\"values\":[$v]}" > /dev/null
done
check "the baseline gives the limits" 200 "$(api POST "/quality/characteristics/$CH/baseline" "{\"from\":\"$PFROM\",\"to\":\"$(date -u -d '+2 seconds' +%Y-%m-%dT%H:%M:%SZ)\"}")"
check "capability from the chart" True "$(api GET "/quality/characteristics/$CH/chart" > /dev/null; python3 -c "import json; c=json.load(open('$WORK/last.json'))['capability']; print(c['cpk'] > 1.33)")"
sleep 1
check "a subgroup beyond 3 sigma breaks rule 1 and raises an alarm" "201 [1] True" \
	"$(api POST "/quality/characteristics/$CH/samples" '{"values":[10.4,10.45,10.5]}') $(json '["violations"]') $(json '["alarm_event_id"] is not None')"
SPC_ALARM=$(json '["alarm_event_id"]')
check "the SPC alarm is an ISA-18.2 alarm on the console, to acknowledge" "spc UNACK" \
	"$(api GET "/alarms/$SPC_ALARM" > /dev/null; python3 -c "import json; d=json.load(open('$WORK/last.json')); d=d.get('alarm', d); print(d.get('alarm_type'), d.get('state'))")"
check "back in control: the alarm clears" CLEARED \
	"$(api POST "/quality/characteristics/$CH/samples" '{"values":[10.0,10.01,9.99]}' > /dev/null; psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT status FROM alarm_events WHERE id = $SPC_ALARM")"

# A routing executed step by step, from SAP: sapmock.py is an SAP Gateway
# that wants basic authentication and a CSRF token (fetched with
# x-csrf-token: Fetch, bound to its session cookie) on every confirmation.
# An order with three operations on Cella 1 is imported with its routing,
# run operation by operation on the line simulator (each operation counts
# its own pieces), and each operation is confirmed to SAP once, with a
# valid token; a further run sends nothing.
python3 -I "$ROOT/test/acceptance/sapmock.py" 18084 sap-acc-pass > "$WORK/sapmock.log" 2>&1 &
PIDS+=($!)
for _ in $(seq 40); do curl -sf http://127.0.0.1:18084/state > /dev/null && break; sleep 0.25; done
sap_state() { curl -s http://127.0.0.1:18084/state | python3 -c "import sys,json; s=json.load(sys.stdin); print($1)"; }
curl -s -X POST http://127.0.0.1:18084/orders -d '[{"ManufacturingOrder":"1000777","Material":"ART-R","TotalQuantity":"20",
	"ProductionUnit":"PC","MfgOrderPlannedStartDate":"/Date(1796630400000)/","operations":[
	{"ManufacturingOrderOperation":"0010","MfgOrderOperationText":"Taglio","WorkCenter":"Cella 1","OpPlannedTotalQuantity":"20"},
	{"ManufacturingOrderOperation":"0020","MfgOrderOperationText":"Piega","WorkCenter":"Cella 1"},
	{"ManufacturingOrderOperation":"0030","MfgOrderOperationText":"Collaudo","WorkCenter":"Cella 1"}]}]'
SAPBASE=http://127.0.0.1:18084/sap/opu/odata/sap
check "an SAP connector (OData v2, basic, the password kept encrypted)" 201 "$(api POST /erp/connectors "{\"name\":\"SAP S4\",\"kind\":\"sap\",\"secret\":\"sap-acc-pass\",
	\"config\":{\"sap\":{\"username\":\"RFC_USER\",\"client\":\"100\",\"order_service_url\":\"$SAPBASE/API_PRODUCTION_ORDER_2_SRV\",
	\"confirmation_service_url\":\"$SAPBASE/API_PROD_ORDER_CONFIRMATION_2_SRV\",\"orders_query\":\"\$expand=to_ProductionOrderOperation\"}}}")"
SAPC=$(json '["id"]')
check "the connector shows no secret, the example mapping filled in" "True ManufacturingOrder ConfirmationYieldQuantity" \
	"$(json '["has_secret"] and "secret" not in json.load(open("'"$WORK"'/last.json"))') $(json '["mapping"]["orders"]["code"]') $(json '["mapping"]["operation_confirmations"]["good"]')"
check "SAP run: the order imported with its routing" "200 1" "$(api POST "/erp/connectors/$SAPC/run") $(json '["results"][0]["created"]')"
api GET '/production-orders?q=1000777' > /dev/null
OR=$(json '[0]["id"]')
check "the SAP order has three operations" "3 erp:SAP S4" "$(json '[0]["operations"]') $(json '[0]["source"]')"
check "on Cella 1 with its counters" 200 "$(api PUT "/production-orders/$OR" "{\"asset_id\":$CELL,\"total_tag_id\":$T_PCS,\"scrap_tag_id\":$T_SCR}")"
ops_field() { api GET "/production-orders/$OR/operations" > /dev/null; python3 -c "import json; o=json.load(open('$WORK/last.json')); print(' '.join(str($1) for x in o))"; }
check "the operations: sequence, machine, counters, all pending" "0010:Cella 1:pending 0020:Cella 1:pending 0030:Cella 1:pending" \
	"$(ops_field "x['external_ref']+':'+x['asset_name']+':'+x['status']")"
OP1=$(ops_field "x['id']" | cut -d' ' -f1)
OP2=$(ops_field "x['id']" | cut -d' ' -f2)
OP3=$(ops_field "x['id']" | cut -d' ' -f3)
opact() { api POST "/production-orders/$OR/operations/$1/actions" "{\"action\":\"$2\"}"; }
check "released: the first operation is ready" "200 ready pending" "$(act "$OR" release) $(ops_field "x['status']" | cut -d' ' -f1-2)"
check "the second operation cannot start before the first" 400 "$(opact "$OP2" start)"
check "the first operation starts the order" "200 running" "$(opact "$OP1" start) $(order_field "$OR" '["order"]["status"]')"
check "the order says its current operation" Taglio "$(json '["order"]["current_operation"]["name"]')"
settle; line "add=8"; settle; line "scrap=1"; settle
check "Taglio from the counters: 8 good, 1 scrap" "8 1" "$(ops_field "int(x['good_qty'])" | cut -d' ' -f1) $(ops_field "int(x['scrap_qty'])" | cut -d' ' -f1)"
check "Taglio completed: Piega ready" "200 completed ready pending" "$(opact "$OP1" complete) $(ops_field "x['status']")"
check "the operator panel offers Piega at Cella 1" Piega \
	"$(api GET "/production-orders/current-operation?asset_id=$CELL" > /dev/null; json '["ready"][0]["name"]')"
check "Piega started" 200 "$(opact "$OP2" start)"
settle; line "add=5"; settle
check "Piega: 5 good (what Taglio counted is not its)" "200 5" "$(opact "$OP2" complete) $(ops_field "int(x['good_qty'])" | cut -d' ' -f2)"
check "Collaudo started" 200 "$(opact "$OP3" start)"
settle; line "add=4"; settle
check "a scrap entered on the order goes to its running operation" 200 "$(api POST "/production-orders/$OR/quantities" '{"scrap":1,"reason":"pannello"}')"
check "the last operation completes the order" "200 completed" "$(opact "$OP3" complete) $(order_field "$OR" '["order"]["status"]')"
check "the order: good from its last operation, scrap from all" "4.0 2.0 20.0" \
	"$(json '["order"]["good_qty"]+0.0') $(json '["order"]["scrap_qty"]+0.0') $(json '["order"]["progress"]+0.0')"
check "each operation's OEE over its own run" True "$(python3 -c "
import json; d=json.load(open('$WORK/last.json')); o=d['operations']
print(len(o) == 3 and all(x['active_seconds'] > 0 and x['oee']['quality'] is not None for x in o))")"
check "SAP run: three confirmations, one CSRF token, none refused" "200 3 1 0 3" \
	"$(api POST "/erp/connectors/$SAPC/run") $(json '["results"][1]["created"]') $(sap_state 's["fetches"]') $(sap_state 's["refused"]') $(sap_state 'len(s["confirmations"])')"
check "the confirmations: order, operation, yield and scrap as OData v2 strings, the last final" \
	"1000777/0010/8/1/ 1000777/0020/5/0/ 1000777/0030/4/1/X" \
	"$(sap_state "' '.join('/'.join([c['OrderID'], c['OrderOperation'], c['ConfirmationYieldQuantity'], c['ConfirmationScrapQuantity'], c['FinalConfirmationType']]) for c in s['confirmations'])")"
check "SAP's confirmation ids kept, one per operation" 3 \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT COUNT(DISTINCT external_id) FROM erp_messages WHERE connector_id = $SAPC AND operation_id IS NOT NULL AND external_id <> ''")"
curl -s -X POST http://127.0.0.1:18084/expire > /dev/null
check "run again (SAP's tokens expired): nothing sent twice" "200 0 3" \
	"$(api POST "/erp/connectors/$SAPC/run") $(json '["results"][1]["created"]') $(sap_state 'len(s["confirmations"])')"
# A correction after the confirmation: the last operation is taken back, one
# piece fewer. SAP's period is closed at first: the refusal is kept with
# SAP's words, and one message is sent again by itself.
check "the connection test: login and orders, nothing booked" "200 True 1000777 3" \
	"$(api POST "/erp/connectors/$SAPC/test") $(json '["ok"]') $(json '["steps"][0]["sample"][0]["code"]') $(sap_state 'len(s["confirmations"])')"
check "a confirmed operation taken back, one piece fewer" "200 200 200" \
	"$(opact "$OP3" reopen) $(api POST "/production-orders/$OR/quantities" '{"good":-1}') $(opact "$OP3" complete)"
curl -s -X POST http://127.0.0.1:18084/close-period > /dev/null
api POST "/erp/connectors/$SAPC/run" > /dev/null
check "SAP refuses the reversal: kept with its words" "200 1 reversal refused True" \
	"$(api GET "/erp/messages?connector_id=$SAPC") $(json '.__len__()') $(json '[0]["kind"]') $(json '[0]["status"]') $(json '[0]["error"].__contains__("Posting only possible")')"
MSG=$(json '[0]["id"]')
check "CLI: openedge mes erp messages" 1 "$("$WORK/cli" mes erp messages 2>&1 | grep -c 'reversal .*refused .*Posting only possible')"
check "rival: our messages are not listed, sent or settled" "200 0 404 404" \
	"$(rapi GET "/erp/messages?status=all") $(json '.__len__()') $(rapi POST "/erp/messages/$MSG/resend") $(rapi POST "/erp/messages/$MSG/settle" '{}')"
curl -s -X POST http://127.0.0.1:18084/open-period > /dev/null
check "CLI: openedge mes erp resend: taken back in SAP" "1 00100003/1" \
	"$("$WORK/cli" mes erp resend "$MSG" 2>&1 | grep -c '"status": "sent"') $(sap_state "s['cancelled'][0]")"
check "the next run confirms the new quantity, once" "200 4 0030/3 4" \
	"$(api POST "/erp/connectors/$SAPC/run") $(sap_state "len(s['confirmations'])") $(sap_state "s['confirmations'][-1]['OrderOperation']+'/'+s['confirmations'][-1]['ConfirmationYieldQuantity']") $(api POST "/erp/connectors/$SAPC/run" > /dev/null; sap_state "len(s['confirmations'])")"
check "nothing left to sort out" "200 0" "$(api GET "/erp/messages?connector_id=$SAPC") $(json '.__len__()')"
check "CLI: openedge mes ops list" 3 "$("$WORK/cli" mes ops list "$OR" 2>&1 | grep -c 'Cella 1 .*completed')"
check "rival: our operations are not found" "404 404" \
	"$(rapi GET "/production-orders/$OR/operations") $(rapi POST "/production-orders/$OR/operations/$OP1/actions" '{"action":"start"}')"

# Outbound connections (internal/netguard): an organization's connector or
# webhook cannot make the server call itself, the cloud metadata service or
# a name that resolves to them. (The webhook sink and the SAP mock above are
# allowed by the operator, by address and port, OPENEDGE_OUTBOUND_ALLOW.)
check "ERP pull_url on the server itself refused" 400 \
	"$(api POST /erp/connectors '{"name":"SSRF 1","kind":"rest","config":{"pull_url":"http://127.0.0.1:18081/api/health"}}')"
check "ERP push_url on the metadata service refused" 400 \
	"$(api POST /erp/connectors '{"name":"SSRF 2","kind":"rest","config":{"push_url":"http://169.254.169.254/latest/meta-data/"}}')"
check "SAP service on localhost (resolved) refused" 400 \
	"$(api POST /erp/connectors '{"name":"SSRF 3","kind":"sap","config":{"sap":{"order_service_url":"http://localhost:18081/x"}}}')"
check "webhook to the metadata service and to the server itself refused" "400 400" \
	"$(api POST /organizations/2/webhooks '{"url":"http://169.254.169.254/latest","events":["rule.active"]}') $(api POST /organizations/2/webhooks '{"url":"http://127.0.0.1:18081/api","events":["rule.active"]}')"
check "a pull of bookings from the metadata service refused" 400 \
	"$(api POST /resources/connectors '{"name":"SSRF 4","kind":"rest","config":{"url":"http://169.254.169.254/latest"},"mapping":{}}')"
check "the refusal says why" True "$(python3 -c "import json; print('metadata' in json.load(open('$WORK/last.json'))['error'])")"

# Planned time is the window less the UNION of the non-production stretches:
# a maintenance window and a stop justified as planned that overlap are left
# out once (the sum took the overlap out twice). A machine of its own, so no
# other stop is in its profile's window.
api POST /tags "{\"gateway_id\":1,\"code\":\"40121\",\"alias\":\"mes_c2_pezzi\",\"data_type\":\"INT\",\"historize\":true}" > /dev/null
T_C2=$(tid_of mes_c2_pezzi)
api POST /forecast/assets "{\"name\":\"Cella 2\",\"line\":\"Linea MES\",\"equipment_type\":\"press\",\"state_tag_id\":null,\"tag_ids\":[$T_C2]}" > /dev/null
CELL2=$(json '["id"]')
check "an OEE profile on Cella 2: 10 minutes, respecting maintenance, not shifts" 201 \
	"$(api POST /oee/profiles "{\"name\":\"Cella 2\",\"produced_tag_id\":$T_C2,\"window_minutes\":10,\"respect_shifts\":false,\"respect_maintenance\":true}")"
PROF2=$(json '["id"]')
ago() { date -u -d "-$1 seconds" +%Y-%m-%dT%H:%M:%SZ; }
check "a maintenance window 6 to 3 minutes ago" 201 \
	"$(api POST /maintenance "{\"title\":\"Lubrificazione\",\"start_at\":\"$(ago 360)\",\"end_at\":\"$(ago 180)\",\"reason\":\"acceptance\"}")"
check "a stop 4 to 2 minutes ago, justified as planned (overlapping the window)" 201 \
	"$(api POST /downtime/events "{\"asset_id\":$CELL2,\"start_at\":\"$(ago 240)\",\"end_at\":\"$(ago 120)\",\"reason_id\":$R_SET}")"
api GET /maintenance > /dev/null
cp "$WORK/last.json" "$WORK/mes-maint.json"
api GET "/downtime/events?asset_id=$CELL2" > /dev/null
cp "$WORK/last.json" "$WORK/mes-c2-stops.json"
api GET /oee > /dev/null
check "planned time: the window less the union of the window and the stop, from the recorded intervals (not the sum)" True \
	"$(python3 -c "
import json, time
from datetime import datetime
t = lambda s: datetime.fromisoformat(s.replace('Z', '+00:00')).timestamp()
snap = next(p['snapshot'] for p in json.load(open('$WORK/last.json'))['profiles'] if p['profile_id'] == $PROF2)
end = time.time(); start = end - 600
m = json.load(open('$WORK/mes-maint.json')); m = m.get('windows', m) if isinstance(m, dict) else m
spans = [(t(w['start_at']), t(w['end_at'])) for w in m if 'setup' not in w['title'].lower() and 'cambio' not in w['title'].lower()]
spans += [(t(e['start_at']), t(e['end_at'])) for e in json.load(open('$WORK/mes-c2-stops.json')) if e['category'] == 'planned']
spans = sorted((max(a, start), min(b, end)) for a, b in spans if b > start and a < end)
union, cur = 0.0, None
for a, b in spans:
    if cur and a <= cur[1]: cur = (cur[0], max(cur[1], b))
    else:
        if cur: union += cur[1] - cur[0]
        cur = (a, b)
if cur: union += cur[1] - cur[0]
want = 10 - union / 60
summed = 10 - sum(b - a for a, b in spans) / 60
print(abs(snap['planned_minutes'] - want) < 0.05 and abs(want - 6) < 0.05 and abs(snap['planned_minutes'] - summed) > 0.9)")"

# Two core-api on one database (high availability, or several behind a
# balancer): both take the automatic SPC samples, one per slot is stored.
env "${COMMON[@]}" MQTT_USERNAME="$MQTT_ADMIN" MQTT_PASSWORD="$MQTT_ADMIN_PASS" MQTT_CLIENT_ID=core-api-b REDIS_HOST=127.0.0.1 \
	JWT_SECRET=acceptance-secret-key-minimum-32-chars-ok ENCRYPTION_KEY=acceptance-encryption-key-32byte PORT=18082 FORECAST_ENABLED=false \
	OPENEDGE_PUBLIC_URL=http://127.0.0.1:18081 API_RATE_LIMIT_PER_MINUTE=60000 API_RATE_LIMIT_BURST=5000 \
	"$WORK/core-api" > "$WORK/core-api-b.log" 2>&1 &
CORE_B=$!
PIDS+=($CORE_B)
for _ in $(seq 60); do curl -sf http://127.0.0.1:18082/ready > /dev/null && break; sleep 1; done
check "a second core-api on the same database" 200 "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18082/ready)"
check "an automatic c chart on the scrap counter, every 2 s" 201 "$(api POST /quality/characteristics \
	"{\"name\":\"Scarti HA\",\"chart\":\"c\",\"subgroup_size\":1,\"sampling\":\"auto\",\"tag_id\":$T_SCR,\"interval_s\":2,\"asset_id\":$CELL}")"
CH_HA=$(json '["id"]')
sleep 17 # the second core-api reads the characteristic within 15 s
line "scrap=1"; settle
HA_FROM=$(date -u +%Y-%m-%dT%H:%M:%SZ)
sleep 5; line "scrap=2"; sleep 5
HA_TO=$(date -u +%Y-%m-%dT%H:%M:%SZ)
check "one sample per slot with two core-api sampling (and at least 4 slots)" True \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT COUNT(*) = COUNT(DISTINCT slot) AND COUNT(*) >= 4 AND COUNT(*) <= 6
		FROM quality_samples WHERE characteristic_id = $CH_HA AND taken_at >= '$HA_FROM' AND taken_at < '$HA_TO'" | sed 's/t/True/;s/f/False/')"
check "the defects counted once (2, or 3 with the first scrap after a reading: never doubled)" True \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT COALESCE(SUM(defects), 0) BETWEEN 2 AND 3 FROM quality_samples WHERE characteristic_id = $CH_HA" | sed 's/t/True/;s/f/False/')"
kill "$CORE_B" 2> /dev/null
wait "$CORE_B" 2> /dev/null
check "the automatic characteristic removed" 204 "$(api DELETE "/quality/characteristics/$CH_HA")"

# The namespace: the current order, retained, and its events.
sleep 1
kill "$MES_SUB" 2> /dev/null
wait "$MES_SUB" 2> /dev/null
check "namespace: …/_order carried order A running" True \
	"$(grep "^$ORDER_TOPIC " "$WORK/mes-uns.txt" | cut -d' ' -f2- | python3 -c "import sys,json; print(any(json.loads(l).get('code')=='OP-A' and json.loads(l).get('status')=='running' for l in sys.stdin))")"
check "namespace: …/_events/order has start, pause, resume, complete, close" "close complete pause resume start" \
	"$(grep '_events/order ' "$WORK/mes-uns.txt" | cut -d' ' -f2- | python3 -c "import sys,json; print(' '.join(sorted(set(json.loads(l)['event'] for l in sys.stdin) & {'start','pause','resume','complete','close'})))")"
check "namespace: …/_order carried the order with its operation running" True \
	"$(grep "^$ORDER_TOPIC " "$WORK/mes-uns.txt" | cut -d' ' -f2- | python3 -c "import sys,json; print(any(json.loads(l).get('code')=='1000777' and (json.loads(l).get('operation') or {}).get('name')=='Taglio' and json.loads(l)['operation']['status']=='running' for l in sys.stdin))")"
check "namespace: …/_events/order has the operations' transitions" "operation.complete operation.ready operation.start" \
	"$(grep '_events/order ' "$WORK/mes-uns.txt" | cut -d' ' -f2- | python3 -c "import sys,json; print(' '.join(sorted(set(json.loads(l)['event'] for l in sys.stdin) & {'operation.start','operation.complete','operation.ready'})))")"
check "namespace: retained, the machine has no order now" none \
	"$(timeout 5 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -C 1 -t "$ORDER_TOPIC" 2> /dev/null | python3 -c 'import sys,json; print(json.load(sys.stdin)["status"])')"

# The shift and production report and the tax credit evidence.
check "a report template with the MES sections" 201 "$(api POST /reports/templates '{"name":"Turno MES","definition":{"title":"Report di turno","orientation":"landscape","sections":[{"type":"mes_orders","title":"Ordini"},{"type":"mes_downtime","title":"Fermi"},{"type":"mes_spc","title":"SPC"},{"type":"mes_oee","title":"OEE"},{"type":"mes_interconnection","title":"Interconnessione"},{"type":"mes_energy_savings","title":"Energia"}]}}')"
RT=$(json '["id"]')
curl -s -o "$WORK/mes-report.pdf" -X POST "$API/reports/templates/$RT/preview" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2' \
	-H 'Content-Type: application/json' -d "{\"period\":{\"kind\":\"custom\",\"from\":\"$PFROM\",\"to\":\"$PTO\"},\"format\":\"pdf\"}"
check "the PDF lists the orders, the Pareto, the SPC and the machine connected" "True True True True" \
	"$("$BACNET_PY" -c "
import pypdf; t = ' '.join(p.extract_text() for p in pypdf.PdfReader('$WORK/mes-report.pdf').pages)
print('OP-A' in t and 'OP-C' in t, 'Guasto meccanico' in t, 'Diametro' in t, 'Cella 1' in t)")"
check "the 5.0 energy savings come from the Energia module (on for this organization)" True \
	"$("$BACNET_PY" -c "
import pypdf; t = ' '.join(p.extract_text() for p in pypdf.PdfReader('$WORK/mes-report.pdf').pages)
print('Generale' in t and 'pacchetto Energia' not in t and 'modulo Energia' not in t)")"
check "a machine of another organization refused in a template" 400 \
	"$(api POST /reports/templates "{\"name\":\"x\",\"definition\":{\"title\":\"x\",\"sections\":[{\"type\":\"mes_orders\",\"params\":{\"machines\":[999999]}}]}}")"

# CLI and MCP.
check "CLI: openedge mes orders list" 1 "$("$WORK/cli" mes orders list 2>&1 | grep -c 'OP-B .*completed')"
check "CLI: openedge mes downtime pareto" 1 "$("$WORK/cli" mes downtime pareto --from "$PFROM" --to "$PTO" 2>&1 | grep -c 'Guasto meccanico')"
check "CLI: openedge mes trace (backward, by code)" 1 "$("$WORK/cli" mes trace FIN-01 --backward 2>&1 | grep -c 'lot ACC-2026-01')"
check "CLI: openedge mes lots list" 1 "$("$WORK/cli" mes lots list -q FIN-01 2>&1 | grep -c 'FIN-01 .*30 ')"
check "CLI: a lot nobody received is not consumed by mistake" 1 "$("$WORK/cli" mes lots consume FIN-0I --order "$OC" --qty 1 2>&1 | grep -c 'lot_not_found')"
check "CLI: a lot corrected keeps what is not named" "available 40.0 pz" "$("$WORK/cli" mes lots set FIN-01 --qty 40 --uom pz --seen-status available 2>&1 | python3 -c "
import json, sys; l = json.load(sys.stdin); print(l['status'], l['quantity'] + 0.0, l['uom'])")"
check "CLI: a number names a lot by its code, not by its id" 1 "$("$WORK/cli" mes lots set "$(lot_of FIN-01)" --notes x 2>&1 | grep -c 'no lot with code')"
check "CLI: with --id it is the id" "FIN-01" "$("$WORK/cli" mes lots set "$(lot_of FIN-01)" --id --notes x 2>&1 | python3 -c "
import json, sys; print(json.load(sys.stdin)['code'])")"
machine_is() { api GET /scheduling/resources > /dev/null; python3 -c "
import json; m = [x for x in json.load(open('$WORK/last.json')) if x['id'] == $CELL][0]
print(m['calendar'], m['efficiency_pct'] + 0.0, m['counters']['scrap_tag_id'])"; }
WAS=$(machine_is)
check "CLI: a machine given a counter keeps the rest, and gives it back" "${WAS% *} $T_SCR | $WAS" \
	"$("$WORK/cli" mes schedule counters "$CELL" --scrap-tag "$T_SCR" > /dev/null 2>&1; machine_is) | $("$WORK/cli" mes schedule counters "$CELL" --scrap-tag 0 > /dev/null 2>&1; machine_is)"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"get_production_order\",\"arguments\":{\"order_id\":$OB}}}" \
	"{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"tools/call\",\"params\":{\"name\":\"get_lot_trace\",\"arguments\":{\"lot\":\"ACC-2026-01\"}}}" \
	"{\"jsonrpc\":\"2.0\",\"id\":4,\"method\":\"tools/call\",\"params\":{\"name\":\"record_lot_movement\",\"arguments\":{\"kind\":\"consumed\",\"order_id\":$OC,\"lot_code\":\"FIN-0I\"}}}" \
	| timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-mes.out" 2> "$WORK/mcp-mes.log"
check "MCP: get_production_order and get_lot_trace" "1 1" \
	"$(grep -c 'OP-B' "$WORK/mcp-mes.out" | awk '{print ($1>0)}') $(grep '"id":3' "$WORK/mcp-mes.out" | grep -c 'FIN-01')"
check "MCP: a refused movement says why" 1 "$(grep '"id":4' "$WORK/mcp-mes.out" | grep -c 'lot_not_found')"

# The daily work: an order changed and called off, scrap with its reason in
# the production report, a stop corrected, split and voided, what a member
# without a role may not do.
api POST /production-orders '{"code":"OP-DAY","item":"ART-9","quantity":10}' > /dev/null
OD=$(json '["id"]')
check "an order is changed" "200 12.0" "$(api PUT "/production-orders/$OD" '{"quantity":12}') $(json '["quantity"] + 0.0')"
check "an order called off says why" "400 200 cancelled" \
	"$(api POST "/production-orders/$OD/actions" '{"action":"cancel"}') $(api POST "/production-orders/$OD/actions" '{"action":"cancel","reason":"withdrawn"}') $(json '["status"]')"
check "and is taken back" "200 planned" "$(api POST "/production-orders/$OD/actions" '{"action":"reopen"}') $(json '["status"]')"
api POST /production-orders/scrap-reasons '{"code":"DAY","name":"Daily burr"}' > /dev/null
BURR=$(json '["id"]')
api POST "/production-orders/$OD/actions" '{"action":"start"}' > /dev/null
check "scrap with its reason, and rework" 200 \
	"$(api POST "/production-orders/$OD/quantities" "{\"good\":9,\"scrap\":3,\"rework\":2,\"defect_id\":$BURR}")"
check "the report by order: quality and first pass" "9.0 3.0 75.0 58.3" "$(api GET "/production-orders/report?group_by=order&order_id=$OD" > /dev/null
	python3 -c "import json; r = json.load(open('$WORK/last.json'))['rows'][0]; print(r['good'] + 0.0, r['scrap'] + 0.0, r['quality'] + 0.0, round(r['first_pass'], 1))")"
check "CLI: openedge mes report --by reason" 1 "$("$WORK/cli" mes report --by reason --order "$OD" 2>&1 | grep -c 'Daily burr .*3 ')"
# The clock is read once: four readings could fall on two different seconds.
read -r D0 D1 D2 D3 <<< "$(python3 -c "
import datetime as d; now = d.datetime.now(d.timezone.utc)
print(*[(now - d.timedelta(days=3, minutes=m)).strftime('%Y-%m-%dT%H:%M:%SZ') for m in (60, 50, 40, 30)])")"
check "a stop entered by hand" 201 "$(api POST /downtime/events "{\"asset_id\":$CELL,\"start_at\":\"$D0\",\"end_at\":\"$D3\"}")"
DAY=$(json '["id"]')
check "two stops of a machine do not overlap" 409 "$(api POST /downtime/events "{\"asset_id\":$CELL,\"start_at\":\"$D1\",\"end_at\":\"$D2\"}")"
check "corrected with its reason, 1800 s to 1200 s" "400 200 1200.0" \
	"$(api PUT "/downtime/events/$DAY" "{\"end_at\":\"$D2\"}") $(api PUT "/downtime/events/$DAY" "{\"end_at\":\"$D2\",\"reason\":\"ran before\"}") $(json '["seconds"] + 0.0')"
check "split in two" "200 600.0 600.0" \
	"$(api POST "/downtime/events/$DAY/split" "{\"at\":\"$D1\"}") $(json '[0]["seconds"] + 0.0') $(json '[1]["seconds"] + 0.0')"
check "voided, its story kept" "204 404 void,split,correct" \
	"$(api POST "/downtime/events/$DAY/void" '{"reason":"never was"}') $(api GET "/downtime/events/$DAY") $(api GET "/downtime/changes?event_id=$DAY" > /dev/null
	python3 -c "import json; print(','.join(c['action'] for c in json.load(open('$WORK/last.json'))))")"
check "CLI: openedge mes downtime changes" 1 "$("$WORK/cli" mes downtime changes --machine "$CELL" 2>&1 | grep -c 'never was')"

# Another organization: the modules off answer 403 (and the CLI and MCP say
# so); on, nothing of ours is visible to it.
check "the global admin switches the MES off for the rival" 200 \
	"$(api PUT "/organizations/$RIVAL/modules" '{"disable":["production_orders","downtime","quality","traceability"]}')"
check "rival, modules off: orders, downtime, SPC, lots, ERP refused" "403 403 403 403 403 module_disabled" \
	"$(rapi GET /production-orders) $(rapi GET /downtime/events) $(rapi GET /quality/characteristics) $(rapi GET /traceability/lots) $(rapi GET /erp/connectors) $(json '["code"]')"
OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL "$WORK/cli" mes orders list > "$WORK/cli-mes-off.log" 2>&1
check "CLI: openedge mes says the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/cli-mes-off.log" | awk '{print ($1>0)}')"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_downtime_pareto","arguments":{}}}' \
	| OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-mes-off.out" 2> /dev/null
check "MCP: a MES tool says the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/mcp-mes-off.out")"
# Labor and batch need the orders: they went off with them and come back with them.
check "switched back on (labor and batch too)" 200 "$(api PUT "/organizations/$RIVAL/modules" '{"enable":["production_orders","downtime","quality","traceability","labor","batch"]}')"
check "rival: our orders are not in its list, not found by id" "200 0 404" \
	"$(rapi GET /production-orders) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))") $(rapi GET "/production-orders/$OA")"
check "rival: cannot start, justify, trace, sample or export ours" "404 404 404 404 404" \
	"$(rapi POST "/production-orders/$OB/actions" '{"action":"reopen"}') $(rapi PUT "/downtime/events/$DT_A/justify" '{"reason_id":0}') $(rapi GET "/traceability/lots/$L_RAW/trace") $(rapi POST "/quality/characteristics/$CH/samples" '{"values":[1,2,3]}') $(rapi GET "/erp/connectors/$ERP/export.csv")"
check "rival: its Pareto has none of our stops" "200 0" "$(rapi GET "/downtime/pareto?from=$PFROM&to=$PTO") $(json '["stops"]')"
check "rival: cannot put our machine in its order" 400 "$(rapi POST /production-orders "{\"code\":\"R-1\",\"asset_id\":$CELL}")"
line "run=0"
