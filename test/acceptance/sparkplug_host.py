"""A Sparkplug B host application that owes nothing to OpenEdge.

It decodes with the Eclipse Tahu schema (sparkplug_b.proto as compiled by
pysparkplug) and encodes its commands with pysparkplug, so what the
acceptance run checks is that OpenEdge's edge nodes speak Sparkplug B to
someone else's implementation, not to its own decoder.

    sparkplug_host.py listen  --group org-2 --out FILE        record the group
    sparkplug_host.py dcmd    --group org-2 --node N --device D (--name M | --alias A)
                              --type INT32|DOUBLE|BOOLEAN --value V   write a metric
    sparkplug_host.py rebirth --group org-2 --node N           ask a node to be born again

listen writes one JSON line per message, as a host sees it: the message
type, node, device, seq, and each metric with its name (resolved from the
births when the message carries only aliases, as DDATA does), alias, type,
value and properties. "seq_ok" says the node's sequence went on as the
specification wants (NBIRTH 0, then +1 mod 256).

Needs paho-mqtt and pysparkplug (pip install pysparkplug).
"""
import argparse
import json
import sys
import time

import paho.mqtt.client as mqtt
from pysparkplug import DataType, DCmd, Metric, NCmd
from pysparkplug._protobuf import Payload  # Tahu's schema, compiled

NS = "spBv1.0"


def connect(a, client_id):
    c = mqtt.Client(client_id=client_id, clean_session=True)
    if a.user:
        c.username_pw_set(a.user, a.password)
    c.connect(a.host, a.port, keepalive=30)
    return c


def value_of(m):
    if m.is_null:
        return None
    kind = m.WhichOneof("value")
    return getattr(m, kind) if kind else None


def props_of(m):
    out = {}
    if not m.HasField("properties"):
        return out
    for k, v in zip(m.properties.keys, m.properties.values):
        kind = v.WhichOneof("value")
        out[k] = getattr(v, kind) if kind else None
    return out


def listen(a):
    births = {}  # (node, device) -> {alias: name}
    last_seq = {}  # node -> seq
    out = open(a.out, "a", buffering=1)

    def on_message(_c, _u, msg):
        parts = msg.topic.split("/")
        if len(parts) < 4 or parts[0] != NS:
            return
        mtype, node = parts[2], parts[3]
        device = parts[4] if len(parts) > 4 else ""
        try:
            p = Payload.FromString(msg.payload)
        except Exception as e:  # noqa: BLE001 - a host logs and goes on
            out.write(json.dumps({"topic": msg.topic, "type": mtype, "error": str(e)}) + "\n")
            return
        seq = p.seq if p.HasField("seq") else None
        seq_ok = True
        if mtype == "NBIRTH":
            seq_ok = seq == 0
            last_seq[node] = seq
            for k in [k for k in births if k[0] == node]:
                del births[k]
        elif mtype in ("DBIRTH", "DDATA", "DDEATH", "NDATA"):
            prev = last_seq.get(node)
            seq_ok = prev is not None and seq == (prev + 1) % 256
            last_seq[node] = seq
        key = (node, device)
        if mtype in ("NBIRTH", "DBIRTH"):
            births[key] = {m.alias: m.name for m in p.metrics if m.HasField("alias")}
        names = births.get(key, {})
        metrics = []
        for m in p.metrics:
            name = m.name if m.name else names.get(m.alias, "")
            metrics.append({
                "name": name, "alias": m.alias if m.HasField("alias") else None,
                "datatype": DataType(m.datatype).name if m.datatype else None,
                "value": value_of(m), "is_null": m.is_null, "properties": props_of(m),
            })
        out.write(json.dumps({
            "topic": msg.topic, "type": mtype, "node": node, "device": device, "seq": seq, "seq_ok": seq_ok,
            "retained": bool(msg.retain), "ts": p.timestamp, "metrics": metrics, "received": int(time.time() * 1000),
        }, default=str) + "\n")

    c = connect(a, "acceptance-spb-host")
    c.on_message = on_message
    c.subscribe(f"{NS}/{a.group}/#", qos=0)
    c.loop_forever()


DTYPES = {"INT32": (DataType.INT32, int), "INT64": (DataType.INT64, int), "DOUBLE": (DataType.DOUBLE, float),
          "BOOLEAN": (DataType.BOOLEAN, lambda s: s.lower() in ("1", "true", "on"))}


def send(a, topic, payload):
    c = connect(a, "acceptance-spb-cmd")
    c.loop_start()
    info = c.publish(topic, payload, qos=0, retain=False)
    info.wait_for_publish(timeout=5)
    time.sleep(0.3)
    c.loop_stop()
    c.disconnect()


def dcmd(a):
    dtype, conv = DTYPES[a.type]
    now = int(time.time() * 1000)
    metric = Metric(timestamp=now, name=a.name or None, alias=a.alias or None, datatype=dtype, value=conv(a.value))
    send(a, f"{NS}/{a.group}/DCMD/{a.node}/{a.device}", DCmd(timestamp=now, metrics=(metric,)).encode())


def rebirth(a):
    now = int(time.time() * 1000)
    metric = Metric(timestamp=now, name="Node Control/Rebirth", datatype=DataType.BOOLEAN, value=True)
    send(a, f"{NS}/{a.group}/NCMD/{a.node}", NCmd(timestamp=now, metrics=(metric,)).encode())


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("mode", choices=["listen", "dcmd", "rebirth"])
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=1883)
    ap.add_argument("--user", default="")
    ap.add_argument("--password", default="")
    ap.add_argument("--group", required=True)
    ap.add_argument("--out")
    ap.add_argument("--node")
    ap.add_argument("--device")
    ap.add_argument("--name")
    ap.add_argument("--alias", type=int)
    ap.add_argument("--type", default="INT32", choices=sorted(DTYPES))
    ap.add_argument("--value")
    a = ap.parse_args()
    {"listen": listen, "dcmd": dcmd, "rebirth": rebirth}[a.mode](a)


if __name__ == "__main__":
    sys.exit(main())
