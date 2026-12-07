"""A controlled station (IEC 60870-5-104 server) for the acceptance run.

c104 (lib60870-C underneath) plays the station: an implementation of IEC
104 that shares nothing with internal/iec104. Common address 1:

  1001 M_SP_TB_1  breaker closed            5001 C_SC_NA_1  select-and-execute, returns 1001
  1002 M_DP_TB_1  disconnector              5002 C_DC_NA_1  select-and-execute, returns 1002
  2001 M_ME_TF_1  flow m3/h (float)         6001 C_SE_NC_1  set point, select-and-execute, returns 6101
  2002 M_ME_NB_1  pressure (scaled)         6101 M_ME_NC_1  set point read back
  2003 M_ME_NA_1  level (normalized)
  2004 M_ME_NC_1  a sensor reported invalid
  3001 M_IT_TB_1  energy counter

    python iec104sim.py --port 12404 --control 18089

The control port speaks HTTP:

  GET /state                       the points, and the commands received (JSON)
  GET /event?ioa=2001&value=12.5&ts=1767225600123
                                   set a point, with its time tag (ms since the epoch,
                                   now by default), and send it spontaneously
"""

import argparse
import datetime
import json
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

import c104

COMMANDS = []
LOCK = threading.Lock()


def at(ms):
    return datetime.datetime.fromtimestamp(ms / 1000, tz=datetime.timezone.utc)


def build(port):
    server = c104.Server(ip="127.0.0.1", port=port, tick_rate_ms=50, select_timeout_ms=10000)
    st = server.add_station(common_address=1)
    pts = {
        1001: st.add_point(io_address=1001, type=c104.Type.M_SP_TB_1),
        1002: st.add_point(io_address=1002, type=c104.Type.M_DP_TB_1),
        2001: st.add_point(io_address=2001, type=c104.Type.M_ME_TF_1),
        2002: st.add_point(io_address=2002, type=c104.Type.M_ME_NB_1),
        2003: st.add_point(io_address=2003, type=c104.Type.M_ME_NA_1),
        2004: st.add_point(io_address=2004, type=c104.Type.M_ME_NC_1),
        3001: st.add_point(io_address=3001, type=c104.Type.M_IT_TB_1),
        6101: st.add_point(io_address=6101, type=c104.Type.M_ME_NC_1),
    }
    now = datetime.datetime.now(datetime.timezone.utc)
    pts[1001].info = c104.SingleInfo(on=True, recorded_at=now)
    pts[1002].info = c104.DoubleInfo(state=c104.Double.OFF, recorded_at=now)
    pts[2001].info = c104.ShortInfo(actual=42.5, recorded_at=now)
    pts[2002].info = c104.ScaledInfo(actual=c104.Int16(1234))
    pts[2003].info = c104.NormalizedInfo(actual=c104.NormalizedFloat(0.5))
    pts[2004].info = c104.ShortInfo(actual=7.0, quality=c104.Quality.Invalid)
    pts[3001].info = c104.BinaryCounterInfo(counter=100000, sequence=c104.UInt5(0), quality=c104.BinaryCounterQuality(), recorded_at=now)
    pts[6101].info = c104.ShortInfo(actual=0.0)

    def record(point, message, kind):
        with LOCK:
            COMMANDS.append({"ioa": point.io_address, "type": str(point.type), "kind": kind,
                             "value": jsonable(point.value), "select": bool(getattr(message, "is_select_command", False))})
        return c104.ResponseState.SUCCESS

    sc = st.add_point(io_address=5001, type=c104.Type.C_SC_NA_1, related_io_address=1001,
                      related_io_autoreturn=True, command_mode=c104.CommandMode.SELECT_AND_EXECUTE)
    dc = st.add_point(io_address=5002, type=c104.Type.C_DC_NA_1, related_io_address=1002,
                      related_io_autoreturn=True, command_mode=c104.CommandMode.SELECT_AND_EXECUTE)
    se = st.add_point(io_address=6001, type=c104.Type.C_SE_NC_1, related_io_address=6101,
                      related_io_autoreturn=True, command_mode=c104.CommandMode.SELECT_AND_EXECUTE)

    # c104 checks the callbacks' parameter names and annotations.
    def on_setpoint(point: c104.Point, previous_info: c104.Information, message: c104.IncomingMessage) -> c104.ResponseState:
        pts[6101].info = c104.ShortInfo(actual=float(point.value))
        return record(point, message, "setpoint")

    def on_single(point: c104.Point, previous_info: c104.Information, message: c104.IncomingMessage) -> c104.ResponseState:
        pts[1001].info = c104.SingleInfo(on=bool(point.value), recorded_at=datetime.datetime.now(datetime.timezone.utc))
        return record(point, message, "single")

    def on_double(point: c104.Point, previous_info: c104.Information, message: c104.IncomingMessage) -> c104.ResponseState:
        pts[1002].info = c104.DoubleInfo(state=point.value, recorded_at=datetime.datetime.now(datetime.timezone.utc))
        return record(point, message, "double")

    se.on_receive(callable=on_setpoint)
    sc.on_receive(callable=on_single)
    dc.on_receive(callable=on_double)
    return server, pts


def jsonable(v):
    if isinstance(v, (bool, int, float, str)) or v is None:
        return v
    for conv in (float, int):
        try:
            return conv(v)
        except (TypeError, ValueError):
            pass
    return str(v)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, default=12404)
    ap.add_argument("--control", type=int, default=18089)
    args = ap.parse_args()
    server, pts = build(args.port)
    server.start()

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *a):
            pass

        def answer(self, code, obj):
            body = json.dumps(obj).encode()
            self.send_response(code)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def do_GET(self):
            u = urlparse(self.path)
            q = {k: v[0] for k, v in parse_qs(u.query).items()}
            if u.path == "/state":
                with LOCK:
                    cmds = list(COMMANDS)
                self.answer(200, {"points": {str(k): jsonable(p.value) for k, p in pts.items()},
                                  "commands": cmds, "connections": server.active_connection_count})
                return
            if u.path == "/event":
                ioa = int(q["ioa"])
                ts = at(int(q["ts"])) if "ts" in q else datetime.datetime.now(datetime.timezone.utc)
                v = q["value"]
                p = pts[ioa]
                if ioa == 1001:
                    p.info = c104.SingleInfo(on=v.lower() in ("1", "true"), recorded_at=ts)
                elif ioa == 1002:
                    p.info = c104.DoubleInfo(state=c104.Double.ON if v in ("2", "true") else c104.Double.OFF, recorded_at=ts)
                elif ioa == 3001:
                    p.info = c104.BinaryCounterInfo(counter=int(v), sequence=c104.UInt5(0), quality=c104.BinaryCounterQuality(), recorded_at=ts)
                elif ioa == 2001:
                    p.info = c104.ShortInfo(actual=float(v), recorded_at=ts)
                elif ioa == 2002:
                    p.info = c104.ScaledInfo(actual=c104.Int16(int(v)))
                else:
                    p.info = c104.ShortInfo(actual=float(v))
                ok = p.transmit(cause=c104.Cot.SPONTANEOUS)
                self.answer(200, {"sent": bool(ok)})
                return
            self.answer(404, {"error": "unknown"})

    http = ThreadingHTTPServer(("127.0.0.1", args.control), Handler)
    print(f"IEC 104 station on 127.0.0.1:{args.port}, control on {args.control}", flush=True)
    try:
        http.serve_forever()
    finally:
        server.stop()


if __name__ == "__main__":
    main()
