"""A stand-in for a browser push service (FCM, Mozilla, Apple), for the
acceptance run (test/acceptance/run.sh, "Mobile app" section).

It checks a Web Push request the way a real one does, with libraries that
are not the server's: the VAPID token (RFC 8292: ES256 signed with the key
in k=, audience this origin, an expiry within 24 hours, a contact subject)
with `cryptography`, and the payload (RFC 8291, aes128gcm) decrypted with
the subscription's own private key and auth secret by `http_ece`.

    python3 pushsink.py PORT OUTDIR

    POST /new/<name>  -> {"endpoint", "keys": {"p256dh", "auth"}}: a browser
                         subscribing (a P-256 key pair and an auth secret)
    POST /vapid       -> body: the server's public key, as /api/push/config
                         gives it; a push signed with another key is refused
    POST /push/<name> -> a push; 201 when it verifies and decrypts. A name
                         ending in "gone" answers 410 (the subscription
                         expired), as a push service does
    GET  /log         -> every push received, in order (also OUTDIR/log.jsonl)
"""

import base64
import json
import os
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import http_ece
from cryptography.exceptions import InvalidSignature
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec
from cryptography.hazmat.primitives.asymmetric.utils import encode_dss_signature

PORT = int(sys.argv[1])
OUT = sys.argv[2]
os.makedirs(OUT, exist_ok=True)
ORIGIN = f'http://127.0.0.1:{PORT}'
LOCK = threading.Lock()
SUBS = {}  # name -> (private key, auth secret)
LOG = []
STATE = {'vapid': None}


def b64d(s):
    s = s.strip()
    return base64.urlsafe_b64decode(s + '=' * (-len(s) % 4))


def b64e(b):
    return base64.urlsafe_b64encode(b).rstrip(b'=').decode()


def verify_vapid(header):
    """Raises ValueError unless the Authorization header is a valid VAPID one."""
    if not header.startswith('vapid '):
        raise ValueError('not the vapid scheme')
    parts = dict(p.strip().split('=', 1) for p in header[len('vapid '):].split(','))
    token, key = parts.get('t', ''), parts.get('k', '')
    if STATE['vapid'] and key != STATE['vapid']:
        raise ValueError('k= is not the server public key')
    pub = ec.EllipticCurvePublicKey.from_encoded_point(ec.SECP256R1(), b64d(key))
    h, c, s = token.split('.')
    header_doc = json.loads(b64d(h))
    if header_doc.get('alg') != 'ES256':
        raise ValueError('alg %r' % header_doc.get('alg'))
    sig = b64d(s)
    if len(sig) != 64:
        raise ValueError('signature is not r||s')
    der = encode_dss_signature(int.from_bytes(sig[:32], 'big'), int.from_bytes(sig[32:], 'big'))
    try:
        pub.verify(der, (h + '.' + c).encode(), ec.ECDSA(hashes.SHA256()))
    except InvalidSignature:
        raise ValueError('signature does not verify')
    claims = json.loads(b64d(c))
    if claims.get('aud') != ORIGIN:
        raise ValueError('aud %r' % claims.get('aud'))
    left = claims.get('exp', 0) - time.time()
    if not 0 < left <= 24 * 3600:
        raise ValueError('exp out of range')
    if not str(claims.get('sub', '')).startswith(('mailto:', 'https:')):
        raise ValueError('sub %r' % claims.get('sub'))


class Handler(BaseHTTPRequestHandler):
    def reply(self, code, doc=None):
        body = json.dumps(doc).encode() if doc is not None else b''
        self.send_response(code)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == '/log':
            with LOCK:
                return self.reply(200, LOG)
        self.reply(404, {'error': 'no'})

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get('Content-Length', 0)))
        if self.path == '/vapid':
            STATE['vapid'] = body.decode().strip()
            return self.reply(204)
        if self.path.startswith('/new/'):
            name = self.path[len('/new/'):]
            priv = ec.generate_private_key(ec.SECP256R1())
            auth = os.urandom(16)
            with LOCK:
                SUBS[name] = (priv, auth)
            pub = priv.public_key().public_bytes(serialization.Encoding.X962, serialization.PublicFormat.UncompressedPoint)
            return self.reply(200, {'endpoint': f'{ORIGIN}/push/{name}', 'keys': {'p256dh': b64e(pub), 'auth': b64e(auth)}})
        if not self.path.startswith('/push/'):
            return self.reply(404, {'error': 'no'})
        name = self.path[len('/push/'):]
        rec = {'name': name, 'at': time.time(), 'urgency': self.headers.get('Urgency'),
               'ttl': self.headers.get('TTL'), 'topic': self.headers.get('Topic')}
        code = 201
        if name.endswith('gone'):
            rec['status'], code = 'gone', 410
        else:
            try:
                verify_vapid(self.headers.get('Authorization', ''))
                if self.headers.get('Content-Encoding') != 'aes128gcm':
                    raise ValueError('Content-Encoding %r' % self.headers.get('Content-Encoding'))
                with LOCK:
                    priv, auth = SUBS[name]
                plain = http_ece.decrypt(body, private_key=priv, auth_secret=auth, version='aes128gcm')
                rec['payload'] = json.loads(plain)
                rec['status'] = 'ok'
            except Exception as e:  # noqa: BLE001 - every failure is recorded and refused
                rec['status'], rec['error'], code = 'refused', str(e), 400
        with LOCK:
            LOG.append(rec)
            with open(os.path.join(OUT, 'log.jsonl'), 'a') as f:
                f.write(json.dumps(rec) + '\n')
        self.reply(code, {'status': rec['status']})

    def log_message(self, *a):
        pass


ThreadingHTTPServer(('127.0.0.1', PORT), Handler).serve_forever()
