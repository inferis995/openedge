"""A TCP relay that can cut a remote site off, for the acceptance run.

It relays --listen to --target (a driver's way to the broker) and, on
GET /cut?seconds=30 on its control port, drops every relayed connection and
refuses new ones for that long: the site is disconnected, the driver spools.

    python tcpcut.py --listen 18885 --target 1883 --control 18087
"""

import argparse
import asyncio
import time

CUT_UNTIL = 0.0
CONNS = set()


async def pipe(r, w):
    try:
        while True:
            b = await r.read(65536)
            if not b:
                break
            w.write(b)
            await w.drain()
    except (ConnectionResetError, BrokenPipeError, asyncio.CancelledError):
        pass
    finally:
        w.close()


async def relay(reader, writer, target):
    if time.monotonic() < CUT_UNTIL:
        writer.close()
        return
    try:
        tr, tw = await asyncio.open_connection("127.0.0.1", target)
    except OSError:
        writer.close()
        return
    pair = (writer, tw)
    CONNS.add(pair)
    try:
        await asyncio.gather(pipe(reader, tw), pipe(tr, writer))
    finally:
        CONNS.discard(pair)


async def control(reader, writer):
    global CUT_UNTIL
    line = (await reader.readline()).decode(errors="replace")
    while (await reader.readline()) not in (b"\r\n", b"\n", b""):
        pass
    body = b"{}"
    if "/cut" in line:
        secs = 30.0
        if "seconds=" in line:
            secs = float(line.split("seconds=")[1].split()[0].split("&")[0])
        CUT_UNTIL = time.monotonic() + secs
        for a, b in list(CONNS):
            a.close()
            b.close()
        body = b'{"cut": true}'
    writer.write(b"HTTP/1.0 200 OK\r\nContent-Length: %d\r\n\r\n" % len(body) + body)
    await writer.drain()
    writer.close()


async def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--listen", type=int, required=True)
    ap.add_argument("--target", type=int, required=True)
    ap.add_argument("--control", type=int, required=True)
    a = ap.parse_args()
    s1 = await asyncio.start_server(lambda r, w: relay(r, w, a.target), "127.0.0.1", a.listen)
    s2 = await asyncio.start_server(control, "127.0.0.1", a.control)
    print(f"relay {a.listen} -> {a.target}, control {a.control}", flush=True)
    async with s1, s2:
        await asyncio.gather(s1.serve_forever(), s2.serve_forever())


if __name__ == "__main__":
    asyncio.run(main())
