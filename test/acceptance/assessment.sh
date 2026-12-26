# OT security assessments (docs/modules/ASSESSMENT.md), read by run.sh after the
# batch section: its helpers (api, aapi, rapi, check, json, psqlq, wait_for,
# sig…), the acceptance organization (2) with its operator, the rival and
# the Compliance pack on (esignature: the sign-off is signed).
#
# A consultant with the assessor role and no organization of its own is
# assigned to the acceptance organization: it works there through the
# assessment routes only, nowhere else, and not in the rival. It creates a
# NIS2 + IEC 62443-3-3 + quick check assessment with two zones at SL 2 and
# SL 3, answers in bulk from a CSV through the CLI and per zone through the
# MCP server, attaches a photo (its SHA-256 kept; HTML refused; an upload
# retried with its client id stored once). The customer's operator reads
# and comments but does not answer. Figures: compliance, SL-A per FR, gaps
# by risk. Submitted, the answers stop; the sign-off asks for an electronic
# signature (428), never from the MCP server, and freezes the assessment:
# its snapshot's hash is in the audit trail, whose chain still verifies,
# and nothing of it changes. The technical and executive PDFs carry the
# expected sections, in Italian and English; the CSV, Excel and JSON
# exports. A re-assessment carries the answers over, an improved answer
# shows in its delta, its snapshot chains to the first; a snapshot changed
# behind the database's back is found. Gaps become remediation actions the
# operator closes. Another organization reaches none of it; switched off,
# the module answers 403 (CLI too).

echo "== Sicurezza OT: NIS2 / IEC 62443 assessments"
psqlq() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "$1"; }
CONS_PASS='Consulente-Pass-2026!'
capi() { # as the consultant (assessor role, no organization), in organization 2
	curl -s -o "$WORK/last.json" -w '%{http_code}' -X "$1" "$API$2" -H "Authorization: Bearer $CONS_TOKEN" \
		-H 'Content-Type: application/json' -H "X-Organization-ID: ${ORG:-2}" ${3:+-d "$3"}
}
pdfhas() { # pdfhas FILE WORD…: the words the PDF's text lacks (empty when it has them all)
	"$BACNET_PY" -c "
import sys, pypdf
t = ' '.join(p.extract_text() for p in pypdf.PdfReader(sys.argv[1]).pages)
print(' '.join(w for w in sys.argv[2:] if w not in t))" "$@" 2> /dev/null
}

check "the catalog: the Sicurezza OT pack with its assessment module" "ot_security ['/api/assessments']" \
	"$(api GET /modules/catalog > /dev/null; python3 -c "
import json; m = {x['key']: x for x in json.load(open('$WORK/last.json'))['modules']}
print(m['assessment']['pack'], m['assessment']['api_prefixes'])")"
check "four catalogs, versioned, with what they mark uncertain" "acn_base:116 iec62443_3_3:100 nis2:39 quickcheck:30 True" \
	"$(api GET /assessments/frameworks > /dev/null; python3 -c "
import json; d = json.load(open('$WORK/last.json'))
print(' '.join(f\"{f['key']}:{f['questions']}\" for f in d), all(f['version'] for f in d) and d[2]['uncertain'] > 0)")"

# ── The consultant: assessor role, no organization of its own ──────────
check "a user with the assessor role and no organization" 201 \
	"$(api POST /users "{\"username\":\"consulente\",\"password\":\"$CONS_PASS\",\"role\":\"assessor\",\"full_name\":\"Marco Consulente\"}")"
CONS_ID=$(psqlq "SELECT id FROM users WHERE username = 'consulente'")
CONS_TOKEN=$(curl -s -X POST "$API/auth/login" -H 'Content-Type: application/json' \
	-d "{\"username\":\"consulente\",\"password\":\"$CONS_PASS\"}" | python3 -c 'import sys,json; print(json.load(sys.stdin)["token"])')
check "not assigned yet: organization 2's assessments refused" 403 "$(capi GET /assessments)"
check "an organization's administrator cannot assign another organization's user" 404 \
	"$(rapi POST /assessments/assignments "{\"user_id\":$CONS_ID}")"
check "the global administrator assigns the consultant to organization 2" 201 "$(api POST /assessments/assignments "{\"user_id\":$CONS_ID}")"
check "now it reads them, and is a writer there" "200 True" \
	"$(capi GET /assessments) $(capi GET /assessments/me > /dev/null; json '["writer"]')"
check "the assignment works on the assessment routes only: tags and the dashboard of organization 2 refused" "403 403" \
	"$(capi GET /tags) $(capi GET /dashboard/overview)"
check "and not in the rival, where it is not assigned" 403 "$(ORG=$RIVAL capi GET /assessments)"

# ── Create ───────────────────────────────────────────────────────────────
check "the operator of the customer cannot create one" 403 \
	"$(aapi POST /assessments '{"title":"x","frameworks":["quickcheck"]}')"
check "the consultant creates NIS2 + IEC 62443-3-3 + quick check with two zones" 201 \
	"$(capi POST /assessments '{"title":"Assessment NIS2 Acceptance","frameworks":["nis2","iec62443_3_3","quickcheck"],"language":"it",
		"zones":[{"name":"Cella robot","sl_target":2},{"name":"Rete di controllo","sl_target":3}],
		"scope":{"site_ids":[1],"lines":["Linea 1"],"description":"Stabilimento di prova"}}')"
ASM=$(json '["id"]')
ZR=$(json '["zones"][0]["id"]')
check "numbered, two zones, three frameworks, the consultant as lead" "VA- 2 3 Marco Consulente" \
	"$(python3 -c "import json; a = json.load(open('$WORK/last.json')); print(a['number'][:3], len(a['zones']), len(a['frameworks']), a['lead'])")"
check "applicable questions: NIS2 39 + quick check 30 + IEC per zone up to its SL-T" True \
	"$(capi GET "/assessments/$ASM/score" > /dev/null; python3 -c "
import json; s = json.load(open('$WORK/last.json'))
z = s['frameworks'][1]['zones']
print(s['overall']['applicable'] == 39 + 30 + z[0]['applicable'] + z[1]['applicable'] and 0 < z[0]['applicable'] < z[1]['applicable'])")"

# ── Answers: CSV through the CLI, per zone through MCP ───────────────────
{ echo 'framework;question_id;zone;value;maturity;notes'; printf '%s\n' \
	'nis2;NIS2-GOV-01;;no;;Nessuna delibera del CdA' 'nis2;NIS2-GOV-02;;;2;' 'nis2;NIS2-A-01;;partial;;' 'nis2;NIS2-B-01;;yes;;' \
	'nis2;NIS2-C-01;;no;;Backup PLC su chiavetta' 'nis2;NIS2-S-01;;na;;' 'quickcheck;QC-08;;no;;rete piatta' 'quickcheck;QC-11;;yes;;'; } \
	> "$WORK/asm-answers.csv"
OPENEDGE_TOKEN=$CONS_TOKEN OPENEDGE_ORG_ID=2 "$WORK/cli" assessment answer "$ASM" -f "$WORK/asm-answers.csv" > "$WORK/asm-cli.log" 2>&1
check "CLI: eight answers from a CSV" 8 "$(python3 -c "import json; print(len(json.load(open('$WORK/asm-cli.log'))['saved']))" 2> /dev/null)"
MCP_ANSWERS=$(python3 -c "import json; print(json.dumps({'jsonrpc': '2.0', 'id': 2, 'method': 'tools/call', 'params': {'name': 'answer_assessment_questions',
	'arguments': {'assessment_id': $ASM, 'answers': [
		{'framework': 'iec62443_3_3', 'question_id': 'SR1.1', 'zone': 'Cella robot', 'value': 'yes'},
		{'framework': 'iec62443_3_3', 'question_id': 'SR5.1', 'zone': 'Rete di controllo', 'value': 'partial', 'notes': 'VLAN ma nessun firewall',
		 'signature': {'password': 'x'}},
		{'framework': 'iec62443_3_3', 'question_id': 'SR5.2', 'zone': 'Rete di controllo', 'value': 'no'}]}}}))")
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	"$MCP_ANSWERS" '{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}' \
	| OPENEDGE_TOKEN=$CONS_TOKEN OPENEDGE_ORG_ID=2 timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-asm.out" 2> "$WORK/mcp-asm.log"
check "MCP: three answers per zone by the zone's name" 3 "$(psqlq "SELECT count(*) FROM assessment_answers WHERE assessment_id = $ASM AND framework = 'iec62443_3_3'")"
check "MCP: the nine assessment tools, none of them signs" "9 0" "$(python3 -c "
import json, re
raw = open('$WORK/mcp-asm.out').read()
for at in [x.start() for x in re.finditer(r'\{\"jsonrpc\"', raw)]:
    m = json.JSONDecoder().raw_decode(raw[at:])[0]
    if m.get('id') == 3:
        names = [t['name'] for t in m['result']['tools']]
        a = [n for n in names if 'assessment' in n or 'remediation' in n]
        print(len(a), len([n for n in a if n.startswith('sign') or n.startswith('approve') or 'freeze' in n]))" 2> /dev/null)"
check "an answer above the zone's SL-T refused" 400 \
	"$(capi PUT "/assessments/$ASM/answers" "{\"answers\":[{\"framework\":\"iec62443_3_3\",\"question_id\":\"SR1.1-RE2\",\"zone_id\":$ZR,\"value\":\"yes\"}]}")"
check "the customer's operator reads the assessment but does not answer" "200 403" \
	"$(aapi GET "/assessments/$ASM") $(aapi PUT "/assessments/$ASM/answers" '{"answers":[{"framework":"nis2","question_id":"NIS2-B-01","value":"no"}]}')"
check "the operator comments (a reply for the consultant)" 201 \
	"$(aapi POST "/assessments/$ASM/comments" '{"framework":"nis2","question_id":"NIS2-GOV-01","zone_id":0,"body":"Il CdA approva a marzo"}')"

# ── Evidence ─────────────────────────────────────────────────────────────
python3 -c "import sys; sys.stdout.buffer.write(b'\x89PNG\r\n\x1a\n' + bytes(range(256)) * 4)" > "$WORK/armadio.png"
printf '<html><script>alert(1)</script></html>' > "$WORK/x.html"
up() { # up FILE CLIENT-ID [TOKEN]
	curl -s -o "$WORK/last.json" -w '%{http_code}' -X POST "$API/assessments/$ASM/evidence" -H "Authorization: Bearer ${3:-$CONS_TOKEN}" \
		-H 'X-Organization-ID: 2' -F "file=@$1" -F framework=nis2 -F question_id=NIS2-C-01 -F zone_id=0 -F "client_id=$2"
}
check "a photo of the cabinet on NIS2-C-01, its SHA-256 kept" "201 $(sha256sum "$WORK/armadio.png" | cut -d' ' -f1)" \
	"$(up "$WORK/armadio.png" tablet-1) $(json '["sha256"]')"
EV=$(json '["id"]')
check "the offline queue's retry (same client id) stores it once" "201 $EV 1" \
	"$(up "$WORK/armadio.png" tablet-1) $(json '["id"]') $(psqlq "SELECT count(*) FROM assessment_evidence WHERE assessment_id = $ASM")"
check "HTML refused" 400 "$(up "$WORK/x.html" tablet-2)"
check "the operator does not upload" 403 "$(up "$WORK/armadio.png" op-1 "$USER_TOKEN")"
check "served as an attachment, never sniffed" "image/png nosniff" \
	"$(curl -s -D - -o /dev/null "$API/assessments/$ASM/evidence/$EV" -H "Authorization: Bearer $CONS_TOKEN" -H 'X-Organization-ID: 2' \
		| tr -d '\r' | awk -F': ' 'tolower($1)=="content-type"{c=$2} tolower($1)=="x-content-type-options"{n=$2} END{print c, n}')"

# ── Figures ──────────────────────────────────────────────────────────────
check "gaps by risk: no on a weight-5 question first; partial and maturity counted" "NIS2-GOV-01 5 high 7" \
	"$(capi GET "/assessments/$ASM/gaps" > /dev/null; python3 -c "
import json; g = json.load(open('$WORK/last.json'))['gaps']
print(g[0]['question_id'], g[0]['risk'], g[0]['level'], len(g))")"
check "compliance of NIS2: Σ weight×score / Σ weight over its answered questions" "True" \
	"$(capi GET "/assessments/$ASM/score" > /dev/null; python3 -c "
import json; s = json.load(open('$WORK/last.json'))
n = s['frameworks'][0]
# GOV-01 no w5, GOV-02 maturity 2/5 w4, A-01 partial w4, B-01 yes w5, C-01 no w5 (S-01 n/a)
exp = round(100 * (0 + 4 * 0.4 + 4 * 0.5 + 5 * 1 + 0) / (5 + 4 + 4 + 5 + 5), 1)
print(n['compliance'] == exp)")"
check "SL-A per FR: FR1 of the robot cell reached SL 0 (only SR 1.1 answered), FR5 of the control network 0" "0 0" \
	"$(python3 -c "
import json; s = json.load(open('$WORK/last.json'))
z = s['frameworks'][1]['zones']
fr = lambda zone, k: [f for f in zone['frs'] if f['fr'] == k][0]['sl_achieved']
print(fr(z[0], 'FR1'), fr(z[1], 'FR5'))")"

# ── Review, sign-off, freeze ─────────────────────────────────────────────
check "sent to review" "200 review" "$(capi POST "/assessments/$ASM/submit") $(json '["status"]')"
check "under review the answers stop" 409 "$(capi PUT "/assessments/$ASM/answers" '{"answers":[{"framework":"nis2","question_id":"NIS2-B-01","value":"no"}]}')"
check "the sign-off asks for an electronic signature (Compliance pack on)" "428 signature_required assessment.approve" \
	"$(capi POST "/assessments/$ASM/freeze" '{"note":"ok"}') $(json '["code"]') $(json '["action"]')"
check "never from the MCP server, whatever it carries" 403 \
	"$(curl -s -o "$WORK/last.json" -w '%{http_code}' -X POST "$API/assessments/$ASM/freeze" -H "Authorization: Bearer $CONS_TOKEN" \
		-H 'X-Organization-ID: 2' -H 'X-OpenEdge-Client: mcp' -H 'Content-Type: application/json' \
		-d "{\"signature\":{\"password\":\"$CONS_PASS\",\"meaning\":\"approved\"}}")"
check "a wrong password refused" 403 "$(capi POST "/assessments/$ASM/freeze" '{"signature":{"password":"sbagliata","meaning":"approved"}}')"
check "signed with the password: frozen, with its snapshot's hash" "200 frozen signature 64" \
	"$(capi POST "/assessments/$ASM/freeze" "{\"note\":\"Approvato con il cliente\",\"signature\":{\"password\":\"$CONS_PASS\",\"meaning\":\"approved\",\"reason\":\"chiusura assessment\"}}") \
$(json '["status"]') $(json '["approval"]["kind"]') $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))['snapshot_hash']))")"
H1=$(json '["snapshot_hash"]')
audited "org_id = 2 AND action = 'assessment.freeze' AND details->>'hash' = '$H1'"
check "the audit trail carries the snapshot's hash in its own chain" "1 True" \
	"$(psqlq "SELECT count(*) FROM audit_logs WHERE org_id = 2 AND action = 'assessment.freeze' AND details->>'hash' = '$H1' AND hash IS NOT NULL") \
$(api POST /compliance/audit/verify > /dev/null; json '["result"]["ok"]')"
check "the signature is in the signatures, on the assessment record" "1" \
	"$(psqlq "SELECT count(*) FROM esign_signatures WHERE org_id = 2 AND action = 'assessment.approve' AND record_id = '$ASM'")"
check "nothing of a frozen assessment changes: API and database" "409 409 1" \
	"$(capi PUT "/assessments/$ASM/answers" '{"answers":[{"framework":"nis2","question_id":"NIS2-B-01","value":"no"}]}') \
$(up "$WORK/armadio.png" tablet-9) $(psqlq "UPDATE assessment_answers SET value = 'yes' WHERE assessment_id = $ASM" 2>&1 | grep -c 'is frozen')"
check "a frozen assessment is not deleted" 409 "$(api DELETE "/assessments/$ASM")"

# ── Reports and exports ──────────────────────────────────────────────────
curl -s -o "$WORK/asm-tech-it.pdf" "$API/assessments/$ASM/report.pdf?kind=technical&lang=it" -H "Authorization: Bearer $CONS_TOKEN" -H 'X-Organization-ID: 2'
curl -s -o "$WORK/asm-exec-en.pdf" "$API/assessments/$ASM/report.pdf?kind=executive&lang=en" -H "Authorization: Bearer $CONS_TOKEN" -H 'X-Organization-ID: 2'
check "technical PDF (it): cover, scope, method, scores, SL, gaps, roadmap, annexes" "" \
	"$(pdfhas "$WORK/asm-tech-it.pdf" Acceptance Perimetro Metodo Sintesi 'Punteggi per dominio' 'Livelli di sicurezza' 'Carenze per rischio' 'Piano di rientro' \
		'Allegato: tutte le risposte' 'Allegato: evidenze' armadio.png "${H1:0:16}" NIS2-GOV-01 delibera Cella)"
check "executive PDF (en): summary, security levels, gaps, roadmap, limits, signature" "" \
	"$(pdfhas "$WORK/asm-exec-en.pdf" 'executive summary' 'Scope and method' Summary 'Security levels' 'Gaps by risk' 'Remediation roadmap' 'not legal advice' \
		'Marco Consulente')"
check "the operator downloads its results too" 200 \
	"$(curl -s -o /dev/null -w '%{http_code}' "$API/assessments/$ASM/report.pdf?kind=executive" -H "Authorization: Bearer $USER_TOKEN" -H 'X-Organization-ID: 2')"
audited "org_id = 2 AND action = 'report.generate' AND details->>'template' = 'assessment-technical'"
check "the report generation is audited with its hash" t \
	"$(psqlq "SELECT count(*) > 0 FROM audit_logs WHERE org_id = 2 AND action = 'report.generate' AND details->>'template' = 'assessment-technical'" )"
curl -s -o "$WORK/asm-gaps.csv" "$API/assessments/$ASM/export.csv?what=gaps" -H "Authorization: Bearer $CONS_TOKEN" -H 'X-Organization-ID: 2'
curl -s -o "$WORK/asm.xlsx" "$API/assessments/$ASM/export.xlsx" -H "Authorization: Bearer $CONS_TOKEN" -H 'X-Organization-ID: 2'
curl -s -o "$WORK/asm.json" "$API/assessments/$ASM/export.json?lang=en" -H "Authorization: Bearer $CONS_TOKEN" -H 'X-Organization-ID: 2'
check "CSV of the gaps: a header and one line per gap" 8 "$(grep -c '' "$WORK/asm-gaps.csv")"
check "Excel: the summary, domains, SL, gaps, answers, evidence and actions sheets" "Sintesi Domini SL Carenze Risposte Evidenze Azioni" \
	"$(python3 -c "
import zipfile, re
x = zipfile.ZipFile('$WORK/asm.xlsx').read('xl/workbook.xml').decode()
print(' '.join(re.findall(r'<sheet name=\"([^\"]+)\"', x)))")"
check "JSON for the document templates: questions, scores, snapshot" "True True True" \
	"$(python3 -c "
import json; x = json.load(open('$WORK/asm.json'))
print(len(x['questions']) > 100, x['snapshot']['hash'] == '$H1', x['executive_summary'].startswith('Overall compliance'))")"

# ── Re-assessment and its delta ──────────────────────────────────────────
check "a re-assessment carries the answers over" "201 $ASM True" \
	"$(capi POST "/assessments/$ASM/reassess") $(json '["previous_id"]') $(python3 -c "import json; print(json.load(open('$WORK/last.json'))['summary']['answered'] > 0)")"
ASM2=$(json '["id"]')
check "the board approved the measures: an improved answer" 200 \
	"$(capi PUT "/assessments/$ASM2/answers" '{"answers":[{"framework":"nis2","question_id":"NIS2-GOV-01","value":"yes"}]}')"
check "its delta: one answer improved, compliance up, a gap less" "1 NIS2-GOV-01 True 7 6" \
	"$(capi GET "/assessments/$ASM2/delta" > /dev/null; python3 -c "
import json; d = json.load(open('$WORK/last.json'))
print(len(d['improved']), d['improved'][0]['question_id'], d['change'] > 0, d['gaps_before'], d['gaps_after'])")"
capi POST "/assessments/$ASM2/submit" > /dev/null
check "signed off, its snapshot chains to the first" "200 $H1" \
	"$(capi POST "/assessments/$ASM2/freeze" "{\"signature\":{\"password\":\"$CONS_PASS\",\"meaning\":\"approved\"}}") \
$(capi GET "/assessments/$ASM2/snapshot" > /dev/null; json '["prev_hash"]')"
check "the chain of the organization's snapshots verifies" "True 2" \
	"$(capi GET /assessments/snapshots/verify > /dev/null; json '["valid"]') $(json '["snapshots"]')"
ORIG=$(psqlq "SELECT content FROM assessment_snapshots WHERE assessment_id = $ASM")
psqlq "ALTER TABLE assessment_snapshots DISABLE TRIGGER assessment_snapshots_append_only" > /dev/null
psqlq "UPDATE assessment_snapshots SET content = replace(content, '\"value\":\"no\"', '\"value\":\"yes\"') WHERE assessment_id = $ASM" > /dev/null
check "a snapshot changed behind the database's back is found" "False hash_mismatch" \
	"$(capi GET /assessments/snapshots/verify > /dev/null; json '["valid"]') $(json '["break"]["kind"]')"
echo "UPDATE assessment_snapshots SET content = :'c' WHERE assessment_id = $ASM;" | psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -q -v c="$ORIG" > /dev/null
psqlq "ALTER TABLE assessment_snapshots ENABLE TRIGGER assessment_snapshots_append_only" > /dev/null
check "put back, it verifies again" True "$(capi GET /assessments/snapshots/verify > /dev/null; json '["valid"]')"

# ── Remediation actions ──────────────────────────────────────────────────
OP_ID=$(psqlq "SELECT id FROM users WHERE username = 'operatore'")
check "every gap of the re-assessment becomes an action, given to the operator" "201 6 Op" \
	"$(capi POST "/assessments/$ASM2/actions" "{\"owner_id\":$OP_ID}") $(python3 -c "import json; a = json.load(open('$WORK/last.json')); print(len(a), a[0]['owner'])")"
ACT=$(json '[0]["id"]')
check "made again: the same actions, none twice" "201 6" "$(capi POST "/assessments/$ASM2/actions" '{}') $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
check "the operator closes its action but does not retitle it" "200 done 403" \
	"$(aapi PUT "/assessments/actions/$ACT" '{"status":"done","notes":"delibera approvata"}') $(json '["status"]') $(aapi PUT "/assessments/actions/$ACT" '{"title":"altro"}')"
OPENEDGE_TOKEN=$CONS_TOKEN OPENEDGE_ORG_ID=2 "$WORK/cli" assessment actions --assessment "$ASM2" > "$WORK/asm-actions.log" 2>&1
check "CLI: the actions of the re-assessment" 6 "$(python3 -c "import json; print(len(json.load(open('$WORK/asm-actions.log'))))" 2> /dev/null)"
check "dashboard: two assessments, the trend of the signed ones, the open actions" "2 2 5" \
	"$(capi GET /assessments/dashboard > /dev/null; python3 -c "
import json; o = json.load(open('$WORK/last.json'))[0]; print(o['assessments'], len(o['trend']), o['open_actions'])")"

# ── Another organization, and the module off ─────────────────────────────
check "the rival's administrator: our assessment not found, none listed, our actions not found" "404 200 0 404" \
	"$(rapi GET "/assessments/$ASM") $(rapi GET /assessments) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))") $(rapi PUT "/assessments/actions/$ACT" '{"status":"open"}')"
check "the rival naming our organization is refused" 403 \
	"$(curl -s -o /dev/null -w '%{http_code}' "$API/assessments/$ASM" -H "Authorization: Bearer $RTOKEN" -H 'X-Organization-ID: 2')"
api PUT "/organizations/$RIVAL/modules" '{"disable":["assessment"]}' > /dev/null
check "switched off for the rival: 403 module_disabled" "403 module_disabled" "$(rapi GET /assessments) $(json '["code"]')"
OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL "$WORK/cli" assessment list > "$WORK/asm-off.log" 2>&1
check "CLI: the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/asm-off.log")"
check "organization 2 keeps it" 200 "$(capi GET /assessments)"
api PUT "/organizations/$RIVAL/modules" '{"enable":["assessment"]}' > /dev/null
# An administrator of another organization assigned here is an assessor here,
# not an administrator: it answers, but does not manage the assignments.
RIVAL_ADMIN_ID=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM users WHERE username = 'rivale'")
api POST /assessments/assignments "{\"user_id\":$RIVAL_ADMIN_ID}" > /dev/null
check "the rival's administrator assigned here: a writer, but not an administrator of organization 2" "200 True 403 403" \
	"$(curl -s -o "$WORK/last.json" -w '%{http_code}' "$API/assessments/me" -H "Authorization: Bearer $RTOKEN" -H 'X-Organization-ID: 2') $(json '["writer"]') \
$(curl -s -o /dev/null -w '%{http_code}' -X POST "$API/assessments/assignments" -H "Authorization: Bearer $RTOKEN" -H 'X-Organization-ID: 2' -H 'Content-Type: application/json' -d "{\"user_id\":$RIVAL_ADMIN_ID}") \
$(curl -s -o /dev/null -w '%{http_code}' -X DELETE "$API/assessments/assignments/$CONS_ID" -H "Authorization: Bearer $RTOKEN" -H 'X-Organization-ID: 2')"
api DELETE "/assessments/assignments/$RIVAL_ADMIN_ID" > /dev/null
check "the global administrator unassigns the consultant: it is out" "204 403" \
	"$(api DELETE "/assessments/assignments/$CONS_ID") $(capi GET /assessments)"
