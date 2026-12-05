"""An M-Bus segment behind a serial-over-TCP level converter, for the
acceptance run.

The requests are parsed by pyMeterBus, an independent M-Bus implementation:
the driver's frames are checked against it, not against code of ours. On
the bus:

    primary 5   heat meter, KAM, secondary 12345678 (energy, volume, power,
                flow, flow and return temperatures)
    primary 6   water meter, secondary 22334455, answering in two telegrams
                (FCB toggled between them)
    primary 0   two electricity meters left at the factory address, reached
                only by secondary address (33000001, 33000002): asked at 0
                they collide

    python mbussim.py --address 127.0.0.1:10001 --control 18095

The control port takes GET /set?id=12345678&energy=123500 (and power,
flow_temp, volume) to change a meter's reading, GET /state for the readings
and the requests seen.
"""

import argparse
import asyncio
import json
import struct
from urllib.parse import parse_qs, urlparse

import meterbus
from meterbus.telegram_short import TelegramShort


def manuf(code):
    return ((ord(code[0]) - 64) << 10) | ((ord(code[1]) - 64) << 5) | (ord(code[2]) - 64)


def bcd_id(digits):
    return bytes.fromhex(digits)[::-1]


class Meter:
    def __init__(self, primary, ident, man, medium, version=1):
        self.primary, self.id, self.man, self.medium, self.version = primary, ident, man, medium, version
        self.access = 0
        self.values = {}
        self.selected = False
        self.last_fcb = None
        self.part = 0

    def header(self):
        self.access = (self.access + 1) % 256
        return bcd_id(self.id) + struct.pack("<H", manuf(self.man)) + bytes([self.version, self.medium, self.access, 0, 0, 0])

    def telegrams(self):
        v = self.values
        if self.medium == 0x04:  # heat
            recs = bytes([0x04, 0x06]) + struct.pack("<i", int(v["energy"]))
            recs += bytes([0x04, 0x13]) + struct.pack("<i", int(round(v["volume"] * 1000)))
            recs += bytes([0x02, 0x2B]) + struct.pack("<h", int(v["power"]))
            recs += bytes([0x02, 0x3B]) + struct.pack("<h", int(round(v["flow"] * 1000)))
            recs += bytes([0x02, 0x5A]) + struct.pack("<h", int(round(v["flow_temp"] * 10)))
            recs += bytes([0x02, 0x5E]) + struct.pack("<h", int(round(v["return_temp"] * 10)))
            return [recs]
        if self.medium == 0x07:  # water, two telegrams
            first = bytes([0x04, 0x13]) + struct.pack("<i", int(round(v["volume"] * 1000))) + bytes([0x1F])
            second = bytes([0x02, 0x3B]) + struct.pack("<h", int(round(v["flow"] * 1000)))
            second += bytes([0x44, 0x13]) + struct.pack("<i", int(round(v["volume_last_month"] * 1000)))
            return [first, second]
        # electricity
        recs = bytes([0x04, 0x05]) + struct.pack("<i", int(round(v["energy"] * 10)))
        recs += bytes([0x02, 0xFD, 0x48]) + struct.pack("<h", int(round(v["voltage"] * 10)))
        recs += bytes([0x02, 0xFD, 0x59]) + struct.pack("<h", int(round(v["current"] * 1000)))
        return [recs]

    def rsp_ud(self, fcb):
        parts = self.telegrams()
        if fcb == self.last_fcb:
            pass  # the master did not get the last one: the same again
        elif self.last_fcb is None:
            self.part = 0
        else:
            self.part = (self.part + 1) % len(parts)
        self.last_fcb = fcb
        data = self.header() + parts[self.part]
        if self.part == len(parts) - 1:
            self.last_fcb, self.part = None, 0
        body = bytes([0x08, self.primary if self.primary != 0xFD else 0xFD, 0x72]) + data
        return bytes([0x68, len(body), len(body), 0x68]) + body + bytes([sum(body) & 0xFF, 0x16])

    def matches(self, mask_id, man, version, medium):
        for a, b in zip(mask_id, self.id):
            if a not in ("F", b):
                return False
        return (man in (0xFFFF, manuf(self.man))) and version in (0xFF, self.version) and medium in (0xFF, self.medium)


class Bus:
    def __init__(self):
        heat = Meter(5, "12345678", "KAM", 0x04, 0x19)
        heat.values = {"energy": 123456, "volume": 987.654, "power": 15300, "flow": 1.234, "flow_temp": 65.2, "return_temp": 42.1}
        water = Meter(6, "22334455", "ZRI", 0x07)
        water.values = {"volume": 321.5, "flow": 0.75, "volume_last_month": 300.25}
        e1 = Meter(0, "33000001", "ABB", 0x02)
        e1.values = {"energy": 1500.5, "voltage": 230.1, "current": 4.25}
        e2 = Meter(0, "33000002", "ABB", 0x02)
        e2.values = {"energy": 2750.0, "voltage": 229.8, "current": 1.5}
        self.meters = [heat, water, e1, e2]
        self.requests = []

    def by_id(self, ident):
        return next(m for m in self.meters if m.id == ident)

    def answer(self, data):
        if data[0] == 0x68:
            return self.answer_long(data)
        try:
            t = meterbus.load(data)
        except Exception as exc:  # not a frame pyMeterBus reads
            self.requests.append(f"unreadable {data.hex()} {exc}")
            return b""
        if isinstance(t, TelegramShort):
            c, a = t.header.cField.parts[0], t.header.aField.parts[0]
            if c & 0x4F == 0x40:  # SND_NKE
                self.requests.append(f"SND_NKE {a}")
                if a == 0xFD:
                    for m in self.meters:
                        m.selected = False
                    return bytes([0xE5])
                hit = [m for m in self.meters if m.primary == a]
                for m in hit:
                    m.last_fcb = None
                return self.reply(hit, lambda m: bytes([0xE5]))
            if c & 0x4F == 0x4B:  # REQ_UD2
                fcb = bool(c & 0x20)
                self.requests.append(f"REQ_UD2 {a} fcb={int(fcb)}")
                hit = [m for m in self.meters if m.selected] if a == 0xFD else [m for m in self.meters if m.primary == a]
                return self.reply(hit, lambda m: m.rsp_ud(fcb))
        return b""

    def answer_long(self, data):
        """A selection (SND_UD, CI 0x52): pyMeterBus reads only answers, so
        the request is checked by hand; its bytes are checked against
        pyMeterBus's own selection frame in internal/mbus."""
        body = data[4:-2]
        if sum(body) & 0xFF != data[-2] or data[-1] != 0x16:
            self.requests.append(f"bad checksum {data.hex()}")
            return b""
        ci, raw = body[2], body[3:]
        if body[1] != 0xFD or ci != 0x52 or len(raw) < 8:
            self.requests.append(f"long CI {ci:#x}")
            return b""
        if True:
            mask = raw[:4][::-1].hex().upper()
            man = struct.unpack("<H", raw[4:6])[0]
            version, medium = raw[6], raw[7]
            self.requests.append(f"SELECT {mask}")
            for m in self.meters:
                m.selected = m.matches(mask, man, version, medium)
            return self.reply([m for m in self.meters if m.selected], lambda m: bytes([0xE5]))
        return b""

    def reply(self, hit, make):
        if not hit:
            return b""
        if len(hit) == 1:
            return make(hit[0])
        # Several meters answering at once: what the master hears is garbage.
        return bytes([0xE5 & 0x4A, 0x68, 0x00, 0xFF])


async def serve(bus, host, port):
    async def handle(reader, writer):
        buf = b""
        while True:
            chunk = await reader.read(512)
            if not chunk:
                break
            buf += chunk
            while buf:
                if buf[0] == 0x10 and len(buf) >= 5:
                    frame, buf = buf[:5], buf[5:]
                elif buf[0] == 0x68 and len(buf) >= 2 and len(buf) >= buf[1] + 6:
                    n = buf[1] + 6
                    frame, buf = buf[:n], buf[n:]
                elif buf[0] not in (0x10, 0x68):
                    buf = buf[1:]
                    continue
                else:
                    break
                await asyncio.sleep(0.02)  # the meter thinks
                out = bus.answer(frame)
                if out:
                    writer.write(out)
                    await writer.drain()
        writer.close()

    server = await asyncio.start_server(handle, host, port)
    async with server:
        await server.serve_forever()


async def control(bus, port):
    async def handle(reader, writer):
        line = (await reader.readline()).decode()
        while (await reader.readline()) not in (b"\r\n", b"\n", b""):
            pass
        status, body = "404 Not Found", "not found\n"
        try:
            _, target, _ = line.split(" ", 2)
            url = urlparse(target)
            if url.path == "/state":
                status, body = "200 OK", json.dumps({"meters": {m.id: m.values for m in bus.meters},
                                                     "requests": bus.requests[-200:]}) + "\n"
            elif url.path == "/set":
                q = {k: v[0] for k, v in parse_qs(url.query).items()}
                m = bus.by_id(q.pop("id"))
                for k, v in q.items():
                    m.values[k] = float(v)
                status, body = "200 OK", "ok\n"
        except Exception as exc:  # report, keep serving
            status, body = "400 Bad Request", f"{exc}\n"
        writer.write(f"HTTP/1.0 {status}\r\nContent-Length: {len(body)}\r\n\r\n{body}".encode())
        await writer.drain()
        writer.close()

    server = await asyncio.start_server(handle, "127.0.0.1", port)
    async with server:
        await server.serve_forever()


async def main():
    p = argparse.ArgumentParser()
    p.add_argument("--address", default="127.0.0.1:10001")
    p.add_argument("--control", type=int, default=0)
    args = p.parse_args()
    host, port = args.address.rsplit(":", 1)
    bus = Bus()
    print(f"mbussim: M-Bus converter at {args.address}", flush=True)
    tasks = [serve(bus, host, int(port))]
    if args.control:
        tasks.append(control(bus, args.control))
    await asyncio.gather(*tasks)


if __name__ == "__main__":
    asyncio.run(main())
