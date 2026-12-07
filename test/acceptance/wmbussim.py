"""A wireless M-Bus receiver stick and the meters it hears, for the acceptance run.

An IMST iM871A on a pseudo-terminal: it answers the driver's configuration
request and, every --interval seconds, passes on a telegram from each meter
in its HCI framing (WMBUSMSG_IND with the RSSI byte). The telegrams are
built here from EN 13757-4/-7 and OMS, encrypted with pycryptodome: the
driver is checked against an encoder that is not its own decoder.

    12345678  KAM water meter, security mode 5 (AES-128-CBC), key K1:
              volume 12.345 m³, flow 0.025 m³/h, last month 10.000 m³
    87654321  ELS heat meter, extended link layer AES-128-CTR, key K2:
              energy 1250 kWh, power 1500 W, flow temperature 65.2 °C
    11223344  DME water meter, not encrypted: volume 98.765 m³
    99887766  a neighbour's meter, encrypted with a key nobody gave us

    python wmbussim.py --path-file /tmp/x/tty --control 18092

The port's path (/dev/pts/N) is written to --path-file. The control port
takes GET /set?meter=12345678&volume=12.5 (also energy, power, flow_temp,
flow), GET /state (the configuration requests received, telegrams sent).
"""

import argparse
import asyncio
import json
import os
import struct
import tty
from urllib.parse import parse_qs, urlparse

from Crypto.Cipher import AES

K1 = bytes.fromhex("000102030405060708090A0B0C0D0E0F")
K2 = bytes.fromhex("F0E1D2C3B4A5968778695A4B3C2D1E0F")
K3 = bytes.fromhex("11111111111111111111111111111111")


def manufacturer(code):
    a, b, c = (ord(x) - 64 for x in code)
    return struct.pack("<H", a << 10 | b << 5 | c)


def bcd(value, size):
    digits = f"{int(round(value)):0{size * 2}d}"[-size * 2:]
    return bytes(int(digits[i:i + 2], 16) for i in range(0, size * 2, 2))[::-1]


def crc_en13757(data):
    crc = 0
    for byte in data:
        crc ^= byte << 8
        for _ in range(8):
            crc = ((crc << 1) ^ 0x3D65) if crc & 0x8000 else crc << 1
            crc &= 0xFFFF
    return crc ^ 0xFFFF


def address(meter_id, maker, version, device_type):
    ident = bytes.fromhex(meter_id)[::-1]  # BCD, least significant byte first
    return manufacturer(maker) + ident + bytes([version, device_type])


class Meter:
    def __init__(self, meter_id, maker, device_type, security, key, values):
        self.id, self.maker, self.type, self.security, self.key = meter_id, maker, device_type, security, key
        self.values = values
        self.access = 0x10
        self.session = 0x1234

    def records(self):
        v = self.values
        if self.type == 0x07:
            out = b"\x0c\x13" + bcd(v["volume"] * 1000, 4)  # 8 digits BCD, m³ × 10⁻³
            if "flow" in v:
                out += b"\x0b\x3b" + bcd(v["flow"] * 1000, 3)  # 6 digits, m³/h × 10⁻³
            if "last_month" in v:
                out += b"\x4c\x13" + bcd(v["last_month"] * 1000, 4)  # storage 1
            return out
        return (b"\x0c\x06" + bcd(v["energy"], 4)  # kWh
                + b"\x0b\x2d" + bcd(v["power"] / 100, 3)  # W × 10²
                + b"\x0a\x5a" + bcd(v["flow_temp"] * 10, 2))  # °C × 10⁻¹

    def telegram(self):
        """The link layer from the C-field on (the stick drops the L-field), no CRCs."""
        self.access = (self.access + 1) & 0xFF
        addr = address(self.id, self.maker, 0x1B, self.type)
        body = self.records()
        if self.security == "cbc":
            plain = b"\x2f\x2f" + body
            plain += b"\x2f" * (-len(plain) % 16)
            blocks = len(plain) // 16
            cfg = 5 << 8 | blocks << 4
            iv = addr + bytes([self.access]) * 8
            enc = AES.new(self.key, AES.MODE_CBC, iv=iv).encrypt(plain)
            return b"\x44" + addr + b"\x7a" + bytes([self.access, 0x00]) + struct.pack("<H", cfg) + enc
        if self.security == "ctr":
            cc = 0x20
            sn = 1 << 29 | self.session  # encryption 1: AES-CTR
            tpl = b"\x7a" + bytes([self.access, 0x00]) + b"\x00\x00" + body
            payload = struct.pack("<H", crc_en13757(tpl)) + tpl
            iv = addr + bytes([cc]) + struct.pack("<I", sn) + b"\x00\x00" + b"\x00"
            enc = AES.new(self.key, AES.MODE_CTR, nonce=b"", initial_value=iv).encrypt(payload)
            return b"\x44" + addr + b"\x8d" + bytes([cc, self.access]) + struct.pack("<I", sn) + enc
        return b"\x44" + addr + b"\x7a" + bytes([self.access, 0x00]) + b"\x00\x00" + body


METERS = [
    Meter("12345678", "KAM", 0x07, "cbc", K1, {"volume": 12.345, "flow": 0.025, "last_month": 10.0}),
    Meter("87654321", "ELS", 0x04, "ctr", K2, {"energy": 1250, "power": 1500, "flow_temp": 65.2}),
    Meter("11223344", "DME", 0x07, "none", None, {"volume": 98.765}),
    Meter("99887766", "KAM", 0x07, "cbc", K3, {"volume": 1.0}),
]


def hci(link, rssi=125):
    """WMBUSMSG_IND on the RADIOLINK endpoint, with the RSSI byte."""
    return bytes([0xA5, 0x40 | 0x02, 0x03, len(link)]) + link + bytes([rssi])


class Stick:
    def __init__(self):
        self.master, self.slave = os.openpty()
        tty.setraw(self.slave)
        os.set_blocking(self.master, False)
        self.path = os.ttyname(self.slave)
        self.config_requests = []
        self.sent = 0
        self.inbuf = b""

    def on_readable(self):
        try:
            data = os.read(self.master, 1024)
        except OSError:
            return
        self.inbuf += data
        while len(self.inbuf) >= 4:
            i = self.inbuf.find(b"\xa5")
            if i < 0:
                self.inbuf = b""
                return
            self.inbuf = self.inbuf[i:]
            if len(self.inbuf) < 4 or len(self.inbuf) < 4 + self.inbuf[3]:
                return
            n = self.inbuf[3]
            msg, self.inbuf = self.inbuf[:4 + n], self.inbuf[4 + n:]
            if msg[1] & 0x0F == 0x01 and msg[2] == 0x03:  # DEVMGMT SET_CONFIG_REQ
                self.config_requests.append(msg.hex())
                self.write(bytes([0xA5, 0x01, 0x04, 0x01, 0x00]))  # SET_CONFIG_RSP, ok

    def write(self, data):
        try:
            os.write(self.master, data)
        except (BlockingIOError, OSError):
            pass  # nobody reads the port: the radio is not waited for

    def transmit(self):
        for m in METERS:
            self.write(hci(m.telegram()))
            self.sent += 1


async def control(reader, writer, stick):
    line = (await reader.readline()).decode()
    if " " not in line:
        writer.close()
        return
    while (await reader.readline()) not in (b"\r\n", b"\n", b""):
        pass
    url = urlparse(line.split(" ")[1])
    q = {k: v[0] for k, v in parse_qs(url.query).items()}
    status, body = "200 OK", {}
    if url.path == "/set":
        meter = next((m for m in METERS if m.id == q.get("meter")), None)
        if meter is None:
            status, body = "404 Not Found", {"error": "no such meter"}
        else:
            for k, v in q.items():
                if k != "meter":
                    meter.values[k] = float(v)
            body = {"ok": True, "values": meter.values}
    elif url.path == "/state":
        body = {"config_requests": stick.config_requests, "sent": stick.sent, "path": stick.path}
    else:
        status, body = "404 Not Found", {"error": "no such path"}
    data = json.dumps(body).encode()
    writer.write(f"HTTP/1.0 {status}\r\nContent-Type: application/json\r\nContent-Length: {len(data)}\r\n\r\n".encode() + data)
    await writer.drain()
    writer.close()


async def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--path-file", required=True)
    ap.add_argument("--control", type=int, default=18092)
    ap.add_argument("--interval", type=float, default=2.0)
    args = ap.parse_args()
    stick = Stick()
    with open(args.path_file, "w") as f:
        f.write(stick.path)
    loop = asyncio.get_running_loop()
    loop.add_reader(stick.master, stick.on_readable)
    server = await asyncio.start_server(lambda r, w: control(r, w, stick), "127.0.0.1", args.control)
    print(f"iM871A on {stick.path}, control on {args.control}", flush=True)

    async def radio():
        while True:
            await asyncio.sleep(args.interval)
            stick.transmit()

    async with server:
        await asyncio.gather(server.serve_forever(), radio())


if __name__ == "__main__":
    asyncio.run(main())
