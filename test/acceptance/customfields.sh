# Custom fields (docs/modules/CUSTOM_FIELDS.md), read by run.sh after the MES: its
# helpers (api, aapi, rapi, check, json, pub…) and its plant (Cella 1, the
# ERP connector of the MES section).
#
# The organization defines its own fields on production orders and lots,
# creates an order through the API and another through the ERP's CSV with
# columns mapped to custom fields, and finds them in the order's detail, the
# list's filters, the namespace (…/_order), the CSV export, a PDF report,
# the CLI and MCP; the values are checked (required, options, locks, roles)
# wherever they come from; a deleted field keeps its values and gets them
# back when restored; another organization sees none of it.

echo "== Custom fields: definitions, values everywhere, validation, tenants"
cf_def() { api POST /custom-fields/definitions "$1"; }
fields_of() { python3 -c "import json; print(sorted(e['key'] for e in json.load(open('$WORK/last.json')).get('fields') or []))"; }

check "a required text field on the orders" 201 "$(cf_def '{"entity":"production_order","key":"commessa","label":"Commessa","label_en":"Job number","type":"text","required":true,"regex":"C-[0-9]{4}-[0-9]{3}","editable_roles":["admin","user"],"section":"Cliente"}')"
CF_COMMESSA=$(json '["id"]')
check "a choice with colours, a default" 201 "$(cf_def '{"entity":"production_order","key":"colore","label":"Colore","type":"choice","default":"blu","options":[{"value":"rosso","label":"Rosso","color":"#dc2626"},{"value":"blu","label":"Blu","color":"#2563eb"}]}')"
check "a mould locked once the order runs" 201 "$(cf_def '{"entity":"production_order","key":"stampo","label":"Stampo","type":"text","locked_states":["running","paused","completed","closed"]}')"
check "a cost only administrators see" 201 "$(cf_def '{"entity":"production_order","key":"costo","label":"Costo","type":"number","unit":"€","decimals":2,"visible_roles":["admin"]}')"
check "a lot's expiry date" 201 "$(cf_def '{"entity":"lot","key":"scadenza","label":"Scadenza","type":"date"}')"
check "a definition refused: a key that is not one, a choice without options" "400 400" \
	"$(cf_def '{"entity":"production_order","key":"Colore 2","label":"x","type":"text"}') $(cf_def '{"entity":"production_order","key":"finitura","label":"Finitura","type":"choice"}')"
check "the same key twice is refused" 409 "$(cf_def '{"entity":"production_order","key":"colore","label":"Altro","type":"text"}')"
check "a starter set never overwrites a field: Commessa skipped, the others added" "200 True" \
	"$(api POST /custom-fields/presets/general) $(python3 -c "import json; r=json.load(open('$WORK/last.json')); print('production_order.commessa' in r['skipped'] and len(r['created']) == 3)")"

# Values through the API, checked.
cf_order() { api POST /production-orders "{\"code\":\"$1\",\"item\":\"ART-CF\",\"quantity\":10,\"asset_id\":$CELL,\"custom\":$2}"; }
check "an order without its required field is refused, the field named" "400 custom_field_invalid commessa required" \
	"$(cf_order CF-0 '{"colore":"rosso"}') $(json '["code"]') $(json '["fields"][0]["key"]') $(json '["fields"][0]["code"]')"
check "a value out of format, an unknown option, an unknown field: refused" "400 regex 400 option 400 unknown" \
	"$(cf_order CF-0 '{"commessa":"C-12"}') $(json '["fields"][0]["code"]') $(cf_order CF-0 '{"commessa":"C-2026-001","colore":"verde"}') $(json '["fields"][0]["code"]') $(cf_order CF-0 '{"commessa":"C-2026-001","nessuno":1}') $(json '["fields"][0]["code"]')"
check "an order with its fields; the option by its label, the default given" "201 C-2026-118 rosso ST-44 1250.5" \
	"$(cf_order CF-1 '{"commessa":"C-2026-118","colore":"Rosso","stampo":"ST-44","costo":"1.250,5"}') $(json '["custom"]["commessa"]') $(json '["custom"]["colore"]') $(json '["custom"]["stampo"]') $(json '["custom"]["costo"]')"
CF_O1=$(json '["id"]')
check "another one with the default colour" "201 blu" "$(cf_order CF-2 '{"commessa":"C-2026-119"}') $(json '["custom"]["colore"]')"
CF_O2=$(json '["id"]')
check "the operator reads the order without the administrators' cost" "200 C-2026-118 False" \
	"$(aapi GET "/production-orders/$CF_O1") $(json '["order"]["custom"]["commessa"]') $(json '["order"]["custom"].get("costo") is not None')"
check "the operator changes the field given to operators, not the others" "200 400 read_only" \
	"$(aapi PUT "/custom-fields/values/production_order/$CF_O2" '{"custom":{"commessa":"C-2026-120"}}') $(aapi PUT "/custom-fields/values/production_order/$CF_O2" '{"custom":{"colore":"rosso"}}') $(json '["fields"][0]["code"]')"

# The list: filter, sort and search on custom fields; an operator cannot
# filter on what it does not see.
check "the list filtered by colour" "200 ['CF-1']" \
	"$(api GET '/production-orders?q=CF-&cf.colore=rosso') $(python3 -c "import json; print([o['code'] for o in json.load(open('$WORK/last.json'))])")"
check "the list sorted by job number, descending" "200 ['CF-2', 'CF-1']" \
	"$(api GET '/production-orders?q=CF-&sort=-cf.commessa') $(python3 -c "import json; print([o['code'] for o in json.load(open('$WORK/last.json'))])")"
check "the search reads the text fields" "200 ['CF-2']" \
	"$(api GET '/production-orders?q=2026-120') $(python3 -c "import json; print([o['code'] for o in json.load(open('$WORK/last.json'))])")"
check "an operator cannot filter on the administrators' field" 400 "$(aapi GET '/production-orders?cf.costo.min=1')"

# The ERP: CSV columns mapped to custom fields (and one named custom.<key>).
check "the ERP connector maps its columns to custom fields" 200 "$(api PUT "/erp/connectors/$ERP" \
	'{"name":"Gestionale","kind":"csv","enabled":true,"config":{"delimiter":";"},"mapping":{"orders":{"code":"OdP","item":"Articolo","quantity":"Qta","machine":"Macchina","custom.commessa":"Commessa","custom.colore":"Tinta"},"confirmations":{"code":"OdP","good":"Buoni","scrap":"Scarti","custom.commessa":"Rif commessa"}}}')"
printf 'OdP;Articolo;Qta;Macchina;Commessa;Tinta;custom.stampo\nOP-CF-E1;ART-CF;40;Cella 1;C-2026-200;Blu;ST-9\nOP-CF-E2;ART-CF;10;Cella 1;C-99;Rosso;\nOP-CF-E3;ART-CF;5;Cella 1;;;\n' > "$WORK/mes-orders.csv"
check "the CSV: two orders created, the job number out of format reported" "200 2 1" "$(erp_import) $(json '["created"]') $(json '["errors"]')"
api GET '/production-orders?q=OP-CF-E1' > /dev/null
CF_E1=$(json '[0]["id"]')
check "the imported order carries the ERP's values" "C-2026-200 blu ST-9" "$(json '[0]["custom"]["commessa"]') $(json '[0]["custom"]["colore"]') $(json '[0]["custom"]["stampo"]')"
api GET '/production-orders?q=OP-CF-E3' > /dev/null
check "an ERP order without the required field is created with the defaults" "None blu" \
	"$(json '[0]["custom"].get("commessa")') $(json '[0]["custom"]["colore"]')"

# The namespace: …/_order carries the fields everybody sees.
check "the ERP order started on Cella 1" 200 "$(api POST "/production-orders/$CF_E1/actions" '{"action":"start"}')"
sleep 1
timeout 5 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -C 1 -t "$ORDER_TOPIC" > "$WORK/cf-uns.json" 2> /dev/null
check "UNS …/_order: the order's custom fields, not the administrators' cost" "OP-CF-E1 C-2026-200 blu False" \
	"$(python3 -c "import json; d=json.load(open('$WORK/cf-uns.json')); print(d['code'], d['custom']['commessa'], d['custom']['colore'], 'costo' in d['custom'])")"
check "running, the mould is locked for everybody" "400 locked" \
	"$(api PUT "/custom-fields/values/production_order/$CF_E1" '{"custom":{"stampo":"ST-10"}}') $(json '["fields"][0]["code"]')"
check "a value changed while it runs is published again" 200 "$(api PUT "/custom-fields/values/production_order/$CF_E1" '{"custom":{"colore":"rosso"}}')"
sleep 1
timeout 5 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -C 1 -t "$ORDER_TOPIC" > "$WORK/cf-uns.json" 2> /dev/null
check "UNS …/_order follows the change" rosso "$(python3 -c "import json; print(json.load(open('$WORK/cf-uns.json'))['custom']['colore'])")"
for a in complete close; do api POST "/production-orders/$CF_E1/actions" "{\"action\":\"$a\"}" > /dev/null; done
check "the confirmation gives the job number back to the ERP" 1 \
	"$(curl -s "$API/erp/connectors/$ERP/export.csv" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2' | grep -c 'Rif commessa\|C-2026-200' | awk '{print ($1>=2)}')"

# A lot with its expiry; the CSV export and import of the values.
check "a lot with its expiry (an Italian date)" "201 2027-03-31" \
	"$(api POST /traceability/lots '{"code":"CF-LOT-1","item":"ART-CF","custom":{"scadenza":"31/03/2027"}}') $(json '["custom"]["scadenza"]')"
CF_LOT=$(json '["id"]')
curl -s "$API/custom-fields/export/production_order?q=CF-&lang=it" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2' > "$WORK/cf-export.csv"
check "the CSV export: the labels, the values, the option's label" "True True True" \
	"$(python3 -c "t=open('$WORK/cf-export.csv', encoding='utf-8-sig').read(); print('Commessa' in t.splitlines()[0], 'C-2026-118' in t, ';Rosso;' in t)")"
printf 'codice;Commessa;Colore\nCF-2;C-2026-121;Rosso\nCF-1;C-1;\nNESSUNO;C-2026-122;\n' > "$WORK/cf-import.csv"
cf_import() { curl -s -o "$WORK/last.json" -w '%{http_code}' -X POST "$API/custom-fields/import/production_order" -H "Authorization: Bearer $TOKEN" \
	-H 'X-Organization-ID: 2' -H 'Content-Type: text/csv' --data-binary "@$WORK/cf-import.csv"; }
check "the CSV import: one updated, a bad value and an unknown order reported by line" "200 1 [3, 4]" \
	"$(cf_import) $(json '["updated"]') $(python3 -c "import json; print([e['line'] for e in json.load(open('$WORK/last.json'))['errors']])")"

# A report: the orders with their custom columns, a list filtered by one.
check "a report with custom columns and a custom-fields list" 201 "$(api POST /reports/templates '{"name":"Campi","definition":{"title":"Ordini per commessa","sections":[{"type":"mes_orders","title":"Ordini","params":{"custom_columns":["commessa","colore"]}},{"type":"custom_records","title":"Commesse rosse","params":{"entity":"production_order","columns":["commessa","colore"],"filters":{"colore":"rosso"},"all_time":true}}]}}')"
CF_RT=$(json '["id"]')
curl -s -o "$WORK/cf-report.pdf" -X POST "$API/reports/templates/$CF_RT/preview" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2' \
	-H 'Content-Type: application/json' -d "{\"period\":{\"kind\":\"day\",\"offset\":0},\"format\":\"pdf\"}"
check "the PDF: the job numbers and the colours as columns" "True True" \
	"$("$BACNET_PY" -c "
import pypdf; t = ' '.join(p.extract_text() for p in pypdf.PdfReader('$WORK/cf-report.pdf').pages)
print('C-2026-118' in t and 'C-2026-200' in t, 'Commessa' in t and 'Rosso' in t)")"
check "a report naming the administrators' field is refused" 400 \
	"$(api POST /reports/templates '{"name":"x","definition":{"title":"x","sections":[{"type":"custom_records","params":{"entity":"production_order","columns":["costo"]}}]}}')"

# CLI and MCP.
check "CLI: openedge custom-fields list" 1 "$("$WORK/cli" custom-fields list production_order 2>&1 | grep -c 'commessa .*Commessa')"
check "CLI: an order created with its custom values" 1 "$("$WORK/cli" mes orders create --code CF-CLI --item ART-CF --qty 5 --set commessa=C-2026-300 --set colore=rosso 2>&1 | grep -c 'C-2026-300')"
check "CLI: openedge custom-fields set refuses an unknown option" 1 "$("$WORK/cli" custom-fields set production_order "$CF_O2" colore=viola 2>&1 | grep -c 'not one of the options' | awk '{print ($1>0)}')"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_custom_fields","arguments":{"entity":"production_order"}}}' \
	"{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"tools/call\",\"params\":{\"name\":\"set_custom_values\",\"arguments\":{\"entity\":\"lot\",\"record_id\":$CF_LOT,\"values\":{\"scadenza\":\"2027-04-30\"}}}}" \
	"{\"jsonrpc\":\"2.0\",\"id\":4,\"method\":\"tools/call\",\"params\":{\"name\":\"list_production_orders\",\"arguments\":{\"q\":\"CF-\",\"filters\":{\"colore\":\"rosso\"}}}}" \
	| timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-cf.out" 2> "$WORK/mcp-cf.log"
check "MCP: list_custom_fields, set_custom_values, list_production_orders filtered" "1 1 1" \
	"$(grep '"id":2' "$WORK/mcp-cf.out" | grep -c 'commessa') $(grep '"id":3' "$WORK/mcp-cf.out" | grep -c '2027-04-30') $(grep '"id":4' "$WORK/mcp-cf.out" | grep -c 'CF-1')"

# A deleted field keeps its values; restored, they come back.
api GET '/custom-fields/definitions?entity=production_order' > /dev/null
CF_COLORE=$(python3 -c "import json; print(next(f['id'] for f in json.load(open('$WORK/last.json'))['fields'] if f['key'] == 'colore'))")
check "the colour field's usage before deleting" "200 True" \
	"$(api GET "/custom-fields/definitions/$CF_COLORE/usage") $(python3 -c "import json; print(json.load(open('$WORK/last.json'))['records'] >= 4)")"
check "deleted: gone from the order, its value kept" "200 200 False rosso" \
	"$(api DELETE "/custom-fields/definitions/$CF_COLORE") $(api GET "/production-orders/$CF_O1") $(json '["order"]["custom"].get("colore") is not None') $(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT custom->>'colore' FROM production_orders WHERE id = $CF_O1")"
check "restored: the value is back" "200 rosso" "$(api POST "/custom-fields/definitions/$CF_COLORE/restore") $(api GET "/production-orders/$CF_O1" > /dev/null; json '["order"]["custom"]["colore"]')"
check "its history: create, delete, restore" "['restore', 'delete', 'create']" \
	"$(api GET "/custom-fields/definitions/$CF_COLORE/history" > /dev/null; python3 -c "import json; print([v['action'] for v in json.load(open('$WORK/last.json'))])")"

# Another organization: none of our fields, none of our values.
check "rival: none of our fields" "200 []" "$(rapi GET '/custom-fields/definitions?entity=production_order&deleted=1') $(fields_of)"
check "rival: our field not found, not changed, not deleted" "404 404 404" \
	"$(rapi GET "/custom-fields/definitions/$CF_COMMESSA") $(rapi PUT "/custom-fields/definitions/$CF_COMMESSA" '{"label":"x","type":"text"}') $(rapi DELETE "/custom-fields/definitions/$CF_COMMESSA")"
check "rival: our order's values not read, not written" "404 404" \
	"$(rapi GET "/custom-fields/values/production_order/$CF_O1") $(rapi PUT "/custom-fields/values/production_order/$CF_O1" '{"custom":{"commessa":"x"}}')"
check "rival: our field's key is free in its own organization" 201 "$(rapi POST /custom-fields/definitions '{"entity":"production_order","key":"commessa","label":"Commessa","type":"text"}')"
check "rival: our export has none of our orders" "200 1" \
	"$(curl -s -o "$WORK/cf-rival.csv" -w '%{http_code}' "$API/custom-fields/export/production_order" -H "Authorization: Bearer $RTOKEN" -H "X-Organization-ID: $RIVAL") $(grep -c '' "$WORK/cf-rival.csv")"
