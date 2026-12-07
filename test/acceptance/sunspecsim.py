"""A SunSpec inverter and meter on Modbus TCP, for the acceptance run.

Written from the SunSpec information model specification and the Modbus
application protocol, sharing nothing with internal/sunspec or the Modbus
driver: a holding register image with "SunS" at 40000, then the common
model (1), a three-phase inverter with scale factors (103), its nameplate
(120), a wye meter (203) and the end marker.

    python sunspecsim.py --port 15502 --control 18086

The control port speaks HTTP:

  GET /state                            the inverter's power and energy
  GET /set?w=8500&wh=123456789          change them
"""

import argparse
import asyncio
import json
import struct
from urllib.parse import parse_qs, urlparse

REGS = {}
STATE = {"w": 8500, "wh": 12_345_678}


def put(addr, values):
    for i, v in enumerate(values):
        REGS[addr + i] = v & 0xFFFF
    return addr + len(values)


def text(s, n):
    b = s.encode().ljust(2 * n, b"\0")
    return [struct.unpack(">H", b[2 * i:2 * i + 2])[0] for i in range(n)]


def build():
    a = put(40000, [0x5375, 0x6E53])
    # Common model: Mn, Md, Opt, Vr, SN (strings), DA, pad
    a = put(a, [1, 66])
    a = put(a, text("OpenSim Solar", 16) + text("SIM-10K-3P", 16) + text("", 8) + text("2.4.1", 8)
            + text("SN-0042", 16) + [1, 0x8000])
    # 103: A (SF -2), V (SF -1), W (SF 0), Hz (SF -2), WH acc32 (SF 0), DC, temps (SF -1), state
    inv = [0] * 50
    inv[0], inv[1], inv[2], inv[3], inv[4] = 1234, 411, 412, 411, (-2) & 0xFFFF
    inv[5], inv[6], inv[7] = 4000, 4001, 3999
    inv[8], inv[9], inv[10], inv[11] = 2301, 2302, 2299, (-1) & 0xFFFF
    inv[12], inv[13] = STATE["w"], 0
    inv[14], inv[15] = 5001, (-2) & 0xFFFF
    inv[16], inv[17] = 8600, 0
    inv[18], inv[19] = 0x8000, 0
    inv[20], inv[21] = 990, (-1) & 0xFFFF
    inv[22], inv[23], inv[24] = STATE["wh"] >> 16, STATE["wh"] & 0xFFFF, 0
    inv[25], inv[26] = 1500, (-2) & 0xFFFF
    inv[27], inv[28] = 6200, (-1) & 0xFFFF
    inv[29], inv[30] = 8900, 0
    inv[31], inv[32], inv[33], inv[34], inv[35] = 412, 455, 0x8000, 0x8000, (-1) & 0xFFFF
    inv[36], inv[37] = 4, 0
    a = put(a, [103, 50])
    global INV
    INV = a
    a = put(a, inv)
    # 120: DERTyp 4 (PV), WRtg 10000 W (SF 0)
    np_ = [0] * 26
    np_[0], np_[1], np_[2] = 4, 10000, 0
    a = put(a, [120, 26])
    a = put(a, np_)
    # 203: W -1500 (SF 0), TotWhExp 5000 (SF 3), TotWhImp 1200 (SF 3)
    m = [0] * 105
    m[14], m[15] = 5000, (-2) & 0xFFFF
    m[16], m[20] = (-1500) & 0xFFFF, 0
    m[36], m[37], m[44], m[45], m[52] = 0, 5000, 0, 1200, 3
    a = put(a, [203, 105])
    a = put(a, m)
    put(a, [0xFFFF, 0])


def update():
    REGS[INV + 12] = STATE["w"] & 0xFFFF
    REGS[INV + 22] = STATE["wh"] >> 16 & 0xFFFF
    REGS[INV + 23] = STATE["wh"] & 0xFFFF


async def modbus(reader, writer):
    try:
        while True:
            hdr = await reader.readexactly(7)
            tid, pid, length, unit = struct.unpack(">HHHB", hdr)
            pdu = await reader.readexactly(length - 1)
            fc = pdu[0]
            if fc in (3, 4) and len(pdu) == 5:
                addr, count = struct.unpack(">HH", pdu[1:5])
                if count < 1 or count > 125 or any((addr + i) not in REGS for i in range(count)):
                    resp = bytes([fc | 0x80, 2])  # illegal data address
                else:
                    data = b"".join(struct.pack(">H", REGS[addr + i]) for i in range(count))
                    resp = bytes([fc, len(data)]) + data
            else:
                resp = bytes([fc | 0x80, 1])  # illegal function
            writer.write(struct.pack(">HHHB", tid, pid, len(resp) + 1, unit) + resp)
            await writer.drain()
    except (asyncio.IncompleteReadError, ConnectionResetError):
        pass
    finally:
        writer.close()


async def control(reader, writer):
    line = (await reader.readline()).decode(errors="replace")
    while (await reader.readline()) not in (b"\r\n", b"\n", b""):
        pass
    parts = line.split()
    u = urlparse(parts[1] if len(parts) > 1 else "/")
    q = {k: v[0] for k, v in parse_qs(u.query).items()}
    if u.path == "/set":
        for k in ("w", "wh"):
            if k in q:
                STATE[k] = int(q[k])
        update()
    data = json.dumps(STATE).encode()
    writer.write(b"HTTP/1.0 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n" % len(data) + data)
    await writer.drain()
    writer.close()


async def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, default=15502)
    ap.add_argument("--control", type=int, default=18086)
    args = ap.parse_args()
    build()
    s1 = await asyncio.start_server(modbus, "127.0.0.1", args.port)
    s2 = await asyncio.start_server(control, "127.0.0.1", args.control)
    print(f"SunSpec device on 127.0.0.1:{args.port}, control on {args.control}", flush=True)
    async with s1, s2:
        await asyncio.gather(s1.serve_forever(), s2.serve_forever())


if __name__ == "__main__":
    asyncio.run(main())
