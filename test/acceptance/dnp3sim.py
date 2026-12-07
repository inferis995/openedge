"""A DNP3 outstation for the acceptance run.

dnp3py (a pure-Python implementation of IEEE 1815-2012 that shares nothing
with internal/dnp3) plays the outstation, link address 10, master 1:

  binary input 0    breaker closed        CROB 0  latches binary output 0 and binary input 0
  binary input 1    door open
  binary output 0   relay state
  analog input 0    flow (integer)        analog output 0  set point, read back
  analog input 1    pressure
  analog input 2    a sensor with COMM_LOST
  counter 0         energy

    python dnp3sim.py --port 20000 --control 18088

The control port speaks HTTP:

  GET /state                       the points and the commands received (JSON)
  GET /event?kind=ai&index=0&value=12&ts=1767225600123
                                   change a point (bi, ai, counter) with the event's time
                                   (ms since the epoch, now by default): an event of class 1
"""

import argparse
import asyncio
import datetime
import json
from urllib.parse import parse_qs, urlparse

from dnp3.core.flags import AnalogQuality, BinaryQuality, CounterQuality
from dnp3.core.timestamp import DNP3Timestamp
from dnp3.database import (AnalogInputConfig, AnalogOutputConfig, BinaryInputConfig, BinaryOutputConfig,
                           CounterConfig, Database)
from dnp3.datalink.builder import build_unconfirmed_user_data
from dnp3.outstation import CommandResult, DefaultCommandHandler, Outstation, OutstationConfig, OutstationTcpRunner
from dnp3.transport.segmenter import Segmenter

COMMANDS = []


class Runner(OutstationTcpRunner):
    """dnp3py's TCP runner answers requests; this one also sends the
    unsolicited responses the outstation generates (on the connection's
    channel, with dnp3py's own segmenter and link framing)."""

    def __init__(self, **kw):
        super().__init__(**kw)
        self.channels = {}

    async def _handle_connection(self, channel):
        self.channels[id(channel)] = channel
        try:
            await super()._handle_connection(channel)
        finally:
            self.channels.pop(id(channel), None)

    async def unsolicited(self):
        seg = Segmenter()
        while True:
            await asyncio.sleep(0.2)
            if not self.channels:
                continue
            frag = self.outstation.generate_unsolicited()
            if frag is None:
                continue
            for s in seg.segment(frag.to_bytes()):
                f = build_unconfirmed_user_data(destination=1, source=10, dir_from_master=False, user_data=s.to_bytes())
                for ch in list(self.channels.values()):
                    try:
                        await ch.write_all(f.to_bytes())
                    except Exception:  # noqa: BLE001 - a closed channel is dropped by its handler
                        pass


class Handler(DefaultCommandHandler):
    def __init__(self, db):
        self.db = db

    def _crob(self, kind, index, code, count, on_time, off_time):
        COMMANDS.append({"kind": kind, "group": 12, "index": index, "code": int(code), "on_ms": on_time})
        if index != 0:
            return CommandResult.not_supported()
        c = int(code) & 0x0F
        tcc = int(code) & 0xC0
        if c in (3, 4):  # latch on / off
            on = c == 3
        elif c == 1 and tcc:  # trip / close pulse
            on = tcc == 0x40
        else:
            on = c == 1
        if kind != "select":
            self.db.update_binary_output(0, on)
            self.db.update_binary_input(0, on)
        return CommandResult.success()

    def select_binary_output(self, index, code, count, on_time, off_time):
        return self._crob("select", index, code, count, on_time, off_time)

    def operate_binary_output(self, index, code, count, on_time, off_time, select_sequence):
        return self._crob("operate", index, code, count, on_time, off_time)

    def direct_operate_binary_output(self, index, code, count, on_time, off_time):
        return self._crob("direct", index, code, count, on_time, off_time)

    def _ao(self, kind, index, value):
        COMMANDS.append({"kind": kind, "group": 41, "index": index, "value": value})
        if index != 0:
            return CommandResult.not_supported()
        if kind != "select":
            self.db.update_analog_output(0, value)
        return CommandResult.success()

    def select_analog_output(self, index, value):
        return self._ao("select", index, value)

    def operate_analog_output(self, index, value, select_sequence):
        return self._ao("operate", index, value)

    def direct_operate_analog_output(self, index, value):
        return self._ao("direct", index, value)


def build():
    db = Database()
    online_b = BinaryQuality.ONLINE
    online_a = AnalogQuality.ONLINE
    db.add_binary_input(0, BinaryInputConfig(), value=True, quality=online_b)
    db.add_binary_input(1, BinaryInputConfig(), value=False, quality=online_b)
    db.add_binary_output(0, BinaryOutputConfig(), value=True, quality=online_b)
    db.add_analog_input(0, AnalogInputConfig(), value=425, quality=online_a)
    db.add_analog_input(1, AnalogInputConfig(), value=38, quality=online_a)
    db.add_analog_input(2, AnalogInputConfig(), value=7, quality=AnalogQuality.ONLINE | AnalogQuality.COMM_LOST)
    db.add_counter(0, CounterConfig(), value=100000, quality=CounterQuality.ONLINE)
    db.add_analog_output(0, AnalogOutputConfig(), value=0, quality=online_a)
    return db


def ts_of(q):
    if "ts" in q:
        return DNP3Timestamp.from_datetime(datetime.datetime.fromtimestamp(int(q["ts"]) / 1000, tz=datetime.timezone.utc))
    return DNP3Timestamp.now()


def state(db):
    def pts(items):
        return {str(p.index): (p.value if not isinstance(p.value, float) or p.value != int(p.value) else int(p.value))
                for p in items}
    return {"bi": pts(db.get_all_binary_inputs()), "bo": pts(db.get_all_binary_outputs()),
            "ai": pts(db.get_all_analog_inputs()), "ao": pts(db.get_all_analog_outputs()),
            "counter": pts(db.get_all_counters()), "commands": COMMANDS}


async def control(reader, writer, db):
    line = (await reader.readline()).decode(errors="replace")
    while (await reader.readline()) not in (b"\r\n", b"\n", b""):
        pass
    parts = line.split()
    u = urlparse(parts[1] if len(parts) > 1 else "/")
    q = {k: v[0] for k, v in parse_qs(u.query).items()}
    code, body = 200, {}
    try:
        if u.path == "/state":
            body = state(db)
        elif u.path == "/event":
            kind, index, v, ts = q["kind"], int(q["index"]), q["value"], ts_of(q)
            if kind == "bi":
                ok = db.update_binary_input(index, v.lower() in ("1", "true"), timestamp=ts)
            elif kind == "counter":
                ok = db.update_counter(index, int(v), timestamp=ts)
            else:
                ok = db.update_analog_input(index, float(v), timestamp=ts)
            body = {"updated": bool(ok)}
        else:
            code, body = 404, {"error": "unknown"}
    except Exception as e:  # noqa: BLE001 - the control port reports, the run decides
        code, body = 400, {"error": str(e)}
    data = json.dumps(body).encode()
    writer.write(f"HTTP/1.0 {code} OK\r\nContent-Type: application/json\r\nContent-Length: {len(data)}\r\n\r\n".encode() + data)
    await writer.drain()
    writer.close()


async def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, default=20000)
    ap.add_argument("--control", type=int, default=18088)
    args = ap.parse_args()
    db = build()
    outstation = Outstation(database=db, config=OutstationConfig(address=10, master_address=1), handler=Handler(db))
    runner = Runner(outstation=outstation, host="127.0.0.1", port=args.port)
    unsol = asyncio.create_task(runner.unsolicited())
    server = await asyncio.start_server(lambda r, w: control(r, w, db), "127.0.0.1", args.control)
    print(f"DNP3 outstation on 127.0.0.1:{args.port}, control on {args.control}", flush=True)
    async with server:
        await runner.run()
    unsol.cancel()


if __name__ == "__main__":
    asyncio.run(main())
