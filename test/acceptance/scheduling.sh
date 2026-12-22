# Production scheduling (docs/modules/SCHEDULING.md), read by run.sh after the MES
# and the custom fields: its helpers (api, aapi, rapi, check, json, pub…),
# the Linea MES line and the rival organization.
#
# Two presses working around the clock get two orders (with the job
# number the custom fields section made required): one with a routing
# (cut on S1, bend on S2), one without (on S1, due in three hours, top
# priority). The scheduler places them (earliest due date first, the bend
# after the cut), a move onto busy time or before the cut is refused with
# its conflicts, a valid move pins the operation and a new run keeps it
# there; the plan is published, its planned times reach the operations,
# the orders and the namespace's …/_order, the operator panel's queue. The
# order starts on the floor and the plan sees it running; the press stops,
# and the published plan is no longer feasible; replanning from now puts
# the cut after the stop, the new plan is published and feasible. Operators
# read but do not plan until named planners; the CLI and MCP; the rival
# sees none of it and gets 403 with the module off.

echo "== Scheduling: finite capacity, moves, publishing, live re-planning"
mk_press() { # name register: a press with a tag of its own (its place in the plant)
	api POST /tags "{\"gateway_id\":1,\"code\":\"$2\",\"alias\":\"sched_$2\",\"data_type\":\"INT\"}" > /dev/null
	local tag
	tag=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM tags WHERE alias = 'sched_$2' AND gateway_id = 1")
	api POST /forecast/assets "{\"name\":\"$1\",\"line\":\"Linea MES\",\"equipment_type\":\"press\",\"state_tag_id\":null,\"tag_ids\":[$tag]}" > /dev/null
	json '["id"]'
}
S1=$(mk_press "Pressa S1" 40121)
S2=$(mk_press "Pressa S2" 40122)
pub -t sys/command/reload/1 -m '{}'
sleep 3
api PUT "/uns/machines/$S1/state" '{"state":"idle"}' > /dev/null
check "the presses plan around the clock" "200 200" \
	"$(api PUT "/scheduling/resources/$S1" '{"calendar":"24x7"}') $(api PUT "/scheduling/resources/$S2" '{"calendar":"24x7","work_center":"PIEGA"}')"
check "a calendar that is not one is refused" 400 "$(api PUT "/scheduling/resources/$S1" '{"calendar":"sometimes"}')"
check "scheduling settings: the defaults, and a rule that is not one refused" "200 edd 400" \
	"$(api GET /scheduling/settings) $(json '["default_rule"]') $(api PUT /scheduling/settings '{"default_rule":"fifo"}')"

# SC-A: cut 10 min + 100 × 36 s on S1, then bend 100 × 18 s on S2.
check "an order with a routing on the two presses" 201 "$(api POST /production-orders \
	"{\"code\":\"SC-A\",\"item\":\"ART-SC\",\"quantity\":100,\"custom\":{\"commessa\":\"C-2026-901\"},\"routing\":[{\"step\":10,\"operation\":\"Taglio\",\"asset_id\":$S1,\"setup_s\":600,\"run_s\":36},{\"step\":20,\"operation\":\"Piega\",\"asset_id\":$S2,\"run_s\":18}]}")"
SCA=$(json '["id"]')
# SC-B: 50 × 72 s = 1 h on S1, due in three hours, top priority.
check "an order without a routing" 201 "$(api POST /production-orders "{\"code\":\"SC-B\",\"item\":\"ART-SB\",\"quantity\":50,\"asset_id\":$S1,\"ideal_cycle_s\":72,\"custom\":{\"commessa\":\"C-2026-902\"}}")"
SCB=$(json '["id"]')
DUE_B=$(date -u -d '+3 hours' +%Y-%m-%dT%H:%M:%SZ)
check "SC-B's due date and priority" 200 "$(api PUT "/scheduling/orders/$SCB" "{\"priority\":1,\"due_at\":\"$DUE_B\"}")"
check "a priority out of 1–9 refused" 400 "$(api PUT "/scheduling/orders/$SCB" '{"priority":0}')"
api POST "/production-orders/$SCA/actions" '{"action":"release"}' > /dev/null
api GET "/production-orders/$SCA/operations" > /dev/null
OPA10=$(python3 -c "import json; print(next(o['id'] for o in json.load(open('$WORK/last.json')) if o['name']=='Taglio'))")
OPA20=$(python3 -c "import json; print(next(o['id'] for o in json.load(open('$WORK/last.json')) if o['name']=='Piega'))")
check "SC-B needs 10 kg of RM-SC, 4 on hand: a warning, not a block" 200 "$(api PUT "/scheduling/orders/$SCB/materials" '[{"item":"RM-SC","quantity":10,"uom":"kg"}]')"
api POST /traceability/lots '{"code":"RM-SC-1","item":"RM-SC","kind":"raw","quantity":4,"uom":"kg"}' > /dev/null

# The operator reads plans but does not make them.
OPUID=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM users WHERE username = 'operatore'")
check "the operator cannot plan: 403 not_planner" "403 not_planner" "$(aapi POST /scheduling/plans '{}') $(json '["code"]')"

check "a plan computed (earliest due date, forward)" 201 "$(api POST /scheduling/plans '{"name":"Collaudo","rule":"edd","direction":"forward"}')"
PLAN=$(json '["plan"]["id"]')
cat > "$WORK/sched-op.py" <<'EOF'
import json, sys
from datetime import datetime
d = json.load(open(sys.argv[1]))
ops = {o['key']: o for o in d['ops']}
t = lambda s: datetime.fromisoformat(s.replace('Z', '+00:00')).timestamp()
def at(key, field): return t(ops[key][field])
key = sys.argv[2]
expr = sys.argv[3]
print(eval(expr, {'ops': ops, 'at': at, 'd': d, 't': t, 'o': ops.get(key)}))
EOF
sop() { python3 "$WORK/sched-op.py" "$WORK/last.json" "$1" "$2"; }
check "SC-B first on S1 (due first), the cut after it, the bend after the cut on S2" "True True True" \
	"$(sop "ord:$SCB" "o['resource']==$S1 and abs(at('ord:$SCB','end')-at('ord:$SCB','start')-3600)<2") $(sop "op:$OPA10" "o['resource']==$S1 and at('op:$OPA10','start')>=at('ord:$SCB','end')-1 and o['plan_setup_s']==600") $(sop "op:$OPA20" "o['resource']==$S2 and at('op:$OPA20','start')>=at('op:$OPA10','end')-1")"
check "the material warning on SC-B" True "$(python3 -c "import json; print(any(c['kind']=='material' and c['order_id']==$SCB for c in json.load(open('$WORK/last.json'))['conflicts']))")"
check "the operator reads the plan" "200 False" "$(aapi GET "/scheduling/plans/$PLAN") $(json '["can_plan"]')"

# Moves: onto SC-B's time on S1 (the bend may go there: S1 is not its
# machine), before the cut ends, into the past; then a valid one.
B_START=$(sop "ord:$SCB" "o['start']")
A10_END=$(sop "op:$OPA10" "o['end']")
A20_START=$(sop "op:$OPA20" "o['start']")
move() { api POST "/scheduling/plans/$PLAN/moves" "{\"key\":\"$1\",\"resource\":$2,\"start\":\"$3\"${4:-}}"; }
kinds() { python3 -c "import json; print(' '.join(sorted({c['kind'] for c in json.load(open('$WORK/last.json')).get('conflicts', []) if c['severity']=='error'})))"; }
check "the cut onto SC-B's time: refused, capacity" "409 capacity" "$(move "op:$OPA10" "$S1" "$B_START") $(kinds)"
check "the bend before the cut ends: refused, precedence" "409 precedence" "$(move "op:$OPA20" "$S2" "$B_START") $(kinds)"
check "the bend on S1, a machine it cannot use: refused" "409 resource" "$(move "op:$OPA20" "$S1" "$A10_END") $(kinds)"
LATER=$(python3 -c "from datetime import datetime, timedelta; print((datetime.fromisoformat('$A20_START'.replace('Z','+00:00'))+timedelta(hours=1)).strftime('%Y-%m-%dT%H:%M:%SZ'))")
check "a dry run of a valid move changes nothing" "200 True" "$(move "op:$OPA20" "$S2" "$LATER" ',"dry_run":true') $(json '["ok"]')"
check "the bend an hour later: accepted" "200 True" "$(move "op:$OPA20" "$S2" "$LATER") $(json '["ok"]')"
check "scheduled again (by priority): the moved bend stays where it was put, pinned" "200 True True" \
	"$(api POST "/scheduling/plans/$PLAN/run" '{"rule":"priority"}') $(sop "op:$OPA20" "abs(at('op:$OPA20','start')-t('$LATER'))<1") $(sop "op:$OPA20" "o['pinned']")"
check "the operator cannot move" 403 "$(aapi POST "/scheduling/plans/$PLAN/moves" "{\"key\":\"op:$OPA20\",\"resource\":$S2,\"start\":\"$LATER\"}")"

# Publish.
check "published" "200 published" "$(api POST "/scheduling/plans/$PLAN/publish" '{}') $(json '["status"]')"
check "the operations and the orders carry their planned times" "true true true" \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT (planned_start = '$LATER'::timestamptz)::text FROM production_order_operations WHERE id = $OPA20") $(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT (planned_start IS NOT NULL AND planned_end IS NOT NULL)::text FROM production_orders WHERE id = $SCB") $(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT (planned_end >= '$LATER'::timestamptz)::text FROM production_orders WHERE id = $SCA")"
check "the panel's queue of S1: SC-B then the cut" "200 SC-B Taglio" \
	"$(aapi GET "/scheduling/machines/$S1/queue") $(python3 -c "import json; q=json.load(open('$WORK/last.json')); print(q[0]['order_code'], q[1]['name'])")"
check "the published plan holds" "200 True" "$(api GET /scheduling/status) $(json '["feasible"]')"
check "a draft cannot be published twice, the published one not deleted" "409 409" \
	"$(api POST "/scheduling/plans/$PLAN/publish" '{}') $(api DELETE "/scheduling/plans/$PLAN")"

# The floor: SC-B starts; the plan sees it, the namespace carries the planned times.
check "SC-B starts on S1" 200 "$(api POST "/production-orders/$SCB/actions" '{"action":"start"}')"
sleep 1
check "…/_order of S1 carries SC-B with its planned start and end" "SC-B running True" \
	"$(timeout 5 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -C 1 -t uns/2/plant/line/linea-mes/pressa-s1/_order 2> /dev/null \
		| python3 -c 'import sys,json; d=json.load(sys.stdin); print(d["code"], d["status"], bool(d.get("planned_start")) and bool(d.get("planned_end")))')"
check "the published plan shows it running, the status counts it" "200 running 1 True" \
	"$(api GET "/scheduling/plans/published") $(sop "ord:$SCB" "o['status']") $(api GET /scheduling/status > /dev/null; json '["running"]') $(json '["feasible"]')"
# S1 stops (a fault on its state): the stop holds it 30 minutes more, SC-B
# overruns into the cut: the plan can no longer be kept.
check "a stop detector on S1's state" 200 "$(api PUT /downtime/detectors "{\"asset_id\":$S1,\"source\":\"state\",\"min_seconds\":1}")"
api PUT "/uns/machines/$S1/state" '{"state":"fault"}' > /dev/null
sched_infeasible() { api GET /scheduling/status > /dev/null; json '["feasible"]==False and any(i["kind"]=="downtime" for i in json.load(open("'"$WORK"'/last.json"))["issues"])' 2> /dev/null; }
wait_for 45 sched_infeasible
check "the stop makes the published plan infeasible (downtime, overlap)" "False True" \
	"$(json '["feasible"]') $(python3 -c "import json; i=json.load(open('$WORK/last.json'))['issues']; print(any(x['kind']=='downtime' for x in i) and any(x['kind']=='capacity' and x['severity']=='error' for x in i))")"
check "replan from now" 201 "$(api POST /scheduling/plans '{"replan":true}')"
REPLAN=$(json '["plan"]["id"]')
check "the replan: SC-B stays running on S1, the cut after it, based on the published plan" "True True $PLAN" \
	"$(sop "ord:$SCB" "o['locked'] and o['resource']==$S1") $(sop "op:$OPA10" "at('op:$OPA10','start')>=at('ord:$SCB','end')-1") $(json '["plan"]["based_on"]')"
# The planner unpins the bend and computes again, then publishes.
api POST "/scheduling/plans/$REPLAN/pins" "{\"key\":\"op:$OPA20\",\"pinned\":false}" > /dev/null
api POST "/scheduling/plans/$REPLAN/run" '{}' > /dev/null
check "the comparison of the two plans: SC-B ends later in the replan (the stop)" "200 True" \
	"$(api GET "/scheduling/plans/compare?a=$PLAN&b=$REPLAN") $(python3 -c "import json; o=[x for x in json.load(open('$WORK/last.json'))['orders'] if x['code']=='SC-B'][0]; print(o['delta_h']>0.4)")"
api PUT "/uns/machines/$S1/state" '{"state":"running"}' > /dev/null
check "the replan published: the one before archived, the plan holds again" "200 archived True" \
	"$(api POST "/scheduling/plans/$REPLAN/publish" '{}') $(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT status FROM sched_plans WHERE id = $PLAN") $(sleep 2; api GET /scheduling/status > /dev/null; json '["feasible"]')"

# Planners: the operator named one plans.
check "the operator named planner" "200 True" \
	"$(api PUT /scheduling/settings "{\"planners\":[$OPUID]}") $(aapi GET /scheduling/me > /dev/null; json '["can_plan"]')"
check "the planner computes a scenario" 201 "$(aapi POST /scheduling/plans '{"name":"Scenario operatore","rule":"setup"}')"
OPPLAN=$(json '["plan"]["id"]')
check "only administrators change the settings" 403 "$(aapi PUT /scheduling/settings '{"planners":[]}')"

# CLI and MCP.
check "CLI: openedge mes schedule list" 1 "$("$WORK/cli" mes schedule list 2>&1 | grep -c "Scenario operatore")"
check "CLI: openedge mes schedule status" 1 "$("$WORK/cli" mes schedule status 2>&1 | grep -c 'feasible')"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"get_production_schedule\",\"arguments\":{\"asset_id\":$S1}}}" \
	"{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"tools/call\",\"params\":{\"name\":\"move_scheduled_operation\",\"arguments\":{\"plan_id\":$OPPLAN,\"key\":\"op:$OPA10\",\"asset_id\":$S2,\"start\":\"$LATER\"}}}" \
	| timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-sched.out" 2> "$WORK/mcp-sched.log"
check "MCP: the published plan of S1, a move to a machine that cannot refused" "1 1" \
	"$(grep '"id":2' "$WORK/mcp-sched.out" | grep -c 'SC-B') $(grep '"id":3' "$WORK/mcp-sched.out" | grep -c 'resource')"

# The rival: module off, then on and nothing of ours.
check "the rival with scheduling off: 403 module_disabled" "200 403 module_disabled" \
	"$(api PUT "/organizations/$RIVAL/modules" '{"disable":["scheduling"]}') $(rapi GET /scheduling/plans) $(json '["code"]')"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_schedule_status","arguments":{}}}' \
	| OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-sched-off.out" 2> /dev/null
check "MCP: a scheduling tool says the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/mcp-sched-off.out")"
api PUT "/organizations/$RIVAL/modules" '{"enable":["scheduling"]}' > /dev/null
check "rival: our plans are not in its list, not found by id" "200 0 404" \
	"$(rapi GET /scheduling/plans) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))") $(rapi GET "/scheduling/plans/$REPLAN")"
check "rival: cannot move, pin, run, publish, compare ours" "404 404 404 404 404" \
	"$(rapi POST "/scheduling/plans/$OPPLAN/moves" "{\"key\":\"op:$OPA10\",\"resource\":$S1,\"start\":\"$LATER\"}") $(rapi POST "/scheduling/plans/$OPPLAN/pins" "{\"key\":\"op:$OPA10\",\"pinned\":true}") $(rapi POST "/scheduling/plans/$OPPLAN/run" '{}') $(rapi POST "/scheduling/plans/$OPPLAN/publish" '{}') $(rapi GET "/scheduling/plans/compare?a=$PLAN&b=$REPLAN")"
check "rival: cannot change our orders, operations, machines; our queue is empty for it" "404 404 404 200 0" \
	"$(rapi PUT "/scheduling/orders/$SCB" '{"priority":2}') $(rapi PUT "/scheduling/operations/$OPA20" '{"transfer_s":60}') $(rapi PUT "/scheduling/resources/$S1" '{"calendar":"24x7"}') $(rapi GET "/scheduling/machines/$S1/queue") $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
check "rival: its own plan has none of our orders" "201 0" \
	"$(rapi POST /scheduling/plans '{}') $(python3 -c "import json; print(sum(1 for o in json.load(open('$WORK/last.json'))['orders'] if o['code'].startswith('SC-')))")"
check "rival: no block on our machine" 400 "$(rapi POST /scheduling/blocks "{\"asset_id\":$S1,\"start_at\":\"$LATER\",\"end_at\":\"$DUE_B\"}")"
api POST "/production-orders/$SCB/actions" '{"action":"pause"}' > /dev/null
