# SIEM export (Sicurezza OT pack)

Module `siem_export` of the **Sicurezza OT e NIS2** pack (`ot_security`,
[MODULES.md](../reference/MODULES.md)): OpenEdge's security-relevant events streamed to
the organization's SIEM (and, for the platform's operator, to a SOC that
watches every organization), with a persistent queue and at-least-once
delivery.

Code: [`internal/siem`](../../internal/siem) (encoders, destinations, sender),
the queue and its triggers in [`internal/db/siem.go`](../../internal/db/siem.go),
handlers in [`internal/handlers/siem.go`](../../internal/handlers/siem.go), routes
and the sender in [`services/core-api/nis2.go`](../../services/core-api/nis2.go),
UI in **Impostazioni › Moduli › Esportazione SIEM**.

## What is sent

| Category | Events | Source | Severity (0–10) |
|---|---|---|---|
| `auth` | sign-in (`login`), **failed sign-in** (`login_failed`), sign-out, MFA, re-authentication for a signature, **lockouts** (`account_locked`, `account_locked_attempt`) | audit trail; `security_events` | 2 success, 5 failure, 8 lockout |
| `access` | users, roles and permissions, invitations, API keys, connected apps, module switches, assessor assignments, the incident team | audit trail | 6 |
| `command` | **writes to the plant**: tag writes and releases, recipe loads, batch commands, BACnet schedules, MQTT client writes, any `*.write` | audit trail (the API's and the drivers' own records) | 6 |
| `config` | every other change through the API (`tags.update`, `rules.create`, …) | audit trail | 4 |
| `esign` | electronic signatures | audit trail | 3 |
| `export` | data exported or downloaded | audit trail | 4 |
| `audit` | audit chain verification, retention runs | audit trail | 4–5 |
| `alarm` | an alarm raised and each change of its state (acknowledged, cleared, shelved…) | `alarm_events` | critical 9, warning 6, info 3 |
| `incident` | NIS2 incident changes: created, updated, significance, report submitted, actions, evidence ([NIS2_INCIDENTS.md](NIS2_INCIDENTS.md)) | audit trail (`incident.*`) | by the incident's severity: low 4 … critical 10 |
| `security` | other `security_events` | `security_events` | by its severity |
| `ot_finding` | findings of the OT modules to come (asset inventory, vulnerabilities, passive monitoring) | `siem.Enqueue` from Go | the finding's |

A failed record (`success = false`) other than a sign-in gets 6. The
mapping is in SQL (`siem_audit_category`, `siem_audit_severity`) so it covers
every writer of the audit trail.

## How events are queued

The database queues each event **in the transaction that wrote it**: an
`AFTER INSERT` trigger on `audit_logs` and `security_events`, an `AFTER
INSERT OR UPDATE OF status` trigger on `alarm_events`, and `siem_enqueue()`
for the events a module raises itself (`siem.Enqueue`). So:

- an event is queued if and only if it is committed, whoever wrote it — the
  API, a driver's own `INSERT`, a server of another version;
- each enabled destination that wants it gets a row in `siem_queue` (its
  organization, or any organization for a platform-wide destination; the
  destination's categories, empty for all; its minimum severity; an
  organization's destination only while the organization has the module on);
- the triggers never make the writer fail: an error is a warning in the
  database log; with no destination at all they cost one indexed lookup.

Each event has a stable **uid** (`audit:<id>`, `security:<id>`,
`alarm:<id>:<state>`, a module's own): what a receiver deduplicates on.

## Delivery semantics

- **At least once.** Rows leave the queue only after the destination took
  them: an HTTP 2xx (for Elastic, every item created or already there), a
  syslog write the connection accepted. A failure keeps the batch; it is
  sent again after a backoff (2 s doubled at each consecutive failure up to
  5 minutes, ±20 %). A receiver may therefore see an event twice — after a
  timeout whose request did arrive, or a TCP connection reset after the
  write — and deduplicates on the uid (Elastic does it by itself: the uid is
  the document `_id` of a `create`, a second one answers 409, counted as
  delivered).
- **One sender per destination.** Every core-api runs the sender
  (`OPENEDGE_SIEM_TICK`, every second); each destination is drained under a
  PostgreSQL advisory lock (`cluster.Exclusive`) and its rows are taken
  `FOR UPDATE SKIP LOCKED` in the transaction that deletes them, so servers
  behind a balancer, or both servers of a pair while they switch over, never
  send the same batch at the same time, and a destination of a failed server
  is drained by another. A slow destination does not hold up the others
  (each is drained in its own goroutine, one at a time per destination).
- **Order**: by queue id within a destination (the order the events were
  committed, per destination).
- **Backpressure.** A destination's queue holds at most `max_queue` events
  (default 100 000). Beyond, the destination goes to *overflow*: new events
  are **dropped and counted** (`dropped_total`) until the queue is below
  90 %. *Svuota* (purge) empties a queue on purpose, counted the same way. A
  batch holds at most `batch_size` events (default 200); a drain runs at
  most 10 s, then the next tick goes on.
- **Refusals for good.** An HTTP 400 or 422 (a malformed request) and the
  items an Elastic bulk refuses with a 4xx other than 409/429 are not sent
  again: they are counted (`rejected_total`) with the reason in the last
  error. Authentication and address errors (401, 403, 404), throttling (429),
  a payload too large (413, lower the batch size) and server errors are
  retried: the events wait for the fix.
- **Syslog has no acknowledgement.** Over TCP a closed receiver is noticed
  by reading the connection after each batch (EOF or reset: the batch is
  sent again on a new connection); a receiver that crashes after taking the
  bytes may still lose them. UDP has no delivery guarantee at all: a
  datagram is cut at 2048 bytes (RFC 5426). For a guarantee use TCP/TLS or
  HTTPS.

## Health

Per destination (UI, `GET /api/siem/destinations`, CLI, MCP): **state** —
*ok*, *retrying* (failures, fewer than 5 in a row), *failing* (5 or more),
*overflow*, *idle* (nothing sent yet), *disabled* — events queued and the
oldest one's age, sent, dropped and rejected totals, last success, last error
with its time, latency of the last batch, consecutive failures and the next
attempt. *Prova* sends one synthetic event (`siem.test`) now, outside the
queue, and says whether it arrived and how long it took. *Invia ora* sends
the queue without waiting for the backoff.

## Transports and formats

| Transport | Formats | Notes |
|---|---|---|
| `syslog_udp` | `rfc5424`, `cef`, `leef`, `json` | one message per datagram, ≤ 2048 bytes (RFC 5426); default port 514 |
| `syslog_tcp` | the same | RFC 6587 framing: **octet counting** (default) or LF (line breaks in a message become spaces); port 514 |
| `syslog_tls` | the same | TLS ≥ 1.2, octet counting (RFC 5425); the server's certificate is verified against the system's roots or the CA given (PEM); optional server name; optional client certificate and key (mTLS, the key stored encrypted); port 6514 |
| `https` | `json_lines`, `splunk_hec`, `elastic_bulk` | POST of a batch; an authentication header (default `Authorization`) with a value stored encrypted (`ENCRYPTION_KEY`) and never shown again; CA (PEM) for a private PKI; redirects not followed |

CEF, LEEF and JSON over syslog are wrapped in an RFC 5424 header with no
structured data (`<PRI>1 TIMESTAMP HOST openedge - CATEGORY - CEF:0|…`),
the way SIEMs ingest them.

Every outbound connection goes through the outbound policy
(`internal/netguard`, [MES.md](MES.md) "Outbound connections"): loopback,
link-local and the metadata services always refused, private networks when
`outbound_block_private` is on, the operator's exceptions in
`OPENEDGE_OUTBOUND_ALLOW`; checked when the destination is saved and at every
connection (DNS rebinding). A SIEM on the plant's LAN needs
`outbound_block_private` off (on-prem default) or an exception.

### RFC 5424 (`rfc5424`)

`<PRI>1 TIMESTAMP HOSTNAME APP-NAME PROCID MSGID [SD] MSG`

- PRI = facility × 8 + severity; facility **13** (log audit) by default
  (`options.facility`, 1–23); severity from the 0–10 scale: ≥ 9 critical (2),
  8 error (3), 6–7 warning (4), 4–5 notice (5), 2–3 informational (6), 0–1
  debug (7);
- TIMESTAMP in UTC with microseconds; HOSTNAME the server's or
  `options.hostname`; APP-NAME `openedge`; PROCID `-`; MSGID the category;
- one structured-data element `[openedge@32473 uid="…" category="…"
  severity="…" event="…" action="…" outcome="…" org_id="…" org="…"
  user="…" src="…" audit_hash="…"]`, values escaped (`"`, `\` and `]` take a
  backslash, RFC 5424 §6.3.3). **32473 is the documentation enterprise
  number of RFC 5612**: put your organization's IANA private enterprise
  number in `options.sd_id`;
- MSG: the UTF-8 byte order mark (RFC 5424 asks it of a UTF-8 message;
  `options.bom: false` leaves it out), the event in words, then the details
  as JSON.

### CEF (`cef`)

`CEF:0|OpenEdge|OpenEdge|<version>|<action>|<message>|<severity 0–10>|<extension>`

Header fields escape `\` and `|` with a backslash; extension values escape
`\` and `=` and write line breaks as `\n`/`\r`.

| CEF key | Field |
|---|---|
| `rt` | event time, epoch milliseconds |
| `cat` | category |
| `act` | event (`login_failed`, `tag.write`, `alarm.active`…) |
| `outcome` | success / failure |
| `externalId` | uid |
| `dvchost` | OpenEdge's host name |
| `suser`, `suid` | user name, user id |
| `src` | source address (only when it is an IP address) |
| `requestClientApplication` | user agent |
| `cs1Label=orgId` `cs1` | organization id |
| `cs2Label=orgName` `cs2` | organization name |
| `cs3Label=details` `cs3` | details, JSON (≤ 4000 characters) |
| `cs4Label=auditHash` `cs4` | the audit record's chain hash |
| `cs5Label=tag` `cs5` | the alarm's tag |
| `msg` | the event in words |

### LEEF (`leef`)

`LEEF:2.0|OpenEdge|OpenEdge|<version>|<action>|^|key=value^key=value…`
with `^` as the declared delimiter. Values escape `\` and `^` with a
backslash and write tabs and line breaks as `\t`, `\n`, `\r`. Keys: QRadar's
`devTime` (with `devTimeFormat` `yyyy-MM-dd'T'HH:mm:ss.SSSX`), `cat`, `sev`
(1–10), `usrName`, `src`, `resource` (an alarm's tag); and `eventName`,
`outcome`, `externalId`, `orgId`, `orgName`, `details`, `msg`.

### JSON, JSON lines, Splunk HEC, Elastic bulk

One JSON object per event, with Elastic Common Schema names where one fits:

| Field | Meaning |
|---|---|
| `@timestamp` | event time (UTC, RFC 3339) |
| `message` | the event in words |
| `event.id` | uid |
| `event.kind` / `event.module` / `event.dataset` | `event` / `openedge` / `openedge.<category>` |
| `event.action`, `event.outcome`, `event.severity` | event, success/failure, 0–10 |
| `event.category` | ECS category where one fits: `authentication` (auth), `iam` (access), `configuration` (config), `intrusion_detection` (incident) |
| `event.created` | event time |
| `user.name`, `user.id` | who acted |
| `source.ip` | source address (only an IP address) |
| `user_agent.original` | user agent |
| `organization.id`, `organization.name` | the organization |
| `observer.vendor/product/version/hostname` | OpenEdge |
| `log.level` | low, medium, high, critical |
| `openedge.category`, `openedge.severity_label`, `openedge.source`, `openedge.action` | OpenEdge's own |
| `openedge.*` | the rest of the event: `details`, `audit_id`, `audit_seq`, `audit_hash`, an alarm's `alarm_id`, `tag`, `status`, `alarm_severity`, `message`, `value` … |

- `json` (over syslog) and `json_lines` (HTTPS, `application/x-ndjson`, one
  object per line): the object as above.
- `splunk_hec`: `{"time": <epoch s.ms>, "host", "source": "openedge",
  "sourcetype": "openedge:security" (options.sourcetype), "index"
  (options.index, when set), "event": {…}}` per event; the URL is the
  collector's (`…/services/collector/event`), the token goes in the
  credential (sent as `Authorization: Splunk <token>`).
- `elastic_bulk`: per event `{"create":{"_index":"openedge-security"
  (options.index),"_id":"<uid>"}}` then the object; the URL is the cluster's
  `…/_bulk` (OpenSearch the same); credential e.g. `ApiKey <base64>` or
  `Basic <base64>`.

`GET /api/siem/meta` shows a sample event in every format (also in the UI,
*Come appare un evento in ogni formato*).

## Who configures

An organization's **administrators** manage its destinations (the routes
require the admin role and the module). A **global administrator** also
manages **platform-wide** destinations (`?scope=platform`): they receive the
events of every organization — and of none — whatever the organizations'
module switches, for the operator's own SOC.

## API

All under `/api/siem`, `RequireAuth`, organization context, the admin role,
`RequireModule(siem_export)`; `?scope=platform` for the platform's (global
administrator).

| Method | Path | What |
|---|---|---|
| GET | `/meta` | transports, formats, categories, sample event in every format |
| GET / POST | `/destinations` | list with status, create |
| GET / PUT / DELETE | `/destinations/:id` | secrets write-only: `auth_value`, `tls_client_key_pem` ("" removes) |
| POST | `/destinations/:id/test` | a test event now |
| POST | `/destinations/:id/retry` | drain now |
| POST | `/destinations/:id/purge` | empty the queue (counted as dropped) |

Example:

```json
{"name": "QRadar", "transport": "syslog_tls", "host": "siem.example.com", "port": 6514,
 "format": "leef", "tls_ca_pem": "-----BEGIN CERTIFICATE-----…", "categories": ["auth", "access", "command", "incident"],
 "min_severity": 4}
```

## CLI and MCP

```bash
openedge siem destinations [--platform]
openedge siem add '{"name":"Splunk","transport":"https","url":"https://splunk.example:8088/services/collector/event","format":"splunk_hec","auth_value":"<token>"}'
openedge siem test 3
openedge siem retry 3
openedge siem delete 3
```

MCP: `list_siem_destinations` (with their health), `test_siem_destination`.

## Limits

- Syslog over UDP and TCP give no delivery guarantee (above); prefer TLS or
  HTTPS.
- Duplicates are possible (at least once): deduplicate on `event.id` / the
  `uid` (Elastic does).
- A destination's order is the commit order of its queue rows, not the
  events' own timestamps across servers (an alarm's time is the time it was
  raised; an audit record's, the time it was written).
- Events written while no destination existed are not sent afterwards: the
  audit trail itself (with its export) remains the record.
- The SIEM's own parsing (CEF/LEEF device support module, index templates)
  is configured on the SIEM.

## Tests

- `internal/siem`: RFC 5424 (header, PRI, escaping, BOM), CEF (header and
  extension escaping read back by a parser), LEEF (delimiter escaping), JSON,
  HEC and bulk documents, backoff; syslog over TCP and TLS (octet counting,
  a closed receiver, the outbound policy refusing loopback, an unknown
  certificate refused), UDP (cut at 2048) and LF framing, HTTP (503 and 401
  retried, 400 refused, Elastic 409 as delivered, 429 retried, item
  rejections counted); against Postgres: the triggers queue sign-ins,
  failures, writes, lockouts and alarm states by organization, category and
  severity, the platform destination takes both organizations, a drain to a
  syslog TCP listener, an HTTP sink down then back (backoff, nothing sent
  during it, delivered after), two senders sharing the database deliver 300
  events once each, overflow drops and counts, the module off, `Enqueue`
  from Go, a deleted destination takes its queue.
- `test/acceptance/nis2.sh`: delivery to a syslog TCP listener and to an
  HTTP sink that comes back.
