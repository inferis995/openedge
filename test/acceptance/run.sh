#!/usr/bin/env bash
#
# Write acceptance: a value written through every way the product offers
# (REST API, i3X, CLI, MCP, MQTT sys/write, the Unified Namespace's _set)
# reaches a PLC, and what must be refused is refused.
# Also the Unified Namespace itself (uns/{org}/…): retained state for a cold
# client, metadata, topics that stay put when a tag changes gateway, tenant
# isolation and nothing left on the old data/ topics; Sparkplug B on the
# drivers, read and commanded by an independent host (births, data, deaths,
# DCMD for Modbus and BACnet); machine state, shift and the explorer. And
# the calculated tags and rules: a value turned into a calculated one on its
# topic and in history within a second, a chain, a cycle refused, a rule
# with a duration raising an alarm, writing, notifying and calling a
# webhook, then clearing, and another organization unable to read ours
# through an expression. And the mobile app: Web Push to a stand-in push
# service that checks the VAPID token and decrypts the payload on its own
# (pushsink.py), an alarm reaching the right users only, an expired
# subscription removed, acknowledgement with a comment, favorites.
# And the alarm workflow of ISA-18.2: an escalation
# to its second level after the delay and stopped by the acknowledgement, a
# mandatory comment, shelving that expires, suppression by a machine's state,
# the KPIs of a scripted burst, and another organization unable to see or
# acknowledge our alarms. And the Utility vertical: an IEC 104 station
# (c104) and a DNP3 outstation (dnp3py) read, their events kept at their
# own time, commanded with select-before-operate, a site cut off the broker
# for 30 s losing nothing; a SunSpec inverter discovered on Modbus and the
# performance ratio of its plant, a water district's night flow alarm, the
# remote sites view, the pack switched off and another organization kept out.
# And the Energia pack (ISO 50001): a meter
# simulator's day through the namespace, the tree's balance with its
# unmetered share, F1/F2/F3 bands and costs to the cent, a baseline that
# finds a 10 % saving, the peak demand alarm raised before the quarter
# hour's average gets there, the monthly report by email, the module off for
# another organization and its meters out of its reach. And the Compliance
# pack (compliance.sh): a recipe load refused without an electronic
# signature and accepted with one (password and TOTP), the two-person rule,
# the MCP server unable to sign, the audit trail append-only and a record
# altered behind its back found by the chain verification, a HACCP cold
# room's deviation with its alarm, signed corrective action and log PDF, a
# retention run archiving then deleting outside a legal hold, the modules
# off and another organization kept out. And the OT security assessments
# (assessment.sh): an assessor assigned to one organization, an interview
# answered through the CLI and MCP, evidence, the signed sign-off that
# freezes it into the audit chain, the PDFs, a re-assessment's delta, a
# tampered snapshot found, remediation actions, other organizations out.
# And the NIS2 incidents and the SIEM export (nis2.sh): an incident from an
# alarm, its deadlines and the e-mail warning at the threshold, the drafts and
# their PDF, a submission frozen into the audit chain (never from MCP), the
# assessor's limits, a syslog TCP listener and an HTTP sink that comes back.
# And an account limited to an area (plant_scope.sh): what it sees and writes,
# and every way of naming the area next door without saying so, refused.
#
# The real core-api and the real Modbus, S7 and OPC UA drivers run as
# processes against Postgres, Redis and Mosquitto; plcsim stands in for the
# PLCs and reports what it holds, so each check reads the device, not a log.
# OPC UA runs SignAndEncrypt/Basic256Sha256 with a username login.
#
# Needs: Go, a running Postgres reachable as $PGUSER/$PGPASSWORD on
# 127.0.0.1:5432 with CREATEDB, redis-server, mosquitto (with the dynamic-security plugin), mosquitto_ctrl, mosquitto_pub,
# curl and python3, and a Python with bacpypes3, xknx, pyMeterBus,
# pysparkplug, pysnmp, cpppo, pycryptodome, c104 and dnp3py as $OPENEDGE_BACNET_PYTHON
# (see .github/workflows/ci.yml for the versions) for the BACnet, KNX,
# M-Bus, SNMP, EtherNet/IP and wireless M-Bus devices and the Sparkplug B
# host. No Docker. Ports used: 1883
# (MQTT), 6379 (Redis), 18081 (core-api), 15020/11020/14840/18099 (plcsim),
# UDP 47808/47809 and 18097 (BACnet device and driver), 18093 (the web
# server the rules' webhook and Slack notification post to), 18094 (the
# stand-in push service; its Python also needs http_ece and cryptography),
# UDP 16161 and 11162 and TCP 18091 (SNMP agent, traps, its control), TCP
# 44818 (EtherNet/IP controller), 18092 (the wireless M-Bus stick's control),
# 12404 and 18089 (IEC 104 station, its control), 20001 and 18088 (DNP3
# outstation, its control), 15502 and 18086 (SunSpec device, its control),
# 18885 and 18087 (the relay that cuts a site off the broker, its control),
# 18084 (the SAP Gateway stand-in, sapmock.py) and 18082 (a second core-api
# for the MES high-availability check), 18071 and 18072 (the SIEM syslog
# listener and HTTP sink, siemsink.py). The webhook sink, the SAP mock and the
# SIEM receivers are
# allowed by address and port (OPENEDGE_OUTBOUND_ALLOW): the outbound policy
# refuses loopback otherwise.
#
#   PGUSER=test PGPASSWORD=test test/acceptance/run.sh
#
# Exit status: 0 when every check passes.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
WORK=${WORK:-$(mktemp -d)}
PGUSER=${PGUSER:-test}
PGPASSWORD=${PGPASSWORD:-test}
export PGPASSWORD
DB=openedge_acceptance
API=http://127.0.0.1:18081/api
ADMIN_PASS='Acceptance-Pass-2026!'
PASS=0
FAIL=0
PIDS=()

cleanup() {
	for p in "${PIDS[@]}"; do kill "$p" 2>/dev/null; done
	[ -n "${MOSQ_PID:-}" ] && kill "$MOSQ_PID" 2>/dev/null
	redis-cli -p 6379 shutdown nosave >/dev/null 2>&1
}
trap cleanup EXIT

check() { # check "description" expected actual
	if [ "$2" == "$3" ]; then
		printf '  PASS  %s\n' "$1"
		PASS=$((PASS + 1))
	else
		printf '  FAIL  %s: expected %s, got %s\n' "$1" "$2" "$3"
		FAIL=$((FAIL + 1))
	fi
}
state() { curl -s http://127.0.0.1:18099/state | python3 -c "import sys,json; s=json.load(sys.stdin); print($1)"; }
now_ms() { python3 -c 'import time; print(int(time.time()*1000))'; }
api() { # api METHOD PATH [BODY] -> prints HTTP status
	curl -s -o "$WORK/last.json" -w '%{http_code}' -X "$1" "$API$2" -H "Authorization: Bearer $TOKEN" \
		-H 'Content-Type: application/json' -H 'X-Organization-ID: 2' ${3:+-d "$3"}
}
json() { python3 -c "import sys,json; print(json.load(open('$WORK/last.json'))$1)"; }
# The API answers before its audit record is stored: wait for it (5 s at most)
# before a check that reads it.
audited() { # audited "condition on audit_logs"
	for _ in $(seq 20); do
		[ "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT EXISTS (SELECT 1 FROM audit_logs WHERE $1)")" = t ] && return 0
		sleep 0.25
	done
	return 0
}
write() { api POST "/tags/$1/write" "{\"value\":$2}"; }
# A REAL tag is a straight line between two values, unless its settings say
# that a value holds until the next one: what is worked out by hand below.
stairs() { api PUT /history/storage "{\"tag_ids\":[$(IFS=,; echo "$*")],\"trend_line\":\"step\"}"; } # stairs TAG...

# A leftover run on these ports would answer instead of this one.
for port in 1883 6379 18081 15020 11020 14840 18099 18097 18096 18095 10001 18883 18093 18094 18025 18091 18092 44818 \
	12404 18089 20001 18088 15502 18086 18885 18087 18085 18084 18082; do
	if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
		echo "port $port is already in use: stop the previous run first" >&2
		exit 2
	fi
done

echo "== build (in $WORK)"
cd "$ROOT"
BACNET_PY=${OPENEDGE_BACNET_PYTHON:-python3}
if ! "$BACNET_PY" -c 'import bacpypes3, xknx, meterbus, pypdf, pysparkplug, paho.mqtt, http_ece, cryptography, pysnmp, cpppo, Crypto.Cipher, c104, dnp3.outstation' 2> /dev/null; then
	echo "no bacpypes3, xknx, pyMeterBus, pypdf, pysparkplug, http_ece, cryptography, pysnmp, cpppo, pycryptodome, c104 and dnp3py in $BACNET_PY: set OPENEDGE_BACNET_PYTHON to a Python that has them" >&2
	exit 2
fi
for p in core-api engine-historian driver-modbus driver-s7 driver-opcua driver-bacnet driver-knx driver-mbus driver-snmp driver-enip driver-wmbus driver-iec104 driver-dnp3 cli; do
	go build -o "$WORK/$p" "./services/$p" || exit 1
done
go build -o "$WORK/plcsim" ./test/acceptance/plcsim || exit 1
go build -o "$WORK/driverenv" ./test/acceptance/driverenv || exit 1

echo "== infrastructure"
psql -h 127.0.0.1 -U "$PGUSER" -d postgres -qc "DROP DATABASE IF EXISTS $DB" -c "CREATE DATABASE $DB" || exit 1
python3 -I test/acceptance/plain_schema.py migrations/*.sql > "$WORK/schema.sql"
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -q -f "$WORK/schema.sql" > "$WORK/schema.log" 2>&1
# Slack notifications go to the local web server of the rules' section.
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qc "INSERT INTO global_settings (key, value) VALUES
	('notif_slack_enabled', 'true'), ('notif_slack_webhook_url', 'http://127.0.0.1:18093/slack')
	ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value"
redis-server --port 6379 --daemonize yes --save '' > /dev/null
# The broker as in production: dynamic security, the platform role for the
# services, receiving denied unless a role allows it (mosquitto/
# docker-entrypoint.sh does the same). The drivers then log in with their
# organization's account, as driver-manager starts them with
# DRIVER_MQTT_CREDENTIALS=organization, so a topic that role does not grant
# fails the run. A copy of the binary, because a distribution's AppArmor
# profile may confine /usr/sbin/mosquitto to files under /etc/mosquitto.
MQTT_ADMIN=core-api
MQTT_ADMIN_PASS=acceptance-mqtt-admin
PLUGIN=$(find /usr -name mosquitto_dynamic_security.so 2> /dev/null | head -1)
cp "$(command -v mosquitto)" "$WORK/mosquitto-bin"
mosquitto_ctrl dynsec init "$WORK/dynsec.json" "$MQTT_ADMIN" "$MQTT_ADMIN_PASS" > /dev/null
{
	echo "listener 1883 127.0.0.1"
	echo "allow_anonymous false"
	echo "plugin $PLUGIN"
	echo "plugin_opt_config_file $WORK/dynsec.json"
	[ "$(id -u)" = 0 ] && echo "user root"
} > "$WORK/mosquitto.conf"
"$WORK/mosquitto-bin" -c "$WORK/mosquitto.conf" > "$WORK/mosquitto.log" 2>&1 &
MOSQ_PID=$!
sleep 2
ctrl() { mosquitto_ctrl -h 127.0.0.1 -p 1883 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" dynsec "$@" > /dev/null 2>&1; }
ctrl createRole openedge-platform
for acl in publishClientSend publishClientReceive subscribePattern unsubscribePattern; do
	ctrl addRoleACL openedge-platform "$acl" '#' allow 1
done
ctrl addClientRole "$MQTT_ADMIN" openedge-platform 1
ctrl setDefaultACLAccess publishClientReceive deny
pub() { mosquitto_pub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" "$@"; }
mkdir -p "$WORK/plc-certs"
"$WORK/plcsim" -cert-dir "$WORK/plc-certs" > "$WORK/plcsim.log" 2>&1 &
PIDS+=($!)

COMMON=(DB_HOST=127.0.0.1 DB_USER="$PGUSER" DB_PASSWORD="$PGPASSWORD" DB_NAME=$DB MQTT_HOST=127.0.0.1)
# The rest of a driver's environment, as driver-manager gives it: words without
# spaces, to leave unquoted.
driver_env() { env "${COMMON[@]}" ENCRYPTION_KEY=acceptance-encryption-key-32byte "$WORK/driverenv" "$1"; }
env "${COMMON[@]}" MQTT_USERNAME="$MQTT_ADMIN" MQTT_PASSWORD="$MQTT_ADMIN_PASS" REDIS_HOST=127.0.0.1 JWT_SECRET=acceptance-secret-key-minimum-32-chars-ok ENCRYPTION_KEY=acceptance-encryption-key-32byte \
	OPENEDGE_INITIAL_ADMIN_PASSWORD="$ADMIN_PASS" PORT=18081 FORECAST_ENABLED=false OPENEDGE_PUBLIC_URL=http://127.0.0.1:18081 \
	OPENEDGE_PUSH_ALLOWED_ENDPOINTS=http://127.0.0.1:18094/ OPENEDGE_ENERGY_PEAK_TICK_SECONDS=2 \
	OPENEDGE_OUTBOUND_ALLOW=127.0.0.1:18093,127.0.0.1:18084,127.0.0.1:18071,127.0.0.1:18072 OPENEDGE_NIS2_TICK=2s OPENEDGE_SIEM_TICK=500ms \
	OPENEDGE_RESOURCES_TICK=1s OPENEDGE_RESOURCES_PULL_TICK=3s OPENEDGE_FDD_SUMMARY_INTERVAL=3s \
	OPENEDGE_CMMS_PLAN_INTERVAL=3s OPENEDGE_FDD_LEARN_INTERVAL=1h \
	OPENEDGE_QUALITY_DUE_TICK=2s OPENEDGE_LABOR_TICK=1s OPENEDGE_SCHED_STATUS_TTL=0 OPENEDGE_OEE_OVERVIEW_TTL=0 \
	OPENEDGE_HACCP_TICK_SECONDS=2 OPENEDGE_AUDIT_ANCHOR_DIR="$WORK/anchors" \
	API_RATE_LIMIT_PER_MINUTE=60000 API_RATE_LIMIT_BURST=5000 "$WORK/core-api" > "$WORK/core-api.log" 2>&1 &
PIDS+=($!)
for _ in $(seq 60); do curl -sf http://127.0.0.1:18081/ready > /dev/null && break; sleep 1; done

echo "== plant"
TOKEN=$(curl -s -X POST "$API/auth/login" -H 'Content-Type: application/json' \
	-d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASS\"}" | python3 -c 'import sys,json; print(json.load(sys.stdin)["token"])')
api POST /organizations '{"name":"Acceptance"}' > /dev/null
api POST /sites '{"name":"Plant","org_id":2}' > /dev/null
api POST /areas '{"name":"Line","site_id":1}' > /dev/null
api POST /gateways '{"name":"MB","area_id":1,"driver_type":"MODBUS_TCP","scan_rate_ms":500,"enabled":true,"connection_config":{"transport":"tcp","host":"127.0.0.1","port":15020,"slave_id":1}}' > /dev/null
api POST /gateways '{"name":"S7","area_id":1,"driver_type":"S7","scan_rate_ms":500,"enabled":true,"connection_config":{"host":"127.0.0.1","port":11020,"rack":0,"slot":2}}' > /dev/null
api POST /gateways '{"name":"UA","area_id":1,"driver_type":"OPC_UA","scan_rate_ms":500,"enabled":true,"connection_config":{"endpoint":"opc.tcp://127.0.0.1:14840","security_mode":"SignAndEncrypt","security_policy":"Basic256Sha256","auth_mode":"Username","username":"operator","password":"secret"}}' > /dev/null
api POST /gateways '{"name":"LORA","area_id":1,"driver_type":"LORAWAN","scan_rate_ms":500,"enabled":true,"connection_config":{"server_type":"ttn_v3","host":"127.0.0.1","username":"plant@ttn","application_id":"plant"}}' > /dev/null
while IFS='|' read -r gw code alias dt; do
	api POST /tags "{\"gateway_id\":$gw,\"code\":\"$code\",\"alias\":\"$alias\",\"data_type\":\"$dt\",\"historize\":true}" > /dev/null
done <<'EOF'
1|40001|mb_setpoint|INT
1|40011.2|mb_bit|BOOL
1|40021|mb_dint|DINT
1|40031|mb_real|REAL
1|00001|mb_coil|BOOL
2|DB1.DBW2|s7_int|INT
2|DB1.DBD4|s7_real|REAL
2|DB1.DBD8|s7_dint|DINT
2|DB1.DBX0.3|s7_bit|BOOL
3|ns=1;s=Setpoint|ua_setpoint|DINT
3|ns=1;s=Running|ua_running|BOOL
3|ns=1;s=Flow|ua_flow|REAL
4|lora1/value|lora_tag|REAL
EOF

# The organization's MQTT login, which core-api made with the organization
# (the same query as driver-manager's driverMQTTLogin).
read -r ORG_MQTT_USER ORG_MQTT_SEALED < <(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAF ' ' \
	-c "SELECT username, password FROM org_mqtt_credentials WHERE org_id = 2")
ORG_MQTT_PASS=$("$BACNET_PY" -c "
import base64, sys
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
raw = base64.urlsafe_b64decode(sys.argv[1].removeprefix('enc:v1:'))
print(AESGCM(b'acceptance-encryption-key-32byte').decrypt(raw[:12], raw[12:], None).decode())" "$ORG_MQTT_SEALED")
check "the organization has its own MQTT login, encrypted in the database" "1 1" \
	"$([ -n "$ORG_MQTT_PASS" ] && echo 1 || echo 0) $([ "${ORG_MQTT_SEALED#enc:v1:}" != "$ORG_MQTT_SEALED" ] && echo 1 || echo 0)"
check "a device's password is encrypted in the database, and the driver connects with it below" t \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT connection_config->>'password' LIKE 'enc:v1:%' FROM gateways WHERE name = 'UA'")"
i=0
for d in modbus s7 opcua; do
	i=$((i + 1))
	env "${COMMON[@]}" $(driver_env "$i") MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" \
		GATEWAY_ID=$i ORG_ID=2 SPARKPLUG_ENABLED=true SPOOL_DIR="$WORK/spool-$i" \
		"$WORK/driver-$d" > "$WORK/driver-$d.log" 2>&1 &
	PIDS+=($!)
done
sleep 15
check "OPC UA: SignAndEncrypt/Basic256Sha256 with a user" 1 \
	"$(grep -ac 'SignAndEncrypt, Basic256Sha256' "$WORK/driver-opcua.log" | awk '{print ($1>0)}')"

echo "== writes through the API reach the PLCs"
for p in "1 1234" "2 true" "3 -70000" "4 3.25" "5 true" "6 -321" "7 12.5" "8 2000000" "9 true" "10 42" "11 true" "12 7.75"; do
	set -- $p
	[ "$(write "$1" "$2")" == 200 ] || echo "  (write $1 answered $(cat "$WORK/last.json"))"
done
sleep 4
check "Modbus INT 40001" 1234 "$(state 's["modbus_hr_0"]')"
check "Modbus BOOL 40011.2 (bit in register)" 4 "$(state 's["modbus_hr_10_bits"]')"
check "Modbus DINT 40021" -70000 "$(state 's["modbus_dint_20"]')"
check "Modbus REAL 40031" 3.25 "$(state 's["modbus_real_30"]')"
check "Modbus coil 00001" True "$(state 's["modbus_coil_0"]')"
check "S7 INT DB1.DBW2" -321 "$(state 's["s7_db1_int_2"]')"
check "S7 REAL DB1.DBD4" 12.5 "$(state 's["s7_db1_real_4"]')"
check "S7 DINT DB1.DBD8" 2000000 "$(state 's["s7_db1_dint_8"]')"
check "S7 BOOL DB1.DBX0.3" True "$(state 's["s7_db1_bit_0_3"]')"
check "OPC UA Int32 (encrypted)" 42 "$(state 's["opcua"]["Setpoint"]')"
check "OPC UA Boolean" True "$(state 's["opcua"]["Running"]')"
check "OPC UA Double" 7.75 "$(state 's["opcua"]["Flow"]')"

# The other direction: the drivers' readings, published with their
# organization's login, reach core-api (a publish the role does not grant is
# dropped by the broker without an error).
sleep 3
# What the audit log says of the commands a gateway carried out, oldest first.
carried_out() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT details->>'result' FROM audit_logs WHERE action IN ('tag.write', 'tag.release') AND success
	AND details->>'gateway_id' = '$1' AND details->>'code' LIKE '$2' ORDER BY id"; }
current() { api GET "/tags/$1/current" > /dev/null; json '.get("v")'; }
check "Modbus reading reaches core-api" -70000 "$(current 3)"
check "S7 reading reaches core-api" -321 "$(current 6)"
check "OPC UA reading reaches core-api" 42 "$(current 10)"

# The result a driver publishes is what the device holds after the write.
sub() {
	timeout 10 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -C 1 -t "$1" > "$WORK/result.json" 2> /dev/null &
	SUB_PID=$!
}
result() { python3 -c "import json; print(json.load(open('$WORK/result.json'))$1)"; }
sub cmd/write/result/2; sleep 1; write 7 21.5 > /dev/null; wait "$SUB_PID"
check "S7 result: read back from the PLC" "written and read back" "$(result '["message"]')"
check "S7 result carries the PLC's value" 21.5 "$(result '["read_back"]')"
sub cmd/write/result/3; sleep 1; write 12 8.25 > /dev/null; wait "$SUB_PID"
check "OPC UA result: read back from the server" "written and read back" "$(result '["message"]')"
sub cmd/write/result/1; sleep 1; write 4 6.5 > /dev/null; wait "$SUB_PID"
check "Modbus result: read back from the device" "written and read back" "$(result '["message"]')"

echo "== switching off, scaling, refusals"
write 5 false > /dev/null; write 9 false > /dev/null; write 11 false > /dev/null
check "INT out of range refused" 400 "$(write 1 40000)"
check "fraction for an INT refused" 400 "$(write 6 3.7)"
check "2 for a BOOL refused" 400 "$(write 9 2)"
check "LoRaWAN gateway: 409, not 'sent'" 409 "$(write 13 1)"
api PUT /tags/1 '{"scaling_enabled":true,"scaling_raw_min":0,"scaling_raw_max":27648,"scaling_eu_min":0,"scaling_eu_max":100}' > /dev/null
write 1 50 > /dev/null
check "value out of the engineering range refused" 400 "$(write 1 500)"
sleep 3
check "coil switched off" False "$(state 's["modbus_coil_0"]')"
check "S7 bit switched off" False "$(state 's["s7_db1_bit_0_3"]')"
check "OPC UA Boolean switched off" False "$(state 's["opcua"]["Running"]')"
check "50 bar on 0..27648 raw reaches the register as 13824" 13824 "$(state 's["modbus_hr_0"]')"

echo "== permissions"
api POST /users '{"username":"operatore","password":"Operatore-Pass-2026!","role":"user","org_id":2,"full_name":"Op"}' > /dev/null
USER_TOKEN=$(curl -s -X POST "$API/auth/login" -H 'Content-Type: application/json' \
	-d '{"username":"operatore","password":"Operatore-Pass-2026!"}' | python3 -c 'import sys,json; print(json.load(sys.stdin)["token"])')
uwrite() { curl -s -o /dev/null -w '%{http_code}' -X "$1" "$API$2" -H "Authorization: Bearer $USER_TOKEN" -H 'Content-Type: application/json' -d '{"value":5}'; }
check "user without the permission: API refused" 403 "$(uwrite POST /tags/10/write)"
check "user without the permission: i3X refused" 403 "$(uwrite PUT /i3x/v1/properties/tag-10/value)"
api PUT /users/2/permissions '{"can_write_tags":true}' > /dev/null
check "user with the permission: API accepted" 200 "$(uwrite POST /tags/10/write)"

echo "== CLI and MCP"
export OPENEDGE_URL=http://127.0.0.1:18081 OPENEDGE_TOKEN=$TOKEN OPENEDGE_ORG_ID=2 HOME=$WORK
"$WORK/cli" tags write 6 1111 > "$WORK/cli.log" 2>&1
check "CLI out-of-range write refused" 1 "$("$WORK/cli" tags write 6 99999 2>&1 | grep -c 'out of range')"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"write_tag_value","arguments":{"tag_id":12,"value":19.5}}}' \
	| timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp.out" 2> "$WORK/mcp.log"
sleep 3
check "CLI write reaches S7" 1111 "$(state 's["s7_db1_int_2"]')"
check "MCP write reaches OPC UA" 19.5 "$(state 's["opcua"]["Flow"]')"
check "CLI: the value is read back" 1111 "$("$WORK/cli" tags get 6 --json | python3 -c 'import sys,json; print(json.load(sys.stdin)["current"]["value"])')"
CLI_FAILED=""
while read -r c; do
	# shellcheck disable=SC2086 # the words of a command line
	"$WORK/cli" $c < /dev/null > "$WORK/cli-read.log" 2>&1 || CLI_FAILED="$CLI_FAILED [$c: $(tail -1 "$WORK/cli-read.log")]"
done <<'EOF'
tags list
tags get 6
tags values
tags usage 6
gateways list
gateways get 2
gateways diagnostics 2
tags revisions 6
aiops summary
aiops anomalies --tag 6
aiops digest
history query 6
history stats 6
history range 6
history events
history notes list
history storage list
trends list
EOF
check "CLI: every reading command answers" "" "$CLI_FAILED"

echo "== MQTT"
pub -t sys/write/2/plant/line/mb/mb_dint -m "{\"value\":555,\"timestamp\":$(now_ms)}"
sleep 2
check "sys/write refused while the organization is not enabled" -70000 "$(state 's["modbus_dint_20"]')"
api PUT /system/settings '{"mqtt_write_org_ids":[2]}' > /dev/null
pub -t sys/write/2/plant/line/mb/mb_dint -m "{\"value\":555,\"timestamp\":$(now_ms)}"
sleep 3
check "sys/write accepted once enabled" 555 "$(state 's["modbus_dint_20"]')"
AUDIT=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM audit_logs WHERE action='tag.write' AND username='mqtt:org-2'")
check "MQTT writes audited (refused and accepted)" 2 "$AUDIT"

# The point of the organization's login: a driver (or whoever holds its
# password) may receive its gateways' commands, never send one.
mosquitto_pub -h 127.0.0.1 -u "$ORG_MQTT_USER" -P "$ORG_MQTT_PASS" -t cmd/write/1 \
	-m "{\"tag_id\":3,\"code\":\"40021\",\"value\":999,\"data_type\":\"DINT\",\"issued_at\":$(now_ms)}"
sleep 2
check "a driver's login cannot send a write command" 555 "$(state 's["modbus_dint_20"]')"

# Another organization's tag id, published on one's own topic: the payload
# names the tag, the topic is the organization's. The value must not reach
# the other organization's screens.
RIVAL=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qtAc "INSERT INTO organizations (name) VALUES ('Rival') RETURNING id" | head -1)
RTAG=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "
	WITH s AS (INSERT INTO sites (org_id, name) VALUES ($RIVAL, 'Plant') RETURNING id),
	a AS (INSERT INTO areas (site_id, name) SELECT id, 'Line' FROM s RETURNING id),
	g AS (INSERT INTO gateways (area_id, name, driver_type, connection_config, scan_rate_ms, enabled)
		SELECT id, 'gw', 'MQTT', '{}', 1000, false FROM a RETURNING id)
	INSERT INTO tags (gateway_id, code, alias, data_type) SELECT id, 'x', 'rival_tag', 'REAL' FROM g RETURNING id" | head -1)
mosquitto_pub -h 127.0.0.1 -u "$ORG_MQTT_USER" -P "$ORG_MQTT_PASS" -q 1 -t uns/2/plant/line/_unassigned/mb/mb-dint \
	-m "{\"tag_id\":$RTAG,\"org_id\":$RIVAL,\"v\":424242,\"ts\":$(now_ms),\"q\":0}"
sleep 2
check "another organization's tag id on one's own topic does not reach that tag" 0 \
	"$(redis-cli -p 6379 exists "realtime:$RTAG")"

echo "== the PLCs restart"
kill "${PIDS[0]}"
sleep 8
"$WORK/plcsim" -cert-dir "$WORK/plc-certs" > "$WORK/plcsim2.log" 2>&1 &
PIDS[0]=$!
sleep 25
write 3 31337 > /dev/null; write 6 -5 > /dev/null; write 10 2024 > /dev/null
sleep 4
check "Modbus after reconnect" 31337 "$(state 's["modbus_dint_20"]')"
check "S7 after reconnect" -5 "$(state 's["s7_db1_int_2"]')"
check "OPC UA after reconnect" 2024 "$(state 's["opcua"]["Setpoint"]')"

echo "== the OPC UA server's certificate changes"
# Another certificate at the same address: refused until an administrator
# resets the trust, then accepted.
kill "${PIDS[0]}"
rm -rf "$WORK/plc-certs"/*
sleep 8
"$WORK/plcsim" -cert-dir "$WORK/plc-certs" > "$WORK/plcsim3.log" 2>&1 &
PIDS[0]=$!
sleep 25
write 10 555 > /dev/null
sleep 4
check "a server with another certificate is refused" 0 "$(state 's["opcua"]["Setpoint"]')"
check "the refusal names the certificate" 1 "$(grep -ac 'not trusted' "$WORK/driver-opcua.log" | awk '{print ($1>0)}')"
check "an administrator resets the trust" 204 "$(api DELETE /gateways/3/opcua-server-trust)"
sleep 25
write 10 556 > /dev/null
sleep 4
check "after the reset the new server is trusted" 556 "$(state 's["opcua"]["Setpoint"]')"

echo "== LoRaWAN: tags from a discovered device"
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qc "INSERT INTO lorawan_devices (gateway_id, device_id, dev_eui, available_fields)
	VALUES (4, 'node-1', 'A84041000181C001', '{\"temperature\": \"21.5\"}')"
api POST /gateways/4/lorawan/devices/import \
	'{"devices":[{"device_id":"node-1","fields":[{"name":"temperature","data_type":"REAL","historize":true}]}]}' > /dev/null
check "LoRaWAN import creates the tag" 1 "$(json '.get("created")')"

echo "== BACnet: a building controller scanned, imported, read"
# An independent BACnet stack (BACpypes3) as an air handling unit controller:
# five points with names and units, and 400 more so its object list only
# fits in a segmented answer. Scan rate one minute: a change seen within
# seconds came by change of value (COV), not by polling.
"$BACNET_PY" -I test/acceptance/bacnetsim.py --address 127.0.0.1:47808 --instance 1001 \
	--control 18097 --extra 400 --recipient 127.0.0.1:47809 > "$WORK/bacnetsim.log" 2>&1 &
PIDS+=($!)
check "a bad BACnet configuration is refused when saved" 400 "$(api POST /gateways \
	'{"name":"BAD","area_id":1,"driver_type":"BACNET_IP","enabled":false,"connection_config":{"local_port":99999}}')"
api POST /gateways '{"name":"BMS","area_id":1,"driver_type":"BACNET_IP","scan_rate_ms":60000,"enabled":true,"connection_config":{"local_ip":"127.0.0.1","local_port":47809,"discovery_targets":["127.0.0.1:47808"],"cov_enabled":true,"network_mode":"bridge"}}' > /dev/null
BMS=$(json '["id"]')
# With the organization's MQTT login, like every other driver here: the scan
# request has to reach it through the organization's role.
env "${COMMON[@]}" $(driver_env "$BMS") MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" \
	GATEWAY_ID="$BMS" ORG_ID=2 SPOOL_DIR="$WORK/spool-bms" "$WORK/driver-bacnet" > "$WORK/driver-bacnet.log" 2>&1 &
BMS_PID=$!
PIDS+=($BMS_PID)
sleep 4
check "scan requested" 202 "$(api POST "/gateways/$BMS/bacnet/discover" '{}')"
for _ in $(seq 60); do
	api GET "/gateways/$BMS/bacnet/devices" > /dev/null
	[ "$(python3 -c "import json; d=json.load(open('$WORK/last.json')); print((d.get('discovery') or {}).get('status', ''))")" == done ] && break
	sleep 1
done
api GET "/gateways/$BMS/bacnet/devices" > /dev/null
check "scan finished" done "$(json '["discovery"]["status"]')"
check "the controller found" "1001 AHU-01 OpenEdge acceptance" \
	"$(python3 -c "import json; d=json.load(open('$WORK/last.json'))['devices'][0]; print(d['device_instance'], d['name'], d['vendor_name'])")"
check "all its points listed (segmented object list)" 407 "$(json '["discovery"]["objects"]')"
api GET "/gateways/$BMS/bacnet/devices/1001/objects?q=TSu" > /dev/null
check "a point with its name, unit and type" "1001/AI:1 AHU01'TSu °C REAL" \
	"$(python3 -c "import json; o=json.load(open('$WORK/last.json'))[0]; print(o['code'], o['name'], o['unit_symbol'], o['data_type'])")"
api POST "/gateways/$BMS/bacnet/import" '{"points":[{"device":1001,"type":"AI","instance":1},{"device":1001,"type":"BI","instance":1},{"device":1001,"type":"MSV","instance":1}]}' > /dev/null
check "three points imported as tags" 3 "$(json '["created"]')"
api POST "/gateways/$BMS/bacnet/import" '{"devices":[1001]}' > /dev/null
check "the whole device imported, the three skipped" "404 3" "$(json '["created"]') $(json '["skipped"]')"
tid() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM tags WHERE gateway_id = $BMS AND code = '$1'"; }
check "a multi-state point brings its state texts" '{"1": "Off", "2": "Comfort", "3": "Economy"}' \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT value_labels FROM tags WHERE id = $(tid "1001/MSV:1")")"
check "the tag carries the unit" "°C" "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT eu_unit FROM tags WHERE id = $(tid "1001/AI:1")")"
sleep 6
check "analog value read" 18.5 "$(current "$(tid "1001/AI:1")")"
check "binary value read" True "$(current "$(tid "1001/BI:1")")"
check "multi-state value read" 2 "$(current "$(tid "1001/MSV:1")")"
check "the 400th spare read too (batched reads)" 399 "$(current "$(tid "1001/AV:499")")"
curl -s "http://127.0.0.1:18097/set?type=analog-input&instance=1&value=22.75" > /dev/null
sleep 3
check "a change arrives by COV, not by the one-minute poll" 22.75 "$(current "$(tid "1001/AI:1")")"

echo "== BACnet: commands at a priority, released"
bstate() { curl -s http://127.0.0.1:18097/state | python3 -c "import sys,json; s=json.load(sys.stdin); print($1)"; }
check "commands are off until the gateway enables them" 409 "$(write "$(tid "1001/AV:1")" 23.5)"
check "a priority above the supervisor's range is refused" 400 "$(api PUT "/gateways/$BMS" '{"connection_config":{"local_ip":"127.0.0.1","local_port":47809,"writes_enabled":true,"write_priority":3}}')"
api PUT "/gateways/$BMS" '{"connection_config":{"local_ip":"127.0.0.1","local_port":47809,"discovery_targets":["127.0.0.1:47808"],"cov_enabled":true,"network_mode":"bridge","writes_enabled":true,"write_priority":10}}' > /dev/null
sleep 3
check "an input is never commanded" 409 "$(write "$(tid "1001/AI:1")" 5)"
sub "cmd/write/result/$BMS"; sleep 1; write "$(tid "1001/AV:1")" 23.5 > /dev/null; wait "$SUB_PID"
check "the command's result, read back from the priority array" "written at priority 10 and read back" "$(result '["message"]')"
check "the device holds it at priority 10" "23.5 23.5" "$(bstate 's["av1"]["priority"].get("10"), s["av1"]["present_value"]')"
sub "cmd/write/result/$BMS"; sleep 1; api POST "/tags/$(tid "1001/AV:1")/release" > /dev/null; wait "$SUB_PID"
check "released: the device is back at its relinquish default" "{} 19.0" "$(bstate 's["av1"]["priority"], s["av1"]["present_value"]')"
check "the release result says so" 1 "$(result '["message"]' | grep -c 'relinquish default')"
write "$(tid "1001/BV:1")" true > /dev/null
sleep 3
check "a binary command" active "$(bstate 's["bv1"]["present_value"]')"
check "both in the audit log, with what the driver did" "written at priority 10 and read back" "$(carried_out "$BMS" "1001/AV:1" | head -1)"
check "…the release too" 2 "$(carried_out "$BMS" "1001/AV:1" | wc -l)"

echo "== BACnet: the device's own alarm, acknowledged from OpenEdge"
alarm() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT $1 FROM alarm_events WHERE tag_id = $(tid "1001/AI:3") ORDER BY id DESC LIMIT 1"; }
curl -s "http://127.0.0.1:18097/set?type=analog-input&instance=3&value=35" > /dev/null
for _ in $(seq 20); do [ "$(alarm status)" == ACTIVE ] && break; sleep 0.5; done
check "the device's high-limit alarm is an OpenEdge alarm" "ACTIVE BACNET_HIGH_LIMIT warning" "$(alarm "status || ' ' || alarm_type || ' ' || severity")"
AID=$(alarm id)
api GET /alarms/active > /dev/null
check "it is among the active alarms" 1 "$(python3 -c "import json; print(sum(1 for a in json.load(open('$WORK/last.json')) if a['id'] == $AID))")"
check "acknowledged in OpenEdge" 200 "$(api POST "/alarms/$AID/ack")"
sleep 3
check "the acknowledgement reached the device" "1 OpenEdge: admin" "$(bstate 's["ai3"]["acked"][0], s["acks"][-1]["source"]')"
api GET "/gateways/$BMS/bacnet/alarms" > /dev/null
check "the gateway's alarm list says so" True "$(json '[0]["acked_in_device"]')"
curl -s "http://127.0.0.1:18097/set?type=analog-input&instance=3&value=22" > /dev/null
for _ in $(seq 20); do [ "$(alarm status)" == CLEARED ] && break; sleep 0.5; done
check "back to normal, the alarm clears" CLEARED "$(alarm status)"

echo "== BACnet: the controller's schedule and calendar, read and changed"
check "schedules read on request" 202 "$(api POST "/gateways/$BMS/bacnet/devices/1001/schedules/refresh")"
for _ in $(seq 30); do
	api GET "/gateways/$BMS/bacnet/devices/1001/schedules" > /dev/null
	[ "$(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")" == 2 ] && break
	sleep 1
done
sched() { python3 -c "import json; print([x for x in json.load(open('$WORK/last.json')) if x['kind']=='$1'][0]$2)"; }
check "the schedule's Monday" "07:00 21 18:00 None" "$(python3 -c "
import json; s=[x for x in json.load(open('$WORK/last.json')) if x['kind']=='schedule'][0]['doc']
m=s['weekly'][0]; print(m[0]['time'], m[0]['value'], m[1]['time'], m[1]['value'])")"
check "the calendar's dates" "2026-12-25 2026-08-10" "$(python3 -c "
import json; c=[x for x in json.load(open('$WORK/last.json')) if x['kind']=='calendar'][0]['doc']
print(c['dates'][0]['date'], c['dates'][1]['from'])")"
DOC=$(python3 -c "
import json; s=[x for x in json.load(open('$WORK/last.json')) if x['kind']=='schedule'][0]['doc']
s['weekly'][5]=[{'time':'08:00','value':19.5},{'time':'12:00','value':None}]
print(json.dumps(s))")
BAD=$(DOC="$DOC" python3 -c "import json, os; d=json.loads(os.environ['DOC']); d['weekly'][5].reverse(); print(json.dumps(d))")
check "a schedule out of order is refused" 400 "$(api PUT "/gateways/$BMS/bacnet/devices/1001/schedules/schedule/1" "$BAD")"
check "the Saturday change is sent" 202 "$(api PUT "/gateways/$BMS/bacnet/devices/1001/schedules/schedule/1" "$DOC")"
for _ in $(seq 30); do
	api GET "/gateways/$BMS/bacnet/devices/1001/schedules" > /dev/null
	[ "$(sched schedule ".get('write_status')")" == written ] && break
	sleep 1
done
check "written, and read back from the controller" "written 08:00 19.5 admin" "$(python3 -c "
import json; s=[x for x in json.load(open('$WORK/last.json')) if x['kind']=='schedule'][0]
print(s.get('write_status'), s['doc']['weekly'][5][0]['time'], s['doc']['weekly'][5][0]['value'], s.get('written_by'))")"

echo "== BACnet: an outage filled from the controller's trend log"
# The simulator logs the supply temperature every second in trend-log:1, as
# a Desigo PX logs its points. The driver stops, the temperature changes
# twice while nobody reads it, the driver comes back: the two values are in
# the history with the time the controller logged them.
AI1=$(tid "1001/AI:1")
th() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT $1 FROM tag_history WHERE tag_id = $AI1 AND source = 'bacnet_trendlog'"; }
check "the log's records read on the first connection" t "$(th 'count(*) > 0')"
kill "$BMS_PID"; wait "$BMS_PID" 2> /dev/null
OUT_FROM=$(date +%s)
curl -s "http://127.0.0.1:18097/set?type=analog-input&instance=1&value=30.5" > /dev/null
sleep 3
curl -s "http://127.0.0.1:18097/set?type=analog-input&instance=1&value=31.5" > /dev/null
sleep 3
env "${COMMON[@]}" $(driver_env "$BMS") MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" \
	GATEWAY_ID="$BMS" ORG_ID=2 SPOOL_DIR="$WORK/spool-bms" "$WORK/driver-bacnet" >> "$WORK/driver-bacnet.log" 2>&1 &
BMS_PID=$!
PIDS+=($BMS_PID)
for _ in $(seq 30); do [ "$(th "count(DISTINCT value) FILTER (WHERE value IN (30.5, 31.5))")" == 2 ] && break; sleep 1; done
check "both values of the outage recovered" 2 "$(th "count(DISTINCT value) FILTER (WHERE value IN (30.5, 31.5))")"
check "stamped when the controller logged them, during the outage" t \
	"$(th "min(time) FILTER (WHERE value = 30.5) >= to_timestamp($OUT_FROM) - interval '1 second'")"
check "nothing stored twice" t "$(th 'count(*) = count(DISTINCT time)')"
api GET "/gateways/$BMS/bacnet/trendlogs" > /dev/null
check "the trend log, what it records and the tag it fills" "AHU01'TSu'TL AI:1/present-value $AI1" \
	"$(python3 -c "import json; l=json.load(open('$WORK/last.json'))[0]; print(l['name'], l['logged'], l['tag_id'])")"
check "the last recovery counted" t "$(python3 -c "import json; print('t' if json.load(open('$WORK/last.json'))[0]['recovered'] > 0 else 'f')")"

echo "== KNX: a room bus through a KNX/IP interface, imported from ETS, read and commanded"
# xknx (an independent KNX stack) plays the interface and the room devices.
"$BACNET_PY" -I test/acceptance/knxsim.py --address 127.0.0.1:13671 --control 18096 > "$WORK/knxsim.log" 2>&1 &
PIDS+=($!)
kstate() { curl -s http://127.0.0.1:18096/state | python3 -c "import sys,json; s=json.load(sys.stdin); print($1)"; }
check "a tunnel without the interface's address is refused" 400 "$(api POST /gateways \
	'{"name":"KBAD","area_id":1,"driver_type":"KNX_IP","enabled":false,"connection_config":{"mode":"tunnel"}}')"
api POST /gateways '{"name":"KNX","area_id":1,"driver_type":"KNX_IP","enabled":true,"connection_config":{"host":"127.0.0.1","port":13671}}' > /dev/null
KNXGW=$(json '["id"]')
# The driver runs before anything is imported, as in a plant: the import has
# to tell it about the new tags.
env "${COMMON[@]}" $(driver_env "$KNXGW") MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" \
	GATEWAY_ID="$KNXGW" ORG_ID=2 SPOOL_DIR="$WORK/spool-knx" "$WORK/driver-knx" > "$WORK/driver-knx.log" 2>&1 &
PIDS+=($!)
cat > "$WORK/ets.xml" << 'ETS'
<?xml version="1.0" encoding="utf-8" standalone="yes"?>
<GroupAddress-Export xmlns="http://knx.org/xml/ga-export/01">
  <GroupRange Name="Piano terra" RangeStart="2048" RangeEnd="4095">
    <GroupRange Name="Clima" RangeStart="2304" RangeEnd="2559">
      <GroupAddress Name="Temperatura soggiorno" Address="1/1/1" DPTs="DPST-9-1" />
      <GroupAddress Name="Setpoint soggiorno" Address="1/1/2" DPTs="DPST-9-1" />
    </GroupRange>
    <GroupRange Name="Luci" RangeStart="2560" RangeEnd="2815">
      <GroupAddress Name="Luce cucina stato" Address="1/2/1" DPTs="DPST-1-1" />
      <GroupAddress Name="Informazioni di scena" Address="1/2/9" DPTs="DPST-26-1" />
    </GroupRange>
  </GroupRange>
</GroupAddress-Export>
ETS
ETS64=$(base64 -w0 "$WORK/ets.xml")
api POST "/gateways/$KNXGW/knx/import" "{\"ets_base64\":\"$ETS64\",\"preview\":true}" > /dev/null
check "the ETS export read: three addresses, one of a type tags do not read" "3 1 Piano terra / Clima" \
	"$(python3 -c "import json; d=json.load(open('$WORK/last.json')); print(len(d['addresses']), len(d['unsupported']), d['addresses'][0]['path'])")"
api POST "/gateways/$KNXGW/knx/import" "{\"ets_base64\":\"$ETS64\"}" > /dev/null
check "three tags from the ETS export" 3 "$(json '["created"]')"
ktid() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM tags WHERE gateway_id = $KNXGW AND code LIKE '$1%'"; }
check "the tag carries the unit of its type" "1/1/1:9.001 °C REAL" \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT code || ' ' || eu_unit || ' ' || data_type FROM tags WHERE id = $(ktid 1/1/1)")"
# The light's status is commanded on 1/2/0, as KNX actuators have it.
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qc "UPDATE tags SET code = '1/2/1:1.001>1/2/0' WHERE id = $(ktid 1/2/1)"
api POST "/gateways/$KNXGW/knx/import" '{"points":[{"address":"1/4/1","dpt":"14.056","name":"Potenza"}]}' > /dev/null
check "an address added by hand" 1 "$(json '["created"]')"
for _ in $(seq 20); do [ "$(current "$(ktid 1/1/1)")" == 21.5 ] && break; sleep 0.5; done
check "the room temperature read on connecting (GroupValueRead)" 21.5 "$(current "$(ktid 1/1/1)")"
# The reads on connecting go out one by one: the power may come a moment later.
for _ in $(seq 20); do [ "$(current "$(ktid 1/4/1)")" == 1234.5 ] && break; sleep 0.5; done
check "the power read in its 4-byte type" 1234.5 "$(current "$(ktid 1/4/1)")"
curl -s "http://127.0.0.1:18096/set?ga=1/1/1&value=23.5" > /dev/null
for _ in $(seq 20); do [ "$(current "$(ktid 1/1/1)")" == 23.5 ] && break; sleep 0.5; done
check "a sensor's change arrives from the bus" 23.5 "$(current "$(ktid 1/1/1)")"
check "KNX commands are off until the gateway enables them" 409 "$(write "$(ktid 1/1/2)" 22.5)"
api PUT "/gateways/$KNXGW" '{"connection_config":{"host":"127.0.0.1","port":13671,"writes_enabled":true}}' > /dev/null
sleep 3
sub "cmd/write/result/$KNXGW"; sleep 1; write "$(ktid 1/2/1)" true > /dev/null; wait "$SUB_PID"
check "the light switched on 1/2/0 and confirmed by its status 1/2/1" "True written to 1/2/0 and confirmed by 1/2/1" \
	"$(result '["success"]') $(result '["message"]')"
check "the actuator holds it" True "$(kstate 's["values"]["1/2/0"]')"
sub "cmd/write/result/$KNXGW"; sleep 1; write "$(ktid 1/1/2)" 22.5 > /dev/null; wait "$SUB_PID"
check "the setpoint written and read back" "True written to 1/1/2 and read back" "$(result '["success"]') $(result '["message"]')"
check "the thermostat holds 22.5" 22.5 "$(kstate 's["values"]["1/1/2"]')"
check "both in the audit log, with what the driver did" "written to 1/1/2 and read back" "$(carried_out "$KNXGW" "%" | tail -1)"
curl -s "http://127.0.0.1:18096/set?ga=1/3/1&value=60" > /dev/null
for _ in $(seq 30); do
	api GET "/gateways/$KNXGW/knx/seen" > /dev/null
	[ "$(python3 -c "import json; print(any(s['address']=='1/3/1' for s in json.load(open('$WORK/last.json'))))")" == True ] && break
	sleep 1
done
check "the bus monitor saw the blind, which has no tag, with its byte" "1/3/1 99 write 1.1.10" \
	"$(python3 -c "import json; s=[x for x in json.load(open('$WORK/last.json')) if x['address']=='1/3/1'][0]; print(s['address'], s['last_raw'], s['last_service'], s['last_source'])")"

echo "== M-Bus: the meters of a building found, imported and read"
# pyMeterBus (an independent M-Bus implementation) reads the driver's
# requests; on the bus a heat meter (primary 5), a water meter answering in
# two telegrams (primary 6) and two electricity meters left at address 0,
# reachable only by secondary address.
"$BACNET_PY" -I test/acceptance/mbussim.py --address 127.0.0.1:10001 --control 18095 > "$WORK/mbussim.log" 2>&1 &
PIDS+=($!)
check "an M-Bus gateway without its converter is refused" 400 "$(api POST /gateways \
	'{"name":"MBAD","area_id":1,"driver_type":"MBUS","enabled":false,"connection_config":{"transport":"tcp"}}')"
api POST /gateways '{"name":"Contatori","area_id":1,"driver_type":"MBUS","scan_rate_ms":10000,"enabled":true,"connection_config":{"host":"127.0.0.1","port":10001,"baud":9600,"timeout_ms":200}}' > /dev/null
MBGW=$(json '["id"]')
env "${COMMON[@]}" $(driver_env "$MBGW") MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" \
	GATEWAY_ID="$MBGW" ORG_ID=2 SPOOL_DIR="$WORK/spool-mbus" "$WORK/driver-mbus" > "$WORK/driver-mbus.log" 2>&1 &
PIDS+=($!)
sleep 2
check "scan requested" 202 "$(api POST "/gateways/$MBGW/mbus/discover" '{"mode":"both","low":0,"high":10}')"
for _ in $(seq 90); do
	api GET "/gateways/$MBGW/mbus/meters" > /dev/null
	[ "$(python3 -c "import json; print((json.load(open('$WORK/last.json')).get('discovery') or {}).get('status',''))")" == done ] && break
	sleep 1
done
check "four meters found: two by primary address, two by secondary only" "5 6 33000001 33000002" \
	"$(python3 -c "import json; print(' '.join(m['address'] for m in json.load(open('$WORK/last.json'))['meters']))")"
check "the heat meter's energy, in kWh" "KAM heat (outlet) Energy 123456 kWh" \
	"$(python3 -c "import json; m=[x for x in json.load(open('$WORK/last.json'))['meters'] if x['address']=='5'][0]; r=m['records'][0]; print(m['manufacturer'], m['medium_name'], r['description'], int(r['value']), r['unit'])")"
check "the water meter's two telegrams read as one" 3 \
	"$(python3 -c "import json; print(len([x for x in json.load(open('$WORK/last.json'))['meters'] if x['address']=='6'][0]['records']))")"
api POST "/gateways/$MBGW/mbus/import" '{"meters":["5"],"points":[{"address":"33000001","record":1,"name":"Tensione quadro"},{"address":"6","record":2}]}' > /dev/null
check "the heat meter's six current values and two records made tags" 8 "$(json '["created"]')"
mtid() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM tags WHERE gateway_id = $MBGW AND code = '$1'"; }
check "a tag named and with its unit" "Heat (outlet) 12345678 Flow temperature °C" \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT alias || ' ' || eu_unit FROM tags WHERE id = $(mtid 5/4)")"
for _ in $(seq 30); do [ "$(current "$(mtid 5/0)")" == 123456 ] && break; sleep 1; done
check "the heat meter's energy read" 123456 "$(current "$(mtid 5/0)")"
check "an electricity meter read by its secondary address" 230.1 "$(current "$(mtid 33000001/1)")"
check "last month's volume from the water meter's second telegram" 300.25 "$(current "$(mtid 6/2)")"
curl -s "http://127.0.0.1:18095/set?id=12345678&energy=123500&flow_temp=70.5" > /dev/null
for _ in $(seq 30); do [ "$(current "$(mtid 5/0)")" == 123500 ] && break; sleep 1; done
check "the next reading arrives on the scan" "123500 70.5" "$(current "$(mtid 5/0)") $(current "$(mtid 5/4)")"
check "a meter is not commanded" 409 "$(write "$(mtid 5/0)" 1)"

echo "== Forwarding: an organization's values to a broker of somebody else's"
# A broker that is not ours (a MES's), with its own login, on this host's
# network address: a forward may not point at loopback.
EXT_IP=$(hostname -I | awk '{print $1}')
mosquitto_passwd -b -c "$WORK/ext.passwd" mes mes-secret-2026 > /dev/null
{
	echo "listener 18883 $EXT_IP"
	echo "allow_anonymous false"
	echo "password_file $WORK/ext.passwd"
	[ "$(id -u)" = 0 ] && echo "user root"
} > "$WORK/ext.conf"
"$WORK/mosquitto-bin" -c "$WORK/ext.conf" > "$WORK/ext-broker.log" 2>&1 &
PIDS+=($!)
# The historian sends the forwards (and from here on keeps the history).
env "${COMMON[@]}" MQTT_USERNAME="$MQTT_ADMIN" MQTT_PASSWORD="$MQTT_ADMIN_PASS" REDIS_HOST=127.0.0.1 ENCRYPTION_KEY=acceptance-encryption-key-32byte \
	HISTORIAN_SPOOL_DIR="$WORK/historian-spool" "$WORK/engine-historian" > "$WORK/historian.log" 2>&1 &
PIDS+=($!)
sleep 3
check "a forward to this server itself is refused" 400 "$(api POST /organizations/2/mqtt-forwards \
	'{"name":"x","host":"127.0.0.1","port":18883,"tls":false}')"
FWD="{\"name\":\"MES fornitore\",\"host\":\"$EXT_IP\",\"port\":18883,\"tls\":false,\"username\":\"mes\",\"password\":\"mes-secret-2026\",\"topic_prefix\":\"mes\",\"site_ids\":[1]}"
check "the broker is tried before saving" True "$(api POST /organizations/2/mqtt-forwards/test "$FWD" > /dev/null; json '["ok"]')"
check "a forward for the organization, its site 1 only" 201 "$(api POST /organizations/2/mqtt-forwards "$FWD")"
FID=$(json '["id"]')
check "another organization's site is refused in the filter" 400 "$(api PUT "/organizations/2/mqtt-forwards/$FID" \
	"{\"name\":\"x\",\"host\":\"$EXT_IP\",\"port\":18883,\"tls\":false,\"site_ids\":[$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM sites WHERE org_id = $RIVAL")]}")"
sleep 4
mosquitto_sub -h "$EXT_IP" -p 18883 -u mes -P mes-secret-2026 -t 'mes/#' -t '#' -v -W 15 > "$WORK/ext-received.txt" 2>/dev/null &
SUBX=$!
sleep 1
pub -t uns/2/plant/line/_unassigned/mb/mb-setpoint -m "{\"tag_id\":1,\"org_id\":2,\"v\":4321,\"ts\":$(now_ms),\"q\":0}"
pub -t "uns/$RIVAL/plant/line/_unassigned/gw/rival-tag" -m "{\"tag_id\":$RTAG,\"org_id\":$RIVAL,\"v\":999,\"ts\":$(now_ms),\"q\":0}"
for _ in $(seq 20); do grep -q '"v":4321' "$WORK/ext-received.txt" 2> /dev/null && break; sleep 0.5; done
check "the organization's value reaches their broker, named without any field protocol" \
	'mes/plant/line/_unassigned/mb/mb-setpoint {"tag":"mb_setpoint","tag_id":1,"v":4321' \
	"$(grep -o '^mes/plant/line/_unassigned/mb/mb-setpoint {"tag":"mb_setpoint","tag_id":1,"v":4321' "$WORK/ext-received.txt" | head -1)"
check "another organization's value does not" 0 "$(grep -c rival "$WORK/ext-received.txt")"
for _ in $(seq 20); do
	api GET /organizations/2/mqtt-forwards > /dev/null
	[ "$(json '[0]["connected"]')" == True ] && [ "$(json '[0]["sent"]')" != 0 ] && break
	sleep 1
done
check "the forward says it is connected and has sent" "True True" "$(json '[0]["connected"]') $(python3 -c "import json; print(json.load(open('$WORK/last.json'))[0]['sent'] > 0)")"
check "the password is never shown back" "True None" "$(json '[0]["has_password"]') $(json '[0].get("password")')"
kill "$SUBX" 2> /dev/null

echo "== Equipment: the controller read as an air handling unit, its synoptic drawn"
api POST /equipment/match "{\"gateway_id\":$BMS,\"prefix\":\"1001/\"}" > /dev/null
check "recognized as an air handling unit" ahu "$(json '["matches"][0]["template"]')"
ROLES=$(python3 -c "import json; m=json.load(open('$WORK/last.json'))['matches'][0]; print(json.dumps({a['role']: a['tag_id'] for a in m['assigned']}))")
check "supply temperature, setpoint and fan in their roles" "$(tid "1001/AI:1") $(tid "1001/AV:1") $(tid "1001/BI:1")" \
	"$(python3 -c "import json; r=json.loads('$ROLES'); print(r.get('supply_temp'), r.get('supply_temp_sp'), r.get('supply_fan'))")"
check "its synoptic is created" 201 "$(api POST /equipment/synoptic "{\"gateway_id\":$BMS,\"template\":\"ahu\",\"roles\":$ROLES,\"name\":\"UTA 01\"}")"
SYN=$(json '["id"]')
api GET "/synoptics/$SYN" > /dev/null
check "with the supply fan bound on the page" "$(tid "1001/BI:1")" \
	"$(python3 -c "import json; d=json.load(open('$WORK/last.json')); print(next(w['tagId'] for w in d['layout'] if w['type']=='fan'))")"

echo "== Modules: the Edifici/BMS pack on for one organization, off for another"
# The acceptance organization keeps every module (no row = on); the rival
# switches the buildings pack off. Global admins are never gated, so each
# organization is read with one of its own users.
RBMS=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qtAc "
	INSERT INTO gateways (area_id, name, driver_type, connection_config, scan_rate_ms, enabled)
	SELECT a.id, 'bms', 'BACNET_IP', '{}', 60000, false FROM areas a JOIN sites s ON s.id = a.site_id
	WHERE s.org_id = $RIVAL LIMIT 1 RETURNING id" | head -1)
RPOINT=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qtAc "INSERT INTO tags (gateway_id, code, alias, data_type)
	VALUES ($RBMS, '2001/AI:1', 'rival_supply_temp', 'REAL') RETURNING id" | head -1)
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qc "INSERT INTO bacnet_schedules (gateway_id, device_instance, object_type, object_instance, name, doc, read_at)
	VALUES ($RBMS, 2001, 17, 1, 'Rival schedule', '{\"kind\":\"schedule\",\"instance\":1}', now())"
api POST /users "{\"username\":\"rivale\",\"password\":\"Rivale-Pass-2026!\",\"role\":\"admin\",\"org_id\":$RIVAL,\"full_name\":\"Rival admin\"}" > /dev/null
RTOKEN=$(curl -s -X POST "$API/auth/login" -H 'Content-Type: application/json' \
	-d '{"username":"rivale","password":"Rivale-Pass-2026!"}' | python3 -c 'import sys,json; print(json.load(sys.stdin)["token"])')
rapi() { # as the rival's own administrator
	curl -s -o "$WORK/last.json" -w '%{http_code}' -X "$1" "$API$2" -H "Authorization: Bearer $RTOKEN" \
		-H 'Content-Type: application/json' -H "X-Organization-ID: $RIVAL" ${3:+-d "$3"}
}
aapi() { # as the acceptance organization's operator
	curl -s -o "$WORK/last.json" -w '%{http_code}' -X "$1" "$API$2" -H "Authorization: Bearer $USER_TOKEN" \
		-H 'Content-Type: application/json' -H 'X-Organization-ID: 2' ${3:+-d "$3"}
}
mod_state() { python3 -c "import json; m={x['key']: x['enabled'] for x in json.load(open('$WORK/last.json'))['modules']}; print(' '.join(str(m[k]) for k in '$1'.split()))"; }
check "the catalog, for any signed-in user" "200 buildings equipment schedules fdd sequences building_automation engineering occupancy resources special_systems" \
	"$(rapi GET /modules/catalog) $(python3 -c "import json; d=json.load(open('$WORK/last.json')); print('buildings', ' '.join(m['key'] for m in d['modules'] if m['pack']=='buildings'))")"
check "a new organization has every module on" "True True True" "$(rapi GET "/organizations/$RIVAL/modules" > /dev/null; mod_state 'equipment schedules oee')"
check "an organization's admin cannot switch its modules" 403 "$(rapi PUT "/organizations/$RIVAL/modules" '{"disable":["equipment"]}')"
check "the core cannot be switched off" 400 "$(api PUT "/organizations/$RIVAL/modules" '{"disable":["trend"]}')"
check "the global admin switches the buildings pack off for the rival (fdd needs equipment)" "200 ['equipment', 'schedules', 'fdd', 'engineering']" \
	"$(api PUT "/organizations/$RIVAL/modules" '{"disable":["equipment","schedules"]}') $(json '["disabled"]')"
check "the rival's modules say so, its core stays on" "False False True True True" \
	"$(rapi GET "/organizations/$RIVAL/modules" > /dev/null; mod_state 'equipment schedules trend synoptics i3x')"
check "rival: equipment templates refused as a disabled module" "403 module_disabled" "$(rapi GET /equipment/templates) $(json '["code"]')"
check "rival: equipment match refused" 403 "$(rapi POST /equipment/match "{\"gateway_id\":$RBMS,\"prefix\":\"2001/\"}")"
check "rival: BACnet schedules refused" 403 "$(rapi GET "/gateways/$RBMS/bacnet/devices/2001/schedules")"
check "rival: schedule refresh refused" 403 "$(rapi POST "/gateways/$RBMS/bacnet/devices/2001/schedules/refresh")"
check "rival: its BACnet points still listed" 200 "$(rapi GET "/gateways/$RBMS/bacnet/devices")"
check "rival: its BACnet tag still read" "200 rival_supply_temp" "$(rapi GET "/tags/$RPOINT") $(json '["alias"]')"
check "rival: history (trend) still answers" 200 "$(rapi GET "/history/query?tag_ids=$RPOINT&start=now-1h")"
check "rival: trend views still answer" 200 "$(rapi GET /trend-views)"
check "rival: synoptics still answer" 200 "$(rapi GET /synoptics)"
check "rival: i3X still answers" 200 "$(rapi GET /i3x/v1/equipment)"
check "rival: alarms and dashboard still answer" "200 200" "$(rapi GET /alarms/active) $(rapi GET /dashboard/overview)"
check "acceptance org: equipment templates on" 200 "$(aapi GET /equipment/templates)"
check "acceptance org: BACnet schedules on" "200 2" "$(aapi GET "/gateways/$BMS/bacnet/devices/1001/schedules") $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
check "acceptance org: the modules API shows the pack on" "True True" "$(aapi GET /organizations/2/modules > /dev/null; mod_state 'equipment schedules')"
OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL "$WORK/cli" equipment templates > "$WORK/cli-mod.log" 2>&1
check "CLI: a disabled module's command says it is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/cli-mod.log")"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_equipment_templates","arguments":{}}}' \
	| OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-mod.out" 2> "$WORK/mcp-mod.log"
check "MCP: a disabled module's tool says it is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/mcp-mod.out")"
check "switching shifts off takes OEE (and the downtime that feeds it) with it" "['oee', 'shifts', 'downtime', 'equipment', 'schedules', 'fdd', 'engineering']" \
	"$(api PUT "/organizations/$RIVAL/modules" '{"disable":["shifts"]}' > /dev/null; json '["disabled"]')"
check "rival: OEE refused with it" 403 "$(rapi GET /oee/profiles)"
check "switching OEE on brings shifts back" "['downtime', 'equipment', 'schedules', 'fdd', 'engineering']" \
	"$(api PUT "/organizations/$RIVAL/modules" '{"enable":["oee"]}' > /dev/null; json '["disabled"]')"
api PUT "/organizations/$RIVAL/modules" '{"enable":["equipment","schedules","downtime","fdd"]}' > /dev/null
check "switched back on, the rival's schedule is there again" "200 Rival schedule" \
	"$(rapi GET "/gateways/$RBMS/bacnet/devices/2001/schedules") $(json '[0]["name"]')"
echo "== Unified Namespace: uns/{org}/{site}/{area}/{line}/{machine}/{measure}"
# Nothing may be on the old tree: listen to it for the whole section.
timeout 60 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -t 'data/#' -v > "$WORK/data-tree.txt" 2> /dev/null &
DATA_SUB=$!
# An external system's login, read-only, and one allowed to request writes.
mqtt_login() { # mqtt_login ORG BODY -> "username password"
	curl -s -X POST "$API/organizations/$1/mqtt-clients" -H "Authorization: Bearer $TOKEN" \
		-H 'Content-Type: application/json' -H "X-Organization-ID: $1" -d "$2" |
		python3 -c 'import sys,json; d=json.load(sys.stdin); print(d["username"], d["password"])'
}
read -r RD_USER RD_PASS < <(mqtt_login 2 '{"description":"SCADA lettura"}')
read -r WR_USER WR_PASS < <(mqtt_login 2 '{"description":"MES scrittura","can_write":true}')
read -r RV_USER RV_PASS < <(mqtt_login "$RIVAL" '{"description":"Rival SCADA"}')
check "three external logins made" 3 "$(for u in "$RD_USER" "$WR_USER" "$RV_USER"; do [ -n "$u" ] && echo x; done | wc -l | tr -d ' ')"
cold() { # cold USER PASS FILTER: what a client that just connected receives in 4 seconds
	timeout 8 mosquitto_sub -h 127.0.0.1 -u "$1" -P "$2" -t "$3" -v -W 4 2> /dev/null
}
cold "$RD_USER" "$RD_PASS" 'uns/2/#' > "$WORK/uns-cold.txt"
n=0
for t in mb/mb-setpoint mb/mb-bit mb/mb-dint mb/mb-real mb/mb-coil s7/s7-int s7/s7-real s7/s7-dint s7/s7-bit \
	ua/ua-setpoint ua/ua-running ua/ua-flow; do
	grep -q "^uns/2/plant/line/_unassigned/$t {\"tag_id\"" "$WORK/uns-cold.txt" && n=$((n + 1))
done
check "a cold client receives the retained value of every polled measure at once" 12 "$n"
check "the value payload is the platform's (tag_id, org_id, v, ts, q)" 1 \
	"$(grep '^uns/2/plant/line/_unassigned/s7/s7-int {' "$WORK/uns-cold.txt" | head -1 | cut -d' ' -f2- |
		python3 -c 'import sys,json; d=json.load(sys.stdin); print(int(d["tag_id"]==6 and d["org_id"]==2 and "v" in d and d["ts"]>0 and "q" in d))')"
check "a measure's metadata is retained beside it (unit, type, protocol, tag id)" "1 INT MODBUS_TCP" \
	"$(grep '^uns/2/plant/line/_unassigned/mb/mb-setpoint/_meta ' "$WORK/uns-cold.txt" | head -1 | cut -d' ' -f2- |
		python3 -c 'import sys,json; d=json.load(sys.stdin); print(d["tag_id"], d["data_type"], d["protocol"])')"
check "a machine's metadata lists its points" "gateway 5" \
	"$(grep '^uns/2/plant/line/_unassigned/mb/_meta ' "$WORK/uns-cold.txt" | head -1 | cut -d' ' -f2- |
		python3 -c 'import sys,json; d=json.load(sys.stdin); print(d["type"], len(d["points"]))')"

# A machine with a line: its tags move under it, the old topics are cleared.
api POST /forecast/assets '{"name":"Pressa 1","description":"Pressa idraulica","line":"Linea A","equipment_type":"press","state_tag_id":null,"tag_ids":[3]}' > /dev/null
ASSET=$(json '["id"]')
MACHINE=uns/2/plant/line/linea-a/pressa-1
for _ in $(seq 20); do
	[ "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT topic FROM uns_retained WHERE tag_id = 3 AND kind = 'value'")" == "$MACHINE/mb-dint" ] && break
	sleep 0.5
done
check "a tag bound to a machine lives under the machine and its line" "$MACHINE/mb-dint" \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT topic FROM uns_retained WHERE tag_id = 3 AND kind = 'value'")"
sleep 2
cold "$RD_USER" "$RD_PASS" 'uns/2/#' > "$WORK/uns-machine.txt"
check "its value is there at once, retained" 1 "$(grep -c "^$MACHINE/mb-dint {\"tag_id\":3" "$WORK/uns-machine.txt")"
check "the machine's metadata says what it is" "press Pressa 1 1" \
	"$(grep "^$MACHINE/_meta " "$WORK/uns-machine.txt" | head -1 | cut -d' ' -f2- |
		python3 -c 'import sys,json; d=json.load(sys.stdin); print(d["type"], d["name"], len(d["points"]))')"
check "the old topic of the moved tag is cleared" 0 "$(grep -c '^uns/2/plant/line/_unassigned/mb/mb-dint ' "$WORK/uns-machine.txt")"

# The PLC goes to another gateway: the machine's tag keeps its topic.
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qc "UPDATE tags SET gateway_id = 2 WHERE id = 3"
api PUT /tags/3 '{"historize":true}' > /dev/null
for _ in $(seq 20); do
	cold "$RD_USER" "$RD_PASS" "$MACHINE/mb-dint/_meta" > "$WORK/uns-moved.txt"
	grep -q '"protocol":"S7"' "$WORK/uns-moved.txt" && break
	sleep 0.5
done
check "moved to another gateway (the metadata says S7 now), the topic is the same" "S7 $MACHINE/mb-dint" \
	"$(cut -d' ' -f2- "$WORK/uns-moved.txt" | tail -1 | python3 -c 'import sys,json; d=json.load(sys.stdin); print(d["protocol"], d["topic"])')"
check "and nothing was cleared or moved for it" "$MACHINE/mb-dint" \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT topic FROM uns_retained WHERE tag_id = 3 AND kind = 'value'")"

# A tag deleted: its retained value and metadata are cleared.
api POST /tags '{"gateway_id":2,"code":"DB1.DBW20","alias":"da_cancellare","data_type":"INT","historize":false}' > /dev/null
DEL=$(json '["id"]')
for _ in $(seq 20); do [ -n "$(cold "$RD_USER" "$RD_PASS" 'uns/2/plant/line/_unassigned/s7/da-cancellare/_meta')" ] && break; sleep 0.5; done
check "a new tag's metadata appears" 1 "$(cold "$RD_USER" "$RD_PASS" 'uns/2/plant/line/_unassigned/s7/da-cancellare/_meta' | grep -c "\"tag_id\":$DEL")"
api DELETE "/tags/$DEL" > /dev/null
sleep 3
check "deleted, its topics are cleared" 0 "$(cold "$RD_USER" "$RD_PASS" 'uns/2/plant/line/_unassigned/s7/da-cancellare/#' | wc -l | tr -d ' ')"

# Tenants: the rival's login reads its own tree, and nothing of ours.
check "another organization's login receives nothing of this one" 0 \
	"$(cold "$RV_USER" "$RV_PASS" 'uns/2/#' | wc -l | tr -d ' ')"
check "not even through a wider filter" 0 "$(cold "$RV_USER" "$RV_PASS" '#' | grep -c '^uns/2/')"
check "while it reads its own tree (its tag's metadata)" 1 \
	"$(cold "$RV_USER" "$RV_PASS" "uns/$RIVAL/#" | grep -c "/rival-tag/_meta {\"tag_id\":$RTAG")"

# Writes: …/{measure}/_set, only for a login allowed to write.
SET=uns/2/plant/line/_unassigned/s7/s7-int/_set
mosquitto_pub -h 127.0.0.1 -u "$WR_USER" -P "$WR_PASS" -q 1 -t "$SET" -m "{\"value\":4242,\"ts\":$(now_ms)}"
sleep 3
check "_set writes the value to the PLC (through the driver)" 4242 "$(state 's["s7_db1_int_2"]')"
mosquitto_pub -h 127.0.0.1 -u "$RD_USER" -P "$RD_PASS" -q 1 -t "$SET" -m "{\"value\":1,\"ts\":$(now_ms)}"
mosquitto_pub -h 127.0.0.1 -u "$ORG_MQTT_USER" -P "$ORG_MQTT_PASS" -q 1 -t "$SET" -m "{\"value\":2,\"ts\":$(now_ms)}"
mosquitto_pub -h 127.0.0.1 -u "$RV_USER" -P "$RV_PASS" -q 1 -t "$SET" -m "{\"value\":3,\"ts\":$(now_ms)}"
sleep 3
check "a read-only login, the edge's and another organization's cannot write" 4242 "$(state 's["s7_db1_int_2"]')"
mosquitto_pub -h 127.0.0.1 -u "$WR_USER" -P "$WR_PASS" -q 1 -r -t "$SET" -m "{\"value\":5,\"ts\":$(now_ms)}"
sleep 3
# Published with the retained flag it is carried out once, as it arrives, and
# removed from the broker: nothing is left to replay at the next restart.
check "a write request published retained is carried out once" 5 "$(state 's["s7_db1_int_2"]')"
check "and removed from the broker, so it never replays" 0 "$(cold "$WR_USER" "$WR_PASS" "$SET" | wc -l | tr -d ' ')"
check "UNS writes audited (the two carried out, none refused)" "2 0" \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FILTER (WHERE success), count(*) FILTER (WHERE NOT success) FROM audit_logs WHERE action = 'tag.write' AND username = 'uns:org-2'" | tr '|' ' ')"
api POST "/organizations/2/mqtt-clients/$(api GET /organizations/2/mqtt-clients > /dev/null; python3 -c "import json; print([c['id'] for c in json.load(open('$WORK/last.json')) if c['username']=='$WR_USER'][0])")/write" '{"can_write":false}' > /dev/null
sleep 1
mosquitto_pub -h 127.0.0.1 -u "$WR_USER" -P "$WR_PASS" -q 1 -t "$SET" -m "{\"value\":6,\"ts\":$(now_ms)}"
sleep 3
check "the write grant withdrawn, the same login no longer writes" 5 "$(state 's["s7_db1_int_2"]')"

# Alarm transitions are events under the machine.
timeout 20 mosquitto_sub -h 127.0.0.1 -u "$RD_USER" -P "$RD_PASS" -t 'uns/2/+/+/+/+/_events/alarm' -C 1 -W 15 > "$WORK/uns-alarm.txt" 2> /dev/null &
ALARM_SUB=$!
sleep 1
api PUT /tags/6/alarms '[{"alarm_type":"high","threshold":5000,"severity":"warning","message":"troppo alto","enabled":true}]' > /dev/null
sleep 3
write 6 6000 > /dev/null
wait "$ALARM_SUB"
check "an alarm transition is published under its machine (…/_events/alarm)" "ACTIVE NORMAL 6" \
	"$(python3 -c "import json; d=json.load(open('$WORK/uns-alarm.txt')); print(d['status'], d['previous'], d['tag_id'])" 2> /dev/null)"

echo "== Calculated tags and rules"
# A web server of somebody else's: the organization's webhook and the Slack
# channel (set up with the infrastructure) both post here.
cat > "$WORK/hooks.py" << 'PY'
import http.server, sys
out = sys.argv[1]
class H(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get('Content-Length', 0))).decode('utf-8', 'replace')
        with open(out, 'a') as f:
            f.write(self.path + ' ' + body.replace('\n', ' ') + '\n')
        self.send_response(200)
        self.end_headers()
    def log_message(self, *a):
        pass
http.server.HTTPServer(('127.0.0.1', 18093), H).serve_forever()
PY
python3 -I "$WORK/hooks.py" "$WORK/hooks.txt" &
PIDS+=($!)
# The simulator: the LoRaWAN tag (no driver polls it here), published as a
# device would, on its own namespace topic.
LORA_TOPIC=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT topic FROM uns_retained WHERE tag_id = 13 AND kind = 'value'")
[ -z "$LORA_TOPIC" ] && LORA_TOPIC=uns/2/plant/line/_unassigned/lora/lora-tag
lora() { pub -q 1 -r -t "$LORA_TOPIC" -m "{\"tag_id\":13,\"org_id\":2,\"v\":$1,\"ts\":$(now_ms),\"q\":0}"; }
lora 1
check "a calculated tag is created in an area" 201 \
	"$(api POST /calculated-tags '{"alias":"lora_doppio","area_id":1,"unit":"kW","expression":"lora_tag * 2"}')"
C1=$(json '["tag_id"]')
check "it reads the tag it names, of its own organization" "[13]" "$(json '["inputs"]' | python3 -c 'import sys,ast; print([i["id"] for i in ast.literal_eval(sys.stdin.read())])')"
api POST /calculated-tags "{\"alias\":\"lora_piu_uno\",\"area_id\":1,\"expression\":\"t$C1 + 1\"}" > /dev/null
C2=$(json '["tag_id"]')
check "a three-level chain" 201 "$(api POST /calculated-tags "{\"alias\":\"lora_per_dieci\",\"area_id\":1,\"expression\":\"tag(\\\"lora_piu_uno\\\") * 10\"}")"
C3=$(json '["tag_id"]')
CALC_NODE=uns/2/plant/line/_unassigned/calculated
sleep 3
# A value from the simulator: the calculated tag on its topic within a second.
timeout 10 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -R -C 1 -W 8 -t "$CALC_NODE/lora-doppio" > "$WORK/calc1.txt" 2> /dev/null &
SUB1=$!
timeout 10 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -R -C 1 -W 8 -t "$CALC_NODE/lora-per-dieci" > "$WORK/calc3.txt" 2> /dev/null &
SUB3=$!
# Sparkplug B (docs/adr/0002): the area's gateway of calculated tags is an
# edge node of its own, as every driver's gateway is.
timeout 10 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -t 'spBv1.0/org-2/DDATA/#' -W 6 -F '%t' > "$WORK/calc-spb.txt" 2> /dev/null &
SUBS=$!
sleep 1
T0=$(now_ms)
lora 21.5
wait "$SUB1"
T1=$(now_ms)
wait "$SUB3"
wait "$SUBS"
check "and as a Sparkplug B metric of the calculated gateway's edge node" 1 \
	"$(grep -c '^spBv1.0/org-2/DDATA/calculated_[0-9]*/calculated$' "$WORK/calc-spb.txt" | awk '{print ($1>0)}')"
check "the calculated value is on its own topic (tag id, value, good quality)" "$C1 43.0 0" \
	"$(python3 -c "import json; d=json.load(open('$WORK/calc1.txt')); print(d['tag_id'], float(d['v']), d['q'])" 2> /dev/null)"
check "within a second of the simulator's value" 1 "$([ $((T1 - T0)) -lt 1000 ] && echo 1 || echo "0 ($((T1 - T0)) ms)")"
check "the chain settles: (21.5 × 2 + 1) × 10" 440 \
	"$(python3 -c "import json; print(round(json.load(open('$WORK/calc3.txt'))['v'], 6))" 2> /dev/null | sed 's/\.0$//')"
for _ in $(seq 20); do
	[ "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM tag_history WHERE tag_id = $C3 AND value = 440")" != 0 ] && break
	sleep 0.25
done
check "and stored in history like a driver's value" "43 440" \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT (SELECT value FROM tag_history WHERE tag_id = $C1 ORDER BY time DESC LIMIT 1), (SELECT value FROM tag_history WHERE tag_id = $C3 ORDER BY time DESC LIMIT 1)" | tr '|' ' ')"
check "core-api shows it like any tag" 440 "$(api GET "/tags/$C3/current" > /dev/null; json '["v"]' | sed 's/\.0$//')"
check "a cycle is refused with a clear 400" "400 dependency_cycle" \
	"$(api PUT "/calculated-tags/$C1" "{\"expression\":\"t$C3 / 10\"}") $(json '["code"]')"
grep -q "→" "$WORK/last.json" && echo "        ($(json '["error"]'))"
check "an expression that does not compile is refused, with where" "400 invalid_expression" \
	"$(api POST /calculated-tags/test '{"expression":"lora_tag *"}') $(json '["code"]')"
check "the test evaluates now without saving (a window over the history)" "200 21.5" \
	"$(api POST /calculated-tags/test '{"expression":"max(lora_tag, \"1m\")"}') $(json '["value"]')"
check "a calculated tag is not written" 409 "$(write "$C1" 5)"
check "one read by another cannot be deleted" "409 in_use" "$(api DELETE "/calculated-tags/$C2") $(json '["code"]')"
check "the dependency view" "t13 t$C1 t$C2 t$C3" \
	"$(api GET "/calculated-tags/dependencies?tag_id=$C2" > /dev/null; python3 -c "import json; d=json.load(open('$WORK/last.json')); print(' '.join(sorted(n['id'] for n in d['nodes'])))")"
sleep 6
check "the list shows the last value and no error" "43.0 " \
	"$(api GET /calculated-tags > /dev/null; python3 -c "import json; d=[c for c in json.load(open('$WORK/last.json')) if c['tag_id']==$C1][0]['status']; print(float(d['last_value']), d['last_error'])")"

# Tenants: the rival cannot read our tags through an expression.
RAREA=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT a.id FROM areas a JOIN sites s ON s.id = a.site_id WHERE s.org_id = $RIVAL LIMIT 1")
check "another organization cannot name our tag by id" "400 invalid_expression" \
	"$(rapi POST /calculated-tags "{\"alias\":\"furto\",\"area_id\":$RAREA,\"expression\":\"t13 * 2\"}") $(json '["code"]')"
check "nor by alias" "400 invalid_expression" \
	"$(rapi POST /calculated-tags "{\"alias\":\"furto\",\"area_id\":$RAREA,\"expression\":\"lora_tag * 2\"}") $(json '["code"]')"
check "nor peek at its value with a test" 400 "$(rapi POST /calculated-tags/test '{"expression":"t13"}')"
check "nor build a rule on it" 400 "$(rapi POST /rules '{"name":"x","condition":"t13 > 1"}')"
check "nor put a calculated tag in our area" 400 "$(rapi POST /calculated-tags "{\"alias\":\"x\",\"area_id\":1,\"expression\":\"t$RTAG\"}")"
check "and sees none of ours" "200 0" "$(rapi GET /calculated-tags) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
check "while its own works" 201 "$(rapi POST /calculated-tags "{\"alias\":\"rival_calc\",\"area_id\":$RAREA,\"expression\":\"rival_tag + 1\"}")"

# A rule: lora_tag above 50 for 2 seconds; clears below 40.
api POST /organizations/2/webhooks '{"url":"http://127.0.0.1:18093/hook","events":["rule.active","rule.cleared"]}' > /dev/null
RULE_BODY='{"name":"LoRa alto","condition":"lora_tag > 50","clear_condition":"lora_tag < 40","for_ms":2000,"severity":"critical",
	"actions":[{"type":"alarm","tag_id":13,"message":"LoRa sopra 50"},{"type":"write","tag_id":6,"value":777},
	{"type":"write","tag_id":6,"value":-1,"when":"cleared"},{"type":"notify","channels":["slack"]},{"type":"webhook","when":"both"}]}'
check "a rule that writes a calculated tag is refused" 400 \
	"$(api POST /rules "{\"name\":\"x\",\"condition\":\"lora_tag > 1\",\"actions\":[{\"type\":\"write\",\"tag_id\":$C1,\"value\":1}]}")"
check "a rule is created" 201 "$(api POST /rules "$RULE_BODY")"
RID=$(json '["id"]')
sleep 2
rstate() { api GET "/rules/$RID" > /dev/null; json '["state"]["state"]'; }
open_rule_alarms() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM alarm_events WHERE tag_id = 13 AND alarm_type = 'rule' AND $1"; }
S7_BEFORE=$(state 's["s7_db1_int_2"]')
lora 60
sleep 1
check "true for less than its duration: pending, nothing done yet" "pending 0 $S7_BEFORE" \
	"$(rstate) $(open_rule_alarms "status = 'ACTIVE'") $(state 's["s7_db1_int_2"]')"
for _ in $(seq 20); do [ "$(rstate)" == active ] && break; sleep 0.25; done
check "held for 2 s: active" active "$(rstate)"
for _ in $(seq 20); do [ "$(state 's["s7_db1_int_2"]')" == 777 ] && break; sleep 0.25; done
check "its alarm is open" 1 "$(open_rule_alarms "status = 'ACTIVE' AND clear_time IS NULL")"
check "its write reached the PLC (the audited write path)" "777 1" \
	"$(state 's["s7_db1_int_2"]') $(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM audit_logs WHERE action = 'tag.write' AND username = 'rule:org-2' AND success")"
for _ in $(seq 20); do grep -q 'rule.active' "$WORK/hooks.txt" 2> /dev/null && grep -q 'LoRa alto' <(grep '^/slack' "$WORK/hooks.txt") && break; sleep 0.25; done
check "its webhook was called" 1 "$(grep -c '^/hook .*"event":"rule.active"' "$WORK/hooks.txt")"
check "its notification went out (Slack)" 1 "$([ "$(grep '^/slack' "$WORK/hooks.txt" | grep -c 'LoRa alto')" -ge 1 ] && echo 1 || echo 0)"
lora 45
sleep 1
check "within the hysteresis it stays active" active "$(rstate)"
lora 30
for _ in $(seq 20); do [ "$(rstate)" == cleared ] && break; sleep 0.25; done
check "below the clear condition: cleared" cleared "$(rstate)"
for _ in $(seq 20); do [ "$(open_rule_alarms "status = 'CLEARED'")" == 1 ] && [ "$(state 's["s7_db1_int_2"]')" == -1 ] && break; sleep 0.25; done
check "its alarm cleared, its clearing write done" "1 0 -1" \
	"$(open_rule_alarms "status = 'CLEARED'") $(open_rule_alarms "clear_time IS NULL") $(state 's["s7_db1_int_2"]')"
check "the webhook told of the clearing" 1 "$(grep -c '^/hook .*"event":"rule.cleared"' "$WORK/hooks.txt")"
check "every transition recorded with what its actions did" "pending active cleared" \
	"$(api GET "/rules/$RID/events" > /dev/null; python3 -c "
import json; ev = json.load(open('$WORK/last.json'))[::-1]
print(' '.join(e['to'] for e in ev if all(o['ok'] for o in (e['outcome'] or []))))")"
check "CLI: calc list" 1 "$(OPENEDGE_TOKEN=$TOKEN OPENEDGE_ORG_ID=2 "$WORK/cli" calc list 2>&1 | grep -c lora_per_dieci)"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"test_expression","arguments":{"expression":"lora_tag + 0.5"}}}' \
	| OPENEDGE_TOKEN=$TOKEN OPENEDGE_ORG_ID=2 timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-calc.out" 2> /dev/null
check "MCP: test_expression" 1 "$(grep -c '30.5' "$WORK/mcp-calc.out")"

kill "$DATA_SUB" 2> /dev/null; wait "$DATA_SUB" 2> /dev/null
check "nothing was published on the old data/ tree" 0 "$(wc -l < "$WORK/data-tree.txt" | tr -d ' ')"
check "nothing in the code publishes or subscribes data/ any more" 0 \
	"$(grep -rnE '"data/|data/#|data/%s' --include=*.go services internal test/load | grep -v '_test.go' | wc -l | tr -d ' ')"

echo "== Scheduled reports: a daily report by email, the archive, signed links, tenants"
# A test SMTP relay that keeps every message, and the platform's email
# settings pointed at it (no STARTTLS, no login).
python3 -I test/acceptance/smtpsink.py 18025 "$WORK/mail" > "$WORK/smtp.log" 2>&1 &
PIDS+=($!)
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qc "INSERT INTO global_settings (key, value) VALUES
	('notif_email_enabled', 'true'), ('notif_email_smtp_host', '127.0.0.1'), ('notif_email_smtp_port', '18025'),
	('notif_email_use_tls', 'false'), ('notif_email_from', 'openedge@acceptance.test')
	ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value"
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qc "UPDATE users SET email = 'operatore@acceptance.test' WHERE username = 'operatore'"
# Yesterday in Rome, one reading every hour on a tag nothing else writes, a
# reading the day before (the counter's start) and one today (outside the
# period), and an alarm. The tag holds each reading until the next one: what
# the day is worth does not depend on today's reading.
RTZ=Europe/Rome
YDAY=$(python3 -c "import datetime, zoneinfo; print(datetime.datetime.now(zoneinfo.ZoneInfo('$RTZ')).date() - datetime.timedelta(days=1))")
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qc "
	INSERT INTO tag_history (time, tag_id, value, source)
	SELECT (TIMESTAMP '$YDAY 00:30' + make_interval(hours => h)) AT TIME ZONE '$RTZ', 13, 1000 + 10 * h + (h % 3) * 0.25, 'acceptance'
	FROM generate_series(0, 23) h;
	INSERT INTO tag_history (time, tag_id, value, source) VALUES
		((TIMESTAMP '$YDAY 00:00' - INTERVAL '1 hour') AT TIME ZONE '$RTZ', 13, 990, 'acceptance'),
		((TIMESTAMP '$YDAY 00:10' + INTERVAL '1 day') AT TIME ZONE '$RTZ', 13, 99999, 'acceptance');
	INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, value_at_trigger, trigger_time)
	VALUES (13, 'ACTIVE', 'HIGH', 'critical', 'Soglia superata (prova)', 1100, (TIMESTAMP '$YDAY 10:05') AT TIME ZONE '$RTZ')"
# What the report must say, straight from the history.
# By time: a value counts for as long as it lasted, and the day begins with
# the one of the evening before.
check "the tag of the report is a stair on trends" "200 1" "$(stairs 13) $(json '["updated"]')"
read -r EXP_AVG EXP_MIN EXP_MAX EXP_LAST EXP_DELTA < <(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAF ' ' -c "
	WITH day AS (SELECT TIMESTAMP '$YDAY' AT TIME ZONE '$RTZ' AS a, (TIMESTAMP '$YDAY' + INTERVAL '1 day') AT TIME ZONE '$RTZ' AS b),
	held AS (SELECT greatest(time, a) AS since, lead(time, 1, b) OVER (ORDER BY time) AS until, value, a FROM tag_history, day WHERE tag_id = 13 AND time < b),
	d AS (SELECT since, extract(epoch FROM until - since) AS secs, value FROM held WHERE until > a)
	SELECT sum(value * secs) / sum(secs), min(value), max(value), (array_agg(value ORDER BY since DESC))[1],
		(array_agg(value ORDER BY since DESC))[1] - (array_agg(value ORDER BY since))[1] FROM d")
check "the history API says the same of that day" "True" \
	"$(api GET "/history/query?tag_ids=13&start=yesterday&end=today&interval=1d&tz=$RTZ&functions=average,min,max,last,increase" > /dev/null
	python3 -c "
import json; c = json.load(open('$WORK/last.json'))['series'][0]['columns']
print(all(abs(c[f][0] - x) < 1e-6 for f, x in zip(['average', 'min', 'max', 'last', 'increase'], [$EXP_AVG, $EXP_MIN, $EXP_MAX, $EXP_LAST, $EXP_DELTA])))")"
"$WORK/cli" history query lora_tag --start yesterday --end today --interval 1d --tz "$RTZ" --functions average --json > "$WORK/cli-history.json" 2>&1
check "so does the CLI, that finds the tag by name" "True" \
	"$(python3 -c "import json; print(abs(json.load(open('$WORK/cli-history.json'))['series'][0]['columns']['average'][0] - $EXP_AVG) < 1e-6)")"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"query_history\",\"arguments\":{\"tags\":[\"lora_tag\"],\"start\":\"yesterday\",\"end\":\"today\",\"interval\":\"1d\",\"tz\":\"$RTZ\",\"functions\":[\"average\"]}}}" \
	| timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-history.out" 2> "$WORK/mcp-history.log"
check "and the MCP server" "True" "$(python3 -c "
import json; r = json.loads(open('$WORK/mcp-history.out').read().splitlines()[1])['result']
print(abs(json.loads(r['content'][0]['text'])['series'][0]['rows'][0][1] - $EXP_AVG) < 0.001)")"
check "reports settings: the organization's time zone" 200 \
	"$(api PUT /reports/settings "{\"timezone\":\"$RTZ\",\"retention_days\":30,\"link_threshold_kb\":5120,\"link_ttl_hours\":24}")"
TPL='{"name":"Giornaliero","definition":{"title":"Report giornaliero","header":{"show_organization":true,"site_id":1},
	"sections":[{"type":"table","title":"Misure","tags":[13],"aggregates":["avg","min","max","last"]},
	{"type":"kpi","title":"Contatore","tiles":[{"label":"Consumo","tag_id":13,"aggregate":"delta","unit":"kWh"}]},
	{"type":"chart","title":"Andamento","tags":[13],"chart":"line","interval":"hour"},
	{"type":"alarms","title":"Allarmi","list":true}]}}'
check "the operator without the permission cannot create a template" 403 "$(aapi POST /reports/templates "$TPL")"
check "an administrator creates the template" 201 "$(api POST /reports/templates "$TPL")"
RTPL=$(json '["id"]')
check "a template naming another organization's tag is refused" 400 \
	"$(api POST /reports/templates "{\"name\":\"x\",\"definition\":{\"title\":\"x\",\"sections\":[{\"type\":\"table\",\"tags\":[$RTAG]}]}}")"
# Daily, at the next minute in Rome: the schedule's first run is now.
CRON=$(python3 -c "import datetime, zoneinfo; t = datetime.datetime.now(zoneinfo.ZoneInfo('$RTZ')) + datetime.timedelta(minutes=1); print(t.minute, t.hour, '* * *')")
check "a daily schedule for yesterday, to a user and an outside address" 201 "$(api POST /reports/schedules \
	"{\"template_id\":$RTPL,\"name\":\"Ogni giorno\",\"cron\":\"$CRON\",\"period\":{\"kind\":\"day\",\"offset\":-1},\"formats\":[\"pdf\",\"xlsx\"],
	\"recipients\":{\"user_ids\":[2],\"emails\":[\"direzione@cliente.test\"]}}")"
RSCH=$(json '["id"]')
for _ in $(seq 100); do [ -f "$WORK/mail/001.eml" ] && break; sleep 1; done
"$BACNET_PY" -I test/acceptance/reportmail.py "$WORK/mail/001.eml" > "$WORK/mail1.json" 2> "$WORK/mail1.err"
mail() { python3 -c "import json; m=json.load(open('$WORK/$1')); print($2)"; }
check "the scheduled report arrives, to both recipients" "direzione@cliente.test operatore@acceptance.test" \
	"$(mail mail1.json "' '.join(sorted(m['envelope_to']))")"
check "with a PDF and an Excel attached" "application/pdf application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" \
	"$(mail mail1.json "' '.join(a['type'] for a in m['attachments'])")"
check "the Excel numbers are the day's history (avg, min, max, last)" "True" \
	"$(mail mail1.json "all(abs(a - b) < 1e-6 for a, b in zip(next(r for r in m['xlsx_rows'] if r and r[0] == 'lora_tag')[2:6], [$EXP_AVG, $EXP_MIN, $EXP_MAX, $EXP_LAST]))")"
check "the counter's growth over the day (from the reading before it)" "True" \
	"$(mail mail1.json "abs(next(r for r in m['xlsx_rows'] if r and r[0] == 'Consumo')[1] - $EXP_DELTA) < 1e-6")"
itnum() { python3 -c "print(f'{$1:,.2f}'.replace(',', '_').replace('.', ',').replace('_', '.'))"; }
check "the PDF says the same, in Italian figures" "True" \
	"$(mail mail1.json "all(x in next(l for l in m['pdf_text'].splitlines() if l.startswith('lora_tag')) for x in '$(itnum "$EXP_AVG") $(itnum "$EXP_MIN") $(itnum "$EXP_MAX") $(itnum "$EXP_LAST")'.split())")"
check "and lists yesterday's alarm, not today's reading" "True False" \
	"$(mail mail1.json "'Soglia superata (prova)' in m['pdf_text'], '99.999' in m['pdf_text']")"
for _ in $(seq 20); do api GET "/reports/schedules/$RSCH" > /dev/null; [ "$(json '["last_status"]')" == ok ] && break; sleep 1; done
check "the schedule ran and moves to tomorrow" "ok True" \
	"$(json '["last_status"]') $(python3 -c "import json, datetime; d=json.load(open('$WORK/last.json')); print(datetime.datetime.fromisoformat(d['next_run_at']) - datetime.datetime.now(datetime.timezone.utc) > datetime.timedelta(hours=23))")"
api GET /reports/archive > /dev/null
RARC=$(json '[0]["id"]')
check "the report is in the archive, sent" "sent attachments pdf,xlsx" \
	"$(json '[0]["delivery_status"]') $(json '[0]["delivery"]["mode"]') $(python3 -c "import json; print(','.join(f['format'] for f in json.load(open('$WORK/last.json'))[0]['files']))")"
check "the operator reads the archive and downloads the file" "200 200" \
	"$(aapi GET /reports/archive) $(curl -s -o "$WORK/arch.pdf" -w '%{http_code}' "$API/reports/archive/$RARC/files/pdf" -H "Authorization: Bearer $USER_TOKEN")"
check "the archived file is the one that was sent" "%PDF-" "$(head -c 5 "$WORK/arch.pdf")"
# Above the size threshold the email carries signed links instead.
api PUT /reports/settings "{\"timezone\":\"$RTZ\",\"retention_days\":30,\"link_threshold_kb\":0,\"link_ttl_hours\":24}" > /dev/null
check "run now" 202 "$(api POST "/reports/schedules/$RSCH/run")"
for _ in $(seq 60); do [ -f "$WORK/mail/002.eml" ] && break; sleep 1; done
"$BACNET_PY" -I test/acceptance/reportmail.py "$WORK/mail/002.eml" > "$WORK/mail2.json" 2> "$WORK/mail2.err"
check "a large report goes out as two links, nothing attached" "2 0" "$(mail mail2.json "len(m['links']), len(m['attachments'])")"
LINK=$(mail mail2.json "m['links'][0]")
check "the signed link downloads the report without signing in" 200 "$(curl -s -o "$WORK/link.bin" -w '%{http_code}' "$LINK")"
check "it is the report" True "$(python3 -c "d=open('$WORK/link.bin','rb').read(); print(d[:5] == b'%PDF-' or d[:2] == b'PK')")"
# Change a character well inside the signature, not the last one: the last
# base64 character carries padding bits the decoder ignores, so changing it
# can leave the signature valid.
BAD_LINK=$(python3 -c "import sys; l=sys.argv[1]; i=len(l)-10; print(l[:i] + ('B' if l[i] == 'A' else 'A') + l[i+1:])" "$LINK")
check "a link with a changed signature is refused" 410 "$(curl -s -o /dev/null -w '%{http_code}' "$BAD_LINK")"
api POST "/reports/archive/$RARC/link" '{"format":"pdf","ttl_seconds":3}' > /dev/null
SHORT=$(json '["path"]')
check "a short link works" 200 "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:18081$SHORT")"
sleep 4
check "and expires" 410 "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:18081$SHORT")"
# Another organization's administrator sees none of it.
check "org B: the archive is empty" "200 0" "$(rapi GET /reports/archive) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
check "org B: org A's report is not found" 404 "$(rapi GET "/reports/archive/$RARC")"
check "org B: nor its file" 404 "$(rapi GET "/reports/archive/$RARC/files/pdf")"
check "org B: nor a link to it" 404 "$(rapi POST "/reports/archive/$RARC/link" '{"format":"pdf"}')"
check "org B: org A's template, schedule and report cannot be touched" "404 404 404" \
	"$(rapi GET "/reports/templates/$RTPL") $(rapi POST "/reports/schedules/$RSCH/run") $(rapi DELETE "/reports/archive/$RARC")"
check "org B: org A's tag cannot go in its template" 400 \
	"$(rapi POST /reports/templates '{"name":"spia","definition":{"title":"x","sections":[{"type":"table","tags":[13]}]}}')"
check "org B: asking for org A by header is refused" 403 \
	"$(curl -s -o /dev/null -w '%{http_code}' "$API/reports/archive" -H "Authorization: Bearer $RTOKEN" -H 'X-Organization-ID: 2')"
api PUT "/reports/schedules/$RSCH" "{\"template_id\":$RTPL,\"name\":\"Ogni giorno\",\"cron\":\"$CRON\",\"period\":{\"kind\":\"day\",\"offset\":-1},\"enabled\":false}" > /dev/null

echo "== Sparkplug B: every driver an edge node, read and commanded by a host that is not OpenEdge"
# The host (test/acceptance/sparkplug_host.py) decodes with Eclipse Tahu's
# schema and encodes with pysparkplug. It logs in as an external system of
# the organization with the write grant: births, data and deaths of org-2,
# and DCMD/NCMD to org-2's edge nodes only.
read -r SP_USER SP_PASS < <(mqtt_login 2 '{"description":"Host Sparkplug","can_write":true}')
read -r RW_USER RW_PASS < <(mqtt_login "$RIVAL" '{"description":"Rival Sparkplug host","can_write":true}')
SPB=$WORK/spb.jsonl
: > "$SPB"
"$BACNET_PY" -I test/acceptance/sparkplug_host.py listen --user "$SP_USER" --password "$SP_PASS" --group org-2 --out "$SPB" \
	> "$WORK/spb-host.log" 2>&1 &
SPB_PID=$!
PIDS+=($SPB_PID)
host() { "$BACNET_PY" -I test/acceptance/sparkplug_host.py "$@" --group org-2; }
# spb EXPR: a Python expression over L, the messages the host has seen.
spb() { python3 -c "import json; L=[json.loads(l) for l in open('$SPB')]; print($1)"; }
spbwait() { # spbwait EXPR: until EXPR holds (20 s)
	for _ in $(seq 40); do [ "$(spb "$1")" == True ] && return 0; sleep 0.5; done
	return 1
}
MB_NODE=mb_1
BMS_NODE=bms_$BMS
sleep 2
# Births are not retained (Sparkplug 3.0): a host that comes later asks.
host rebirth --user "$SP_USER" --password "$SP_PASS" --node "$MB_NODE"
spbwait "any(m['type']=='DBIRTH' and m['node']=='$MB_NODE' for m in L)"
check "a rebirth request (NCMD) is answered by NBIRTH, seq 0, with bdSeq and Node Control/Rebirth" "True 0 True True" \
	"$(spb "(lambda b: (True, b['seq'], any(x['name']=='bdSeq' for x in b['metrics']), any(x['name']=='Node Control/Rebirth' for x in b['metrics'])))([m for m in L if m['type']=='NBIRTH' and m['node']=='$MB_NODE'][-1])" | tr -d '(),')"
check "the gateway's device is born with every measure, aliased by its tag id" "1 2 4 5" \
	"$(spb "' '.join(str(x['alias']) for x in sorted([m for m in L if m['type']=='DBIRTH' and m['node']=='$MB_NODE' and m['device']=='mb'][-1]['metrics'], key=lambda x: x['alias'] or 0) if x['alias'] and x['alias'] < 2**40)")"
# Tag 1 is scaled (0..27648 raw, 0..100 engineering): a double, with its range.
check "types and properties from the tag (scaled INT, BOOL, REAL; tagId, range, unsTopic)" "DOUBLE BOOLEAN DOUBLE 1 0.0 100.0 uns/2/plant/line/_unassigned/mb/mb-setpoint" \
	"$(spb "(lambda d: ' '.join([d['mb-setpoint']['datatype'], d['mb-bit']['datatype'], d['mb-real']['datatype'], str(d['mb-setpoint']['properties']['tagId']), str(d['mb-setpoint']['properties']['engLow']), str(d['mb-setpoint']['properties']['engHigh']), d['mb-setpoint']['properties']['unsTopic']]))({x['name']: x for x in [m for m in L if m['type']=='DBIRTH' and m['device']=='mb'][-1]['metrics']})")"
write 1 25 > /dev/null
spbwait "any(m['type']=='DDATA' and m['node']=='$MB_NODE' and any(x['alias']==1 and x['value']==25 for x in m['metrics']) for m in L)"
check "a change is reported by exception (DDATA), by alias, resolved from the birth" "mb-setpoint 25.0" \
	"$(spb "' '.join(str(v) for v in [(x['name'], x['value']) for m in L if m['type']=='DDATA' and m['node']=='$MB_NODE' for x in m['metrics'] if x['alias']==1][-1])")"
check "the node's sequence numbers run unbroken" True "$(spb "all(m['seq_ok'] for m in L if m['node']=='$MB_NODE')")"
host dcmd --user "$SP_USER" --password "$SP_PASS" --node "$MB_NODE" --device mb --name mb-setpoint --type DOUBLE --value 75
sleep 3
check "Modbus: a DCMD by metric name reaches the PLC, in engineering units (75 of 0..100 = 20736)" 20736 "$(state 's["modbus_hr_0"]')"
check "carried out on the write path, audited as sparkplug:org-2" 1 \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM audit_logs WHERE action = 'tag.write' AND username = 'sparkplug:org-2' AND success")"
host dcmd --user "$RD_USER" --password "$RD_PASS" --node "$MB_NODE" --device mb --name mb-setpoint --type DOUBLE --value 10
host dcmd --user "$RW_USER" --password "$RW_PASS" --node "$MB_NODE" --device mb --name mb-setpoint --type DOUBLE --value 20
host dcmd --user "$ORG_MQTT_USER" --password "$ORG_MQTT_PASS" --node "$MB_NODE" --device mb --name mb-setpoint --type DOUBLE --value 30
host dcmd --user "$SP_USER" --password "$SP_PASS" --node "$MB_NODE" --device mb --name mb-setpoint --type DOUBLE --value 500
sleep 3
check "a read-only login, another organization's writer and the edge's login cannot command; out of range is refused" 20736 "$(state 's["modbus_hr_0"]')"
timeout 8 mosquitto_sub -h 127.0.0.1 -u "$RW_USER" -P "$RW_PASS" -t 'spBv1.0/#' -v -W 6 > "$WORK/spb-rival.txt" 2> /dev/null &
RSUB=$!
sleep 1
host rebirth --user "$SP_USER" --password "$SP_PASS" --node "$MB_NODE"
wait "$RSUB"
check "another organization's host sees none of this organization's births" 0 "$(grep -c '^spBv1.0/org-2/' "$WORK/spb-rival.txt")"

# A building protocol: the BACnet controller's points, with their units, and
# a DCMD by alias (the tag id) to its setpoint, at the gateway's priority.
host rebirth --user "$SP_USER" --password "$SP_PASS" --node "$BMS_NODE"
spbwait "any(m['type']=='DBIRTH' and m['node']=='$BMS_NODE' for m in L)"
AI1=$(tid "1001/AI:1")
AV1=$(tid "1001/AV:1")
check "BACnet: the controller's points are born with their unit (engUnit)" "°C" \
	"$(spb "[x['properties'].get('engUnit') for m in L if m['type']=='DBIRTH' and m['node']=='$BMS_NODE' for x in m['metrics'] if x['alias']==$AI1][-1]")"
host dcmd --user "$SP_USER" --password "$SP_PASS" --node "$BMS_NODE" --device bms --alias "$AV1" --type DOUBLE --value 21.5
sleep 4
check "BACnet: a DCMD by alias commands the setpoint at the gateway's priority" "21.5 21.5" \
	"$(bstate 's["av1"]["priority"].get("10"), s["av1"]["present_value"]')"
curl -s "http://127.0.0.1:18097/set?type=analog-input&instance=1&value=24.25" > /dev/null
spbwait "any(m['type']=='DDATA' and m['node']=='$BMS_NODE' and any(x['alias']==$AI1 and x['value']==24.25 for x in m['metrics']) for m in L)"
check "BACnet: a change of value reaches the host as DDATA" True \
	"$(spb "any(m['type']=='DDATA' and m['node']=='$BMS_NODE' and any(x['alias']==$AI1 and x['value']==24.25 for x in m['metrics']) for m in L)")"

# Deaths: a device that stops answering, a driver stopped, a driver killed.
# Each death and birth is looked for after the message the step started
# from, never by counting the host's log once the step is under way: the
# driver polls every 500 ms and is back on a restarted PLC within a second,
# so its DBIRTH can be in the log before a count taken after the restart.
N0=$(spb "len(L)")
kill "${PIDS[0]}"
spbwait "any(m['type']=='DDEATH' and m['node']=='$MB_NODE' and m['device']=='mb' for m in L[$N0:])"
check "the PLC gone: its device dies (DDEATH)" True \
	"$(spb "any(m['type']=='DDEATH' and m['node']=='$MB_NODE' and m['device']=='mb' for m in L[$N0:])")"
# The DBIRTH that counts is one after that DDEATH.
N1=$(spb "next((i + 1 for i in range($N0, len(L)) if L[i]['type']=='DDEATH' and L[i]['node']=='$MB_NODE' and L[i]['device']=='mb'), len(L))")
wait "${PIDS[0]}" 2> /dev/null # its ports are free before it starts again
"$WORK/plcsim" -cert-dir "$WORK/plc-certs" > "$WORK/plcsim4.log" 2>&1 &
PIDS[0]=$!
for _ in $(seq 60); do # a minute: the PLC starts, the driver retries
	[ "$(spb "any(m['type']=='DBIRTH' and m['node']=='$MB_NODE' and m['device']=='mb' for m in L[$N1:])")" == True ] && break
	sleep 1
done
check "back: it is born again (DBIRTH)" True \
	"$(spb "any(m['type']=='DBIRTH' and m['node']=='$MB_NODE' and m['device']=='mb' for m in L[$N1:])")"
BD=$(spb "[x['value'] for m in L if m['type']=='NBIRTH' and m['node']=='$MB_NODE' for x in m['metrics'] if x['name']=='bdSeq'][-1]")
N2=$(spb "len(L)")
pkill -TERM -f "$WORK/driver-modbus"
spbwait "any(m['type']=='NDEATH' and m['node']=='$MB_NODE' for m in L[$N2:])"
check "a driver stopped announces its death (NDEATH) with its session's bdSeq" "$BD" \
	"$(spb "[x['value'] for m in L if m['type']=='NDEATH' and m['node']=='$MB_NODE' for x in m['metrics'] if x['name']=='bdSeq'][-1]")"
host rebirth --user "$SP_USER" --password "$SP_PASS" --node s7_2
spbwait "any(m['type']=='NBIRTH' and m['node']=='s7_2' for m in L)"
BD=$(spb "[x['value'] for m in L if m['type']=='NBIRTH' and m['node']=='s7_2' for x in m['metrics'] if x['name']=='bdSeq'][-1]")
N2=$(spb "len(L)")
pkill -KILL -f "$WORK/driver-s7"
spbwait "any(m['type']=='NDEATH' and m['node']=='s7_2' for m in L[$N2:])"
check "a driver killed: the broker sends its will, the NDEATH of its session" "$BD" \
	"$(spb "[x['value'] for m in L if m['type']=='NDEATH' and m['node']=='s7_2' for x in m['metrics'] if x['name']=='bdSeq'][-1]")"
check "no birth is left retained on the broker" 0 \
	"$(timeout 5 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -t 'spBv1.0/org-2/+/#' -v -W 3 2> /dev/null | grep -c BIRTH)"
check "every message the host saw was decodable Sparkplug B" 0 "$(spb "sum(1 for m in L if 'error' in m)")"
i=0
for d in modbus s7; do
	i=$((i + 1))
	env "${COMMON[@]}" $(driver_env "$i") MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" \
		GATEWAY_ID=$i ORG_ID=2 SPOOL_DIR="$WORK/spool-$i" "$WORK/driver-$d" >> "$WORK/driver-$d.log" 2>&1 &
	PIDS+=($!)
done

found() { read -r n; [ "${n:-0}" -gt 0 ] && echo True || echo False; }
echo "== SNMP: a UPS walked, imported, read, written, its traps made alarms"
# pysnmp (an independent SNMP implementation) plays the UPS's network card:
# v3 authPriv with SHA-256 and AES, the UPS-MIB, ifTable and ENTITY-SENSOR
# objects, SET for the read-write user, traps and informs on request.
"$BACNET_PY" -I test/acceptance/snmpsim.py --address 127.0.0.1:16161 --control 18091 > "$WORK/snmpsim.log" 2>&1 &
PIDS+=($!)
snmpsim() { curl -s "http://127.0.0.1:18091$1"; }
check "an SNMP gateway without its agent is refused" 400 "$(api POST /gateways \
	'{"name":"SBAD","area_id":1,"driver_type":"SNMP","enabled":false,"connection_config":{"version":"2c"}}')"
check "v3 without a user is refused" 400 "$(api POST /gateways \
	'{"name":"SBAD","area_id":1,"driver_type":"SNMP","enabled":false,"connection_config":{"host":"127.0.0.1","version":"3"}}')"
api POST /gateways '{"name":"UPS","area_id":1,"driver_type":"SNMP","scan_rate_ms":1000,"enabled":true,"connection_config":{"host":"127.0.0.1","port":16161,"version":"3","username":"ops","auth_protocol":"SHA256","auth_passphrase":"ops-auth-2026","priv_protocol":"AES","priv_passphrase":"ops-priv-2026","trap_port":11162,"trap_community":"public"}}' > /dev/null
SNMPGW=$(json '["id"]')
env "${COMMON[@]}" $(driver_env "$SNMPGW") MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" SPARKPLUG_ENABLED=true \
	GATEWAY_ID="$SNMPGW" ORG_ID=2 SPOOL_DIR="$WORK/spool-snmp" "$WORK/driver-snmp" > "$WORK/driver-snmp.log" 2>&1 &
PIDS+=($!)
sleep 2
check "walk requested (system, interfaces, UPS-MIB, sensors)" 202 "$(api POST "/gateways/$SNMPGW/snmp/discover" '{}')"
for _ in $(seq 60); do
	api GET "/gateways/$SNMPGW/snmp/objects" > /dev/null
	[ "$(python3 -c "import json; print((json.load(open('$WORK/last.json')).get('discovery') or {}).get('status',''))")" == done ] && break
	sleep 1
done
check "the agent says who it is (v3, authPriv SHA-256/AES)" "UPS-QE1 OpenUPS 3000 network card, firmware 2.4.1" \
	"$(json '["discovery"]["sys_name"]') $(json '["discovery"]["sys_descr"]')"
check "the battery voltage found, named, with the MIB's factor and unit" "upsBatteryVoltage.0 1.3.6.1.2.1.33.1.2.5.0*0.1 V 2724" \
	"$(python3 -c "import json; o=[x for x in json.load(open('$WORK/last.json'))['objects'] if x['oid']=='1.3.6.1.2.1.33.1.2.5.0'][0]; print(o['name'], o['code'], o['unit'], o['value'])")"
check "a sensor of ENTITY-SENSOR-MIB named and scaled by its own columns" "Battery string 1.3.6.1.2.1.99.1.1.1.4.2*0.001 V" \
	"$(python3 -c "import json; o=[x for x in json.load(open('$WORK/last.json'))['objects'] if x['oid']=='1.3.6.1.2.1.99.1.1.1.4.2'][0]; print(o['alias'], o['code'], o['unit'])")"
api POST "/gateways/$SNMPGW/snmp/import" '{"presets":["ups","entity_sensor"],"points":[{"oid":"1.3.6.1.2.1.33.1.9.7.0","name":"Autonomia minima","data_type":"DINT"},{"oid":"1.3.6.1.2.1.2.2.1.8.2"}]}' > /dev/null
check "the UPS's and the sensors' useful values and two objects made tags" "20 0" "$(json '["created"]') $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))['errors']))")"
stid() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM tags WHERE gateway_id = $SNMPGW AND code = '$1'"; }
BATV=$(stid '1.3.6.1.2.1.33.1.2.5.0*0.1')
for _ in $(seq 30); do [ "$(current "$BATV")" == 272.4 ] && break; sleep 1; done
check "the battery voltage read, in volts" 272.4 "$(current "$BATV")"
check "the inlet temperature read through its sensor's precision" 25.3 "$(current "$(stid '1.3.6.1.2.1.99.1.1.1.4.1*0.1')")"
check "the output load and an interface's state (TruthValue: down)" "38 False" \
	"$(current "$(stid '1.3.6.1.2.1.33.1.4.4.1.5.1')") $(current "$(stid '1.3.6.1.2.1.2.2.1.8.2')")"
snmpsim "/set?oid=1.3.6.1.2.1.33.1.2.5.0&value=2731" > /dev/null
for _ in $(seq 20); do [ "$(current "$BATV")" == 273.1 ] && break; sleep 0.5; done
check "a change reaches the platform on the next scan" 273.1 "$(current "$BATV")"
sleep 3
check "and the history" t "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) > 0 FROM tag_history WHERE tag_id = $BATV AND value = 273.1")"
check "the value is on its Unified Namespace topic" 273.1 \
	"$(cold "$RD_USER" "$RD_PASS" 'uns/2/plant/line/_unassigned/ups/upsbatteryvoltage' | head -1 | cut -d' ' -f2- | python3 -c 'import sys,json; print(json.load(sys.stdin)["v"])')"
LOWBATT=$(stid '1.3.6.1.2.1.33.1.9.7.0')
check "SET is off until the gateway allows it" 409 "$(write "$LOWBATT" 8)"
api PUT "/gateways/$SNMPGW" '{"connection_config":{"host":"127.0.0.1","port":16161,"version":"3","username":"ops","auth_protocol":"SHA256","auth_passphrase":"ops-auth-2026","priv_protocol":"AES","priv_passphrase":"ops-priv-2026","trap_port":11162,"trap_community":"public","writes_enabled":true}}' > /dev/null
sleep 3
sub "cmd/write/result/$SNMPGW"; sleep 1; write "$LOWBATT" 8 > /dev/null; wait "$SUB_PID"
check "SET reaches the agent and is read back" "written and read back 8" "$(result '["message"]') $(snmpsim /state | python3 -c 'import sys,json; print(json.load(sys.stdin)["sets"][-1]["value"])')"
# Traps: a linkDown (v1) and its linkUp; an inform of UPS-MIB's alarm
# table (answered), and its removal. Each one an OpenEdge alarm on a tag of
# the trap alarm, which reaches the namespace as a machine event too.
timeout 25 mosquitto_sub -h 127.0.0.1 -u "$RD_USER" -P "$RD_PASS" -t 'uns/2/+/+/+/+/_events/alarm' -v > "$WORK/snmp-events.txt" 2> /dev/null &
EVSUB=$!
sleep 1
snmpsim "/trap?kind=linkdown&version=1&target=127.0.0.1:11162" > /dev/null
trapstate() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT e.status FROM alarm_events e JOIN tags t ON t.id = e.tag_id WHERE t.gateway_id = $SNMPGW AND t.code = 'trap:$1' ORDER BY e.id DESC LIMIT 1"; }
for _ in $(seq 20); do [ "$(trapstate linkDown/2)" == ACTIVE ] && break; sleep 0.5; done
check "a v1 linkDown raises an alarm on the interface's own tag" ACTIVE "$(trapstate linkDown/2)"
for _ in $(seq 20); do [ "$(current "$(stid trap:linkDown/2)")" == True ] && break; sleep 0.5; done
check "the alarm's tag reads true" True "$(current "$(stid trap:linkDown/2)")"
snmpsim "/trap?kind=linkup&version=2c&target=127.0.0.1:11162" > /dev/null
for _ in $(seq 20); do [ "$(trapstate linkDown/2)" == CLEARED ] && break; sleep 0.5; done
check "linkUp (v2c) clears it" "CLEARED False" "$(trapstate linkDown/2) $(sleep 1; current "$(stid trap:linkDown/2)")"
# The alarm workflow (ISA-18.2) applies to trap alarms as to any other.
TRAPAID=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT e.id FROM alarm_events e JOIN tags t ON t.id = e.tag_id WHERE t.gateway_id = $SNMPGW AND t.code = 'trap:linkDown/2' ORDER BY e.id DESC LIMIT 1")
check "back to normal unacknowledged (RTNUN), priority from its severity" "200 RTNUN 3" \
	"$(api GET "/alarms/$TRAPAID") $(json '["state"]') $(json '["priority"]')"
check "acknowledged: normal, raise, clear and ack in its log" "200 NORM raise,clear,ack" \
	"$(api POST "/alarms/$TRAPAID/ack" '{"comment":"porta ricollegata"}') $(api GET "/alarms/$TRAPAID" > /dev/null; json '["state"]') $(python3 -c "import json; print(','.join(t['action'] for t in json.load(open('$WORK/last.json'))['transitions']))")"
snmpsim "/trap?kind=coldstart&version=2c&target=127.0.0.1:11162" > /dev/null
for _ in $(seq 20); do [ "$(trapstate coldStart)" == CLEARED ] && break; sleep 0.5; done
check "an event (coldStart) is raised and back to normal at once, nothing left to acknowledge" "CLEARED NORM" \
	"$(trapstate coldStart) $(api GET "/alarms/$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT e.id FROM alarm_events e JOIN tags t ON t.id = e.tag_id WHERE t.gateway_id = $SNMPGW AND t.code = 'trap:coldStart' ORDER BY e.id DESC LIMIT 1")" > /dev/null; json '["state"]')"
check "an inform is answered" True "$(snmpsim "/trap?kind=alarm_add&version=2c&inform=1&target=127.0.0.1:11162" | python3 -c 'import sys,json; print(json.load(sys.stdin)["answered"])')"
for _ in $(seq 20); do [ "$(trapstate upsAlarm/upsAlarmLowBattery)" == ACTIVE ] && break; sleep 0.5; done
check "UPS-MIB: the alarm table's entry, named and with its severity" "ACTIVE critical" \
	"$(trapstate upsAlarm/upsAlarmLowBattery) $(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT e.severity FROM alarm_events e JOIN tags t ON t.id = e.tag_id WHERE t.code = 'trap:upsAlarm/upsAlarmLowBattery'")"
snmpsim "/trap?kind=alarm_remove&version=2c&target=127.0.0.1:11162" > /dev/null
for _ in $(seq 20); do [ "$(trapstate upsAlarm/upsAlarmLowBattery)" == CLEARED ] && break; sleep 0.5; done
check "and its removal clears it" CLEARED "$(trapstate upsAlarm/upsAlarmLowBattery)"
check "a trap alarm's state is the driver's: not written" 409 "$(write "$(stid trap:linkDown/2)" 1)"
snmpsim "/trap?kind=linkdown&version=2c&target=127.0.0.1:11162&community=wrong" > /dev/null
sleep 1
check "traps listed with the alarm each raised or cleared; one with another community dropped" "5 clear upsAlarm/upsAlarmLowBattery" \
	"$(api GET "/gateways/$SNMPGW/snmp/traps" > /dev/null; json '.__len__()') $(json '[0]["action"]') $(json '[0]["alarm_key"]')"
sleep 2
kill "$EVSUB" 2> /dev/null
check "the alarms reach the namespace as the machine's events" True \
	"$(grep -c 'Link down: 2' "$WORK/snmp-events.txt" | found)"
check "rival: the agent's objects are not found" 404 "$(rapi GET "/gateways/$SNMPGW/snmp/objects")"
check "rival: nor its traps, nor a walk" "404 404" "$(rapi GET "/gateways/$SNMPGW/snmp/traps") $(rapi POST "/gateways/$SNMPGW/snmp/discover" '{}')"
check "CLI: openedge gateways snmp objects" True "$("$WORK/cli" gateways snmp objects "$SNMPGW" --preset ups | grep -c upsOutputVoltage | found)"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"list_snmp_traps\",\"arguments\":{\"gateway_id\":$SNMPGW,\"limit\":2}}}" \
	| timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-snmp.out" 2> "$WORK/mcp-snmp.log"
check "MCP: list_snmp_traps" True "$(grep -c 'upsAlarm' "$WORK/mcp-snmp.out" | found)"
# Sparkplug B: the UPS is an edge node; its points are born with their unit.
UPS_NODE=ups_$SNMPGW
host rebirth --user "$SP_USER" --password "$SP_PASS" --node "$UPS_NODE"
spbwait "any(m['type']=='DBIRTH' and m['node']=='$UPS_NODE' for m in L)"
check "Sparkplug: the UPS's battery voltage is born with its unit" "V" \
	"$(spb "[x['properties'].get('engUnit') for m in L if m['type']=='DBIRTH' and m['node']=='$UPS_NODE' for x in m['metrics'] if x['alias']==$BATV][-1]")"
snmpsim "/set?oid=1.3.6.1.2.1.33.1.2.5.0&value=2702" > /dev/null
spbwait "any(m['type']=='DDATA' and m['node']=='$UPS_NODE' and any(x['alias']==$BATV and x['value']==270.2 for x in m['metrics']) for m in L)"
check "Sparkplug: its change is reported by exception (DDATA)" True \
	"$(spb "any(m['type']=='DDATA' and m['node']=='$UPS_NODE' and any(x['alias']==$BATV and x['value']==270.2 for x in m['metrics']) for m in L)")"

echo "== EtherNet/IP: a Logix controller read by name, batched, written"
# cpppo (an independent EtherNet/IP implementation, its Logix simulator)
# plays the controller: atomic tags, an array, a STRING, a UDT member by
# path, a program-scope tag; the identity object for the generic attribute.
"$BACNET_PY" -I -m cpppo.server.enip --address 127.0.0.1:44818 'Speed=REAL' 'Count=DINT' 'Levels=REAL[10]' \
	'Small=SINT' 'Line_Name=STRING' 'Motor.Speed=REAL' 'Motor.Running=BOOL' 'Program:Main.Counter=INT' 'Status=DINT' \
	> "$WORK/cpppo.log" 2>&1 &
PIDS+=($!)
sleep 3
check "an EtherNet/IP gateway without its controller is refused" 400 "$(api POST /gateways \
	'{"name":"EBAD","area_id":1,"driver_type":"ETHERNET_IP","enabled":false,"connection_config":{"path":"1,0"}}')"
api POST /gateways '{"name":"PLC Logix","area_id":1,"driver_type":"ETHERNET_IP","scan_rate_ms":500,"enabled":true,"connection_config":{"host":"127.0.0.1","port":44818,"path":"1,0"}}' > /dev/null
ENIPGW=$(json '["id"]')
while IFS='|' read -r code alias dt; do
	api POST /tags "{\"gateway_id\":$ENIPGW,\"code\":\"$code\",\"alias\":\"$alias\",\"data_type\":\"$dt\",\"historize\":true}" > /dev/null
done <<'EOF'
Speed|enip_speed|REAL
Count|enip_count|DINT
Levels[3]|enip_level3|REAL
Small:SINT|enip_small|INT
Line_Name|enip_line|STRING
Motor.Speed|enip_motor_speed|REAL
Motor.Running|enip_motor_running|BOOL
Program:Main.Counter|enip_counter|INT
Status.5|enip_status5|BOOL
@1/1/7:SHORT_STRING|enip_product|STRING
EOF
etid() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM tags WHERE gateway_id = $ENIPGW AND alias = '$1'"; }
env "${COMMON[@]}" $(driver_env "$ENIPGW") MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" \
	GATEWAY_ID="$ENIPGW" ORG_ID=2 SPOOL_DIR="$WORK/spool-enip" "$WORK/driver-enip" > "$WORK/driver-enip.log" 2>&1 &
PIDS+=($!)
for _ in $(seq 30); do [ "$(current "$(etid enip_speed)")" == 0 ] && break; sleep 1; done
check "read by name in Multiple Service Packets on one connection" "0 0 0" \
	"$(current "$(etid enip_speed)") $(current "$(etid enip_count)") $(current "$(etid enip_counter)")"
check "the identity's product name, a generic CIP attribute" True "$(python3 -c "print(len('''$(current "$(etid enip_product)")''') > 0)")"
check "writes are off until the gateway allows them" 409 "$(write "$(etid enip_speed)" 12.5)"
api PUT "/gateways/$ENIPGW" '{"connection_config":{"host":"127.0.0.1","port":44818,"path":"1,0","writes_enabled":true}}' > /dev/null
sleep 2
sub "cmd/write/result/$ENIPGW"; sleep 1; write "$(etid enip_speed)" 12.5 > /dev/null; wait "$SUB_PID"
check "Write Tag reaches the controller and is read back" "written and read back 12.5" "$(result '["message"]') $(result '["read_back"]')"
for p in "enip_count -70000" "enip_level3 3.25" "enip_small -5" "enip_motor_speed 1450" "enip_motor_running true" "enip_counter 7"; do
	set -- $p
	[ "$(write "$(etid "$1")" "$2")" == 200 ] || echo "  (write $1 answered $(cat "$WORK/last.json"))"
done
[ "$(api POST "/tags/$(etid enip_line)/write" '{"value":"Linea 1"}')" == 200 ] || echo "  (write enip_line answered $(cat "$WORK/last.json"))"
sleep 3
check "DINT, an array element, a SINT, a UDT member, a BOOL member, a program tag" "-70000 3.25 -5 1450 True 7" \
	"$(current "$(etid enip_count)") $(current "$(etid enip_level3)") $(current "$(etid enip_small)") $(current "$(etid enip_motor_speed)") $(current "$(etid enip_motor_running)") $(current "$(etid enip_counter)")"
check "a STRING" "Linea 1" "$(current "$(etid enip_line)")"
check "out of a SINT's range refused by the driver" False \
	"$(sub "cmd/write/result/$ENIPGW"; sleep 1; write "$(etid enip_small)" 300 > /dev/null; wait "$SUB_PID"; result '["success"]')"
sleep 2
check "values reach the history" t "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) > 0 FROM tag_history WHERE tag_id = $(etid enip_count) AND value = -70000")"
check "rival: the controller's tag list is not found" "404 404" "$(rapi GET "/gateways/$ENIPGW/enip/tags") $(rapi POST "/gateways/$ENIPGW/enip/import" '{"tags":["Speed"]}')"
check "the upload of a controller without a Symbol object still reads its identity" 202 "$(api POST "/gateways/$ENIPGW/enip/discover")"
for _ in $(seq 30); do
	api GET "/gateways/$ENIPGW/enip/tags" > /dev/null
	s=$(python3 -c "import json; print((json.load(open('$WORK/last.json')).get('discovery') or {}).get('status',''))")
	[ "$s" == done ] || [ "$s" == error ] && break
	sleep 1
done
check "…its product name recorded" True "$(python3 -c "import json; print(bool((json.load(open('$WORK/last.json'))['discovery'] or {}).get('product_name')))")"
api POST "/gateways/$ENIPGW/enip/import" '{"points":[{"code":"Levels[4]","name":"Livello 4"},{"code":"Status.6"}]}' > /dev/null
check "import by code: a path and a bit (bit types inferred)" "2 BOOL" "$(json '["created"]') $(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT data_type FROM tags WHERE gateway_id = $ENIPGW AND code = 'Status.6'")"

echo "== Wireless M-Bus: meters heard through an iM871A on a serial port, decrypted, imported"
# The stick (test/acceptance/wmbussim.py) is a pseudo-terminal: telegrams
# built and AES-encrypted in Python (pycryptodome), not by our decoder:
# a mode-5 water meter, an ELL AES-CTR heat meter, a meter in clear, and a
# neighbour's meter whose key nobody has.
"$BACNET_PY" -I test/acceptance/wmbussim.py --path-file "$WORK/wmbus-tty" --control 18092 --interval 1 > "$WORK/wmbussim.log" 2>&1 &
PIDS+=($!)
for _ in $(seq 30); do [ -s "$WORK/wmbus-tty" ] && break; sleep 0.2; done
WTTY=$(cat "$WORK/wmbus-tty")
check "a wM-Bus gateway without its stick is refused" 400 "$(api POST /gateways \
	'{"name":"WBAD","area_id":1,"driver_type":"WMBUS","enabled":false,"connection_config":{"mode":"T1"}}')"
api POST /gateways "{\"name\":\"Contatori radio\",\"area_id\":1,\"driver_type\":\"WMBUS\",\"enabled\":true,\"connection_config\":{\"device\":\"$WTTY\",\"mode\":\"T1\",\"stale_after_s\":30}}" > /dev/null
WMGW=$(json '["id"]')
env "${COMMON[@]}" $(driver_env "$WMGW") MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" \
	GATEWAY_ID="$WMGW" ORG_ID=2 SPOOL_DIR="$WORK/spool-wmbus" "$WORK/driver-wmbus" > "$WORK/driver-wmbus.log" 2>&1 &
PIDS+=($!)
for _ in $(seq 30); do
	api GET "/gateways/$WMGW/wmbus/meters" > /dev/null
	[ "$(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))['meters']))")" == 4 ] && break
	sleep 1
done
check "the stick set to T1 with the RSSI on (iM871A SET_CONFIG)" a5010306000203300100 \
	"$(curl -s http://127.0.0.1:18092/state | python3 -c 'import sys,json; print(json.load(sys.stdin)["config_requests"][0])')"
wm() { python3 -c "import json; m=[x for x in json.load(open('$WORK/last.json'))['meters'] if x['id']=='$1'][0]; print($2)"; }
check "four meters heard, with manufacturer, medium and signal" "11223344 DME water -60" \
	"$(wm 11223344 "m['id'], m['manufacturer'], m['medium_name'], m['rssi_dbm']")"
check "the meter in clear decoded" "98.765 m³" "$(wm 11223344 "m['records'][0]['value'], m['records'][0]['unit']")"
check "encrypted meters wait for their key" "True False False" "$(wm 12345678 "m['encrypted'], m['decrypted'], m['has_key']")"
check "a key that is not 32 hex digits is refused" 400 "$(api PUT "/gateways/$WMGW/wmbus/meters/12345678/key" '{"key":"0011"}')"
check "the water meter's key (mode 5, AES-CBC)" 200 "$(api PUT "/gateways/$WMGW/wmbus/meters/12345678/key" '{"key":"00010203-04050607-08090A0B-0C0D0E0F"}')"
check "the heat meter's key (ELL, AES-CTR)" 200 "$(api PUT "/gateways/$WMGW/wmbus/meters/87654321/key" '{"key":"F0E1D2C3B4A5968778695A4B3C2D1E0F"}')"
check "the key is stored encrypted, never in the clear" f \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT bool_or(key_enc ILIKE '%0f0e1%' OR key_enc ILIKE '%F0E1D2%') FROM wmbus_keys WHERE gateway_id = $WMGW")"
check "and never shown back" "None True" "$(api GET "/gateways/$WMGW/wmbus/meters" > /dev/null; wm 12345678 "m.get('key'), m['has_key']")"
for _ in $(seq 30); do
	api GET "/gateways/$WMGW/wmbus/meters" > /dev/null
	[ "$(wm 87654321 "m['decrypted'] and len(m['records'] or []) == 3")" == True ] && [ "$(wm 12345678 "m['decrypted']")" == True ] && break
	sleep 1
done
check "decrypted: the water meter's volume, the heat meter's energy" "12.345 m³ 1250 kWh" \
	"$(wm 12345678 "m['records'][0]['value'], m['records'][0]['unit']") $(wm 87654321 "int(m['records'][0]['value']), m['records'][0]['unit']")"
check "the neighbour's meter stays encrypted" "False encrypted: the meter has no key" "$(wm 99887766 "m['decrypted'], m['error']")"
api POST "/gateways/$WMGW/wmbus/import" '{"meters":["87654321"],"points":[{"meter":"12345678","record":0,"name":"Acqua generale"},{"meter":"12345678","record":2},{"meter":"11223344","record":0}]}' > /dev/null
check "the heat meter's three current values and three records made tags" 6 "$(json '["created"]')"
wtid() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM tags WHERE gateway_id = $WMGW AND code = '$1'"; }
check "a tag named and with its unit" "Heat (outlet) 87654321 Flow temperature °C" \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT alias || ' ' || eu_unit FROM tags WHERE id = $(wtid 87654321/0A5A)")"
for _ in $(seq 30); do [ "$(current "$(wtid 12345678/0C13)")" == 12.345 ] && break; sleep 1; done
check "values read from the telegrams" "12.345 10 1250 65.2 98.765" \
	"$(current "$(wtid 12345678/0C13)") $(current "$(wtid 12345678/4C13)") $(current "$(wtid 87654321/0C06)") $(current "$(wtid 87654321/0A5A)") $(current "$(wtid 11223344/0C13)")"
curl -s "http://127.0.0.1:18092/set?meter=12345678&volume=12.5" > /dev/null
for _ in $(seq 20); do [ "$(current "$(wtid 12345678/0C13)")" == 12.5 ] && break; sleep 0.5; done
check "the next telegram arrives" 12.5 "$(current "$(wtid 12345678/0C13)")"
sleep 3
check "and the history" t "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) > 0 FROM tag_history WHERE tag_id = $(wtid 12345678/0C13) AND value = 12.5")"
check "a meter is not commanded" 409 "$(write "$(wtid 12345678/0C13)" 1)"
check "rival: the meters are not found, nor their keys" "404 404" \
	"$(rapi GET "/gateways/$WMGW/wmbus/meters") $(rapi PUT "/gateways/$WMGW/wmbus/meters/12345678/key" '{"key":"000102030405060708090A0B0C0D0E0F"}')"
check "the key deleted: the meter is encrypted again" 204 "$(api DELETE "/gateways/$WMGW/wmbus/meters/87654321/key")"
for _ in $(seq 20); do
	api GET "/gateways/$WMGW/wmbus/meters" > /dev/null
	[ "$(wm 87654321 "m['decrypted']")" == False ] && break
	sleep 1
done
check "…and its tags go bad" "False 2" "$(wm 87654321 "m['decrypted']") $(api GET "/tags/$(wtid 87654321/0C06)/current" > /dev/null; json '.get("q")')"
check "CLI: openedge gateways wmbus meters" True "$("$WORK/cli" gateways wmbus meters "$WMGW" | grep -c 99887766 | found)"

echo "== Unified Namespace: machine state, shift, explorer"
check "a machine without a state tag takes its state from the API" 200 \
	"$(api PUT "/uns/machines/$ASSET/state" '{"state":"setup","reason":"cambio stampo"}')"
sleep 1
check "…published retained on its _state" "setup api cambio stampo" \
	"$(cold "$RD_USER" "$RD_PASS" "$MACHINE/_state" | head -1 | cut -d' ' -f2- | python3 -c 'import sys,json; d=json.load(sys.stdin); print(d["state"], d["source"], d["reason"])')"
check "a state word that is not one is refused" 400 "$(api PUT "/uns/machines/$ASSET/state" '{"state":"in marcia!"}')"
check "the area says which shift it is in (retained _state)" True \
	"$(cold "$RD_USER" "$RD_PASS" 'uns/2/plant/line/_state' | head -1 | cut -d' ' -f2- | python3 -c 'import sys,json; print("shift" in json.load(sys.stdin))')"
check "explorer: the organization's sites" "200 plant" "$(api GET /uns/tree) $(json '["children"][0]["name"]')"
check "explorer: a machine's measures with tag id and value" "200 mb-dint 3" \
	"$(api GET '/uns/tree?path=plant/line/linea-a/pressa-1') $(json '["children"][0]["name"]') $(json '["children"][0]["tag_id"]')"
check "explorer: a measure's metadata and topics" "200 1 uns/2/plant/line/_unassigned/mb/mb-setpoint/_set" \
	"$(api GET '/uns/node?path=plant/line/_unassigned/mb/mb-setpoint') $(json '["meta"]["tag_id"]') $(json '["topics"]["set"]')"
check "explorer: search" True "$(api GET '/uns/tree?q=setpoint' > /dev/null; python3 -c "import json; print({1, 10} <= {c['tag_id'] for c in json.load(open('$WORK/last.json'))['children']})")"
check "explorer: another organization's tree is not reachable" 0 \
	"$(rapi GET /uns/tree > /dev/null; python3 -c "import json; print(sum(1 for c in json.load(open('$WORK/last.json'))['children'] if c['topic'].startswith('uns/2/')))")"
check "CLI: openedge uns tree" 1 "$("$WORK/cli" uns tree plant/line/_unassigned/mb | grep -c 'mb-setpoint')"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"browse_uns","arguments":{"search":"pressa"}}}' \
	| timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-uns.out" 2> "$WORK/mcp-uns.log"
check "MCP: browse_uns" 1 "$(grep -c 'linea-a/pressa-1/mb-dint' "$WORK/mcp-uns.out" | awk '{print ($1>0)}')"

echo "== Mobile app: manifest, Web Push, acknowledgement with a comment, favorites"
check "the web manifest: standalone, start page and scope, icons in every size" True "$(python3 -c "
import json, os; m = json.load(open('services/web-ui/public/manifest.webmanifest'))
sizes = {i['sizes'] for i in m['icons'] if os.path.exists('services/web-ui/public' + i['src'])}
print(m['display'] == 'standalone' and m['start_url'].startswith('/m') and m['scope'] == '/'
      and {'192x192', '512x512', '144x144', '96x96', '48x48'} <= sizes
      and any(i.get('purpose') == 'maskable' for i in m['icons']))")"
"$BACNET_PY" -I test/acceptance/pushsink.py 18094 "$WORK/push" > "$WORK/pushsink.log" 2>&1 &
PIDS+=($!)
for _ in $(seq 20); do curl -sf http://127.0.0.1:18094/log > /dev/null && break; sleep 0.25; done
check "push is on, with the server's VAPID public key" "200 True 87" \
	"$(aapi GET /push/config) $(json '["enabled"]') $(json '["public_key"]' | tr -d '\n' | wc -c | tr -d ' ')"
curl -s -X POST http://127.0.0.1:18094/vapid --data-binary "$(json '["public_key"]')" > /dev/null
check "the VAPID private key is stored encrypted" 1 \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM push_vapid WHERE private_key LIKE 'enc:%'")"
api PUT /users/2/permissions '{"can_write_tags":true,"can_ack_alarms":true}' > /dev/null
newsub() { curl -s -X POST "http://127.0.0.1:18094/new/$1" | python3 -c "import sys,json; d=json.load(sys.stdin); d['device_name']='$1'; print(json.dumps(d))"; }
SUB_OP=$(newsub op-phone)
check "the operator subscribes a phone" 201 "$(aapi POST /push/subscriptions "$SUB_OP")"
check "and a second device" 201 "$(aapi POST /push/subscriptions "$(newsub op-gone)")"
check "org B's admin subscribes too" 201 "$(rapi POST /push/subscriptions "$(newsub rival)")"
check "an endpoint that is no push service is refused" 400 \
	"$(aapi POST /push/subscriptions "$(echo "$SUB_OP" | python3 -c "import sys,json; d=json.load(sys.stdin); d['endpoint']='http://10.199.0.1:18081/api/x'; print(json.dumps(d))")")"
check "each user lists only their own devices" "2 1" \
	"$(aapi GET /push/subscriptions > /dev/null; json '.__len__()') $(rapi GET /push/subscriptions > /dev/null; json '.__len__()')"
check "nobody removes another user's device" 404 \
	"$(rapi DELETE "/push/subscriptions/$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM push_subscriptions WHERE device_name = 'op-phone'")")"
pushlog() { curl -s http://127.0.0.1:18094/log | python3 -c "import sys,json; L=json.load(sys.stdin); print($1)"; }
# An alarm of org A (tag 12), as an edge driver reports it: the row is
# written, then the event goes to sys/alarms with its id.
PUSH_AID=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qtAc "INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, value_at_trigger)
	VALUES (12, 'ACTIVE', 'HIGH', 'critical', 'Portata alta (push)', 77.5) RETURNING id" | head -1)
pub -t sys/alarms/2/plant/line/ua/ua-flow -m "{\"event_id\":$PUSH_AID,\"tag_id\":12,\"status\":\"ACTIVE\",\"alarm_type\":\"HIGH\",\"severity\":\"critical\",\"message\":\"Portata alta (push)\",\"value_at_trigger\":77.5,\"threshold\":50,\"tag_alias\":\"ua_flow\",\"timestamp\":$(now_ms)}"
for _ in $(seq 40); do [ "$(pushlog "sum(1 for r in L if r['name'] in ('op-phone', 'op-gone'))")" -ge 2 ] && break; sleep 0.25; done
sleep 1
check "the alarm reaches the operator's phone: VAPID verified, payload decrypted" "ok /alarms/$PUSH_AID high" \
	"$(pushlog "' '.join(str(x) for r in L if r['name'] == 'op-phone' for x in (r['status'], r.get('payload', {}).get('url'), r['urgency']))")"
check "what the lock screen shows" "CRITICAL: ua_flow|Portata alta (push) (77.5 / 50)" \
	"$(pushlog "[r['payload']['title'] + '|' + r['payload']['body'] for r in L if r['name'] == 'op-phone'][0]")"
check "org B's user gets nothing of org A's alarm" 0 "$(pushlog "sum(1 for r in L if r['name'] == 'rival')")"
check "an expired subscription (410) is removed" "1 0" \
	"$(pushlog "sum(1 for r in L if r['name'] == 'op-gone')") $(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM push_subscriptions WHERE device_name = 'op-gone'")"
check "the delivery is recorded on the device" True \
	"$(aapi GET /push/subscriptions > /dev/null; json '[0].get("last_success_at") is not None')"
check "the alarm opens on the phone with where it comes from" "200 ua_flow UA" \
	"$(aapi GET "/alarms/$PUSH_AID") $(json '["tag_name"]') $(json '["gateway_name"]')"
check "org B cannot open org A's alarm" 404 "$(rapi GET "/alarms/$PUSH_AID")"
check "a comment over 500 characters is refused" 400 \
	"$(aapi POST "/alarms/$PUSH_AID/ack" "{\"comment\":\"$(printf 'x%.0s' $(seq 501))\"}")"
check "acknowledged from the phone with a comment" "200 visto, valvola chiusa operatore" \
	"$(aapi POST "/alarms/$PUSH_AID/ack" '{"comment":"visto, valvola chiusa"}') $(aapi GET "/alarms/$PUSH_AID" > /dev/null; json '["ack_comment"]') $(json '["bg_ack_user"]')"
check "acknowledging without a body still works" 200 \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qtAc "INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message) VALUES (12, 'ACTIVE', 'LOW', 'warning', 'nobody') RETURNING id" | head -1 | { read -r id; curl -s -o /dev/null -w '%{http_code}' -X POST "$API/alarms/$id/ack" -H "Authorization: Bearer $USER_TOKEN" -H 'X-Organization-ID: 2'; })"
# Preferences: critical only; a warning is not pushed.
check "preferences saved" "200 critical" "$(aapi PUT /push/preferences '{"enabled":true,"min_severity":"critical","quiet_start":"22:00","quiet_end":"07:00","quiet_allow_critical":true}') $(json '["min_severity"]')"
N_BEFORE=$(pushlog "len(L)")
WARN_AID=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qtAc "INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message) VALUES (11, 'ACTIVE', 'CHANGE', 'warning', 'Avviso (push)') RETURNING id" | head -1)
pub -t sys/alarms/2/plant/line/ua/ua-running -m "{\"event_id\":$WARN_AID,\"tag_id\":11,\"status\":\"ACTIVE\",\"alarm_type\":\"CHANGE\",\"severity\":\"warning\",\"message\":\"Avviso (push)\",\"timestamp\":$(now_ms)}"
sleep 3
check "a warning does not reach a user who wants critical only" "$N_BEFORE" "$(pushlog "len(L)")"
check "the test button reaches the user's device" "200 True" "$(aapi POST /push/test '{}') $(json '["results"][0]["ok"]')"
# Favorites.
check "a favorite tag" 201 "$(aapi POST /favorites '{"kind":"tag","tag_id":12}')"
check "a favorite machine of the namespace" 201 "$(aapi POST /favorites '{"kind":"machine","path":"plant/line/linea-a/pressa-1"}')"
check "a machine that is not there is refused" 404 "$(aapi POST /favorites '{"kind":"machine","path":"plant/line/linea-a/nessuna"}')"
check "the favorites, with the tag's place in the namespace" "200 2 ua_flow pressa-1" \
	"$(aapi GET /favorites) $(json '.__len__()') $(json '[0]["tag"]["name"]') $(json '[1]["machine"]["path"].split("/")[-1]')"
check "org B cannot star org A's tag, nor sees A's favorites" "404 0" \
	"$(rapi POST /favorites '{"kind":"tag","tag_id":12}') $(rapi GET /favorites > /dev/null; json '.__len__()')"
check "signing out on the phone removes its subscription" "200 True 0" \
	"$(aapi POST /push/unsubscribe "{\"endpoint\":\"$(echo "$SUB_OP" | python3 -c 'import sys,json; print(json.load(sys.stdin)["endpoint"])')\"}") $(json '["removed"]') $(aapi GET /push/subscriptions > /dev/null; json '.__len__()')"

echo "== Alarm workflow (ISA-18.2): escalation, comments, shelving, suppression, KPIs, tenants"
# What the screens (the realtime WebSocket's channel) and the namespace hear
# of the transitions, for the whole section.
timeout 150 stdbuf -oL redis-cli -p 6379 SUBSCRIBE realtime_updates:2 > "$WORK/rt-alarm.txt" 2> /dev/null &
RT_SUB=$!
timeout 150 mosquitto_sub -h 127.0.0.1 -u "$RD_USER" -P "$RD_PASS" -t 'uns/2/+/+/+/+/_events/alarm' > "$WORK/uns-alarm-wf.txt" 2> /dev/null &
UNS_SUB=$!
sleep 1
# esc_mails LEVEL ADDRESS: escalation emails of that level, to that address.
esc_mails() {
	python3 -c "
import email, email.header, glob
n = 0
for p in sorted(glob.glob('$WORK/mail/*.eml')):
    m = email.message_from_binary_file(open(p, 'rb'))
    s = str(email.header.make_header(email.header.decode_header(m['Subject'] or '')))
    if 'Escalation level $1,' in s and 'mb_real' in s and '$2' in (m['X-Envelope-To'] or ''):
        n += 1
print(n)"
}
alarm() { api GET "/alarms/$1" > /dev/null; json "$2"; }
open_alarm() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM alarm_events WHERE tag_id = $1 AND clear_time IS NULL ORDER BY id DESC LIMIT 1"; }
wait_for() { # wait_for SECONDS COMMAND...: until the command prints something other than empty, 0 or False
	local end=$((SECONDS + $1))
	shift
	while [ $SECONDS -lt $end ]; do
		local out
		out=$("$@")
		[ -n "$out" ] && [ "$out" != 0 ] && [ "$out" != False ] && return 0
		sleep 0.25
	done
	return 1
}
RUSER=$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM users WHERE username = 'rivale'")

check "settings: a comment is required to acknowledge priority 1" "200 [1]" \
	"$(api PUT /alarms/settings '{"ack_comment_priorities":[1]}') $(json '["ack_comment_priorities"]')"
check "an operator cannot change them" 403 "$(aapi PUT /alarms/settings '{"ack_comment_priorities":[]}')"
POLICY='{"name":"Critici","priorities":[1],"enabled":true,"stop_on_clear":true,"repeat_count":1,"repeat_interval_s":10,
	"levels":[{"delay_s":0,"user_ids":[2]},{"delay_s":5,"emails":["capoturno@acceptance.test"],"channels":["slack"]}]}'
check "an escalation policy: the operator at once, the shift leader and Slack after 5 s" 201 "$(api POST /alarms/escalation-policies "$POLICY")"
POL=$(json '["id"]')
check "a policy naming another organization's user is refused" "400 invalid_policy" \
	"$(api POST /alarms/escalation-policies "{\"name\":\"x\",\"levels\":[{\"delay_s\":0,\"user_ids\":[$RUSER]}]}") $(json '["code"]')"
check "org B cannot read org A's policy" 404 "$(rapi GET "/alarms/escalation-policies/$POL")"
check "an on-call rotation, weekly, in Rome" 201 "$(api POST /alarms/oncall/schedules '{"name":"Reperibilità","timezone":"Europe/Rome",
	"rotation":"weekly","handoff_weekday":1,"handoff_time":"08:00","start_date":"2026-01-05","participants":[2],"enabled":true}')"
check "who is on call now" "200 operatore" "$(api GET /alarms/oncall/now) $(json '[0]["username"]')"
check "org B sees nobody of org A on call" "200 0" "$(rapi GET /alarms/oncall/now) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
check "CLI: openedge alarms oncall" 1 "$("$WORK/cli" alarms oncall 2>&1 | grep -c 'Reperibilità: operatore')"

# The alarm: mb_real above 50, critical (priority 1), with its rationalization.
check "an alarm definition with its rationalization" 200 "$(api PUT /tags/4/alarms '[{"alarm_type":"high","threshold":50,"severity":"critical",
	"message":"temperatura alta","enabled":true,"cause":"scambiatore sporco","consequence":"prodotto fuori specifica","corrective_action":"aprire il bypass"}]')"
api GET /tags/4/alarms > /dev/null
DEF4=$(json '[0]["id"]')
api PUT /tags/4/alarms "[{\"id\":$DEF4,\"alarm_type\":\"high\",\"threshold\":50,\"severity\":\"critical\",\"message\":\"temperatura alta\",\"enabled\":true,
	\"cause\":\"scambiatore sporco\",\"consequence\":\"prodotto fuori specifica\",\"corrective_action\":\"aprire il bypass\"}]" > /dev/null
api GET /tags/4/alarms > /dev/null
check "saved again, the definition keeps its id" "$DEF4 aprire il bypass" "$(json '[0]["id"]') $(json '[0]["corrective_action"]')"
sleep 3
write 4 60 > /dev/null
T0=$SECONDS
wait_for 10 open_alarm 4
A1=$(open_alarm 4)
check "raised: unacknowledged, priority 1 from its severity, with its corrective action" "UNACK 1 aprire il bypass" \
	"$(alarm "$A1" '["state"]') $(json '["priority"]') $(json '["corrective_action"]')"
wait_for 4 esc_mails 1 operatore@acceptance.test
check "escalation level 1 at once, to the operator's email" 1 "$(esc_mails 1 operatore@acceptance.test)"
check "level 2 not before its delay" 0 "$(esc_mails 2 capoturno@acceptance.test)"
wait_for 10 esc_mails 2 capoturno@acceptance.test
check "level 2 after 5 s, to the shift leader" "1 True" "$(esc_mails 2 capoturno@acceptance.test) $([ $((SECONDS - T0)) -ge 5 ] && echo True || echo False)"
wait_for 4 grep -c 'Escalation level 2' "$WORK/hooks.txt"
check "and to Slack" True "$([ "$(grep '^/slack' "$WORK/hooks.txt" | grep -c 'Escalation level 2')" -ge 1 ] && echo True || echo False)"
check "the console shows it with its escalation level" "UNACK 2" \
	"$(api GET '/alarms/console?priority=1' > /dev/null; python3 -c "import json; r=[x for x in json.load(open('$WORK/last.json')) if x['id']==$A1][0]; print(r['state'], r['escalation']['level'])")"
check "acknowledging without a comment is refused" "400 comment_required" "$(api POST "/alarms/$A1/ack") $(json '["code"]')"
check "org B cannot acknowledge it" 404 "$(rapi POST "/alarms/$A1/ack" '{"comment":"mio"}')"
check "nor in bulk" not_found "$(rapi POST /alarms/ack "{\"ids\":[$A1],\"comment\":\"mio\"}" > /dev/null; json '["results"][0]["code"]')"
check "nor read it" 404 "$(rapi GET "/alarms/$A1")"
check "nor shelve it" 404 "$(rapi POST /alarms/shelve "{\"ids\":[$A1],\"minutes\":5,\"reason\":\"x\"}")"
check "nor see it on its console" "200 0" "$(rapi GET /alarms/console) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
check "acknowledged with a comment" "200 ACKED" "$(api POST "/alarms/$A1/ack" '{"comment":"bypass aperto"}') $(json '["state"]')"
SENT=$(( $(esc_mails 1 @) + $(esc_mails 2 @) ))
# Not acknowledged, the policy would repeat level 1 at 15 s and level 2 at 20 s.
while [ $((SECONDS - T0)) -lt 22 ]; do sleep 1; done
check "the escalation stopped at the acknowledgement" "$SENT acknowledged" \
	"$(( $(esc_mails 1 @) + $(esc_mails 2 @) )) $(alarm "$A1" '["escalation"]["stop_reason"]')"
check "who acknowledged, when and why, in the alarm's log" "admin bypass aperto" \
	"$(python3 -c "import json; t=[x for x in json.load(open('$WORK/last.json'))['transitions'] if x['action']=='ack'][0]; print(t['by'], t['comment'])")"
check "and in the audit log" 1 "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM audit_logs WHERE action = 'alarm.ack' AND details->>'comment' = 'bypass aperto'")"

# Shelving, on the same point (still above 50): within its priority's limit,
# with a reason, back on the console when the time is up.
check "shelving longer than priority 1 allows is refused" "400 shelve_too_long" \
	"$(api POST /alarms/shelve "{\"ids\":[$A1],\"minutes\":61,\"reason\":\"taratura\"}") $(json '["code"]')"
check "shelving without a reason is refused" "400 reason_required" "$(api POST /alarms/shelve "{\"ids\":[$A1],\"minutes\":5}") $(json '["code"]')"
check "shelved for 4 s" "200 SHLVD" "$(api POST /alarms/shelve "{\"ids\":[$A1],\"duration_s\":4,\"reason\":\"sensore in taratura\"}") $(alarm "$A1" '["state"]')"
check "off the console, listed among the shelved" "0 1" \
	"$(api GET /alarms/console > /dev/null; python3 -c "import json; print(sum(1 for x in json.load(open('$WORK/last.json')) if x['id']==$A1))") $(api GET /alarms/shelved > /dev/null; python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
unshelved() { [ "$(alarm "$A1" '["state"]')" == ACKED ] && echo 1; }
wait_for 12 unshelved
check "unshelved when its time is up, still active and acknowledged" ACKED "$(alarm "$A1" '["state"]')"
check "recorded as expired, by the system" "unshelve system expired" \
	"$(python3 -c "import json; t=[x for x in json.load(open('$WORK/last.json'))['transitions'] if x['action']=='unshelve'][-1]; print(t['action'], t['by'], t['comment'])")"
write 4 10 > /dev/null
cleared() { [ -z "$(open_alarm 4)" ] && echo 1; }
wait_for 10 cleared
check "back to normal, acknowledged: NORM" NORM "$(alarm "$A1" '["state"]')"
# Cleared before anyone acknowledged it: it waits on the console (RTNUN).
write 4 70 > /dev/null
wait_for 10 open_alarm 4
A2=$(open_alarm 4)
write 4 10 > /dev/null
wait_for 10 cleared
check "back to normal unacknowledged: RTNUN, on the console" "RTNUN 1" \
	"$(alarm "$A2" '["state"]') $(api GET '/alarms/console?state=RTNUN' > /dev/null; python3 -c "import json; print(sum(1 for x in json.load(open('$WORK/last.json')) if x['id']==$A2))")"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"list_alarms_by_state\",\"arguments\":{\"state\":\"RTNUN\"}}}" \
	"{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"tools/call\",\"params\":{\"name\":\"acknowledge_alarms\",\"arguments\":{\"alarm_ids\":[$A2],\"comment\":\"visto dal turno\"}}}" \
	'{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_oncall_now","arguments":{}}}' \
	| timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-alarm.out" 2> "$WORK/mcp-alarm.log"
mcp_text() { # mcp_text ID: the text the MCP server answered to request ID
	python3 -c "
import json
s, dec, i = open('$WORK/mcp-alarm.out').read(), json.JSONDecoder(), 0
while True:
    i = s.find('{\"jsonrpc\"', i)
    if i < 0:
        break
    d, n = dec.raw_decode(s, i)
    i = n
    if d.get('id') == $1:
        print(d.get('result', {}).get('content', [{}])[0].get('text', ''))"
}
check "MCP: list_alarms_by_state, acknowledge_alarms, get_oncall_now" "True 1 True" \
	"$(mcp_text 2 | python3 -c "import sys,json; print(any(x['id']==$A2 for x in json.load(sys.stdin)))") $(mcp_text 3 | python3 -c "import sys,json; print(json.load(sys.stdin)['acknowledged'])") $(mcp_text 4 | grep operatore > /dev/null && echo True)"
check "acknowledged through MCP: NORM" NORM "$(alarm "$A2" '["state"]')"

# Suppression by design: mb_coil on a machine of its own, in setup (its
# state set through the API, as the namespace section does).
api POST /forecast/assets '{"name":"Pressa 2","line":"Linea A","state_tag_id":null,"tag_ids":[5]}' > /dev/null
ASSET2=$(json '["id"]')
check "the machine is in setup" 200 "$(api PUT "/uns/machines/$ASSET2/state" '{"state":"setup","reason":"cambio stampo"}')"
SLACK_BEFORE=$(grep -c 'pressa chiusa' "$WORK/hooks.txt")
api PUT /tags/5/alarms '[{"alarm_type":"bool_true","severity":"warning","message":"pressa chiusa","enabled":true,"suppress_when_not_running":true}]' > /dev/null
sleep 3
write 5 true > /dev/null
wait_for 10 open_alarm 5
A3=$(open_alarm 5)
check "raised while its machine is in setup: suppressed by design, off the console" "DSUPR 0" \
	"$(alarm "$A3" '["state"]') $(api GET /alarms/console > /dev/null; python3 -c "import json; print(sum(1 for x in json.load(open('$WORK/last.json')) if x['id']==$A3))")"
sleep 2
check "and nobody notified" 0 "$(( $(grep -c 'pressa chiusa' "$WORK/hooks.txt") - SLACK_BEFORE ))"
api PUT "/uns/machines/$ASSET2/state" '{"state":"running"}' > /dev/null
on_screen() { [ "$(alarm "$A3" '["state"]')" == UNACK ] && echo 1; }
wait_for 10 on_screen
check "the machine running: the alarm comes on the console" UNACK "$(alarm "$A3" '["state"]')"
wait_for 5 grep -c 'pressa chiusa' "$WORK/hooks.txt"
check "and is announced then" True "$([ $(( $(grep -c 'pressa chiusa' "$WORK/hooks.txt") - SLACK_BEFORE )) -ge 1 ] && echo True || echo False)"
check "suppression and its end in the log, with the machine's state" "suppress unsuppress machine setup" \
	"$(alarm "$A3" '["state"]' > /dev/null; python3 -c "import json; t=json.load(open('$WORK/last.json'))['transitions']; print(' '.join(x['action'] for x in t if x['action'] in ('suppress','unsuppress')), next(x['comment'] for x in t if x['action']=='suppress'))")"
write 5 false > /dev/null

# The KPIs of a scripted burst, three days ago: 15 alarms on mb_setpoint 35 s
# apart (a flood in the first ten minutes, the bad actor), 4 on mb_bit within
# 50 s lasting 1 s each (chattering, fleeting), one on mb_coil acknowledged
# after 2 minutes and cleared after 10.
read -r KFROM KTO < <(python3 -c "
import datetime as d
t = (d.datetime.now(d.timezone.utc) - d.timedelta(days=3)).replace(hour=3, minute=0, second=0, microsecond=0)
print(t.strftime('%Y-%m-%dT%H:%M:%SZ'), (t + d.timedelta(hours=1)).strftime('%Y-%m-%dT%H:%M:%SZ'))")
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qc "
	INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, trigger_time, clear_time, ack_required)
	SELECT 1, 'CLEARED', 'high', 'warning', 'burst', TIMESTAMPTZ '$KFROM' + make_interval(secs => i * 35), TIMESTAMPTZ '$KFROM' + make_interval(secs => i * 35 + 20), FALSE
	FROM generate_series(0, 14) i;
	INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, trigger_time, clear_time, ack_required)
	SELECT 2, 'CLEARED', 'bool_true', 'high', 'chatter', TIMESTAMPTZ '$KFROM' + make_interval(secs => 120 + i * 15), TIMESTAMPTZ '$KFROM' + make_interval(secs => 121 + i * 15), FALSE
	FROM generate_series(0, 3) i;
	INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, trigger_time, ack_time, bg_ack_user, clear_time)
	VALUES (5, 'CLEARED', 'bool_true', 'critical', 'one', TIMESTAMPTZ '$KFROM' + INTERVAL '30 minutes', TIMESTAMPTZ '$KFROM' + INTERVAL '32 minutes', 'admin',
		TIMESTAMPTZ '$KFROM' + INTERVAL '40 minutes')"
check "KPIs: total, % time in flood, peak per 10 min, the bad actor, chattering, fleeting, MTTA, MTTR" "20 16.67 19 mb_setpoint 15 mb_bit 4 120.0 45.2" \
	"$(api GET "/alarms/kpi?from=$KFROM&to=$KTO" > /dev/null; python3 -c "
import json; k = json.load(open('$WORK/last.json'))
print(k['total'], k['percent_time_in_flood'], k['max_per_10min'], k['top'][0]['tag'], k['top'][0]['count'],
      ' '.join(c['tag'] for c in k['chattering']), k['fleeting_count'], float(k['mtta_s']), float(k['mttr_s']))")"
check "org B's KPIs count none of org A's alarms" "200 0" "$(rapi GET "/alarms/kpi?from=$KFROM&to=$KTO") $(json '["total"]')"
check "CLI: openedge alarms kpi" 1 "$("$WORK/cli" alarms kpi --from "$KFROM" --to "$KTO" 2>&1 | grep -c 'Alarms 20 ')"
check "a report template can carry the alarm KPIs (alarm_kpi)" 201 \
	"$(api POST /reports/templates '{"name":"KPI allarmi","definition":{"title":"KPI allarmi","sections":[{"type":"alarm_kpi","title":"Prestazioni"}]}}')"

# Every transition reached the screens and the namespace, with its ISA state.
sleep 1
kill "$RT_SUB" "$UNS_SUB" 2> /dev/null
wait "$RT_SUB" "$UNS_SUB" 2> /dev/null
check "WebSocket: the acknowledgement, as {kind: alarm} with its state" 1 \
	"$(grep '"kind":"alarm"' "$WORK/rt-alarm.txt" | grep "\"event_id\":$A1," | grep -c '"transition":"ack"')"
check "namespace (…/_events/alarm): the acknowledgement keeps the old fields and adds the ISA ones" "ACKNOWLEDGED ACTIVE ACKED UNACK bypass aperto 1" \
	"$(python3 -c "
import json
for l in open('$WORK/uns-alarm-wf.txt'):
    d = json.loads(l)
    if d.get('event_id') == $A1 and d.get('transition') == 'ack':
        print(d['status'], d['previous'], d['state'], d['previous_state'], d['comment'], d['priority'])
        break")"
check "namespace: shelve, unshelve, suppress and escalate are published too" "escalate shelve suppress unshelve unsuppress" \
	"$(python3 -c "
import json
s = set(json.loads(l).get('transition') for l in open('$WORK/uns-alarm-wf.txt'))
print(' '.join(sorted(x for x in s if x in ('shelve','unshelve','suppress','unsuppress','escalate'))))")"

echo "== IEC 60870-5-104: a station (c104) interrogated, its events with their own time, commands confirmed and terminated"
# c104 (lib60870-C underneath) plays the controlled station; the driver
# reaches the broker through tcpcut.py, so the site can be cut off.
"$BACNET_PY" -I test/acceptance/iec104sim.py --port 12404 --control 18089 > "$WORK/iec104sim.log" 2>&1 &
PIDS+=($!)
python3 -I test/acceptance/tcpcut.py --listen 18885 --target 1883 --control 18087 > "$WORK/tcpcut.log" 2>&1 &
PIDS+=($!)
sleep 3
iecsim() { curl -s "http://127.0.0.1:18089$1"; }
check "an IEC 104 gateway without its station is refused" 400 "$(api POST /gateways \
	'{"name":"IBAD","area_id":1,"driver_type":"IEC_104","enabled":false,"connection_config":{"common_address":1}}')"
api POST /gateways '{"name":"RTU Cabina 1","area_id":1,"driver_type":"IEC_104","scan_rate_ms":1000,"enabled":true,"connection_config":{"host":"127.0.0.1","port":12404,"common_address":1,"gi_interval_s":0,"ci_interval_s":0,"t1_s":5,"t2_s":2,"t3_s":5}}' > /dev/null
IECGW=$(json '["id"]')
for p in "1/5001:sc|iec_cmd_breaker|BOOL" "1/5002:dc|iec_cmd_disconnector|BOOL" "1/6001:se_nc|iec_setpoint|REAL"; do
	IFS='|' read -r code alias dt <<< "$p"
	api POST /tags "{\"gateway_id\":$IECGW,\"code\":\"$code\",\"alias\":\"$alias\",\"data_type\":\"$dt\"}" > /dev/null
done
itid() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM tags WHERE gateway_id = $IECGW AND alias = '$1'"; }
env "${COMMON[@]}" $(driver_env "$IECGW") MQTT_PORT=18885 MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" \
	GATEWAY_ID="$IECGW" ORG_ID=2 SPOOL_DIR="$WORK/spool-iec104" "$WORK/driver-iec104" > "$WORK/driver-iec104.log" 2>&1 &
PIDS+=($!)
for _ in $(seq 20); do grep -q 'data transfer started' "$WORK/driver-iec104.log" && break; sleep 1; done
check "STARTDT with the station" 1 "$(grep -c 'data transfer started with 127.0.0.1:12404' "$WORK/driver-iec104.log" | awk '{print ($1>0)}')"
check "the station's image is interrogated on request" 202 "$(api POST "/gateways/$IECGW/telecontrol/discover")"
for _ in $(seq 30); do
	api GET "/gateways/$IECGW/telecontrol/points" > /dev/null
	[ "$(json '["link"].get("discovery_status")' 2> /dev/null)" == done ] && break
	sleep 1
done
check "every point of the general and counter interrogation listed, with its type" "8 M_ME_NC_1 M_IT_TB_1" \
	"$(python3 -c "import json; d=json.load(open('$WORK/last.json'))['points']; m={p['address']: p['type'] for p in d}; print(len(d), m.get('1/2004'), m.get('1/3001'))")"
check "an invalid measurand is listed with its IV flag and bad quality" "IV 2" \
	"$(python3 -c "import json; d=json.load(open('$WORK/last.json'))['points']; p=[x for x in d if x['address']=='1/2004'][0]; print(p['flags'], p['quality'])")"
api POST "/gateways/$IECGW/telecontrol/import" '{"all":true}' > /dev/null
check "import: a tag of each point reported" 8 "$(json '["created"]')"
sleep 3
api POST "/gateways/$IECGW/telecontrol/discover" > /dev/null
for _ in $(seq 20); do [ "$(current "$(itid ioa_1_2001)")" == 42.5 ] && break; sleep 1; done
check "values: short float, scaled, normalized, single and double point, integrated total" "42.5 1234 0.5 True False 100000" \
	"$(current "$(itid ioa_1_2001)") $(current "$(itid ioa_1_2002)") $(current "$(itid ioa_1_2003)") $(current "$(itid ioa_1_1001)") $(current "$(itid ioa_1_1002)") $(current "$(itid ioa_1_3001)")"
check "quality: the invalid measurand is bad" 2 "$(api GET "/tags/$(itid ioa_1_2004)/current" > /dev/null; json '.get("q")')"
EVT=$(now_ms)
iecsim "/event?ioa=2001&value=55.25&ts=$EVT" > /dev/null
for _ in $(seq 20); do [ "$(current "$(itid ioa_1_2001)")" == 55.25 ] && break; sleep 1; done
check "a spontaneous event reaches the screens with the station's time" "55.25 $EVT" \
	"$(current "$(itid ioa_1_2001)") $(api GET "/tags/$(itid ioa_1_2001)/current" > /dev/null; json '.get("ts")')"
sleep 2
check "…and the history at that time to the millisecond" 1 "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM tag_history
	WHERE tag_id = $(itid ioa_1_2001) AND value = 55.25 AND time = 'epoch'::timestamptz + $EVT * interval '1 millisecond'")"
check "commands are off until the gateway allows them" 409 "$(write "$(itid iec_cmd_breaker)" false)"
check "rival: our station's points are not found" "404 404" "$(rapi GET "/gateways/$IECGW/telecontrol/points") $(rapi POST "/gateways/$IECGW/telecontrol/import" '{"all":true}')"
check "rival: our breaker cannot be commanded" True "$(c=$(rapi POST "/tags/$(itid iec_cmd_breaker)/write" '{"value":false}'); [ "$c" == 404 ] || [ "$c" == 403 ] && echo True || echo "$c")"
api PUT "/gateways/$IECGW" '{"connection_config":{"host":"127.0.0.1","port":12404,"common_address":1,"gi_interval_s":0,"ci_interval_s":0,"t1_s":5,"t2_s":2,"t3_s":5,"writes_enabled":true}}' > /dev/null
for _ in $(seq 20); do grep -c 'data transfer started' "$WORK/driver-iec104.log" | grep -q '^[2-9]' && break; sleep 1; done
sleep 2
sub "cmd/write/result/$IECGW"; sleep 1; write "$(itid iec_cmd_breaker)" false > /dev/null; wait "$SUB_PID"
check "single command: selected, executed, confirmed and terminated" "True selected, executed, confirmed and terminated by the station" \
	"$(result '["success"]') $(result '["message"]')"
# c104 runs the select itself (its point is SELECT_AND_EXECUTE: an execute
# with no select before is refused) and calls back on the execute only.
check "…the station executed it after the select it requires" "False" \
	"$(iecsim /state | python3 -c "import sys,json; c=[x for x in json.load(sys.stdin)['commands'] if x['ioa']==5001]; print(c[-1]['select'])")"
for _ in $(seq 10); do [ "$(current "$(itid ioa_1_1001)")" == False ] && break; sleep 1; done
check "…and the breaker's state came back open" False "$(current "$(itid ioa_1_1001)")"
sub "cmd/write/result/$IECGW"; sleep 1; write "$(itid iec_setpoint)" 12.5 > /dev/null; wait "$SUB_PID"
check "set point (C_SE_NC_1) confirmed, read back by the station" "True 12.5" \
	"$(result '["success"]') $(iecsim /state | python3 -c "import sys,json; print(json.load(sys.stdin)['points']['6101'])")"
check "both in the audit log, with what the station did" 2 "$(carried_out "$IECGW" "%" | wc -l)"

echo "== A remote site cut off for 30 s: nothing lost, the station's times kept (store-and-forward)"
curl -s "http://127.0.0.1:18087/cut?seconds=30" > /dev/null
sleep 2
CUT=()
for i in 1 2 3; do
	ts=$(( $(now_ms) - 1000 ))
	iecsim "/event?ioa=2001&value=$((60 + i)).5&ts=$ts" > /dev/null
	CUT+=("$ts")
	sleep 3
done
# The driver reports its spool on its own status cycle: poll while the site
# is still cut off instead of reading a single snapshot.
BACKLOG=False
for _ in $(seq 12); do
	api GET /utility/sites > /dev/null
	BACKLOG=$(python3 -c "import json; d=json.load(open('$WORK/last.json'))['sites']; g=[x for s in d for x in s['gateways'] if x['id']==$IECGW][0]; print(g['backlog_bytes'] > 0)")
	[ "$BACKLOG" == True ] && break
	sleep 1
done
check "remote sites: the gateway's store-and-forward backlog is shown while cut off" True "$BACKLOG"
for _ in $(seq 60); do [ "$(current "$(itid ioa_1_2001)")" == 63.5 ] && break; sleep 1; done
sleep 3
# At least once: a message resent across the outage may be stored twice.
check "after the outage every event is in the history at its own time" 3 "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(DISTINCT (time, value)) FROM tag_history
	WHERE tag_id = $(itid ioa_1_2001) AND (time, value) IN (('epoch'::timestamptz + ${CUT[0]} * interval '1 millisecond', 61.5),
	('epoch'::timestamptz + ${CUT[1]} * interval '1 millisecond', 62.5), ('epoch'::timestamptz + ${CUT[2]} * interval '1 millisecond', 63.5))")"
check "the driver resent its spool" 1 "$(grep -c 'store-and-forward: resent' "$WORK/driver-iec104.log" | awk '{print ($1>0)}')"
api GET /utility/sites > /dev/null
check "remote sites: the site is back, the link connected, the delay of the source times measured" "True True" \
	"$(python3 -c "import json; d=json.load(open('$WORK/last.json'))['sites']; g=[x for s in d for x in s['gateways'] if x['id']==$IECGW][0]; print(g['link']['connected'], g['lag_ms'] is not None)")"

echo "== DNP3: an outstation (dnp3py) polled, its unsolicited events, CROB and analog output select-before-operate"
"$BACNET_PY" -I test/acceptance/dnp3sim.py --port 20001 --control 18088 > "$WORK/dnp3sim.log" 2>&1 &
PIDS+=($!)
sleep 3
dnpsim() { curl -s "http://127.0.0.1:18088$1"; }
check "a DNP3 master and outstation on one link address are refused" 400 "$(api POST /gateways \
	'{"name":"DBAD","area_id":1,"driver_type":"DNP3","enabled":false,"connection_config":{"host":"127.0.0.1","master_address":3,"outstation_address":3}}')"
api POST /gateways '{"name":"Pozzo 7","area_id":1,"driver_type":"DNP3","scan_rate_ms":1000,"enabled":true,"connection_config":{"host":"127.0.0.1","port":20001,"master_address":1,"outstation_address":10,"event_poll_s":0,"integrity_interval_s":0}}' > /dev/null
DNPGW=$(json '["id"]')
dtid() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM tags WHERE gateway_id = $DNPGW AND alias = '$1'"; }
env "${COMMON[@]}" $(driver_env "$DNPGW") MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" \
	GATEWAY_ID="$DNPGW" ORG_ID=2 SPOOL_DIR="$WORK/spool-dnp3" "$WORK/driver-dnp3" > "$WORK/driver-dnp3.log" 2>&1 &
PIDS+=($!)
for _ in $(seq 20); do grep -q 'outstation clock synchronized' "$WORK/driver-dnp3.log" && break; sleep 1; done
check "integrity poll, the restart cleared, the clock set" "1 1" \
	"$(grep -c 'integrity poll of' "$WORK/driver-dnp3.log" | awk '{print ($1>0)}') $(grep -c 'outstation clock synchronized' "$WORK/driver-dnp3.log" | awk '{print ($1>0)}')"
api POST "/gateways/$DNPGW/telecontrol/discover" > /dev/null
for _ in $(seq 30); do
	api GET "/gateways/$DNPGW/telecontrol/points" > /dev/null
	[ "$(json '["link"].get("discovery_status")' 2> /dev/null)" == done ] && break
	sleep 1
done
check "the points of the integrity poll listed: binary, output, analog, counter" "8 bi ai counter" \
	"$(python3 -c "import json; d=json.load(open('$WORK/last.json'))['points']; m={p['address']: p['kind'] for p in d}; print(len(d), m.get('1/0'), m.get('30/2'), m.get('20/0'))")"
api POST "/gateways/$DNPGW/telecontrol/import" '{"points":[{"address":"1/0","name":"dnp_breaker"},{"address":"10/0","name":"dnp_relay"},{"address":"30/0","name":"dnp_flow"},{"address":"30/2","name":"dnp_sensor"},{"address":"20/0","name":"dnp_energy"},{"address":"40/0","name":"dnp_setpoint"}]}' > /dev/null
check "import of chosen points" 6 "$(json '["created"]')"
sleep 3
api POST "/gateways/$DNPGW/telecontrol/discover" > /dev/null
for _ in $(seq 20); do [ "$(current "$(dtid dnp_flow)")" == 425 ] && break; sleep 1; done
check "values: binary input, binary output, analog input, counter" "True True 425 100000" \
	"$(current "$(dtid dnp_breaker)") $(current "$(dtid dnp_relay)") $(current "$(dtid dnp_flow)") $(current "$(dtid dnp_energy)")"
check "quality: COMM_LOST is bad" 2 "$(api GET "/tags/$(dtid dnp_sensor)/current" > /dev/null; json '.get("q")')"
# Newer than the integrity poll's static value, or it is history only.
EVT=$(now_ms)
dnpsim "/event?kind=counter&index=0&value=100250&ts=$EVT" > /dev/null
dnpsim "/event?kind=ai&index=0&value=512" > /dev/null
for _ in $(seq 20); do [ "$(current "$(dtid dnp_energy)")" == 100250 ] && [ "$(current "$(dtid dnp_flow)")" == 512 ] && break; sleep 1; done
check "unsolicited events reach the screens" "100250 512" "$(current "$(dtid dnp_energy)") $(current "$(dtid dnp_flow)")"
sleep 2
check "…a counter event in the history at the outstation's time" 1 "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM tag_history
	WHERE tag_id = $(dtid dnp_energy) AND value = 100250 AND time = 'epoch'::timestamptz + $EVT * interval '1 millisecond'")"
check "commands are off until the gateway allows them" 409 "$(write "$(dtid dnp_relay)" false)"
check "an analog input takes no command" 409 "$(api PUT "/gateways/$DNPGW" '{"connection_config":{"host":"127.0.0.1","port":20001,"master_address":1,"outstation_address":10,"event_poll_s":0,"integrity_interval_s":0,"writes_enabled":true}}' > /dev/null; sleep 3; write "$(dtid dnp_flow)" 1)"
sleep 3
sub "cmd/write/result/$DNPGW"; sleep 1; write "$(dtid dnp_relay)" false > /dev/null; wait "$SUB_PID"
check "CROB latch off: selected and operated, status SUCCESS" "True selected and operated, status SUCCESS" "$(result '["success"]') $(result '["message"]')"
check "…the outstation saw SELECT then OPERATE and opened the relay" "['select', 'operate'] False" \
	"$(dnpsim /state | python3 -c "import sys,json; d=json.load(sys.stdin); c=[x['kind'] for x in d['commands'] if x['group']==12]; print(c[-2:], d['bo']['0'])")"
sub "cmd/write/result/$DNPGW"; sleep 1; write "$(dtid dnp_setpoint)" 37.5 > /dev/null; wait "$SUB_PID"
check "analog output (g41v3) selected and operated" "True 37.5" "$(result '["success"]') $(dnpsim /state | python3 -c "import sys,json; print(json.load(sys.stdin)['ao']['0'])")"
check "rival: our outstation's points are not found" 404 "$(rapi GET "/gateways/$DNPGW/telecontrol/points")"
check "rival: our relay cannot be commanded" True "$(c=$(rapi POST "/tags/$(dtid dnp_relay)/write" '{"value":true}'); [ "$c" == 404 ] || [ "$c" == 403 ] && echo True || echo "$c")"

echo "== Utility: SunSpec inverter on Modbus, PV performance ratio, water district night flow alarm, remote sites"
python3 -I test/acceptance/sunspecsim.py --port 15502 --control 18086 > "$WORK/sunspecsim.log" 2>&1 &
PIDS+=($!)
sleep 2
api POST /gateways '{"name":"Inverter FV","area_id":1,"driver_type":"MODBUS_TCP","scan_rate_ms":1000,"enabled":true,"zero_based":true,"connection_config":{"transport":"tcp","host":"127.0.0.1","port":15502,"slave_id":1}}' > /dev/null
SSGW=$(json '["id"]')
env "${COMMON[@]}" $(driver_env "$SSGW") MQTT_USERNAME="$ORG_MQTT_USER" MQTT_PASSWORD="$ORG_MQTT_PASS" \
	GATEWAY_ID="$SSGW" ORG_ID=2 SPOOL_DIR="$WORK/spool-sunspec" "$WORK/driver-modbus" > "$WORK/driver-modbus-sunspec.log" 2>&1 &
PIDS+=($!)
sleep 4
check "SunSpec discovery requested" 202 "$(api POST "/gateways/$SSGW/sunspec/discover")"
for _ in $(seq 30); do
	api GET "/gateways/$SSGW/sunspec" > /dev/null
	s=$(python3 -c "import json; print((json.load(open('$WORK/last.json')).get('discovery') or {}).get('status',''))")
	[ "$s" == done ] || [ "$s" == error ] && break
	sleep 1
done
check "the model chain at 40000: common, inverter, nameplate, meter; the device's identity" "[1, 103, 120, 203] OpenSim Solar SN-0042" \
	"$(python3 -c "import json; d=json.load(open('$WORK/last.json')); print(d['device']['models'], d['device']['manufacturer'], d['device']['serial'])")"
check "points decoded with their scale factors" "12.34 230.1 50.01 8500.0 -1500.0 5000000.0" \
	"$(python3 -c "
import json
d = {m['id']: {p['point']: p['value'] for p in m['points']} for m in json.load(open('$WORK/last.json'))['models']}
print(round(d[103]['A'], 2), round(d[103]['PhVphA'], 1), round(d[103]['Hz'], 2), float(d[103]['W']), float(d[203]['W']), float(d[203]['TotWhExp']))")"
api POST "/gateways/$SSGW/sunspec/import" '{"models":[103,203],"prefix":"inv"}' > /dev/null
check "import: the monitoring points of the inverter and the meter" "21 []" "$(json '["created"]') $(json '["errors"]')"
sstid() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM tags WHERE gateway_id = $SSGW AND alias = '$1'"; }
rcur() { python3 -c "print(round(float('$(current "$1")'), 4))" 2> /dev/null; }
for _ in $(seq 30); do [ "$(rcur "$(sstid inv_103_hz)")" == 50.01 ] && break; sleep 1; done
check "the inverter read through the Modbus driver at six-digit addresses, scaled" "50.01 8500.0 12.34 12345678.0 5000000.0" \
	"$(rcur "$(sstid inv_103_hz)") $(rcur "$(sstid inv_103_w)") $(rcur "$(sstid inv_103_a)") $(rcur "$(sstid inv_103_wh)") $(rcur "$(sstid inv_203_totwhexp)")"
# The plant's history for one day: 480 kWh produced, 6 kWh/m² of
# irradiation (500 W/m² from 06:00 to 18:00), the inverter tripped from
# 10:00 to 13:00: PR 0.8 on 100 kWp, specific yield 4.8, availability 75 %.
api POST /tags "{\"gateway_id\":$SSGW,\"code\":\"HR1000\",\"alias\":\"meteo_poa\",\"data_type\":\"REAL\"}" > /dev/null
POA=$(json '["id"]')
check "the irradiance and the power are stairs: each value holds until the next" "200 2" "$(stairs "$POA" "$(sstid inv_103_w)") $(json '["updated"]')"
DAY=2026-03-10
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qc "
	INSERT INTO tag_history (time, tag_id, value) VALUES
	('$DAY 00:00Z', $(sstid inv_103_wh), 1000000), ('$DAY 12:00Z', $(sstid inv_103_wh), 1240000), ('$DAY 23:59:59Z', $(sstid inv_103_wh), 1480000),
	('$DAY 00:00Z', $POA, 0), ('$DAY 06:00Z', $POA, 500), ('$DAY 18:00Z', $POA, 0),
	('$DAY 00:00Z', $(sstid inv_103_w), 0), ('$DAY 06:00Z', $(sstid inv_103_w), 50000), ('$DAY 10:00Z', $(sstid inv_103_w), 0),
	('$DAY 13:00Z', $(sstid inv_103_w), 60000), ('$DAY 18:00Z', $(sstid inv_103_w), 0)"
check "a PV plant from the imported tags" 201 "$(api POST /utility/pv/plants "{\"name\":\"Campo FV\",\"peak_power_kwp\":100,\"energy_tag_id\":$(sstid inv_103_wh),\"energy_unit\":\"Wh\",\"power_tag_id\":$(sstid inv_103_w),\"power_unit\":\"W\",\"irradiance_tag_id\":$POA}")"
PLANT=$(json '["id"]')
api GET "/utility/pv/plants/$PLANT/performance?from=${DAY}T00:00:00Z&to=$(date -u -d "$DAY + 1 day" +%Y-%m-%d)T00:00:00Z&by=day" > /dev/null
check "IEC 61724: energy, irradiation, specific yield, PR, availability as computed by hand" "480.0 6.0 4.8 0.8 75.0" \
	"$(python3 -c "
import json
p = json.load(open('$WORK/last.json'))['performance']
print(round(float(p['energy_kwh']), 1), round(float(p['irradiation_kwh_m2']), 3), round(float(p['specific_yield_kwh_kwp']), 3), round(float(p['performance_ratio']), 3), round(float(p['availability_pct']), 1))")"
check "a report template can carry the plant (pv_performance)" 201 \
	"$(api POST /reports/templates "{\"name\":\"Produzione FV\",\"definition\":{\"title\":\"Produzione FV\",\"sections\":[{\"type\":\"pv_performance\",\"params\":{\"plant_id\":$PLANT}}]}}")"
check "water templates: well, tank, pumping station, treatment plant" "well tank pumping_station treatment_plant" \
	"$(api GET /utility/water/templates > /dev/null; python3 -c "import json; print(' '.join(t['id'] for t in json.load(open('$WORK/last.json'))))")"
# A district: inflow 30 m³/h, outflow 4 m³/h all night, a dip of the
# inflow to 12 m³/h from 03:00 to 03:15 (Europe/Rome): MNF 8 m³/h.
api POST /tags "{\"gateway_id\":$SSGW,\"code\":\"HR1010\",\"alias\":\"dist_in\",\"data_type\":\"REAL\"}" > /dev/null
DIN=$(json '["id"]')
api POST /tags "{\"gateway_id\":$SSGW,\"code\":\"HR1012\",\"alias\":\"dist_out\",\"data_type\":\"REAL\"}" > /dev/null
DOUT=$(json '["id"]')
check "so are the flows of the district" "200 2" "$(stairs "$DIN" "$DOUT") $(json '["updated"]')"
NIGHT=2026-03-11
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -qc "
	INSERT INTO tag_history (time, tag_id, value) VALUES
	('$NIGHT 00:00+01', $DIN, 30), ('$NIGHT 03:00+01', $DIN, 12), ('$NIGHT 03:15+01', $DIN, 30),
	('$NIGHT 00:00+01', $DOUT, 4)"
check "a water district with its net inflow tag" "201 True" \
	"$(api POST /utility/water/districts "{\"name\":\"Distretto Nord\",\"inputs\":[$DIN],\"outputs\":[$DOUT],\"mnf_threshold_m3h\":5}") $(json '["net_tag_id"] is not None')"
DIST=$(json '["id"]')
check "rival: a district on our meters is refused" 400 "$(rapi POST /utility/water/districts "{\"name\":\"X\",\"inputs\":[$DIN]}")"
api GET "/utility/water/districts/$DIST/balance?from=${NIGHT}T00:00:00%2B01:00&to=${NIGHT}T04:00:00%2B01:00" > /dev/null
check "water balance: inputs − outputs over the night" "115.5 16.0 99.5" \
	"$(python3 -c "import json; b=json.load(open('$WORK/last.json'))['balance']; print(round(float(b['input_m3']),1), round(float(b['output_m3']),1), round(float(b['loss_m3']),1))")"
check "the night evaluated: MNF 8 m³/h over 5, alarm raised" "200 8.0 raised" \
	"$(api POST "/utility/water/districts/$DIST/mnf/evaluate" "{\"night\":\"$NIGHT\"}") $(json '["flow"]["mnf_m3h"] * 1.0') $(json '["action"]')"
MNFA=$(json '["alarm_event_id"]')
check "…an alarm of the ISA-18.2 workflow, on the console" "mnf_leak True" \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT alarm_type FROM alarm_events WHERE id = $MNFA") $(api GET /alarms/active > /dev/null; python3 -c "
import json
d = json.load(open('$WORK/last.json'))
print(any(r.get('id') == $MNFA for r in d))")"
check "…acknowledged like any alarm" 200 "$(api POST "/alarms/$MNFA/ack" '{"comment":"squadra perdite inviata"}')"
api PUT "/utility/water/districts/$DIST" '{"mnf_threshold_m3h":10}' > /dev/null
check "under a new threshold the night clears the alarm" "cleared t" \
	"$(api POST "/utility/water/districts/$DIST/mnf/evaluate" "{\"night\":\"$NIGHT\"}" > /dev/null; json '["action"]') $(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT clear_time IS NOT NULL FROM alarm_events WHERE id = $MNFA")"
check "the night is stored" "1 8.0" "$(api GET "/utility/water/districts/$DIST/mnf" > /dev/null; python3 -c "import json; n=json.load(open('$WORK/last.json'))['nights']; print(len(n), float(n[0]['mnf_m3h']))")"
check "pump efficiency as a calculated tag (kWh/m³)" 201 \
	"$(api POST /utility/water/pump-efficiency "{\"alias\":\"pompa1_kwh_m3\",\"power_tag_id\":$(sstid inv_103_w),\"flow_tag_id\":$DIN}")"
api GET /utility/sites > /dev/null
check "remote sites: every gateway of the plant, the telecontrol links connected" "True True True" \
	"$(python3 -c "
import json
g = {x['id']: x for s in json.load(open('$WORK/last.json'))['sites'] for x in s['gateways']}
print($IECGW in g and $DNPGW in g, g[$IECGW]['link']['connected'], g[$DNPGW]['link']['connected'])")"
check "rival: our district, plant and gateways are not found" "404 404 False" \
	"$(rapi GET "/utility/water/districts/$DIST") $(rapi GET "/utility/pv/plants/$PLANT") $(rapi GET /utility/sites > /dev/null; python3 -c "import json; print(any(x['id'] in ($IECGW, $DNPGW) for s in json.load(open('$WORK/last.json'))['sites'] for x in s['gateways']))")"
api PUT "/organizations/$RIVAL/modules" '{"disable":["water","renewables","grid"]}' > /dev/null
check "rival with the Utility pack off: 403 module_disabled" "403 module_disabled 403 403 403" \
	"$(rapi GET /utility/water/districts) $(json '["code"]') $(rapi GET /utility/pv/plants) $(rapi GET /utility/sites) $(rapi GET "/gateways/$RBMS/sunspec")"
check "acceptance org: the pack stays on" "200 200" "$(aapi GET /utility/water/districts) $(aapi GET /utility/sites)"
api PUT "/organizations/$RIVAL/modules" '{"enable":["water","renewables","grid"]}' > /dev/null
check "switched back on" 200 "$(rapi GET /utility/water/districts)"
echo "== Energy (ISO 50001): meter tree, bands and costs, baseline, peak alarm, monthly report, module and tenants"
# The meters read tags of gateways no driver polls (LoRaWAN): metersim.py
# publishes their readings on their namespace topics with the meter's own
# timestamps, the historian stores them like any value, and the energy pack
# works from the history. metersim also prints what the pack must find,
# worked out on its own (quarter hours, ARERA bands and holidays, prices).
en_tag() { # en_tag GATEWAY ALIAS -> tag id
	api POST /tags "{\"gateway_id\":$1,\"code\":\"$2/value\",\"alias\":\"$2\",\"data_type\":\"REAL\",\"historize\":true}" > /dev/null
	json '["id"]'
}
en_topic() { echo "$1/$(echo "$2" | tr '[:upper:]_' '[:lower:]-')"; }
EN_MAIN=$(en_tag 4 en_main)
EN_L1=$(en_tag 4 en_line1)
EN_L2=$(en_tag 4 en_line2)
EN_HVAC=$(en_tag 4 en_hvac_kw)
api POST /sites '{"name":"Sede","org_id":2}' > /dev/null
EN_SITE2=$(json '["id"]')
api POST /areas "{\"name\":\"Centrale\",\"site_id\":$EN_SITE2}" > /dev/null
EN_AREA2=$(json '["id"]')
api POST /gateways "{\"name\":\"Contatori\",\"area_id\":$EN_AREA2,\"driver_type\":\"LORAWAN\",\"scan_rate_ms\":500,\"enabled\":true,\"connection_config\":{\"server_type\":\"ttn_v3\",\"host\":\"127.0.0.1\",\"username\":\"plant@ttn\",\"application_id\":\"plant\"}}" > /dev/null
EN_GW2=$(json '["id"]')
EN_BASE=$(en_tag "$EN_GW2" en_base)
EN_TEMP=$(en_tag "$EN_GW2" en_temp)
EN_PEAK=$(en_tag "$EN_GW2" en_peak_kw)
check "the powers metersim publishes hold until the next one" "200 2" "$(stairs "$EN_HVAC" "$EN_PEAK") $(json '["updated"]')"
LORA_NODE=uns/2/plant/line/_unassigned/lora
SEDE_NODE=uns/2/sede/centrale/_unassigned/contatori
check "an organization has the energy module on by default" "200 0" "$(aapi GET /energy/meters) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
check "a tariff on the ARERA F1/F2/F3 calendar" 201 \
	"$(api POST /energy/tariffs '{"name":"Fornitura 2026","carrier":"electricity","calendar":"it-arera-f123","prices":{"F1":0.21,"F2":0.18,"F3":0.15},"fixed_per_unit":0.012}')"
check "the general meter" 201 "$(api POST /energy/meters "{\"name\":\"Generale\",\"site_id\":1,\"tag_id\":$EN_MAIN,\"cost_center\":\"Generale\"}")"
M_MAIN=$(json '["id"]')
api POST /energy/meters "{\"name\":\"Linea 1\",\"site_id\":1,\"parent_id\":$M_MAIN,\"tag_id\":$EN_L1,\"cost_center\":\"Produzione\"}" > /dev/null
M_L1=$(json '["id"]')
api POST /energy/meters "{\"name\":\"Linea 2\",\"site_id\":1,\"parent_id\":$M_MAIN,\"tag_id\":$EN_L2,\"cost_center\":\"Produzione\"}" > /dev/null
check "sub-meters, one on a power (integrated)" 201 \
	"$(api POST /energy/meters "{\"name\":\"HVAC\",\"site_id\":1,\"parent_id\":$M_MAIN,\"tag_id\":$EN_HVAC,\"mode\":\"power\",\"cost_center\":\"Servizi\"}")"
check "a gas meter under an electricity meter is refused" 400 \
	"$(api POST /energy/meters "{\"name\":\"Gas\",\"site_id\":1,\"parent_id\":$M_MAIN,\"carrier\":\"natural_gas\",\"tag_id\":$EN_L1}")"
check "a virtual meter must read a calculated tag" 400 "$(api POST /energy/meters "{\"name\":\"Virtuale\",\"site_id\":1,\"kind\":\"virtual\",\"tag_id\":$EN_L1}")"
check "a virtual meter on a calculated tag" 201 "$(api POST /energy/meters "{\"name\":\"Virtuale\",\"site_id\":1,\"kind\":\"virtual\",\"tag_id\":$C1,\"enabled\":false}")"
EN_CFG=$(python3 -c "
import json, sys
print(json.dumps({'broker': {'username': '$MQTT_ADMIN', 'password': '$MQTT_ADMIN_PASS'}, 'org': 2, 'zone': '$RTZ',
  'prices': {'F1': 0.21, 'F2': 0.18, 'F3': 0.15}, 'fixed': 0.012, 'kw': 800, 'seconds': 24,
  'tags': {'main': {'id': $EN_MAIN, 'topic': '$(en_topic $LORA_NODE en_main)'}, 'line1': {'id': $EN_L1, 'topic': '$(en_topic $LORA_NODE en_line1)'},
           'line2': {'id': $EN_L2, 'topic': '$(en_topic $LORA_NODE en_line2)'}, 'hvac': {'id': $EN_HVAC, 'topic': '$(en_topic $LORA_NODE en_hvac_kw)'},
           'counter': {'id': $EN_BASE, 'topic': '$(en_topic $SEDE_NODE en_base)'}, 'temp': {'id': $EN_TEMP, 'topic': '$(en_topic $SEDE_NODE en_temp)'},
           'power': {'id': $EN_PEAK, 'topic': '$(en_topic $SEDE_NODE en_peak_kw)'}}}))")
hist_count() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT COUNT(*) FROM tag_history WHERE tag_id = $1"; }
sleep 3 # the historian finds tags created a moment ago within two seconds
# Yesterday, every quarter hour. A first value of a tag the historian has not
# loaded yet can be missed: a second pass fills what is missing (a reading
# older than the last one is stored when it is not there yet).
for pass in 1 2; do
	"$BACNET_PY" -I test/acceptance/metersim.py day "$EN_CFG" > "$WORK/en-day.json" 2> "$WORK/en-day.err"
	EN_Q=$(python3 -c "import json; print(json.load(open('$WORK/en-day.json'))['quarters'])")
	for _ in $(seq 30); do [ "$(hist_count "$EN_MAIN")" -ge $((EN_Q + 1)) ] && [ "$(hist_count "$EN_HVAC")" -ge "$EN_Q" ] && break; sleep 1; done
	[ "$(hist_count "$EN_MAIN")" -ge $((EN_Q + 1)) ] && [ "$(hist_count "$EN_L2")" -ge $((EN_Q + 1)) ] && [ "$(hist_count "$EN_HVAC")" -ge "$EN_Q" ] && break
	sleep 3
done
check "the simulated meters' day is in the history (a reading every quarter hour)" "$((EN_Q + 1)) $((EN_Q + 1)) $((EN_Q + 1)) $EN_Q" \
	"$(hist_count "$EN_MAIN") $(hist_count "$EN_L1") $(hist_count "$EN_L2") $(hist_count "$EN_HVAC")"
check "energy_daily computed for yesterday on demand (backfill)" 200 "$(api POST /energy/backfill "{\"from\":\"$YDAY\"}")"
EN_TODAY=$(python3 -c "import datetime; print(datetime.date.fromisoformat('$YDAY') + datetime.timedelta(days=1))")
api GET "/energy/balance?from=$YDAY&to=$EN_TODAY&site_id=1" > /dev/null
cp "$WORK/last.json" "$WORK/en-balance.json"
en_cmp() { # en_cmp PYTHON-EXPRESSION over b (balance) and e (expected) -> True/False
	python3 -c "
import json
b = json.load(open('$WORK/en-balance.json')); e = json.load(open('$WORK/en-day.json'))
g = next(r for r in b['roots'] if r['meter']['name'] == 'Generale')
kids = {c['meter']['name']: c for c in g['children']}
cc = b['cost_centers']
print($1)"
}
check "tree balance: the general meter's day" True "$(en_cmp "abs(g['amount']['quantity'] - e['main']['total']) < 1e-6")"
check "bands F1/F2/F3 of the general meter, quarter hour by quarter hour on the ARERA calendar" True \
	"$(en_cmp "all(abs(g['amount']['by_band'].get(k, 0) - e['main']['bands'][k]) < 1e-6 for k in ('F1', 'F2', 'F3'))")"
check "the HVAC's power integrated over the day, by band" True \
	"$(en_cmp "all(abs(kids['HVAC']['amount']['by_band'].get(k, 0) - e['hvac']['bands'][k]) < 1e-6 for k in ('F1', 'F2', 'F3'))")"
check "the unmetered share: the general meter minus its sub-meters" True \
	"$(en_cmp "abs(g['unmetered']['quantity'] - e['unmetered']['total']) < 1e-6 and abs(g['unmetered_pct'] - 100 * e['unmetered']['total'] / e['main']['total']) < 1e-6")"
check "costs by band to the cent (price of the band + fixed part)" True \
	"$(en_cmp "all(round(g['amount']['cost_by_band'][k], 2) == round(e['main']['cost'][k], 2) for k in ('F1', 'F2', 'F3')) and round(g['amount']['cost'], 2) == round(e['main']['cost_total'], 2)")"
check "cost centers to the cent: each share counted once, adding up to the general meter" True \
	"$(en_cmp "all(round(cc[k]['electricity']['cost'], 2) == round(v['cost'], 2) and abs(cc[k]['electricity']['quantity'] - v['kwh']) < 1e-6 for k, v in e['cost_centers'].items())")"
"$WORK/cli" energy balance --from "$YDAY" --to "$EN_TODAY" > "$WORK/en-cli.txt" 2>&1
check "CLI: openedge energy balance shows the tree and the unmetered share" 2 \
	"$(grep -c -e '^Generale' -e 'non misurato' "$WORK/en-cli.txt")"
check "CO₂ export for CSRD (CSV): the day's electricity from the roots of the tree" True \
	"$(curl -s "$API/energy/co2/export?from=$YDAY&to=$EN_TODAY&format=csv" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2' > "$WORK/en-co2.csv"; python3 -c "
import csv, json
e = json.load(open('$WORK/en-day.json'))
rows = [r for r in csv.DictReader(open('$WORK/en-co2.csv')) if r['carrier'] == 'electricity' and r['site'] == 'Plant']
print(len(rows) == 1 and abs(float(rows[0]['kwh']) - e['main']['total']) < 1e-3 and rows[0]['scope'] == '2')")"
check "and as an Excel workbook" "200 PK" \
	"$(curl -s -o "$WORK/en-co2.xlsx" -w '%{http_code}' "$API/energy/co2/export?year=$(date +%Y)&format=xlsx" -H "Authorization: Bearer $TOKEN" -H 'X-Organization-ID: 2') $(head -c 2 "$WORK/en-co2.xlsx")"

# Baseline (ISO 50006): 90 days of a counter and an outdoor temperature,
# energy = 600 + 30 × HDD, 10 % less in the last 30 days.
api POST /energy/meters "{\"name\":\"Centrale termica\",\"site_id\":$EN_SITE2,\"tag_id\":$EN_BASE}" > /dev/null
M_BASE=$(json '["id"]')
check "a degree-day variable from the outdoor temperature (base 18 °C)" 201 \
	"$(api POST /energy/variables "{\"name\":\"Gradi giorno\",\"source\":\"hdd\",\"tag_id\":$EN_TEMP,\"base_temp\":18}")"
V_HDD=$(json '["id"]')
for pass in 1 2; do
	"$BACNET_PY" -I test/acceptance/metersim.py baseline "$EN_CFG" > "$WORK/en-base.json" 2> "$WORK/en-base.err"
	for _ in $(seq 30); do [ "$(hist_count "$EN_BASE")" -ge 91 ] && [ "$(hist_count "$EN_TEMP")" -ge 360 ] && break; sleep 1; done
	[ "$(hist_count "$EN_BASE")" -ge 91 ] && [ "$(hist_count "$EN_TEMP")" -ge 360 ] && break
	sleep 3
done
read -r BL_FROM BL_TO BL_TRAIN_TO < <(python3 -c "import json; d=json.load(open('$WORK/en-base.json')); print(d['from'], d['to'], d['train_to'])")
check "90 days computed again from the history" "200 90" "$(api POST /energy/backfill "{\"from\":\"$BL_FROM\",\"to\":\"$BL_TO\"}") $(json '["days"]')"
check "the baseline is fitted on its 60 days and accepted (R² ≥ 0.75, CV(RMSE) ≤ 20 %)" "201 True 60" \
	"$(api POST /energy/baselines "{\"name\":\"Centrale termica 2026\",\"meter_ids\":[$M_BASE],\"variable_ids\":[$V_HDD],\"train_from\":\"$BL_FROM\",\"train_to\":\"$BL_TRAIN_TO\",\"report_from\":\"$BL_TRAIN_TO\"}") $(json '["accepted"]') $(json '["model"]["n"]')"
BL=$(json '["id"]')
check "the model finds the slope per degree-day (30 kWh/GG ± 1)" True "$(python3 -c "import json; m=json.load(open('$WORK/last.json'))['model']; print(abs(m['coef'][0] - 30) < 1 and m['r2'] > 0.95)")"
check "the 10 % saving introduced is detected between 9 % and 11 %, the CUSUM going down" "200 True" \
	"$(api GET "/energy/baselines/$BL/cusum") $(python3 -c "
import json; c = json.load(open('$WORK/last.json'))
print(9 <= c['savings_pct'] <= 11 and len(c['points']) == 30 and c['points'][-1]['cusum'] < c['points'][0]['cusum'] < 0)")"
check "an EnPI of kWh per degree-day, judged against the baseline" "201 200 True" \
	"$(api POST /energy/enpis "{\"name\":\"kWh per grado giorno\",\"meter_ids\":[$M_BASE],\"variable_id\":$V_HDD,\"unit\":\"kWh/GG\",\"baseline_id\":$BL}") \
$(api GET "/energy/enpis/$(json '["id"]')/series?from=$BL_TRAIN_TO&to=$EN_TODAY") $(python3 -c "import json; r=json.load(open('$WORK/last.json')); print(r['value'] is not None and 9 <= r['improvement_pct'] <= 11)")"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"get_baseline_cusum\",\"arguments\":{\"baseline_id\":$BL}}}" \
	| OPENEDGE_TOKEN=$TOKEN OPENEDGE_ORG_ID=2 timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-energy.out" 2> "$WORK/mcp-energy.log"
check "MCP: get_baseline_cusum" True "$(python3 -c "
import json
s = open('$WORK/mcp-energy.out').read()
d, _ = json.JSONDecoder().raw_decode(s[s.index('{\"jsonrpc\":\"2.0\",\"id\":2'):])
print(9 <= json.loads(d['result']['content'][0]['text'])['savings_pct'] <= 11)")"

# Peak demand: the forecast of the quarter hour's average power raises an
# alarm (the ISA-18.2 workflow's) before the average itself gets there.
api PUT /energy/settings '{"calendar":"it-arera-f123","hdd_base":18,"cdd_base":22,"r2_min":0.75,"cv_rmse_max":0.2,"peak_enabled":true,"peak_min_elapsed_s":10}' > /dev/null
# Late in a quarter there is too little of it left: wait for the next one.
EN_E=$(python3 -c "import time; print(int(time.time()) % 900)")
if [ "$EN_E" -gt 700 ]; then sleep $((900 - EN_E + 12)); fi
# From now on 800 kW (after 0 since the quarter began): the forecast is
# 800 × (900 − e) / 900 kW; the threshold is 60 % of it.
EN_E=$(python3 -c "import time; print(int(time.time()) % 900)")
EN_TH=$(python3 -c "print(round(0.6 * 800 * (900 - $EN_E - 2) / 900, 1))")
check "a meter watched against a threshold" 201 \
	"$(api POST /energy/meters "{\"name\":\"Cabina MT\",\"site_id\":$EN_SITE2,\"tag_id\":$EN_PEAK,\"mode\":\"power\",\"contracted_kw\":1000,\"peak_threshold_kw\":$EN_TH}")"
M_PEAK=$(json '["id"]')
"$BACNET_PY" -I test/acceptance/metersim.py live "$EN_CFG" > "$WORK/en-live.json" 2> "$WORK/en-live.err" &
EN_LIVE=$!
peak_alarm() { psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT id FROM alarm_events WHERE tag_id = $EN_PEAK AND alarm_type = 'energy_peak' AND clear_time IS NULL ORDER BY id DESC LIMIT 1"; }
wait_for 20 peak_alarm
EN_ALARM=$(peak_alarm)
api GET /energy/peaks/forecast > /dev/null
check "the forecast goes over the threshold while the quarter's average is still below it" "True True" \
	"$(python3 -c "
import json
f = next(x for x in json.load(open('$WORK/last.json')) if x['meter_id'] == $M_PEAK)
print(f['over_threshold'], f['forecast']['average_kw'] < f['threshold_kw'] <= f['forecast']['forecast_kw'])")"
check "the peak alarm is an alarm of the ISA-18.2 console" "warning UNACK" \
	"$(api GET "/alarms/$EN_ALARM" > /dev/null; json '["severity"]') $(json '["state"]')"
check "its message names the meter and the threshold" 1 \
	"$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT message FROM alarm_events WHERE id = $EN_ALARM" | grep -c 'Cabina MT')"
timeout 8 mosquitto_sub -h 127.0.0.1 -u "$MQTT_ADMIN" -P "$MQTT_ADMIN_PASS" -C 1 -W 6 -t 'uns/2/sede/_energy' > "$WORK/en-uns.txt" 2> /dev/null
check "the site's energy summary on the namespace, retained (…/sede/_energy)" True \
	"$(python3 -c "import json; d=json.load(open('$WORK/en-uns.txt')); print(d['site'] == 'Sede' and d['quarter_forecast_kw'] > 0 and 'electricity' in d['today'])" 2> /dev/null)"
wait "$EN_LIVE"

# The monthly report per cost center, through the report engine, by email
# (files attached again: the reports' section left links for every size).
api PUT /reports/settings "{\"timezone\":\"$RTZ\",\"retention_days\":30,\"link_threshold_kb\":5120,\"link_ttl_hours\":24}" > /dev/null
api GET /reports/meta > /dev/null
python3 -c "
import json
d = json.load(open('$WORK/last.json'))['shipped_templates']['energy-monthly-cost-centers']
d['header']['site_id'] = 1
print(json.dumps({'name': 'Energia mensile', 'definition': d}))" > "$WORK/en-tpl.json"
check "the shipped monthly energy template, for the plant" 201 "$(api POST /reports/templates "$(cat "$WORK/en-tpl.json")")"
EN_TPL=$(json '["id"]')
EN_OFF=$(python3 -c "import datetime; y=datetime.date.fromisoformat('$YDAY'); print(0 if y.month == (y + datetime.timedelta(days=1)).month else -1)")
EN_MAILS=$(ls "$WORK/mail" | wc -l)
check "the month (with yesterday) generated and sent" 202 \
	"$(api POST "/reports/templates/$EN_TPL/run" "{\"period\":{\"kind\":\"month\",\"offset\":$EN_OFF},\"formats\":[\"pdf\",\"xlsx\"],\"recipients\":{\"emails\":[\"energia@cliente.test\"]}}")"
for _ in $(seq 60); do [ "$(ls "$WORK/mail" | wc -l)" -gt "$EN_MAILS" ] && break; sleep 1; done
EN_MAIL=$(ls "$WORK/mail" | sort | tail -1)
"$BACNET_PY" -I test/acceptance/reportmail.py "$WORK/mail/$EN_MAIL" > "$WORK/en-mail.json" 2> "$WORK/en-mail.err"
check "to the energy manager, with the PDF and the Excel" "energia@cliente.test 2" \
	"$(mail en-mail.json "' '.join(m['envelope_to']), len(m['attachments'])")"
check "the Excel's cost centers: kWh by band and € to the cent, the total that of the general meter" True \
	"$(python3 -c "
import json
m = json.load(open('$WORK/en-mail.json')); e = json.load(open('$WORK/en-day.json'))
rows = m['xlsx_rows']
tot = next(r for r in rows if r and r[0] == 'Totale')
prod = next(r for r in rows if r and r[0] == 'Produzione')
c = e['cost_centers']['Produzione']
print(round(tot[8], 2) == round(e['main']['cost_total'], 2) and abs(tot[4] - e['main']['total']) < 1e-6
      and round(prod[8], 2) == round(c['cost'], 2) and abs(prod[4] - c['kwh']) < 1e-6
      and all(abs(tot[1 + i] - e['main']['bands'][k]) < 1e-6 for i, k in enumerate(('F1', 'F2', 'F3'))))")"
check "the PDF says the same, in Italian figures" True \
	"$(mail en-mail.json "'$(itnum "$(python3 -c "import json; print(round(json.load(open('$WORK/en-day.json'))['main']['cost_total'], 2))")")' in m['pdf_text'] and 'Produzione' in m['pdf_text']")"

# Tenants and the module switch.
check "org B: org A's meters are not listed" "200 0" "$(rapi GET /energy/meters) $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))))")"
check "org B: org A's meter, tariff and baseline are not found" "404 404 404" \
	"$(rapi GET "/energy/meters/$M_MAIN") $(rapi GET "/energy/baselines/$BL") $(rapi GET "/energy/baselines/$BL/cusum")"
check "org B: org A's tag cannot become its meter" 400 "$(rapi POST /energy/meters "{\"name\":\"spia\",\"site_id\":1,\"tag_id\":$EN_MAIN}")"
check "org B: its balance has none of org A's meters" "200 0" "$(rapi GET "/energy/balance?from=$YDAY&to=$EN_TODAY") $(python3 -c "import json; print(len(json.load(open('$WORK/last.json'))['roots']))")"
check "org B: asking for org A by header is refused" 403 \
	"$(curl -s -o /dev/null -w '%{http_code}' "$API/energy/meters" -H "Authorization: Bearer $RTOKEN" -H 'X-Organization-ID: 2')"
check "the catalog: the Energia pack, its pages and its API" "energy /energy /api/energy" \
	"$(rapi GET /modules/catalog > /dev/null; python3 -c "import json; m=next(x for x in json.load(open('$WORK/last.json'))['modules'] if x['key']=='energy'); print(m['pack'], m['nav_paths'][0], m['api_prefixes'][0])")"
check "the global admin switches the energy module off for org B (tenant billing needs it)" "200 ['engineering', 'energy', 'tenant_billing']" \
	"$(api PUT "/organizations/$RIVAL/modules" '{"disable":["energy"]}') $(json '["disabled"]')"
check "org B: its modules say so, the menu loses the energy pages" False "$(rapi GET "/organizations/$RIVAL/modules" > /dev/null; mod_state energy)"
check "org B: the energy API answers 403 module_disabled" "403 module_disabled 403" \
	"$(rapi GET /energy/meters) $(json '["code"]') $(rapi GET "/energy/balance?from=$YDAY")"
OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL "$WORK/cli" energy meters > "$WORK/cli-en-off.log" 2>&1
check "CLI: openedge energy says the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/cli-en-off.log")"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_energy_balance","arguments":{}}}' \
	| OPENEDGE_TOKEN=$RTOKEN OPENEDGE_ORG_ID=$RIVAL timeout 20 "$WORK/cli" mcp --mode tools > "$WORK/mcp-en-off.out" 2> /dev/null
check "MCP: get_energy_balance says the module is switched off" 1 "$(grep -c 'is switched off for this organization' "$WORK/mcp-en-off.out")"
check "org A keeps its energy pages and API" 200 "$(aapi GET /energy/meters)"
api PUT "/organizations/$RIVAL/modules" '{"enable":["energy","tenant_billing"]}' > /dev/null
. "$ROOT/test/acceptance/mes.sh"
. "$ROOT/test/acceptance/customfields.sh"
. "$ROOT/test/acceptance/scheduling.sh"
. "$ROOT/test/acceptance/buildings.sh"
. "$ROOT/test/acceptance/compliance.sh"
. "$ROOT/test/acceptance/quality_labor.sh"
. "$ROOT/test/acceptance/batch.sh"
. "$ROOT/test/acceptance/assessment.sh"
. "$ROOT/test/acceptance/ot_assets.sh"
. "$ROOT/test/acceptance/nis2.sh"
. "$ROOT/test/acceptance/ot_ids_risk.sh"
. "$ROOT/test/acceptance/plant_scope.sh"

# Last: the organization of all the checks above, with a row in most tables.
echo "== The end of an organization"
check "not while the history of one of its tags is under a legal hold" "409 legal_hold" "$(api DELETE /organizations/2) $(json '["code"]')"
check "the hold is released" 200 "$(api POST "/compliance/retention/holds/$HOLD/release" '{"reason":"fine accettazione"}')"
check "an organization with a plant, orders, batches and charges is deleted" 204 "$(api DELETE /organizations/2)"
check "nothing of its plant is left" 0 "$(psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -tAc "SELECT count(*) FROM sites WHERE org_id = 2")"
check "and it is no longer listed" False \
	"$(api GET /organizations > /dev/null; python3 -c "import json; d=json.load(open('$WORK/last.json')); print(2 in [o['id'] for o in (d if isinstance(d, list) else d['data'])])")"

echo
echo "== $PASS passed, $FAIL failed (logs in $WORK)"
[ "$FAIL" -eq 0 ]
