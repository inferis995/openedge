# The MES-lite (docs/MES.md), read by run.sh after everything else: its
# helpers (api, rapi, check, json, pub, wait_for…) and its plant.
#
# A line behind the Modbus PLC (plcsim: piece counter 40101, scrap counter
# 40102, run state 40103) runs three orders with stops and scrap, as a
# script drives it. The run checks each order's quantities (across a counter
# reset and a pause), its quality and availability, the stops detected from
# the run state (a micro-stop left out) and their Pareto by reason, an order
# imported from a CSV of the ERP, closed and confirmed back once, the lot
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
link() { api POST /traceability/links "{\"kind\":\"$1\",\"order_id\":$2,\"lot_code\":\"$3\",\"quantity\":$4}" > /dev/null; }
link consumed "$OA" ACC-2026-01 120
link produced "$OA" SEMI-01 38
link consumed "$OB" SEMI-01 30
link produced "$OB" FIN-01 30
link consumed "$OC" ACC-2026-02 50
lot_of() { api GET "/traceability/lots?q=$1" > /dev/null; json '[0]["id"]'; }
L_RAW=$(lot_of ACC-2026-01)
L_FIN=$(lot_of FIN-01)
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

# The namespace: the current order, retained, and its events.
sleep 1
kill "$MES_SUB" 2> /dev/null
wait "$MES_SUB" 2> /dev/null
check "namespace: …/_order carried order A running" True \
	"$(grep "^$ORDER_TOPIC " "$WORK/mes-uns.txt" | cut -d' ' -f2- | python3 -c "import sys,json; print(any(json.loads(l).get('code')=='OP-A' and json.loads(l).get('status')=='running' for l in sys.stdin))")"
check "namespace: …/_events/order has start, pause, resume, complete, close" "close complete pause resume start" \
	"$(grep '_events/order ' "$WORK/mes-uns.txt" | cut -d' ' -f2- | python3 -c "import sys,json; print(' '.join(sorted(set(json.loads(l)['event'] for l in sys.stdin) & {'start','pause','resume','complete','close'})))")"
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
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"get_production_order\",\"arguments\":{\"order_id\":$OB}}}" \
	"{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"tools/call\",\"params\":{\"name\":\"get_lot_trace\",\"arguments\":{\"lot\":\"ACC-2026-01\"}}}" \
	| timeout 20 "$WORK/cli" mcp > "$WORK/mcp-mes.out" 2> "$WORK/mcp-mes.log"
check "MCP: get_production_order and get_lot_trace" "1 1" \
	"$(grep -c 'OP-B' "$WORK/mcp-mes.out" | awk '{print ($1>0)}') $(grep '"id":3' "$WORK/mcp-mes.out" | grep -c 'FIN-01')"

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
	| OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL timeout 20 "$WORK/cli" mcp > "$WORK/mcp-mes-off.out" 2> /dev/null
check "MCP: a MES tool says the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/mcp-mes-off.out")"
check "switched back on" 200 "$(api PUT "/organizations/$RIVAL/modules" '{"enable":["production_orders","downtime","quality","traceability"]}')"
check "rival: our orders are not in its list, not found by id" "200 0 404" \
	"$(rapi GET /production-orders) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))") $(rapi GET "/production-orders/$OA")"
check "rival: cannot start, justify, trace, sample or export ours" "404 404 404 404 404" \
	"$(rapi POST "/production-orders/$OB/actions" '{"action":"reopen"}') $(rapi PUT "/downtime/events/$DT_A/justify" '{"reason_id":0}') $(rapi GET "/traceability/lots/$L_RAW/trace") $(rapi POST "/quality/characteristics/$CH/samples" '{"values":[1,2,3]}') $(rapi GET "/erp/connectors/$ERP/export.csv")"
check "rival: its Pareto has none of our stops" "200 0" "$(rapi GET "/downtime/pareto?from=$PFROM&to=$PTO") $(json '["stops"]')"
check "rival: cannot put our machine in its order" 400 "$(rapi POST /production-orders "{\"code\":\"R-1\",\"asset_id\":$CELL}")"
line "run=0"
