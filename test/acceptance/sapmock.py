"""A stand-in SAP Gateway for the acceptance run (docs/modules/MES.md "SAP").

It serves, as OData v2 JSON, the two services the SAP connector talks to:

  /sap/opu/odata/sap/API_PRODUCTION_ORDER_2_SRV/A_ProductionOrder_2
      the production orders, with their operations expanded
      (to_ProductionOrderOperation) when $expand asks for them;
  /sap/opu/odata/sap/API_PROD_ORDER_CONFIRMATION_2_SRV/ProdnOrdConf2
      the confirmations. Like SAP, a POST needs a CSRF token fetched with
      GET …/ (x-csrf-token: Fetch) and sent back with the session cookie it
      was issued to; without them it answers 403 with
      x-csrf-token: Required. Each confirmation gets a ConfirmationGroup.
      CancelProdnOrdConf?ConfirmationGroup='…'&ConfirmationCount='…' takes
      one back.

Every service call needs basic authentication (RFC_USER and the password
given on the command line); sap-client must be 100.

Control (no authentication): GET /state (token fetches, refused POSTs, the
confirmations received), POST /orders (the orders to serve, a JSON list in
the service's field names), POST /expire (every CSRF token stops working), POST /close-period and
/open-period (every booking is refused in between).

    python3 -I sapmock.py <port> <password>
"""

import base64
import json
import secrets
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

ORDERS_PATH = "/sap/opu/odata/sap/API_PRODUCTION_ORDER_2_SRV/A_ProductionOrder_2"
CONF_ROOT = "/sap/opu/odata/sap/API_PROD_ORDER_CONFIRMATION_2_SRV/"
CONF_PATH = CONF_ROOT + "ProdnOrdConf2"
CANCEL_PATH = CONF_ROOT + "CancelProdnOrdConf"
COOKIE = "SAP_SESSIONID_ACC_100"

lock = threading.Lock()
state = {"fetches": 0, "refused": 0, "confirmations": [], "cancelled": [], "period_closed": False, "unauthorized": 0}
orders = []
tokens = {}  # session cookie -> CSRF token
password = ""


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, code, doc=None, headers=None):
        body = b"" if doc is None else json.dumps(doc).encode()
        self.send_response(code)
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        if doc is not None:
            self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def authorized(self):
        auth = self.headers.get("Authorization", "")
        if not auth.startswith("Basic "):
            return False
        try:
            user, _, pw = base64.b64decode(auth[6:]).decode().partition(":")
        except ValueError:
            return False
        return user == "RFC_USER" and pw == password

    def session(self):
        for part in self.headers.get("Cookie", "").split(";"):
            k, _, v = part.strip().partition("=")
            if k == COOKIE:
                return v
        return ""

    def body(self):
        n = int(self.headers.get("Content-Length") or 0)
        return self.rfile.read(n) if n else b""

    def service(self, url):
        if not self.authorized():
            with lock:
                state["unauthorized"] += 1
            self.reply(401)
            return False
        if parse_qs(url.query).get("sap-client") != ["100"]:
            self.reply(400, {"error": {"message": {"value": "sap-client 100 expected"}}})
            return False
        return True

    def do_GET(self):
        url = urlparse(self.path)
        if url.path == "/state":
            with lock:
                self.reply(200, state)
            return
        if url.path == ORDERS_PATH:
            if not self.service(url):
                return
            q = parse_qs(url.query)
            expand = "to_ProductionOrderOperation" in ",".join(q.get("$expand", []))
            with lock:
                results = []
                for o in orders:
                    o = dict(o)
                    ops = o.pop("operations", [])
                    if expand:
                        o["to_ProductionOrderOperation"] = {"results": ops}
                    results.append(o)
            self.reply(200, {"d": {"results": results}})
            return
        if url.path == CONF_ROOT:
            if not self.service(url):
                return
            if self.headers.get("x-csrf-token", "").lower() != "fetch":
                self.reply(200, {"d": {"EntitySets": ["ProdnOrdConf2"]}})
                return
            sess, tok = secrets.token_hex(8), secrets.token_hex(12)
            with lock:
                tokens[sess] = tok
                state["fetches"] += 1
            self.reply(200, {"d": {}}, {"x-csrf-token": tok, "Set-Cookie": f"{COOKIE}={sess}; Path=/; HttpOnly"})
            return
        self.reply(404)

    def do_POST(self):
        url = urlparse(self.path)
        if url.path == "/orders":
            global orders
            with lock:
                orders = json.loads(self.body() or b"[]")
            self.reply(204)
            return
        if url.path == "/expire":
            with lock:
                tokens.clear()
            self.reply(204)
            return
        if url.path in ("/close-period", "/open-period"):
            with lock:
                state["period_closed"] = url.path == "/close-period"
            self.reply(204)
            return
        if url.path in (CONF_PATH, CANCEL_PATH):
            if not self.service(url):
                return
            sess, tok = self.session(), self.headers.get("x-csrf-token", "")
            with lock:
                valid = sess != "" and tokens.get(sess) == tok and tok != ""
                if not valid:
                    state["refused"] += 1
            if not valid:
                self.reply(403, {"error": {"message": {"value": "CSRF token validation failed"}}}, {"x-csrf-token": "Required"})
                return
            if state["period_closed"]:
                self.reply(400, {"error": {"message": {"value": "Posting only possible in periods 2026/11 and 2026/12"}}})
                return
            if url.path == CANCEL_PATH:
                q = parse_qs(url.query)
                group, count = (q.get(k, [""])[0].strip("'") for k in ("ConfirmationGroup", "ConfirmationCount"))
                with lock:
                    known = any(c["ConfirmationGroup"] == group and c["ConfirmationCount"] == count for c in state["confirmations"])
                    if known:
                        state["cancelled"].append(f"{group}/{count}")
                if not known:
                    self.reply(404, {"error": {"message": {"value": "no such confirmation"}}})
                    return
                self.reply(200, {"d": {"ConfirmationGroup": group, "ConfirmationCount": "2"}})
                return
            try:
                doc = json.loads(self.body())
            except ValueError:
                self.reply(400, {"error": {"message": {"value": "not JSON"}}})
                return
            with lock:
                n = len(state["confirmations"]) + 1
                answer = dict(doc, ConfirmationGroup=f"{100000 + n:08d}", ConfirmationCount="1")
                state["confirmations"].append(answer)
            self.reply(201, {"d": answer})
            return
        self.reply(404)


def main():
    global password
    port, password = int(sys.argv[1]), sys.argv[2]
    ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()


if __name__ == "__main__":
    main()
