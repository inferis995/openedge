# Passive IDS and risk assessment (docs/modules/OT_IDS.md, docs/modules/OT_RISK.md), read by
# run.sh after the inventory: its helpers (api, aapi, rapi, capi, check,
# json, psqlq, pdfhas…), the acceptance organization (2) with its zone CELL,
# the consultant with the assessor role, the rival.
#
# The consultant, assigned to organization 2 again, registers a sensor and
# gets its token once. pcapgen writes the traffic with gopacket; the real
# ot-sensor binary reads it once and ships it to core-api. The first batch
# is learned (nothing detected, the hosts join the inventory as a passive
# source); the learning period ended, an EWS stopping the PLC over S7 and a
# scan are detected, the stop as a critical alarm in alarm_events; accepted
# as expected behavior the alarm clears. A wrong token is refused; the
# customer's operator reads and does not act; the rival sees nothing. A risk
# of the cell from the catalog, its countermeasure lowering the residual,
# the SL-T suggestion, a treatment action, the report; acceptance refused
# to an agent. CLI and MCP.

echo "== Sicurezza OT: passive IDS and risk assessment"
go build -o "$WORK/ot-sensor" ./services/ot-sensor || exit 1
go build -o "$WORK/pcapgen" ./test/acceptance/pcapgen || exit 1
api POST /assessments/assignments "{\"user_id\":$CONS_ID}" > /dev/null
# The inventory section switched the rival's ot_assets off and back on with
# ot_zones only: its dependants went off with it.
api PUT "/organizations/$RIVAL/modules" '{"enable":["ot_ids","ot_risk"]}' > /dev/null

check "the catalog: IDS needs the inventory, risk the zones" "ot_security ['ot_assets'] ot_security ['ot_zones']" \
	"$(api GET /modules/catalog > /dev/null; python3 -c "
import json; m = {x['key']: x for x in json.load(open('$WORK/last.json'))['modules']}
print(m['ot_ids']['pack'], m['ot_ids']['requires'], m['ot_risk']['pack'], m['ot_risk']['requires'])")"

# ── The sensor ───────────────────────────────────────────────────────────
check "the customer's operator cannot register a sensor" 403 "$(aapi POST /ot-ids/sensors '{"name":"x"}')"
check "the consultant registers one: its token, once" "201 oes_" "$(capi POST /ot-ids/sensors '{"name":"Switch cella"}') $(json '["token"][:4]')"
SENSOR=$(json '["id"]')
SENSOR_TOKEN=$(json '["token"]')
check "the token is not shown again; learning started" "False True" \
	"$(capi GET /ot-ids/sensors > /dev/null; python3 -c "import json; print('token' in json.load(open('$WORK/last.json'))[0])") \
$(capi GET /ot-ids/settings > /dev/null; json '["learning"]')"
otsensor() { # otsensor FILE TOKEN: the real sensor, once, on a capture pcapgen wrote
	OT_SENSOR_ALLOW_HTTP=1 OT_SENSOR_URL=http://127.0.0.1:18081 OT_SENSOR_TOKEN=$2 OT_SENSOR_QUEUE_DIR="$WORK/otq-$RANDOM" \
		timeout 60 "$WORK/ot-sensor" --pcap "$1" --once --once-timeout 5s > "$WORK/ot-sensor.log" 2>&1
}
"$WORK/pcapgen" -mode learn -o "$WORK/learn.pcap"
"$WORK/pcapgen" -mode attack -o "$WORK/attack.pcap"
check "a wrong token is refused" 1 "$(otsensor "$WORK/learn.pcap" oes_wrong; echo $?)"
check "learning: the batch is learned, nothing detected" "0 0 True" \
	"$(otsensor "$WORK/learn.pcap" "$SENSOR_TOKEN"; echo $?) $(psqlq "SELECT count(*) FROM ot_ids_detections WHERE org_id = 2") \
$(python3 -c "print($(psqlq "SELECT count(*) FROM ot_ids_baseline WHERE org_id = 2") > 5)")"
check "the hosts join the inventory as a passive source (the switch from LLDP)" "switch sw-cella" \
	"$(psqlq "SELECT role || ' ' || hostname FROM ot_assets WHERE org_id = 2 AND ip = '10.20.0.2'")"
check "the sensor is online" online "$(capi GET /ot-ids/sensors > /dev/null; json '[0]["health"]')"

# ── After learning ───────────────────────────────────────────────────────
capi POST /ot-ids/learn '{"days":0}' > /dev/null
check "the attack: a PLC stop from an unexpected source (critical), a scan, a new device" "0 critical job:0x29 1 1" \
	"$(otsensor "$WORK/attack.pcap" "$SENSOR_TOKEN"; echo $?) \
$(capi GET '/ot-ids/detections?kind=dangerous_op' > /dev/null; json '["detections"][0]["severity"]') $(json '["detections"][0]["code"]') \
$(psqlq "SELECT count(*) FROM ot_ids_detections WHERE org_id = 2 AND kind = 'scan'") \
$(psqlq "SELECT count(*) FROM ot_ids_detections WHERE org_id = 2 AND kind = 'new_device' AND src_ip = '10.20.0.40'")"
STOP=$(psqlq "SELECT id FROM ot_ids_detections WHERE org_id = 2 AND kind = 'dangerous_op'")
check "its alarm: active, type ot_ids, critical, under the sensor's tag" "ACTIVE ot_ids critical ot-ids/sensor-$SENSOR" \
	"$(psqlq "SELECT e.status || ' ' || e.alarm_type || ' ' || e.severity || ' ' || t.code FROM alarm_events e JOIN tags t ON t.id = e.tag_id
		JOIN ot_ids_detections d ON d.alarm_event_id = e.id WHERE d.id = $STOP")"
check "the customer's operator reads it but does not act" "200 403" \
	"$(aapi GET "/ot-ids/detections/$STOP") $(aapi POST "/ot-ids/detections/$STOP/action" '{"action":"acknowledge"}')"
check "the rival does not see it" "404 0" "$(rapi GET "/ot-ids/detections/$STOP") $(rapi GET /ot-ids/detections > /dev/null; json '["total"]')"
check "accepted as expected behavior: the alarm clears, the stop joins the baseline" "200 whitelisted CLEARED accepted" \
	"$(capi POST "/ot-ids/detections/$STOP/action" '{"action":"whitelist","note":"arresto programmato"}') $(json '["status"]') \
$(psqlq "SELECT e.status FROM alarm_events e JOIN ot_ids_detections d ON d.alarm_event_id = e.id WHERE d.id = $STOP") \
$(psqlq "SELECT origin FROM ot_ids_baseline WHERE org_id = 2 AND kind = 'op' AND code = 'job:0x29'")"
check "the same stop again: quiet" "0 0" \
	"$(otsensor "$WORK/attack.pcap" "$SENSOR_TOKEN"; echo $?) \
$(psqlq "SELECT count(*) FROM ot_ids_detections WHERE org_id = 2 AND kind = 'dangerous_op' AND status IN ('open','acknowledged')")"

# ── The risk assessment ──────────────────────────────────────────────────
check "a risk of the cell from the catalog (PLC logic changed): 2 × 4 = 8" "201 R-001 8" \
	"$(capi POST /ot-risk/risks "{\"zone_id\":$CELL,\"threat_key\":\"T03\"}") $(json '["number"]') $(json '["result"]["inherent"]')"
RISK=$(json '["id"]')
check "a declared countermeasure lowers the impact: residual 2 × 3 = 6, tolerable" "200 6 True" \
	"$(capi PUT "/ot-risk/risks/$RISK" '{"countermeasures":[{"kind":"manual","label":"Chiave in RUN","reduces":"impact","levels":1}]}') \
$(json '["result"]["residual"]') $(json '["result"]["tolerable"]')"
check "the SL-T the cell's risks call for, with the driving risk" "True R-001" \
	"$(capi GET /ot-risk/sl > /dev/null; python3 -c "
import json; z = [x for x in json.load(open('$WORK/last.json')) if x['zone_id'] == $CELL][0]; print(z['risks'] > 0, z['driver'].split()[0])")"
check "a treatment action in the remediation actions" "201 risk" \
	"$(capi POST "/ot-risk/risks/$RISK/actions" '{}') $(psqlq "SELECT source FROM remediation_actions WHERE ot_risk_id = $RISK")"
check "an agent does not accept a risk" "403 signature_not_interactive" \
	"$(curl -s -o "$WORK/last.json" -w '%{http_code}' -X POST "$API/ot-risk/risks/$RISK/accept" -H "Authorization: Bearer $CONS_TOKEN" \
		-H 'Content-Type: application/json' -H 'X-Organization-ID: 2' -H 'X-OpenEdge-Client: mcp' -d '{}') $(json '["code"]')"
check "the operator reads the register, does not write" "200 403" "$(aapi GET /ot-risk/risks) $(aapi POST /ot-risk/risks "{\"zone_id\":$CELL}")"
check "the rival: not found" 404 "$(rapi GET "/ot-risk/risks/$RISK")"
curl -s -o "$WORK/ot-risk.pdf" "$API/ot-risk/report.pdf?lang=en" -H "Authorization: Bearer $CONS_TOKEN" -H 'X-Organization-ID: 2'
check "the PDF: heat map, SL-T and register" "" "$(pdfhas "$WORK/ot-risk.pdf" "Heat map and SL-T" "Risk register" "R-001")"

# ── CLI and MCP ──────────────────────────────────────────────────────────
OPENEDGE_TOKEN=$CONS_TOKEN OPENEDGE_ORG_ID=2 "$WORK/cli" ot risks > "$WORK/ot-risks.log" 2>&1
check "CLI: the register" R-001 "$(python3 -c "import json; print(json.load(open('$WORK/ot-risks.log'))['risks'][0]['number'])" 2> /dev/null)"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_ot_ids_detections","arguments":{"status":"whitelisted"}}}' \
	'{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}' \
	| OPENEDGE_TOKEN=$CONS_TOKEN OPENEDGE_ORG_ID=2 timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-ids.out" 2> "$WORK/mcp-ids.log"
check "MCP: the accepted stop, and the 10 IDS and risk tools" "True 10" "$(python3 -c "
import json, re
raw = open('$WORK/mcp-ids.out').read()
out = {}
for at in [x.start() for x in re.finditer(r'\{\"jsonrpc\"', raw)]:
    m = json.JSONDecoder().raw_decode(raw[at:])[0]
    out[m.get('id')] = m
print('job:0x29' in out[2]['result']['content'][0]['text'],
      len([t for t in out[3]['result']['tools'] if '_ot_ids' in t['name'] or '_ot_risk' in t['name']]))" 2> /dev/null)"

# ── The modules off ──────────────────────────────────────────────────────
api PUT /organizations/2/modules '{"disable":["ot_ids"]}' > /dev/null
check "IDS off: the sensor's batches and the routes answer 403" "1 403" \
	"$(otsensor "$WORK/learn.pcap" "$SENSOR_TOKEN"; echo $?) $(capi GET /ot-ids/summary)"
api PUT /organizations/2/modules '{"enable":["ot_ids"]}' > /dev/null
api DELETE "/assessments/assignments/$CONS_ID" > /dev/null
