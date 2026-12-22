# OT asset inventory, vulnerabilities, zones and conduits (docs/modules/OT_ASSETS.md),
# read by run.sh after the assessments: its helpers (api, aapi, rapi, capi,
# check, json, psqlq, wait_for, pdfhas…), the acceptance organization (2)
# with its gateways and drivers still running (plcsim's S7 CPU on gateway 2,
# the BACnet simulator's device 1001 on the BMS gateway), the consultant
# with the assessor role, the rival.
#
# The consultant, assigned to organization 2 again, writes; the customer's
# operator reads. What OpenEdge knows becomes the inventory: one device at
# 127.0.0.1 speaking Modbus, S7 and OPC UA is one asset, the BACnet device
# another. The identify step is off until switched on, then plcsim's CPU
# says its order number and firmware (SZL) and the BACnet device its vendor
# and model; asked twice in a minute, the second request is refused. A
# person's name and criticality survive a CSV that says otherwise (the
# CSV's values wait to be accepted); the CSV makes two zones. Zeek logs
# give hosts, a CIP identity and flows. A Siemens-shaped CSAF advisory
# matches the CPU (order number and firmware in range, KEV), is confirmed
# and becomes one remediation action. Assets placed in zones, a conduit
# allowing S7 only: an HTTP flow across it is a finding, an S7 flow is not.
# An assessment takes its zone from the inventory; the SL-T goes to it on
# request. The PDF report, the CLI and MCP. The rival reaches none of it;
# switched off, the modules answer 403.

echo "== Sicurezza OT: asset inventory, vulnerabilities, zones and conduits"
OTD="$ROOT/internal/otassets/testdata"
cfile() { # cfile PATH FILE…: multipart upload as the consultant in organization 2
	local path=$1
	shift
	local args=()
	for f in "$@"; do args+=(-F "files=@$f"); done
	curl -s -o "$WORK/last.json" -w '%{http_code}' -X POST "$API$path" -H "Authorization: Bearer $CONS_TOKEN" -H 'X-Organization-ID: 2' "${args[@]}"
}

check "the catalog: two more modules of the Sicurezza OT pack, zones needing the inventory" "ot_security ot_security ['ot_assets']" \
	"$(api GET /modules/catalog > /dev/null; python3 -c "
import json; m = {x['key']: x for x in json.load(open('$WORK/last.json'))['modules']}
print(m['ot_assets']['pack'], m['ot_zones']['pack'], m['ot_zones']['requires'])")"

# ── Who writes ───────────────────────────────────────────────────────────
api POST /assessments/assignments "{\"user_id\":$CONS_ID}" > /dev/null
check "the consultant assigned to organization 2 writes in its inventory" "200 True" \
	"$(capi GET /ot-assets/me) $(json '["writer"]')"
check "the customer's operator reads it, but does not write" "200 False 403" \
	"$(aapi GET /ot-assets/me) $(json '["writer"]') $(aapi POST /ot-assets/sync '{}')"

# ── What OpenEdge knows ──────────────────────────────────────────────────
check "synced from the gateways" "200 True" "$(capi POST /ot-assets/sync '{}') $(python3 -c "import json; print(json.load(open('$WORK/last.json'))['created'] >= 2)")"
# Every simulator answers on 127.0.0.1: one device at one address, as a PLC
# speaking several protocols is. The BACnet device found there keeps an
# asset of its own (a device behind a router shares the router's address).
check "the device at 127.0.0.1 is one asset with its Modbus, S7 and OPC UA" "1 t" \
	"$(psqlq "SELECT count(*) FROM ot_assets WHERE org_id = 2 AND ip = '127.0.0.1' AND device_key = ''") \
$(psqlq "SELECT protocols ?& array['modbus','s7comm','opcua'] FROM ot_assets WHERE org_id = 2 AND ip = '127.0.0.1' AND device_key = ''")"
PLC=$(psqlq "SELECT id FROM ot_assets WHERE org_id = 2 AND ip = '127.0.0.1' AND device_key = ''")
check "the BACnet device found by the Who-Is is an asset of its own, linked to its gateway" "1 $BMS" \
	"$(psqlq "SELECT count(*) FROM ot_assets WHERE org_id = 2 AND device_key = 'bacnet:1001'") $(psqlq "SELECT gateway_id FROM ot_assets WHERE device_key = 'bacnet:1001'")"
check "no credential of a gateway in the inventory" 0 "$(psqlq "SELECT count(*) FROM ot_asset_sources WHERE org_id = 2 AND data::text ILIKE '%secret%'")"

# ── The identify step ────────────────────────────────────────────────────
check "off by default: asking a gateway refused" 400 "$(capi POST /ot-assets/identify/2/run '{}')"
check "the operator cannot switch it on" 403 "$(aapi PUT /ot-assets/identify/2 '{"enabled":true}')"
check "the consultant switches it on for the S7 and BACnet gateways" "200 200" \
	"$(capi PUT /ot-assets/identify/2 '{"enabled":true,"interval_hours":24}') $(capi PUT "/ot-assets/identify/$BMS" '{"enabled":true}')"
check "a LoRaWAN gateway has none" 400 "$(capi PUT /ot-assets/identify/4 '{"enabled":true}')"
check "asked; asked again within the minute: refused" "202 202 429" \
	"$(capi POST /ot-assets/identify/2/run '{}') $(capi POST "/ot-assets/identify/$BMS/run" '{}') $(capi POST /ot-assets/identify/2/run '{}')"
wait_for 30 psqlq "SELECT count(*) FROM ot_identity_reads WHERE gateway_id = 2 AND identity->>'order_number' <> ''"
check "S7: the CPU's order number and firmware, read from SZL 0x0011" "6ES7 513-1AL02-0AB0 V2.9.4 S C-PLCSIM00001" \
	"$(psqlq "SELECT concat_ws(' ', identity->>'order_number', identity->>'firmware', identity->>'serial') FROM ot_identity_reads WHERE gateway_id = 2")"
wait_for 30 psqlq "SELECT count(*) FROM ot_identity_reads WHERE gateway_id = $BMS AND identity->>'vendor' <> ''"
check "BACnet: the device object's vendor and model" "OpenEdge acceptance|AHU simulator" \
	"$(psqlq "SELECT concat_ws('|', identity->>'vendor', identity->>'model') FROM ot_identity_reads WHERE gateway_id = $BMS AND device_key = 'bacnet:1001'")"
capi POST /ot-assets/sync '{}' > /dev/null
check "the identity in the inventory, its source the device" "V2.9.4 identify 6ES7 513-1AL02-0AB0" \
	"$(capi GET "/ot-assets/$PLC" > /dev/null; python3 -c "
import json; a = json.load(open('$WORK/last.json'))['asset']; print(a['firmware_version'], a['field_sources']['firmware_version']['source'], a['order_number'])")"

# ── A person's values and a CSV ──────────────────────────────────────────
check "the consultant names the CPU and makes it critical" 200 "$(capi PUT "/ot-assets/$PLC" '{"name":"PLC Linea 1","criticality":5}')"
printf '%s\n' 'Nome;Indirizzo IP;Produttore;Modello;Ruolo;Criticità;Zona' \
	'CPU di prova;127.0.0.1;Siemens;CPU 1513-1 PN;PLC;2;Cella 1' \
	'Pannello HMI;192.168.10.20;Siemens;TP1200 Comfort;pannello operatore;3;Cella 1' \
	'Workstation;10.10.0.50;Dell;OptiPlex 7090;EWS;4;Rete di controllo' > "$WORK/ot-assets.csv"
check "preview: the columns mapped by their Italian headers" "200 name ip role zone" \
	"$(cfile /ot-assets/import/preview "$WORK/ot-assets.csv") $(python3 -c "import json; m = json.load(open('$WORK/last.json'))['mapping']; print(m['0'], m['1'], m['4'], m['6'])")"
IMP=$(json '["import_id"]')
check "imported: two new, the CPU updated, two zones made, its person's values waiting" "200 2 1 2 1" \
	"$(capi POST "/ot-assets/import/$IMP/commit" "$(python3 -c "import json; print(json.dumps({'mapping': json.load(open('$WORK/last.json'))['mapping']}))")") \
$(python3 -c "import json; s = json.load(open('$WORK/last.json')); print(s['created'], s['updated'], s['zones_created'], s['conflicts'])")"
check "the person's name and criticality kept; the file's wait to be accepted" "PLC Linea 1 5 2" \
	"$(capi GET "/ot-assets/$PLC" > /dev/null; python3 -c "
import json; a = json.load(open('$WORK/last.json'))['asset']; print(a['name'], a['criticality'], a['pending']['criticality'][0]['value'])")"
check "the CSV's role words read: HMI and engineering workstation" "hmi engineering_workstation" \
	"$(psqlq "SELECT string_agg(role, ' ' ORDER BY ip DESC) FROM ot_assets WHERE org_id = 2 AND ip IN ('192.168.10.20','10.10.0.50')")"

# ── Zeek logs ────────────────────────────────────────────────────────────
check "Zeek: conn, modbus (TSV), cip_identity, bacnet_discovery (JSON)" "200 True True" \
	"$(cfile /ot-assets/import/zeek "$OTD/zeek/conn.log" "$OTD/zeek/modbus.log" "$OTD/zeek/cip_identity.log" "$OTD/zeek/bacnet_discovery.log") \
$(python3 -c "import json; s = json.load(open('$WORK/last.json')); print(s['hosts'] >= 8, s['flows'] >= 6)")"
check "the HMI of the CSV and of the logs: one asset, its MAC from the logs" "1 00:1b:1b:20:20:20" \
	"$(psqlq "SELECT count(*) FROM ot_assets WHERE org_id = 2 AND ip = '192.168.10.20'") $(psqlq "SELECT mac FROM ot_assets WHERE org_id = 2 AND ip = '192.168.10.20'")"
check "the CIP identity seen on the wire, an Internet address left out" "1756-EN2T/D 0" \
	"$(psqlq "SELECT model FROM ot_assets WHERE org_id = 2 AND ip = '192.168.10.12'") $(psqlq "SELECT count(*) FROM ot_assets WHERE org_id = 2 AND ip = '8.8.8.8'")"

# ── A CSAF advisory ──────────────────────────────────────────────────────
check "a Siemens-shaped CSAF advisory imported and matched" "200 SSA-990001 True" \
	"$(cfile /ot-assets/advisories "$OTD/ssa-sample.json") $(python3 -c "import json; r = json.load(open('$WORK/last.json'))['imported'][0]; print(r['tracking_id'], r['matches'] >= 1)")"
capi GET "/ot-assets/vulnerabilities?asset_id=$PLC" > /dev/null
MATCH=$(json '[0]["id"]')
check "the CPU: CVE-2026-90001, KEV, order number and firmware in range, waiting for a person" "CVE-2026-90001 True True suggested" \
	"$(python3 -c "
import json; m = json.load(open('$WORK/last.json'))[0]; codes = [r['code'] for r in m['reasons']]
print(m['cve'], m['kev'], 'order_number' in codes and 'version_in_range' in codes, m['status'])")"
check "the operator cannot confirm it" 403 "$(aapi PUT "/ot-assets/vulnerabilities/$MATCH" '{"status":"confirmed"}')"
check "no action before it is confirmed" 400 "$(capi POST "/ot-assets/vulnerabilities/$MATCH/action" '{}')"
check "confirmed, then one remediation action, due within 30 days (KEV)" "200 201 vulnerability quick_win" \
	"$(capi PUT "/ot-assets/vulnerabilities/$MATCH" '{"status":"confirmed","note":"verificato in campo"}') \
$(capi POST "/ot-assets/vulnerabilities/$MATCH/action" "{\"owner_id\":$OP_ID}") $(json '["source"]') $(json '["horizon"]')"
VACT=$(json '["id"]')
check "asked again: the same action" "200 $VACT" "$(capi POST "/ot-assets/vulnerabilities/$MATCH/action" '{}') $(json '["id"]')"
check "listed with the assessments' actions" 1 \
	"$(capi GET /assessments/actions > /dev/null; python3 -c "import json; print(sum(1 for a in json.load(open('$WORK/last.json')) if a['source'] == 'vulnerability'))")"

# ── Zones, conduits, conformance ─────────────────────────────────────────
CELL=$(psqlq "SELECT id FROM ot_zones WHERE org_id = 2 AND name = 'Cella 1'")
CTRL=$(psqlq "SELECT id FROM ot_zones WHERE org_id = 2 AND name = 'Rete di controllo'")
IDS=$(psqlq "SELECT string_agg(id::text, ',') FROM ot_assets WHERE org_id = 2 AND ip IN ('192.168.10.11','192.168.10.12','192.168.10.30')")
check "the operator cannot move assets" 403 "$(aapi POST /ot-zones/assets "{\"asset_ids\":[$IDS],\"zone_id\":$CELL}")"
check "the PLC, the EtherNet/IP adapter and the Modbus device put in Cella 1" "200 3" \
	"$(capi POST /ot-zones/assets "{\"asset_ids\":[$IDS],\"zone_id\":$CELL}") $(json '["moved"]')"
check "without a conduit: the workstation's S7 and HTTP to the cell are findings" "200 True" \
	"$(capi GET /ot-zones/findings) $(python3 -c "import json; f = json.load(open('$WORK/last.json')); print(sum(1 for x in f if x['kind'] == 'no_conduit') >= 2)")"
OPENEDGE_TOKEN=$CONS_TOKEN OPENEDGE_ORG_ID=2 "$WORK/cli" ot conduit-create --name "Firewall cella" --a "$CTRL" --b "$CELL" \
	--direction a_to_b --rule s7comm:102/tcp > "$WORK/ot-conduit.log" 2>&1
check "CLI: a conduit from the control network to the cell allowing S7 only" "a_to_b s7comm 102" \
	"$(python3 -c "import json; c = json.load(open('$WORK/ot-conduit.log')); print(c['direction'], c['rules'][0]['service'], c['rules'][0]['port'])" 2> /dev/null)"
check "now HTTP across it is a finding, S7 is not" "1 0 0" \
	"$(capi GET /ot-zones/findings > /dev/null; python3 -c "
import json; f = json.load(open('$WORK/last.json'))
print(sum(1 for x in f if x['kind'] == 'protocol_not_allowed' and x['service'] == 'http'), sum(1 for x in f if x['service'] == 's7comm'), sum(1 for x in f if x['kind'] == 'no_conduit' and x['src_zone'] == 'Rete di controllo'))")"
check "the diagram: two zones, the conduit with its finding, the assets in their zones" "2 1 1 True" \
	"$(capi GET /ot-zones/diagram > /dev/null; python3 -c "
import json; d = json.load(open('$WORK/last.json'))
print(len(d['zones']), len(d['conduits']), d['conduits'][0]['findings'], sum(1 for a in d['assets'] if a['zone_id'] == $CELL) >= 4)")"
check "a conduit to another organization's zone refused" 400 \
	"$(rapi POST /ot-zones/conduits "{\"zone_a\":$CTRL,\"zone_b\":$CELL}")"

# ── The assessments' zones ───────────────────────────────────────────────
check "an assessment takes its zone from the inventory" 201 \
	"$(capi POST /assessments "{\"title\":\"Zone dall'inventario\",\"frameworks\":[\"iec62443_3_3\"],\"zones\":[{\"name\":\"Cella 1\",\"sl_target\":2,\"zone_ref\":$CELL}]}")"
AZ=$(json '["zones"][0]["id"]')
check "a reference to a zone that is not the organization's refused" 400 \
	"$(capi POST /assessments '{"title":"x","frameworks":["iec62443_3_3"],"zones":[{"name":"x","sl_target":2,"zone_ref":999999}]}')"
capi PUT "/ot-zones/$CELL" '{"sl_target":3}' > /dev/null
check "the zone lists it; the SL-T stays the assessment's until asked" "1 2" \
	"$(capi GET "/ot-zones/$CELL" > /dev/null; python3 -c "import json; z = json.load(open('$WORK/last.json')); print(len(z['assessments']), z['assessments'][0]['sl_target'])")"
check "SL-T to the assessment on request" "200 3" \
	"$(capi POST "/ot-zones/$CELL/sync-sl" "{\"assessment_zone_id\":$AZ,\"direction\":\"to_assessment\"}") $(psqlq "SELECT sl_target FROM assessment_zones WHERE id = $AZ")"

# ── Report, CLI, MCP ─────────────────────────────────────────────────────
curl -s -o "$WORK/ot-report.pdf" "$API/ot-assets/report.pdf?lang=en" -H "Authorization: Bearer $CONS_TOKEN" -H 'X-Organization-ID: 2'
check "the PDF: inventory, vulnerabilities by zone, zones and conduits" "" \
	"$(pdfhas "$WORK/ot-report.pdf" "Asset inventory" "Vulnerabilities by zone" "Zones, conduits and conformance" "CVE-2026-90001" "Firewall cella" "Cella 1")"
OPENEDGE_TOKEN=$CONS_TOKEN OPENEDGE_ORG_ID=2 "$WORK/cli" ot vulns --kev > "$WORK/ot-vulns.log" 2>&1
check "CLI: the known exploited vulnerabilities" True "$(python3 -c "import json; print(any(m['cve'] == 'CVE-2026-90001' for m in json.load(open('$WORK/ot-vulns.log'))))" 2> /dev/null)"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"check_ot_conformance","arguments":{}}}' \
	'{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}' \
	| OPENEDGE_TOKEN=$CONS_TOKEN OPENEDGE_ORG_ID=2 timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-ot.out" 2> "$WORK/mcp-ot.log"
check "MCP: the conformance findings, and the 14 inventory tools" "True 14" "$(python3 -c "
import json, re
raw = open('$WORK/mcp-ot.out').read()
out = {}
for at in [x.start() for x in re.finditer(r'\{\"jsonrpc\"', raw)]:
    m = json.JSONDecoder().raw_decode(raw[at:])[0]
    out[m.get('id')] = m
print('protocol_not_allowed' in out[2]['result']['content'][0]['text'],
      len([t for t in out[3]['result']['tools'] if ('_ot_' in t['name'] and '_ot_ids' not in t['name'] and '_ot_risk' not in t['name']) or t['name'].endswith('_ot') or 'zeek' in t['name'] or 'csaf' in t['name'] or t['name'] == 'create_vulnerability_action']))" 2> /dev/null)"

# ── Another organization, and the modules off ────────────────────────────
check "the rival: our asset, zone and match not found, nothing listed" "404 404 404 0" \
	"$(rapi GET "/ot-assets/$PLC") $(rapi PUT "/ot-zones/$CELL" '{"name":"x"}') $(rapi PUT "/ot-assets/vulnerabilities/$MATCH" '{"status":"dismissed"}') \
$(rapi GET /ot-assets > /dev/null; json '["total"]')"
check "the rival naming our organization is refused" 403 \
	"$(curl -s -o /dev/null -w '%{http_code}' "$API/ot-assets" -H "Authorization: Bearer $RTOKEN" -H 'X-Organization-ID: 2')"
api PUT "/organizations/$RIVAL/modules" '{"disable":["ot_assets"]}' > /dev/null
check "the inventory off for the rival: its routes and the zones' (which need it) answer 403" "403 module_disabled 403" \
	"$(rapi GET /ot-assets) $(json '["code"]') $(rapi GET /ot-zones)"
check "organization 2 keeps them" "200 200" "$(capi GET /ot-assets) $(capi GET /ot-zones)"
api PUT "/organizations/$RIVAL/modules" '{"enable":["ot_assets","ot_zones"]}' > /dev/null
api DELETE "/assessments/assignments/$CONS_ID" > /dev/null
check "unassigned, the consultant is out of the inventory" 403 "$(capi GET /ot-assets)"
