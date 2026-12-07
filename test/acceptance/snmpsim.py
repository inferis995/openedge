"""An SNMP agent of a UPS with a network card, for the acceptance run.

Requests are answered by pysnmp, an independent SNMP implementation: the
driver is checked against it, not against code of ours. The agent answers
GET, GETNEXT, GETBULK and SET in v1 and v2c (communities public, read, and
private, read-write) and v3 (user "ops", authPriv with HMAC-SHA-256 and
AES-128; user "opsmd5", authNoPriv with MD5). Its objects are a UPS's,
recorded from a 3 kVA online unit:

    system           sysDescr, sysObjectID, sysUpTime, sysName (writable) …
    ifTable          two interfaces: eth0 (up), usb0 (down)
    UPS-MIB          identity, battery, input, output (one line), alarms,
                     upsConfigLowBattTime (writable)
    ENTITY-SENSOR    an inlet temperature (°C, precision 1) and the
                     battery string voltage (millivolts)

    python snmpsim.py --address 127.0.0.1:16161 --control 18094

The control port takes GET /set?oid=1.3.6…&value=231 (an INTEGER or Gauge
keeps its type), GET /trap?kind=linkdown|linkup|onbattery|alarm_add|
alarm_remove|coldstart&version=1|2c&inform=1&target=127.0.0.1:1162
(sends it; an inform waits for the receiver's response), GET /state (the
SETs received, the informs answered).
"""

import argparse
import asyncio
import json
import socket
import time
from urllib.parse import parse_qs, urlparse

from pyasn1.codec.ber import decoder, encoder
from pysnmp.carrier.asyncio.dgram import udp
from pysnmp.entity import config, engine
from pysnmp.entity.rfc3413 import cmdrsp, context
from pysnmp.proto import api
from pysnmp.proto.api import v2c
from pysnmp.smi import error

START = time.time()


def oid(s):
    return tuple(int(x) for x in s.strip(".").split("."))


UPS = "1.3.6.1.2.1.33.1"
IFE = "1.3.6.1.2.1.2.2.1"
SENS = "1.3.6.1.2.1.99.1.1.1"
ENTNAME = "1.3.6.1.2.1.47.1.1.1.1.7"

# OID -> (value, writable)
OBJECTS = {
    "1.3.6.1.2.1.1.1.0": (v2c.OctetString("OpenUPS 3000 network card, firmware 2.4.1"), False),
    "1.3.6.1.2.1.1.2.0": (v2c.ObjectIdentifier("1.3.6.1.4.1.99999.1.1"), False),
    "1.3.6.1.2.1.1.3.0": (None, False),  # sysUpTime: computed
    "1.3.6.1.2.1.1.4.0": (v2c.OctetString("impianti@example.com"), False),
    "1.3.6.1.2.1.1.5.0": (v2c.OctetString("UPS-QE1"), True),
    "1.3.6.1.2.1.1.6.0": (v2c.OctetString("Cabina elettrica"), False),
    IFE + ".1.1": (v2c.Integer(1), False),
    IFE + ".1.2": (v2c.Integer(2), False),
    IFE + ".2.1": (v2c.OctetString("eth0"), False),
    IFE + ".2.2": (v2c.OctetString("usb0"), False),
    IFE + ".5.1": (v2c.Gauge32(100000000), False),
    IFE + ".5.2": (v2c.Gauge32(0), False),
    IFE + ".8.1": (v2c.Integer(1), False),
    IFE + ".8.2": (v2c.Integer(2), False),
    IFE + ".10.1": (v2c.Counter32(123456789), False),
    IFE + ".10.2": (v2c.Counter32(0), False),
    IFE + ".16.1": (v2c.Counter32(98765432), False),
    IFE + ".16.2": (v2c.Counter32(0), False),
    UPS + ".1.1.0": (v2c.OctetString("OpenUPS"), False),
    UPS + ".1.2.0": (v2c.OctetString("OU-3000-RT"), False),
    UPS + ".1.5.0": (v2c.OctetString("UPS quadro elettrico 1"), False),
    UPS + ".2.1.0": (v2c.Integer(2), False),  # batteryNormal
    UPS + ".2.2.0": (v2c.Integer(0), False),
    UPS + ".2.3.0": (v2c.Integer(42), False),
    UPS + ".2.4.0": (v2c.Integer(100), False),
    UPS + ".2.5.0": (v2c.Integer(2724), False),  # 0.1 V DC: 272.4 V
    UPS + ".2.7.0": (v2c.Integer(27), False),
    UPS + ".3.1.0": (v2c.Counter32(3), False),
    UPS + ".3.2.0": (v2c.Integer(1), False),
    UPS + ".3.3.1.2.1": (v2c.Integer(500), False),  # 0.1 Hz
    UPS + ".3.3.1.3.1": (v2c.Integer(229), False),
    UPS + ".4.1.0": (v2c.Integer(3), False),  # normal
    UPS + ".4.2.0": (v2c.Integer(500), False),
    UPS + ".4.3.0": (v2c.Integer(1), False),
    UPS + ".4.4.1.2.1": (v2c.Integer(230), False),
    UPS + ".4.4.1.3.1": (v2c.Integer(52), False),  # 0.1 A: 5.2 A
    UPS + ".4.4.1.4.1": (v2c.Integer(1150), False),
    UPS + ".4.4.1.5.1": (v2c.Integer(38), False),
    UPS + ".6.1.0": (v2c.Gauge32(0), False),
    UPS + ".9.7.0": (v2c.Integer(5), True),  # upsConfigLowBattTime, minutes
    SENS + ".1.1": (v2c.Integer(8), False),  # celsius
    SENS + ".2.1": (v2c.Integer(9), False),  # units
    SENS + ".3.1": (v2c.Integer(1), False),  # one decimal
    SENS + ".4.1": (v2c.Integer(253), False),  # 25.3 °C
    SENS + ".1.2": (v2c.Integer(4), False),  # volts DC
    SENS + ".2.2": (v2c.Integer(8), False),  # milli
    SENS + ".3.2": (v2c.Integer(0), False),
    SENS + ".4.2": (v2c.Integer(272400), False),  # 272.4 V
    ENTNAME + ".1": (v2c.OctetString("Inlet temperature"), False),
    ENTNAME + ".2": (v2c.OctetString("Battery string"), False),
}


class Agent:
    def __init__(self):
        self.values = {oid(k): v for k, (v, _) in OBJECTS.items()}
        self.writable = {oid(k) for k, (_, w) in OBJECTS.items() if w}
        self.sets = []
        self.informs_answered = 0

    def get(self, o):
        if o == oid("1.3.6.1.2.1.1.3.0"):
            return v2c.TimeTicks(int((time.time() - START) * 100))
        return self.values[o]

    def keys(self):
        return sorted(self.values)


class Controller:
    """The MIB of the agent: a sorted table, read and written by OID."""

    def __init__(self, agent):
        self.agent = agent

    def read_variables(self, *varBinds, **context):
        out = []
        for name, _ in varBinds:
            o = tuple(name)
            if o in self.agent.values:
                out.append((name, self.agent.get(o)))
            else:
                out.append((name, v2c.NoSuchInstance()))
        return out

    def read_next_variables(self, *varBinds, **context):
        out = []
        keys = self.agent.keys()
        for name, _ in varBinds:
            o = tuple(name)
            nxt = next((k for k in keys if k > o), None)
            if nxt is None:
                out.append((name, v2c.EndOfMibView()))
            else:
                out.append((v2c.ObjectIdentifier(nxt), self.agent.get(nxt)))
        return out

    def write_variables(self, *varBinds, **context):
        out = []
        for idx, (name, val) in enumerate(varBinds):
            o = tuple(name)
            if o not in self.agent.values:
                raise error.NoSuchObjectError(name=name, idx=idx)
            # Who may write: the "private" community and the v3 user "ops".
            ex = context["snmpEngine"].observer.get_execution_context("rfc3412.receiveMessage:request")
            if str(ex["securityName"]) not in ("rw-area", "ops"):
                raise error.NoAccessError(name=name, idx=idx)
            if o not in self.agent.writable:
                raise error.NotWritableError(name=name, idx=idx)
            cur = self.agent.values[o]
            if cur.__class__ is not val.__class__:
                raise error.WrongTypeError(name=name, idx=idx)
            self.agent.values[o] = val
            self.agent.sets.append({"oid": ".".join(map(str, o)), "value": str(val) if isinstance(val, v2c.OctetString) else int(val)})
            out.append((name, val))
        return out


def start_agent(address, agent):
    host, port = address.rsplit(":", 1)
    snmp = engine.SnmpEngine()
    config.add_transport(snmp, udp.DOMAIN_NAME, udp.UdpTransport().open_server_mode((host, int(port))))
    config.add_v1_system(snmp, "ro-area", "public")
    config.add_v1_system(snmp, "rw-area", "private")
    config.add_v3_user(snmp, "ops", config.USM_AUTH_HMAC192_SHA256, "ops-auth-2026", config.USM_PRIV_CFB128_AES, "ops-priv-2026")
    config.add_v3_user(snmp, "opsmd5", config.USM_AUTH_HMAC96_MD5, "md5-auth-2026")
    for model in (1, 2):
        config.add_vacm_user(snmp, model, "ro-area", "noAuthNoPriv", (1, 3, 6), ())
        config.add_vacm_user(snmp, model, "rw-area", "noAuthNoPriv", (1, 3, 6), (1, 3, 6))
    config.add_vacm_user(snmp, 3, "ops", "authPriv", (1, 3, 6), (1, 3, 6))
    config.add_vacm_user(snmp, 3, "opsmd5", "authNoPriv", (1, 3, 6), ())
    ctx = context.SnmpContext(snmp)
    ctx.unregister_context_name(v2c.OctetString(""))
    ctx.register_context_name(v2c.OctetString(""), Controller(agent))
    cmdrsp.GetCommandResponder(snmp, ctx)
    cmdrsp.NextCommandResponder(snmp, ctx)
    cmdrsp.BulkCommandResponder(snmp, ctx)
    cmdrsp.SetCommandResponder(snmp, ctx)
    snmp.transport_dispatcher.job_started(1)
    return snmp


# ---- notifications, built with pysnmp's protocol modules and sent by hand ----

TRAPS = {
    "linkdown": ("1.3.6.1.6.3.1.1.5.3", 2, [(IFE + ".1.2", v2c.Integer(2))]),
    "linkup": ("1.3.6.1.6.3.1.1.5.4", 3, [(IFE + ".1.2", v2c.Integer(2))]),
    "coldstart": ("1.3.6.1.6.3.1.1.5.1", 0, []),
    "onbattery": ("1.3.6.1.2.1.33.2.1", None, [(UPS + ".2.2.0", v2c.Integer(5)), (UPS + ".2.3.0", v2c.Integer(40)),
                                               (UPS + ".9.7.0", v2c.Integer(5))]),
    "alarm_add": ("1.3.6.1.2.1.33.2.3", None, [(UPS + ".6.2.1.1.7", v2c.Integer(7)),
                                               (UPS + ".6.2.1.2.7", v2c.ObjectIdentifier(UPS + ".6.3.3"))]),
    "alarm_remove": ("1.3.6.1.2.1.33.2.4", None, [(UPS + ".6.2.1.1.7", v2c.Integer(7)),
                                                  (UPS + ".6.2.1.2.7", v2c.ObjectIdentifier(UPS + ".6.3.3"))]),
}


def notification(kind, version, inform, community):
    trap_oid, generic, extra = TRAPS[kind]
    uptime = int((time.time() - START) * 100)
    if version == "1":
        p = api.PROTOCOL_MODULES[api.SNMP_VERSION_1]
        pdu = p.TrapPDU()
        p.apiTrapPDU.set_defaults(pdu)
        if generic is not None:
            p.apiTrapPDU.set_generic_trap(pdu, generic)
            p.apiTrapPDU.set_enterprise(pdu, (1, 3, 6, 1, 4, 1, 99999))
        else:  # an enterprise-specific trap: the v2 OID's last number
            parts = oid(trap_oid)
            p.apiTrapPDU.set_enterprise(pdu, parts[:-1])
            p.apiTrapPDU.set_generic_trap(pdu, 6)
            p.apiTrapPDU.set_specific_trap(pdu, parts[-1])
        p.apiTrapPDU.set_agent_address(pdu, "127.0.0.1")
        p.apiTrapPDU.set_timestamp(pdu, uptime)
        p.apiTrapPDU.set_varbinds(pdu, [(oid(o), v) for o, v in extra])
    else:
        p = api.PROTOCOL_MODULES[api.SNMP_VERSION_2C]
        pdu = p.InformRequestPDU() if inform else p.SNMPv2TrapPDU()
        p.apiPDU.set_defaults(pdu)
        p.apiPDU.set_varbinds(pdu, [((1, 3, 6, 1, 2, 1, 1, 3, 0), p.TimeTicks(uptime)),
                                    ((1, 3, 6, 1, 6, 3, 1, 1, 4, 1, 0), p.ObjectIdentifier(trap_oid))]
                              + [(oid(o), v) for o, v in extra])
    msg = p.Message()
    p.apiMessage.set_defaults(msg)
    p.apiMessage.set_community(msg, community)
    p.apiMessage.set_pdu(msg, pdu)
    return p, msg, pdu


def send_notification(agent, kind, version, inform, target, community):
    p, msg, pdu = notification(kind, version, inform, community)
    host, port = target.rsplit(":", 1)
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.settimeout(2)
    try:
        s.sendto(encoder.encode(msg), (host, int(port)))
        if not inform:
            return {"sent": True}
        data, _ = s.recvfrom(65535)
        rsp, _ = decoder.decode(data, asn1Spec=p.Message())
        rpdu = p.apiMessage.get_pdu(rsp)
        ok = p.apiPDU.get_request_id(rpdu) == p.apiPDU.get_request_id(pdu)
        if ok:
            agent.informs_answered += 1
        return {"sent": True, "answered": ok}
    except socket.timeout:
        return {"sent": True, "answered": False}
    finally:
        s.close()


def typed(cur, value):
    if isinstance(cur, v2c.OctetString):
        return cur.clone(value)
    return cur.clone(int(float(value)))


async def control(reader, writer, agent):
    line = (await reader.readline()).decode()
    if " " not in line:  # a connection that only checks the port is open
        writer.close()
        return
    while (await reader.readline()) not in (b"\r\n", b"\n", b""):
        pass
    url = urlparse(line.split(" ")[1])
    q = {k: v[0] for k, v in parse_qs(url.query).items()}
    status, body = "200 OK", {}
    try:
        if url.path == "/set":
            o = oid(q["oid"])
            agent.values[o] = typed(agent.values[o], q["value"])
            body = {"ok": True}
        elif url.path == "/trap":
            body = await asyncio.get_running_loop().run_in_executor(
                None, send_notification, agent, q["kind"], q.get("version", "2c"), q.get("inform") == "1",
                q.get("target", "127.0.0.1:1162"), q.get("community", "public"))
        elif url.path == "/state":
            body = {"sets": agent.sets, "informs_answered": agent.informs_answered}
        else:
            status, body = "404 Not Found", {"error": "no such path"}
    except Exception as e:  # noqa: BLE001 - reported to the caller
        status, body = "400 Bad Request", {"error": repr(e)}
    data = json.dumps(body).encode()
    writer.write(f"HTTP/1.0 {status}\r\nContent-Type: application/json\r\nContent-Length: {len(data)}\r\n\r\n".encode() + data)
    await writer.drain()
    writer.close()


async def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--address", default="127.0.0.1:16161")
    ap.add_argument("--control", type=int, default=18094)
    args = ap.parse_args()
    agent = Agent()
    start_agent(args.address, agent)
    server = await asyncio.start_server(lambda r, w: control(r, w, agent), "127.0.0.1", args.control)
    print(f"SNMP agent on {args.address}, control on {args.control}", flush=True)
    async with server:
        await server.serve_forever()


if __name__ == "__main__":
    asyncio.run(main())
