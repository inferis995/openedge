"""SIEM receivers for the acceptance run (test/acceptance/nis2.sh):

    python3 -I siemsink.py syslog PORT FILE      # RFC 6587 octet-counted syslog over TCP
    python3 -I siemsink.py http PORT FILE DOWN    # an HTTP sink: 503 while the file DOWN exists

Each message (syslog) or each line of a request body (HTTP) is appended to
FILE, one per line.
"""

import os
import socketserver
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOCK = threading.Lock()


def keep(path, line):
    with LOCK, open(path, "a", encoding="utf-8") as f:
        f.write(line.replace("\n", " ") + "\n")


class Syslog(socketserver.StreamRequestHandler):
    def handle(self):
        while True:
            n = b""
            while True:
                c = self.rfile.read(1)
                if not c:
                    return
                if c == b" ":
                    break
                n += c
            try:
                size = int(n)
            except ValueError:
                return
            msg = self.rfile.read(size)
            keep(self.server.out, msg.decode("utf-8", "replace"))


class Sink(BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", "0") or 0))
        if os.path.exists(self.server.down):
            self.send_response(503)
            self.end_headers()
            self.wfile.write(b"down")
            return
        for line in body.decode("utf-8", "replace").splitlines():
            if line.strip():
                keep(self.server.out, line)
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b"{}")

    def log_message(self, *args):
        pass


class TCP(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True


def main():
    kind, port, out = sys.argv[1], int(sys.argv[2]), sys.argv[3]
    if kind == "syslog":
        srv = TCP(("127.0.0.1", port), Syslog)
        srv.out = out
    else:
        srv = ThreadingHTTPServer(("127.0.0.1", port), Sink)
        srv.out, srv.down = out, sys.argv[4]
    srv.serve_forever()


if __name__ == "__main__":
    main()
