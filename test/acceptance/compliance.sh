# The Compliance pack (docs/modules/COMPLIANCE.md), read by run.sh after the MES:
# its helpers (api, rapi, check, json, write, current, wait_for…) and its
# plant (the Modbus PLC of plcsim behind gateway 1, organization 2).
#
# A recipe whose load requires an electronic signature is refused without
# one, and loaded with one made by a user re-entering password and TOTP
# (audited, listed with printed name, meaning and times); the author of a
# recipe cannot approve it under the two-person rule, another user can; the
# MCP server cannot sign; UPDATE on the audit trail is refused by the
# database, and a record altered behind its back is found by the
# verification at its sequence number (CLI exit 3), the signed anchor
# checks out offline; a HACCP cold room above its limit raises an alarm and
# requires a corrective action, signed, which the HACCP log PDF lists; a
# retention policy archives, then deletes, outside the legal hold, and the
# archive verifies on its own; the modules off answer 403 (CLI, MCP too)
# and another organization sees none of it.

echo "== Compliance: audit trail, electronic signatures, retention, HACCP"
psqlq() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "$1"; }
totp() { python3 -c "
import base64, hashlib, hmac, struct, time
k = base64.b32decode('$1'); c = int(time.time() // 30)
h = hmac.new(k, struct.pack('>Q', c), hashlib.sha1).digest(); o = h[-1] & 15
print('%06d' % ((struct.unpack('>I', h[o:o + 4])[0] & 0x7fffffff) % 1000000))"; }
# sig PASSWORD TOTP MEANING: the signature object of a request body.
sig() { printf '{"password":"%s","totp":"%s","meaning":"%s","reason":"accettazione"}' "$1" "$2" "$3"; }
qapi() { # as the QA manager (organization 2, with MFA once enrolled)
	curl -s -o "$WORK/last.json" -w '%{http_code}' -X "$1" "$API$2" -H "Authorization: Bearer $QA_TOKEN" \
		-H 'Content-Type: application/json' -H 'X-Organization-ID: 2' ${3:+-d "$3"}
}

# The QA manager signs with MFA: the account is created and signed in, then
# enrolled (its TOTP secret set as enrollment would).
QA_SECRET=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP
api POST /users '{"username":"qa","password":"Qualita-Pass-2026!","role":"user","org_id":2,"full_name":"Giulia Ferri"}' > /dev/null
QA_ID=$(psqlq "SELECT id FROM users WHERE username = 'qa'")
api PUT "/users/$QA_ID/permissions" '{"can_write_tags":true,"can_view_audit":true}' > /dev/null
QA_TOKEN=$(curl -s -X POST "$API/auth/login" -H 'Content-Type: application/json' \
	-d '{"username":"qa","password":"Qualita-Pass-2026!"}' | python3 -c 'import sys,json; print(json.load(sys.stdin)["token"])')
psqlq "UPDATE users SET totp_enabled = true, totp_secret = '$QA_SECRET' WHERE id = $QA_ID" > /dev/null

check "the catalog: the Compliance pack and its three modules, signatures needing the audit trail" "data_integrity esignature haccp ['data_integrity']" \
	"$(api GET /modules/catalog > /dev/null; python3 -c "
import json; d = json.load(open('$WORK/last.json'))
m = [x for x in d['modules'] if x['pack'] == 'compliance']
print(' '.join(x['key'] for x in m), next(x['requires'] for x in m if x['key'] == 'esignature'))")"
check "logins are in the organization's hash chain" True \
	"$(qapi GET '/compliance/audit/records?action=login&username=qa' > /dev/null; python3 -c "
import json; r = json.load(open('$WORK/last.json')); print(len(r) > 0 and r[0]['seq'] > 0 and len(r[0]['hash']) == 64)")"
perm_logged() { api GET '/compliance/audit/records?action=users.permissions' > /dev/null; python3 -c "
import json; r = json.load(open('$WORK/last.json')); print(len(r) > 0 and r[0]['details']['route'] == '/api/users/:id/permissions')"; }
wait_for 10 perm_logged
check "configuration changes too (the user's permissions, by route, in the organization's chain)" True "$(perm_logged)"

# ── Signature-required recipe load ──────────────────────────────────────
# A setpoint of its own on the Modbus PLC, read back by the driver.
api POST /tags '{"gateway_id":1,"code":"40171","alias":"cmp_setpoint","data_type":"INT","historize":true}' > /dev/null
T_SP=$(json '["id"]')
pub -t sys/command/reload/1 -m '{}'
sleep 3
write "$T_SP" 100 > /dev/null
cur_is() { [ "$(current "$1")" = "$2" ] && echo 1; }
wait_for 20 cur_is "$T_SP" 100
check "recipe load requires a signature (no two-person rule)" 200 \
	"$(api PUT /compliance/signature-actions/recipe.load '{"required":true,"two_person":false}')"
check "a recipe of one setpoint" 201 \
	"$(api POST /recipes "{\"name\":\"Lotto GxP\",\"description\":\"acceptance\",\"values\":[{\"tag_id\":$T_SP,\"value\":\"4242\"}]}")"
RCP=$(json '["id"]')
check "loaded without a signature: 428 signature_required, MFA asked, nothing written" "428 signature_required True 100" \
	"$(qapi POST "/recipes/$RCP/load") $(json '["code"]') $(json '["mfa"]') $(sleep 2; current "$T_SP")"
check "the password alone: refused, the MFA code is needed" "403 signature_mfa_required" \
	"$(qapi POST "/recipes/$RCP/load" "{\"signature\":$(sig 'Qualita-Pass-2026!' '' performed)}") $(json '["code"]')"
check "a wrong password: refused" "403 signature_reauth_failed" \
	"$(qapi POST "/recipes/$RCP/load" "{\"signature\":$(sig 'wrong' "$(totp $QA_SECRET)" performed)}") $(json '["code"]')"
check "a meaning the action does not allow: refused" "400 signature_meaning" \
	"$(qapi POST "/recipes/$RCP/load" "{\"signature\":$(sig 'Qualita-Pass-2026!' "$(totp $QA_SECRET)" approved-ish)}") $(json '["code"]')"
check "password and TOTP: the recipe is loaded" "200 success" \
	"$(qapi POST "/recipes/$RCP/load" "{\"signature\":$(sig 'Qualita-Pass-2026!' "$(totp $QA_SECRET)" performed)}") $(json '["status"]')"
wait_for 10 cur_is "$T_SP" 4242
check "the setpoint reached the PLC (read back)" 4242 "$(current "$T_SP")"
check "the signature: printed name, meaning, UTC and local time, MFA, the recipe's hash" "Giulia Ferri performed True True True" \
	"$(qapi GET "/compliance/signatures?record_type=recipe&record_id=$RCP" > /dev/null; python3 -c "
import json; s = json.load(open('$WORK/last.json'))[0]
print(s['printed_name'], s['meaning'], s['mfa'], s['signed_at'].endswith('Z') and len(s['local_time']) > 10, len(s['record_hash']) == 64)")"
SIG_ID=$(json '[0]["id"]')
audited "org_id = 2 AND action = 'recipe.load' AND details->>'signature_id' = '$SIG_ID'"
check "audited: esign.sign and the load naming its signature" "1 1" \
	"$(psqlq "SELECT count(*) FROM audit_logs WHERE org_id = 2 AND action = 'esign.sign' AND details->>'signature_id' = '$SIG_ID'") $(psqlq "SELECT count(*) FROM audit_logs WHERE org_id = 2 AND action = 'recipe.load' AND details->>'signature_id' = '$SIG_ID'")"
check "the signature is current (the recipe unchanged since)" True \
	"$(qapi GET "/compliance/signatures/$SIG_ID" > /dev/null; json '["signature"]["current"]')"

# ── Two-person rule ─────────────────────────────────────────────────────
check "the author approving their own recipe: refused" "403 signature_two_person" \
	"$(api POST /compliance/signatures "{\"record_type\":\"recipe\",\"record_id\":\"$RCP\",\"signature\":$(sig "$ADMIN_PASS" '' approved)}") $(json '["code"]')"
sleep "$(python3 -c 'import time; print(31 - int(time.time()) % 30)')" # the next TOTP step: a code is used once
check "another person approves it (recipe.release)" "201 recipe.release approved" \
	"$(qapi POST /compliance/signatures "{\"record_type\":\"recipe\",\"record_id\":\"$RCP\",\"signature\":$(sig 'Qualita-Pass-2026!' "$(totp $QA_SECRET)" approved)}") $(json '["action"]') $(json '["meaning"]')"

# ── The MCP server cannot sign ───────────────────────────────────────────
check "a signature sent by the MCP client is refused" "403 signature_not_interactive" \
	"$(curl -s -o "$WORK/last.json" -w '%{http_code}' -X POST "$API/recipes/$RCP/load" -H "Authorization: Bearer $QA_TOKEN" \
		-H 'Content-Type: application/json' -H 'X-Organization-ID: 2' -H 'X-OpenEdge-Client: mcp' \
		-d "{\"signature\":$(sig 'Qualita-Pass-2026!' "$(totp $QA_SECRET)" performed)}") $(json '["code"]')"
api PUT /compliance/signature-actions/tag.write "{\"required\":true,\"tag_ids\":[$T_SP]}" > /dev/null
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/list"}' \
	"{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"tools/call\",\"params\":{\"name\":\"write_tag_value\",\"arguments\":{\"tag_id\":$T_SP,\"value\":1,\"signature\":{\"password\":\"Qualita-Pass-2026!\",\"meaning\":\"performed\"}}}}" \
	'{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"verify_audit_chain","arguments":{}}}' \
	| OPENEDGE_TOKEN=$QA_TOKEN OPENEDGE_ORG_ID=2 timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-cmp.out" 2> "$WORK/mcp-cmp.log"
check "MCP: no tool signs, a GxP write is refused (signature required), the chain is verified" "0 1 True" \
	"$(python3 -c "
import json, re
out = {}
for line in open('$WORK/mcp-cmp.out', 'rb').read().splitlines():
    if line.strip().startswith(b'{'):
        msg = json.loads(line); out[msg.get('id')] = msg
tools = [t['name'] for t in out[2]['result']['tools']]
print(sum(1 for t in tools if t.startswith(('sign', 'approve'))), int('signature_required' in out[3]['result']['content'][0]['text']),
      '\"ok\":true' in out[4]['result']['content'][0]['text'].replace(' ', ''))")"
check "the GxP tag was not written" 4242 "$(sleep 2; current "$T_SP")"
check "an MQTT write to the GxP tag is refused too, and audited" "4242 1" \
	"$(pub -t sys/write/2/plant/line/mb/cmp_setpoint -m "{\"value\":1,\"timestamp\":$(now_ms)}"; sleep 2; current "$T_SP") $(psqlq "SELECT count(*) FROM audit_logs WHERE action = 'tag.write' AND NOT success AND details->>'error' LIKE '%electronic signature%'" | awk '{print ($1>0)}')"
api PUT /compliance/signature-actions/tag.write '{"required":false}' > /dev/null

# ── The audit trail: append-only, tamper detected, anchors ──────────────
check "UPDATE on the audit trail refused by the database" 1 \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -c "UPDATE audit_logs SET success = false WHERE org_id = 2" 2>&1 | grep -c 'append-only')"
check "DELETE too" 1 "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -c "DELETE FROM audit_logs WHERE org_id = 2" 2>&1 | grep -c 'append-only')"
check "the chain verifies" "200 True" "$(api POST /compliance/audit/verify) $(json '["result"]["ok"]')"
mkdir -p "$WORK/anchors"
check "a signed anchor of the head, kept outside the database" 201 "$(api POST /compliance/audit/anchors)"
cp "$WORK/last.json" "$WORK/anchor.json"
check "the anchor verifies offline with the published key" True \
	"$("$BACNET_PY" -c "
import base64, json
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey
a = json.load(open('$WORK/anchor.json')); d = a['digest']
Ed25519PublicKey.from_public_bytes(base64.b64decode(d['public_key'])).verify(base64.b64decode(a['signature']),
    json.dumps(d, separators=(',', ':'), ensure_ascii=False).encode())
print(True)" 2>&1)"
TSEQ=$(psqlq "SELECT chain_seq FROM audit_logs WHERE org_id = 2 AND action = 'esign.sign' ORDER BY chain_seq LIMIT 1")
# Its meaning as recorded, put back below (an earlier section may have signed first).
TMEANING=$(psqlq "SELECT details->>'meaning' FROM audit_logs WHERE org_id = 2 AND chain_seq = $TSEQ")
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -q -c "ALTER TABLE audit_logs DISABLE TRIGGER audit_logs_immutable" \
	-c "UPDATE audit_logs SET details = jsonb_set(details, '{meaning}', '\"approved\"') WHERE org_id = 2 AND chain_seq = $TSEQ" \
	-c "ALTER TABLE audit_logs ENABLE TRIGGER audit_logs_immutable"
check "a record altered directly in the database: verify names it" "200 False $TSEQ hash_mismatch" \
	"$(api POST /compliance/audit/verify) $(json '["result"]["ok"]') $(json '["result"]["broken"]["seq"]') $(json '["result"]["broken"]["kind"]')"
OPENEDGE_TOKEN=$TOKEN OPENEDGE_ORG_ID=2 "$WORK/cli" compliance verify > "$WORK/cli-verify.log" 2>&1
check "CLI: openedge compliance verify exits 3" 3 "$?"
check "the anchor kept outside still matches (the altered record is older than nothing it covers)" "200 True" \
	"$(api POST /compliance/audit/verify "{\"anchor\":$(python3 -c "import json; print(json.dumps(json.load(open('$WORK/anchor.json'))))")}") $(json '["anchor"]["signature_valid"]')"
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -q -c "ALTER TABLE audit_logs DISABLE TRIGGER audit_logs_immutable" \
	-c "UPDATE audit_logs SET details = jsonb_set(details, '{meaning}', to_jsonb('$TMEANING'::text)) WHERE org_id = 2 AND chain_seq = $TSEQ" \
	-c "ALTER TABLE audit_logs ENABLE TRIGGER audit_logs_immutable"
check "restored, the chain verifies again" True "$(api POST /compliance/audit/verify > /dev/null; json '["result"]["ok"]')"

# ── HACCP: a cold room above its limit ──────────────────────────────────
api POST /tags '{"gateway_id":1,"code":"40151","alias":"cella_frigo","data_type":"INT","historize":true}' > /dev/null
T_COLD=$(json '["id"]')
pub -t sys/command/reload/1 -m '{}'
sleep 3
write "$T_COLD" 3 > /dev/null
wait_for 20 cur_is "$T_COLD" 3
check "a CCP on the cold room: at most 4 °C, recorded every minute, a deviation after 2 s out" 201 \
	"$(api POST /haccp/ccps "{\"name\":\"Cella frigo 1\",\"kind\":\"cold_room\",\"tag_id\":$T_COLD,\"limit_max\":4,\"unit\":\"°C\",\"interval_minutes\":1,\"deviation_delay_s\":2,\"enabled\":true}")"
CCP=$(json '["id"]')
haccp_state() { api GET /haccp/status > /dev/null; python3 -c "import json; d=json.load(open('$WORK/last.json')); print(next(p['state'] for p in d['points'] if p['ccp']['id']==$CCP))"; }
is_state() { [ "$(haccp_state)" = "$1" ] && echo 1; }
wait_for 20 is_state within
check "the first monitoring record, within the limit" within "$(haccp_state)"
write "$T_COLD" 9 > /dev/null
wait_for 30 is_state deviation
check "9 °C: a deviation, a corrective action required" "deviation 1" "$(haccp_state) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))['actions_required']))")"
DEV=$(python3 -c "import json; print(json.load(open('$WORK/last.json'))['actions_required'][0]['id'])")
check "the deviation is an ISA-18.2 alarm on the cold room's tag" "1 critical" \
	"$(psqlq "SELECT count(*), max(severity) FROM alarm_events WHERE tag_id = $T_COLD AND alarm_type = 'haccp_ccp'" | tr '|' ' ')"
check "the corrective action needs a signature (esignature on)" "428 signature_required" \
	"$(api POST "/haccp/deviations/$DEV/corrective-action" '{"action_taken":"Porta della cella chiusa, prodotto spostato in cella 2","product_disposition":"held","disposition_note":"in attesa di analisi"}') $(json '["code"]')"
check "recorded with the administrator's signature" "201 action_recorded" \
	"$(api POST "/haccp/deviations/$DEV/corrective-action" "{\"action_taken\":\"Porta della cella chiusa, prodotto spostato in cella 2\",\"product_disposition\":\"held\",\"disposition_note\":\"in attesa di analisi\",\"signature\":$(sig "$ADMIN_PASS" '' performed)}") $(json '["deviation"]["status"]')"
write "$T_COLD" 3 > /dev/null
dev_closed() { api GET "/haccp/deviations/$DEV" > /dev/null; [ "$(json '["status"]')" = closed ] && echo 1; }
wait_for 30 dev_closed
check "back at 3 °C: the deviation is closed, its alarm cleared" "closed 1" \
	"$(json '["status"]') $(psqlq "SELECT count(*) FROM alarm_events WHERE tag_id = $T_COLD AND alarm_type = 'haccp_ccp' AND clear_time IS NOT NULL")"
check "a manual reading out of the limit opens a deviation at once" "201 False manual" \
	"$(api POST "/haccp/ccps/$CCP/readings" '{"value":6.5,"note":"sonda portatile"}') $(json '["record"]["within"]') $(json '["deviation"]["source"]')"
check "the HACCP log as a PDF (report engine): the point, the excursion, the action, the signer" "True True True True" \
	"$(curl -s -o "$WORK/haccp.pdf" -w '' -X POST "$API/reports/preview" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2' \
		-H 'Content-Type: application/json' -d '{"definition":{"title":"Registro HACCP","language":"it","orientation":"landscape","sections":[{"type":"haccp_log","title":"Registro HACCP"}]},"period":{"kind":"custom","from":"'"$(date -u -d '-1 day' +%Y-%m-%dT%H:%M:%SZ)"'","to":"'"$(date -u -d '+5 min' +%Y-%m-%dT%H:%M:%SZ)"'"},"format":"pdf"}'
	"$BACNET_PY" -c "
import pypdf; t = ' '.join(p.extract_text() for p in pypdf.PdfReader('$WORK/haccp.pdf').pages)
print('Cella frigo 1' in t, 'NON CONFORME' in t, 'Porta della cella chiusa' in t, 'performed' in t)")"

# ── Retention with a legal hold ─────────────────────────────────────────
api POST /tags '{"gateway_id":1,"code":"40161","alias":"storico_gxp","data_type":"INT","historize":false}' > /dev/null
T_OLD=$(json '["id"]')
psqlq "INSERT INTO tag_history (time, tag_id, value) SELECT now() - make_interval(days => d), $T_OLD, d FROM generate_series(0, 49) d" > /dev/null
check "a tag group" 201 "$(api POST /compliance/retention/tag-groups "{\"name\":\"GxP\",\"tag_ids\":[$T_OLD]}")"
GRP=$(json '["id"]')
HFROM=$(python3 -c "import datetime as d; print((d.datetime.now(d.timezone.utc) - d.timedelta(days=45.5)).isoformat())")
HTO=$(python3 -c "import datetime as d; print((d.datetime.now(d.timezone.utc) - d.timedelta(days=39.5)).isoformat())")
check "a legal hold on six of its days" 201 \
	"$(api POST /compliance/retention/holds "{\"name\":\"Ispezione AIFA\",\"data_class\":\"history\",\"tag_ids\":[$T_OLD],\"from\":\"$HFROM\",\"to\":\"$HTO\",\"reason\":\"accettazione\"}")"
HOLD=$(json '["id"]')
check "a history policy: 30 days" 201 \
	"$(api POST /compliance/retention/policies "{\"name\":\"Storico GxP 30 giorni\",\"data_class\":\"history\",\"tag_group_id\":$GRP,\"retain_days\":30,\"enabled\":true}")"
POL=$(json '["id"]')
check "run: 20 rows older than 30 days, 6 held, 14 archived and deleted" "200 14 14" \
	"$(api POST "/compliance/retention/policies/$POL/run") $(json '["archived"]') $(json '["deleted"]')"
ARC=$(json '["archive_id"]')
check "what is left: the 30 recent days and the 6 held" 36 "$(psqlq "SELECT count(*) FROM tag_history WHERE tag_id = $T_OLD")"
check "the archive verifies on the server" "True True 14" \
	"$(api GET "/compliance/retention/archives/$ARC/verify" > /dev/null; json '["ok"]') $(json '["signature_valid"]') $(json '["rows"]')"
curl -s -o "$WORK/archive.zip" "$API/compliance/retention/archives/$ARC/download" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2'
check "and on its own: the manifest's signature and every checksum" "True 14" \
	"$("$BACNET_PY" -c "
import base64, hashlib, json, zipfile
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey
z = zipfile.ZipFile('$WORK/archive.zip'); m = z.read('manifest.json'); man = json.loads(m)
Ed25519PublicKey.from_public_bytes(base64.b64decode(man['public_key'])).verify(base64.b64decode(z.read('manifest.sig').strip()), m)
ok = all(hashlib.sha256(z.read('records/' + f['name'])).hexdigest() == f['sha256'] for f in man['files'])
rows = sum(len(z.read('records/' + f['name']).splitlines()) for f in man['files'])
print(ok, rows)" 2>&1)"
check "a retention run is audited" 1 "$(psqlq "SELECT count(*) FROM audit_logs WHERE org_id = 2 AND action = 'retention.run' AND (details->>'policy_id')::int = $POL")"

# ── Validation pack ─────────────────────────────────────────────────────
curl -s -o "$WORK/iq-oq.pdf" "$API/compliance/validation-pack?format=pdf" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2'
check "the IQ/OQ pack: a template, the matrix, the tests, the configuration" "True True True True" \
	"$("$BACNET_PY" -c "
import pypdf; t = ' '.join(p.extract_text() for p in pypdf.PdfReader('$WORK/iq-oq.pdf').pages)
print('NOT A CERTIFICATION' in t, '11.10(e)' in t, 'OQ-07' in t, 'Cella frigo 1' in t)")"

# ── Modules off, another organization ───────────────────────────────────
check "the global admin switches the Compliance pack off for the rival" "200 ['data_integrity', 'esignature', 'haccp']" \
	"$(api PUT "/organizations/$RIVAL/modules" '{"disable":["data_integrity","haccp"]}') $(json '["disabled"][-3:]')"
check "rival, modules off: audit trail, signatures, retention, HACCP refused" "403 403 403 403 module_disabled" \
	"$(rapi GET /compliance/audit/records) $(rapi GET /compliance/signatures) $(rapi GET /compliance/retention/policies) $(rapi GET /haccp/status) $(json '["code"]')"
OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL "$WORK/cli" compliance verify > "$WORK/cli-cmp-off.log" 2>&1
check "CLI: openedge compliance says the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/cli-cmp-off.log")"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_haccp_status","arguments":{}}}' \
	| OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-cmp-off.out" 2> /dev/null
check "MCP: get_haccp_status says the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/mcp-cmp-off.out")"
check "switched back on" 200 "$(api PUT "/organizations/$RIVAL/modules" '{"enable":["esignature","haccp"]}')"
check "rival: none of our signatures, our signature, CCP, deviation, archive not found" "200 0 404 404 404 404" \
	"$(rapi GET /compliance/signatures) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))") $(rapi GET "/compliance/signatures/$SIG_ID") $(rapi GET "/haccp/ccps/$CCP") $(rapi GET "/haccp/deviations/$DEV") $(rapi GET "/compliance/retention/archives/$ARC/download")"
check "rival: its trail has none of our records, its chain is its own" "200 0" \
	"$(rapi GET '/compliance/audit/records?action=esign.sign') $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
check "rival: cannot put our tag in a CCP, a hold or a GxP setting" "400 400 400" \
	"$(rapi POST /haccp/ccps "{\"name\":\"spia\",\"tag_id\":$T_COLD,\"limit_max\":4}") $(rapi POST /compliance/retention/holds "{\"name\":\"spia\",\"data_class\":\"history\",\"tag_ids\":[$T_COLD]}") $(rapi PUT /compliance/signature-actions/tag.write "{\"required\":true,\"tag_ids\":[$T_COLD]}")"
check "rival: asking for our organization by header is refused" 403 \
	"$(curl -s -o /dev/null -w '%{http_code}' "$API/compliance/audit/records" -H "Authorization: Bearer $RTOKEN" -H 'X-Organization-ID: 2')"
check "rival: the chain of each organization verifies" "True True" \
	"$(rapi POST /compliance/audit/verify > /dev/null; json '["result"]["ok"]') $(api POST /compliance/audit/verify > /dev/null; json '["result"]["ok"]')"
api PUT /compliance/signature-actions/recipe.load '{"required":false}' > /dev/null
