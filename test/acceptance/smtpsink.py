"""A minimal SMTP server for the acceptance run: it accepts every message
and writes each one, as received, to DIR/<n>.eml. No STARTTLS, no AUTH: what
core-api's SMTP client does with a relay that offers neither.

    python3 -I smtpsink.py PORT DIR
"""

import os
import socketserver
import sys


class Handler(socketserver.StreamRequestHandler):
    def reply(self, line):
        self.wfile.write((line + "\r\n").encode())
        self.wfile.flush()

    def handle(self):
        self.reply("220 acceptance-smtp ready")
        rcpt = []
        while True:
            raw = self.rfile.readline()
            if not raw:
                return
            cmd = raw.decode("utf-8", "replace").strip()
            verb = cmd.split(" ", 1)[0].upper()
            if verb in ("EHLO", "HELO"):
                self.wfile.write(b"250-acceptance-smtp\r\n250-8BITMIME\r\n250 SIZE 52428800\r\n")
                self.wfile.flush()
            elif verb == "MAIL":
                rcpt = []
                self.reply("250 OK")
            elif verb == "RCPT":
                rcpt.append(cmd.split(":", 1)[1].strip().strip("<>"))
                self.reply("250 OK")
            elif verb == "DATA":
                self.reply("354 go ahead")
                data = bytearray()
                while True:
                    line = self.rfile.readline()
                    if not line or line in (b".\r\n", b".\n"):
                        break
                    if line.startswith(b".."):
                        line = line[1:]
                    data += line
                n = len(os.listdir(self.server.dir)) + 1
                path = os.path.join(self.server.dir, "%03d.eml" % n)
                with open(path + ".tmp", "wb") as f:
                    f.write(("X-Envelope-To: %s\r\n" % ", ".join(rcpt)).encode())
                    f.write(data)
                os.rename(path + ".tmp", path)
                self.reply("250 queued")
            elif verb == "RSET":
                rcpt = []
                self.reply("250 OK")
            elif verb == "NOOP":
                self.reply("250 OK")
            elif verb == "QUIT":
                self.reply("221 bye")
                return
            else:
                self.reply("502 not implemented")


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True


if __name__ == "__main__":
    port, directory = int(sys.argv[1]), sys.argv[2]
    os.makedirs(directory, exist_ok=True)
    srv = Server(("127.0.0.1", port), Handler)
    srv.dir = directory
    srv.serve_forever()
