# Compliance pack: audit trail, electronic signatures, retention, HACCP

The Compliance pack (`compliance` in [MODULES.md](../reference/MODULES.md)) gives a
regulated plant — pharmaceutical, cosmetics, food — what 21 CFR Part 11, EU
GMP Annex 11 and a HACCP plan ask of the system that keeps its records. Its
three modules are on for every organization; a global administrator
switches them off per organization (Organizations → Modules).

| Module | What |
|---|---|
| `data_integrity` | the audit trail hash-chained per organization and its verification, signed anchors kept outside the database, retention policies with legal hold and signed archives, integrity proofs of the stored history, the IQ/OQ validation pack |
| `esignature` (requires `data_integrity`) | electronic signatures on the actions an organization chooses, the account policy (passwords, sessions, shared accounts), the periodic access review |
| `haccp` | critical control points on tags or read by hand, monitoring records, deviations as ISA-18.2 alarms with a mandatory corrective action, verifications, the HACCP log |

> **What this is not.** OpenEdge provides technical controls that help a
> customer meet these regulations. It does not make a system compliant or
> validated: that is the customer's validation, procedures, training and
> records (see [What remains the customer's](#what-remains-the-customers)).
> The validation pack is a template, not a certification.

Code: [`internal/compliance`](../../internal/compliance) (`chain`, `esign`,
`retention`, `haccp`, `validation`, `signer`), tables and triggers in
[`internal/db/compliance.go`](../../internal/db/compliance.go), handlers in
`internal/handlers/compliance.go` and `haccp.go`, routes and jobs in
`services/core-api/compliance.go`, UI under **Compliance** in the menu.

## The audit trail

`audit_logs` is the one audit trail of the platform. It records:

- sign-ins, failed sign-ins (with the reason), sign-outs, MFA steps,
  re-authentications for a signature;
- **every change made through the API by a signed-in user** — users and
  permissions, tags, alarms, recipes, modules, settings, everything that is a
  POST, PUT, PATCH or DELETE — named by its route (`users.permissions.update`,
  `tags.update`), with the route's parameters, never the body (a body can
  carry a password); handlers that know more write their own record instead
  (`tag.write`, `recipe.load`, `alarm.ack`, `alarm.shelve`, `alarm.close`…);
- **every export and download** (a GET of a route that exports: history,
  reports, CSV, archives, the validation pack);
- writes and commands from every path (API, i3X, MQTT, rules, the namespace,
  Sparkplug, the drivers' own commands), refused ones included;
- electronic signatures (`esign.sign`), report generation (`report.generate`,
  with the SHA-256 of each file), retention runs, chain verifications,
  HACCP readings, corrective actions and verifications.

Each record carries the organization it belongs to (`org_id`: the request's,
or for a record written without one the details' `org_id`, the user's
organization, a source named `…:org-N`, a driver's gateway). Records of no
organization (a global administrator's sign-in) form the platform's chain,
organization 0.

### The hash chain

Every organization has its own chain. When a row is written, a `BEFORE
INSERT` trigger — the database itself, whoever writes: the API, a driver's
own `INSERT`, a server of an older version during an upgrade — takes the
chain's head under a row lock, and stamps the row with:

- `chain_seq`: the organization's next sequence number (1, 2, 3…);
- `prev_hash`: the previous record's hash (64 zeros for the first);
- `hash`: `sha256(prev_hash || canonical record)`.

The canonical record is a list of `name=length:value` lines (`name=-` for a
NULL), the length in bytes, so no value can be made to look like a field
boundary:

```
openedge-audit-v1
org=1:2
seq=2:17
id=3:942
time=26:2026-12-07T10:00:00.123456
user_id=1:4
username=5:alice
action=9:tag.write
ip=8:10.0.0.1
user_agent=11:Mozilla/5.0
success=4:true
pre_existing=5:false
details=26:{"value": 42, "tag_id": 7}
```

`time` is the stored timestamp, `details` the JSON as PostgreSQL prints a
`jsonb`. The form is written once in SQL (`audit_canonical()`) and once in
Go (`chain.Canonical`); a test checks they are the same bytes for every
stored record.

### Protections

- `UPDATE`, `DELETE` and `TRUNCATE` on `audit_logs` are refused by triggers
  (`audit_logs is append-only`, SQLSTATE 42501). So are changes to
  `esign_signatures`, `haccp_records`, `haccp_corrective_actions`,
  `haccp_verifications` and `audit_anchors`.
- The foreign key that rewrote `user_id` to NULL when a user was deleted is
  gone: a record keeps the id of whoever acted.
- When the server's database role is not a superuser it also gives up
  `UPDATE` and `TRUNCATE` on `audit_logs` at start-up. The recommended
  deployment goes further — the application should not own its tables:

  ```sql
  -- as the database owner, once
  CREATE ROLE openedge_app LOGIN PASSWORD '…';
  GRANT CONNECT ON DATABASE openedge TO openedge_app;
  GRANT USAGE ON SCHEMA public TO openedge_app;
  GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO openedge_app;
  GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO openedge_app;
  REVOKE UPDATE, TRUNCATE ON audit_logs, esign_signatures, haccp_records,
         haccp_corrective_actions, haccp_verifications, audit_anchors FROM openedge_app;
  ```

  (migrations then run as the owner, the server as `openedge_app`).
- A superuser or the table's owner can still switch a trigger off. That is
  what the verification and the anchors are for: a change is not prevented
  at that level, it is **detected**.

### Verification

`POST /api/compliance/audit/verify` (UI: *Verifica la catena*, CLI
`openedge compliance verify`, MCP `verify_audit_chain`) walks the
organization's chain from its first record to its head and recomputes every
hash. The answer names the **first broken link**:

| `kind` | means |
|---|---|
| `hash_mismatch` | the record's content no longer gives its hash: it was changed |
| `link_mismatch` | its `prev_hash` is not the previous record's hash: a record before it was changed and re-hashed, or replaced |
| `sequence_gap` | a sequence number is missing or repeated: a record was removed |
| `head_mismatch` | the chain ends before the head the database recorded: records at the end were removed |
| `anchor_mismatch` | a signed anchor names a hash the chain no longer has |

A job on the active server verifies every chain every
`OPENEDGE_AUDIT_VERIFY_HOURS` (6). A broken chain is logged and written to
`security_events` (`audit_chain_broken`, critical). Each verification is
kept (`audit_verifications`); the UI shows the last one and highlights the
broken record. `openedge compliance verify` exits with status 3 when the
chain is broken, for a monitoring script.

### Anchors: a copy of the head outside the database

Someone who can rewrite the table can rewrite the whole chain after the
record they changed. Against that, the head of each chain is **signed and
kept outside the database**:

- once a day (`OPENEDGE_AUDIT_ANCHOR_HOURS`, 24) and on demand
  (`POST /api/compliance/audit/anchors`, *Ancora ora*, `openedge compliance
  anchor -o file.json`), the server signs the digest `{format, org_id, seq,
  hash, records, anchored_at, public_key, key_fingerprint}` with its Ed25519
  key;
- the anchor is stored in `audit_anchors` **and**, when
  `OPENEDGE_AUDIT_ANCHOR_DIR` is set, written as a JSON file to that
  directory (`org-N/<time>-seq<N>.json`). Point it at storage the database
  administrator cannot rewrite: a separate volume synced off-site, an NFS
  share with WORM retention, an object store with object lock.

**The procedure.** Keep the anchors outside the system (the directory, or
the file the UI downloads, filed with the batch records). To check the
trail against an anchor:

1. `openedge compliance verify --anchor anchor.json` (or POST the anchor to
   `/api/compliance/audit/verify` as `{"anchor": …}`): the server checks the
   signature and that the chain still has the anchored hash at the anchored
   sequence number.
2. Offline, with nothing but the anchor and the public key recorded at
   validation time (`openedge compliance signing-key`):

   ```python
   import base64, json
   from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey
   a = json.load(open("anchor.json")); d = a["digest"]
   assert d["public_key"] == "<the key recorded at validation>"
   Ed25519PublicKey.from_public_bytes(base64.b64decode(d["public_key"])).verify(
       base64.b64decode(a["signature"]), json.dumps(d, separators=(",", ":"), ensure_ascii=False).encode())
   ```

   then compare `d["hash"]` with the `hash` of record `d["seq"]` in an
   export (`openedge compliance export --format jsonl`).

The signing key is the 32-byte seed in `OPENEDGE_COMPLIANCE_SIGNING_KEY_FILE`
(raw or base64), or, without it, a key derived from `JWT_SECRET` (both
servers of an active/standby pair then sign with the same key). Record its
fingerprint in the validation file (IQ-07). Rotating `JWT_SECRET` without a
key file changes the key: old anchors still verify with the public key they
carry, and the change is visible (`current_key: false`).

### History from before the chain

The first start of a version with the pack seals the rows already in
`audit_logs`, in one transaction with the table locked: for each
organization a **genesis record** (`audit.genesis`, details
`{"note": "pre-existing", "pre_existing_rows": N}`) at sequence 1, then the
old rows in id order, marked `pre_existing`. Nothing is lost; from then on
the old rows are as protected as the new ones. The chain proves they have
not changed **since the upgrade**, not before it.

### Viewer and export

**Compliance → Audit trail** (`can_view_audit` or administrator): the
chain's state, head and last anchor, the records with filters (action
prefix, user, period, outcome, text in the details), each record's hashes,
CSV and JSON export with the hashes (`GET /api/compliance/audit/export`).

## Electronic signatures

### Actions that require a signature

An organization decides which actions need a signature (**Compliance →
Firme elettroniche → Azioni con firma**, `PUT
/api/compliance/signature-actions/:action`):

| Action | Record signed | Default |
|---|---|---|
| `recipe.release` | the recipe's content (values) | two-person rule on |
| `recipe.load` | the recipe's content as loaded; optionally only *released* recipes (`require_release`) | off |
| `tag.write` | tag and value; optionally only the GxP tags listed (`tag_ids`) | off |
| `alarm.close` | alarm and note | off |
| `order.complete` | the order's quantities, the action (complete/close) | off |
| `workorder.close` | the maintenance work done (CMMS, [CMMS.md](CMMS.md)); two-person rule: not whoever completed it | off |
| `nc.disposition` | a non-conformity's disposition: article, lot, quantity, defects, the lines ([QUALITY_NC.md](QUALITY_NC.md)); two-person rule: not whoever proposed it | **required** |
| `capa.close` | a CAPA's root cause, actions and effectiveness check ([QUALITY_NC.md](QUALITY_NC.md)) | **required** |
| `batch_recipe.approve` | a master recipe version's content ([BATCH.md](BATCH.md)); two-person rule: not its author | **required**, two-person rule on |
| `batch.command` | a batch command (start, hold, restart, stop, abort…) and its reason | off |
| `batch.confirm` | an operator's confirmation of a batch phase and the values recorded | off |
| `batch.release` | the electronic batch record up to its release (length and head hash); two-person rule: not who started the batch | **required**, two-person rule on |
| `haccp.corrective_action` | the deviation and the action taken | **required** |
| `assessment.approve` | an OT security assessment's sign-off: frameworks, zones, the SHA-256 of its answers, compliance and gaps ([ASSESSMENT.md](ASSESSMENT.md)); two-person rule available (not the lead assessor) | **required** |
| `record.approve` | a report, a day's HACCP log, the validation pack, an access review… | **required**, two-person rule on |
| `access_review.sign` | the review's snapshot | **required** |

Each setting lists the **meanings** allowed (approved, reviewed, performed,
verified, released, responsible) and, where the record has an author, the
**two-person rule**: the author (for a recipe, whoever changed it last) cannot
sign it.

### Signing

An action that needs a signature and has none answers **428**
`signature_required` with what the dialog needs (action, record and its
hash, meanings, whether the user has MFA). The web UI then opens the
**signature dialog** — one component for every page, driven by the API
client — and sends the same request again with:

```json
{"signature": {"password": "…", "totp": "123456", "meaning": "approved", "reason": "lotto 2026-118"}}
```

in its body. The server runs the signing flow:

1. **who asks**: a person's own session; never the MCP server (requests
   marked `X-OpenEdge-Client: mcp`), an API key or an OAuth-delegated token
   → `signature_not_interactive`;
2. **the account**: an account marked shared cannot sign while the policy
   forbids it → `signature_shared_account`;
3. **the meaning** is one the action allows → `signature_meaning`;
4. **two-person rule** → `signature_two_person`;
5. **re-authentication** within the action: the password and, when the
   account has MFA, a TOTP code (used once; a recovery code is not accepted)
   → `signature_mfa_required`, `signature_reauth_failed`,
   `signature_account_locked`. Failures count towards the account lockout
   (5 → 30 minutes), and the password is asked only once every other check
   passed.

The signature is then written with its audit record (`esign.sign`) in one
transaction, and the action goes on. It holds the signer's **printed name**
(full name), username, the **date and time in UTC and in the
organization's time zone**, the **meaning**, the reason, the action, the
record and the **SHA-256 of its content**, whether MFA was checked, and the
hash of the signature's manifest line. Signatures are append-only.
`GET /api/compliance/signatures/:id` also says whether the record still has
the content that was signed (`current`).

Signatures are shown in the UI (Compliance → Firme elettroniche, the HACCP
deviations, the access reviews, the validation pack), in the HACCP log, and
exported (`/api/compliance/signatures/export.csv`).

A recipe is **released** from the recipes page (pen icon: `record.approve`
on the recipe, i.e. `recipe.release`); with `require_release` only a recipe
whose current content carries a release signature can be loaded
(`409 recipe_not_released` otherwise).

Writes that arrive where nobody can sign — MQTT `sys/write`, rules, the
namespace's `_set`, Sparkplug DCMD, i3X — are **refused** for a tag whose
writes need a signature, and the refusal is audited.

### Account controls

**Compliance → Firme elettroniche → Politica account** (`/api/compliance/account-policy`,
administrators), for the organization's users while `esignature` is on:

- **password policy**: minimum length (12 at least, the product's floor),
  character classes required, maximum age (an expired password confines the
  next session to changing it);
- **session timeout**: an idle session ends after N minutes (per server, in
  memory); a session older than the re-authentication interval ends
  whatever its activity (the token's issue time);
- **shared accounts**: mark an account as shared; a shared account cannot
  sign while the policy forbids it (the default);
- **unique users**: usernames are unique across the platform; accounts are
  disabled or deleted, never renamed for another person (a procedure — the
  audit trail keeps the old user id).

### Periodic access review

Every `access_review_days` (90 by default) a job opens a review for each
organization: a snapshot of its users with role, permissions, MFA, shared
and locked state, last sign-in. An administrator reviews it (Compliance →
Firme elettroniche → Revisione accessi) and **signs it off**
(`access_review.sign`); a review can also be opened at any time.

## Retention and integrity

### Policies and legal holds

Without a policy nothing is deleted. A **retention policy** (Compliance →
Conservazione dati, administrators) keeps a class of data N days:

| Class | What is deleted | Archive |
|---|---|---|
| `history` | `tag_history` rows of a tag group (or of every tag) | one JSON Lines file per tag, the rows exactly as deleted |
| `audit` | the oldest records of the organization's chain, as a prefix | the records with their hashes (verifiable on their own); the chain keeps the link (`purged_through_seq`/`hash`) and records `audit.purge` |
| `reports` | generated reports (archive and files) | the archive entries and the PDF/Excel files |

A **legal hold** (a name, a class or all, optionally tags, a span of time)
keeps any policy from deleting what it covers until it is released.

Each run (once a day per policy, or *Applica ora*) builds the archive
**before** deleting — for history and reports the rows are deleted and
archived in the same transaction — as a zip with `records/…`, `manifest.json`
(organization, policy, cutoff, holds respected, each file's SHA-256 and row
count, the public key) and `manifest.sig` (Ed25519 over the manifest). The
archive is kept in the database, or as a file under
`OPENEDGE_COMPLIANCE_ARCHIVE_DIR` when set (recommended: storage outside the
database server). It can be downloaded and verified on the server (`GET
…/archives/:id/verify`), by upload (`POST …/archives/verify`), or offline:

```python
import base64, hashlib, json, zipfile
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey
z = zipfile.ZipFile("archive.zip"); m = z.read("manifest.json"); man = json.loads(m)
Ed25519PublicKey.from_public_bytes(base64.b64decode(man["public_key"])).verify(base64.b64decode(z.read("manifest.sig").strip()), m)
assert all(hashlib.sha256(z.read("records/" + f["name"])).hexdigest() == f["sha256"] for f in man["files"])
```

**The platform's own history retention** (`historian_retention_days`,
TimescaleDB `drop_chunks`) deletes history without archiving and knows
nothing of legal holds. With compliance retention in use set it to 0 or
beyond the longest policy; the retention page warns when it is set.

### History integrity proofs

Once a day has settled (`OPENEDGE_HISTORY_PROOF_SETTLE_HOURS`, 6, after
midnight UTC), each tag group of an organization (or "all" its historized
tags when it has no group) gets a **proof**: per tag the row count, minimum,
maximum, first and last time and the SHA-256 of its rows in time order,
hashed into one digest and signed. A day is proven once. `POST
/api/compliance/integrity/proofs/:id/verify` recomputes the day and lists
the tags whose history changed (rows changed, removed or added). Late data
for a proven day (an edge box that was offline longer than the settle
period) shows as a change: set the settle period beyond the longest
expected outage.

## HACCP

A **critical control point** (CCP) has a kind (cold room, freezer, blast
chiller, cooking, hot holding, other), the hazard, a location, critical
limits (lower, upper or both: a value on the limit is within it), a
monitoring frequency, a deviation delay (how long out of limits before it is
a deviation: a door opened for a moment is not) and the planned corrective
action. It reads a tag, or is read by hand.

- **Monitoring**: a job on the active server (`OPENEDGE_HACCP_TICK_SECONDS`,
  15) reads each point's tag and writes a monitoring record (value, limits
  of the time, within or not) at the point's frequency and whenever the
  value crosses a limit either way. Records are append-only.
- **Deviation**: out of the limits for the delay, a deviation opens and a
  **critical ISA-18.2 alarm** (`haccp_ccp`) is raised on the tag, through
  the path every alarm takes (console, notifications, escalation, the
  namespace). Back within the limits, the alarm clears and the deviation
  ends.
- **Corrective action** (mandatory): what was done, by whom and the product
  disposition (released, reworked, discarded, held, not applicable), signed
  when `esignature` is on (`haccp.corrective_action`, required by default).
  A deviation is closed once it has ended **and** has an action; until then
  the HACCP page and `GET /api/haccp/status` list it as "corrective action
  required".
- **Verification**: record reviews, thermometer calibrations, observations,
  with their result.
- **Manual readings** for points without a sensor: **HACCP → Lettura
  manuale** (`/haccp/reading`), a form made for the phone (the installed
  app): the points to read first, one large field, the limit beside it; a
  reading out of the limits opens a deviation at once (an alarm too when the
  point has a tag).
- **Monitoring gaps**: spans longer than the frequency (plus a tenth)
  without a record are reported (`GET /api/haccp/gaps`, the log).

**The HACCP log** for inspections is a report section, `haccp_log`, of the
report engine ([REPORTS.md](REPORTS.md)): monitoring records with their
outcome, deviations with their corrective actions written out in full with
product disposition, performer and electronic signature, verifications, and
the monitoring gaps of the period. The shipped template
`haccp-daily-log` (Report → Report programmati) makes it a daily PDF,
scheduled and emailed like any report. A day's log can be approved with a
signature (`record.approve` on `haccp_log`, record id `YYYY-MM-DD`).

## Validation pack (IQ/OQ)

**Compliance → Pacchetto di convalida** (`GET
/api/compliance/validation-pack?format=pdf|md`, `openedge compliance
validation-pack`): a document for the customer's validation team, generated
from the running system:

1. system description (version, commit, database, TimescaleDB, signing key
   fingerprint, chain head and last verification);
2. configuration snapshot (modules, signature actions, account policy,
   users summary, retention policies and holds, CCPs, plant size);
3. an IQ checklist with blank results;
4. OQ test scripts, each referring to the automated tests that exercise it
   (`test/acceptance/compliance.sh`, `go test ./internal/compliance/...`);
5. the traceability matrix below (requirement → function → test →
   customer's part);
6. an approval page.

It opens with, and is: **a template, not a certification**. It can be
approved with an electronic signature (`record.approve` on
`validation_pack`).

## Part 11 / Annex 11 mapping

| Requirement | OpenEdge | Tests | The customer |
|---|---|---|---|
| 11.10(a), Annex 11 §4 — validation | automated acceptance and unit tests; IQ/OQ template | OQ-01…14 | URS, risk assessment, IQ/OQ/PQ execution and approval |
| 11.10(b), Annex 11 §8 — accurate and complete copies | audit export with hashes (CSV/JSON), PDF/Excel reports, signed archives | OQ-07, OQ-11 | |
| 11.10(c), Annex 11 §17 — protection and retrieval through retention | retention per class, legal holds, signed archives before deletion, history proofs | OQ-11, OQ-12 | retention periods; archive and anchor storage outside the database; backups and restore tests |
| 11.10(d), Annex 11 §12.1 — access limited to authorized individuals | users, roles, granular permissions, MFA, lockout, session timeout, re-authentication interval | OQ-03, OQ-13 | grant on need, MFA where required, run the access review |
| 11.10(e), Annex 11 §9 — secure, time-stamped audit trail, changes do not obscure entries | database-written hash chain, append-only triggers, every change and export recorded, verification job, signed anchors | OQ-06, OQ-07, OQ-08, OQ-14 | review the trail with the records; keep the anchors |
| 11.10(f) — sequencing checks | signature-required actions, released-recipe-only loads, corrective action required after a deviation | OQ-01, OQ-09 | |
| 11.10(g) — authority checks | role, permission and module checks on every route | OQ-13 | |
| 11.10(h) — device checks | per-organization MQTT logins and ACLs, edge API keys, tag ownership on writes | OQ-13 | |
| 11.10(i), Annex 11 §2 — training | — | | train users, keep records |
| 11.10(j) — accountability policy for signatures | — | | adopt the policy, signers acknowledge it |
| 11.10(k), Annex 11 §10 — documentation and change control | configuration snapshot; configuration changes in the trail | OQ-07 | change control of versions and configuration |
| 11.50, Annex 11 §14 — signature manifestation | printed name, UTC and local time, meaning, reason, on screen and in exports | OQ-02 | |
| 11.70, Annex 11 §14 — signature/record linking | record content hash; append-only signatures; `esign.sign` in the chain | OQ-02, OQ-07 | |
| 11.100(a) — unique to one individual | unique usernames, shared accounts refused for signing | OQ-04 | no shared or reassigned accounts |
| 11.100(b)–(c) — identity verification; certification to FDA | — | | verify identities; send the certification letter |
| 11.200(a) — two components, all at each signing | password (and TOTP with MFA) entered at every signature | OQ-02, OQ-03 | |
| 11.200(a)(2), 11.300 — only genuine owners; code/password controls | re-authentication per signature, lockout, no signature from the MCP server, API keys or delegated tokens; password policy, maximum age, MFA, access review | OQ-03, OQ-05 | manage lost tokens and recovery codes; review security events |
| Annex 11 §7.1 — data security and accuracy checks | history integrity proofs, chain verification, archive checksums | OQ-07, OQ-12 | physical security |
| Annex 11 §7.2 — backups | `scripts/backup.sh`; verify the chain after a restore | | schedule backups, test restores |
| Annex 11 §11 — periodic evaluation | access reviews, verification history | | evaluate the system periodically |
| Annex 11 §12.4 — identity and time of data changes | audit trail with user, organization, time and route | OQ-07 | |
| Annex 11 §16 — business continuity | active/standby ([HIGH_AVAILABILITY.md](../deploy/HIGH_AVAILABILITY.md)) | | define and test continuity |
| Reg. (EC) 852/2004 art. 5 — HACCP | CCPs, monitoring, deviations as alarms, corrective actions, verifications, records, HACCP log | OQ-09, OQ-10 | hazard analysis, limits, training |

## What remains the customer's

- **Validation** of the system for its intended use (URS, risk assessment,
  IQ/OQ/PQ, approval) and **change control** afterwards. The validation pack
  is a starting point.
- **Procedures and policies**: the signature accountability policy
  (11.10(j)), identity verification before issuing accounts, the FDA
  certification letter (11.100(c)), training records, record review, the
  HACCP plan and hazard analysis.
- **Infrastructure**: a database role that does not own its tables;
  anchors and archives on storage the database administrator cannot
  rewrite; NTP on servers and edge boxes; TLS; backups and tested restores;
  physical security.
- **Account hygiene**: one account per person, prompt removal of leavers,
  MFA for whoever signs, the periodic access review signed off.
- **SSO**: accounts that sign in only through SSO have no local password to
  re-enter; give signers a local password (and MFA) or keep signing to local
  accounts.

## API

All under `RequireAuth` and the organization context; another
organization's ids answer 404.

| Method | Path | Who | What |
|---|---|---|---|
| GET | `/api/compliance/audit/records` | `can_view_audit` | the trail: `action` (prefix), `username`, `from`, `to`, `success`, `q`, `before_seq`, `limit` |
| GET | `/api/compliance/audit/export` | `can_view_audit` | `format=csv\|jsonl`, same filters |
| GET | `/api/compliance/audit/status` | `can_view_audit` | head, last verification, last anchor, signing key |
| POST | `/api/compliance/audit/verify` | `can_view_audit` | `{anchor?}` → result, first broken link |
| GET / POST | `/api/compliance/audit/anchors` | `can_view_audit` / admin | list / sign the head now |
| GET | `/api/compliance/audit/signing-key` | all | Ed25519 public key and fingerprint |
| GET / POST / PUT / DELETE | `/api/compliance/retention/policies[/:id]` | admin | policies; `POST …/:id/run` applies one now |
| GET / POST | `/api/compliance/retention/holds` | admin | `?all=true` with the released; `POST …/:id/release` |
| GET / POST / PUT / DELETE | `/api/compliance/retention/tag-groups[/:id]` | admin | |
| GET | `/api/compliance/retention/archives[/:id/download\|/:id/verify]` | admin | `POST …/archives/verify` with a zip body |
| GET / POST | `/api/compliance/integrity/proofs` | `can_view_audit` / admin | list / prove a day `{day}`; `POST …/:id/verify` |
| GET | `/api/compliance/validation-pack` | admin | `format=pdf\|md\|json` |
| GET / POST | `/api/compliance/signatures` | all | list (`record_type`, `record_id`, `action`, `username`) / approve a record `{record_type, record_id, signature}` |
| GET | `/api/compliance/signatures/export.csv`, `/:id` | all | |
| GET / PUT | `/api/compliance/signature-actions[/:action]` | all / admin | catalog, settings, meanings |
| GET / PUT | `/api/compliance/account-policy` | admin | `PUT …/shared-accounts/:user_id {shared}` |
| GET / POST | `/api/compliance/access-reviews` | admin | `GET …/:id`, `POST …/:id/sign {notes, signature}` |
| GET | `/api/haccp/status`, `/records`, `/gaps`, `/deviations[/:id]`, `/verifications` | all | |
| GET / POST / PUT / DELETE | `/api/haccp/ccps[/:id]` | all / admin | |
| POST | `/api/haccp/ccps/:id/readings` | all | `{value, note}` |
| POST | `/api/haccp/deviations/:id/corrective-action` | all | `{action_taken, product_disposition, disposition_note, signature?}` |
| POST | `/api/haccp/verifications` | all | `{ccp_id, kind, result, note}` |

## CLI and MCP

```bash
openedge compliance status
openedge compliance verify [--anchor anchor.json]      # exit 3 when broken
openedge compliance audit --action esign. --from 2026-12-01
openedge compliance export --format jsonl -o trail.jsonl
openedge compliance anchor -o anchor-$(date +%F).json   # keep it outside
openedge compliance signing-key
openedge compliance signatures --record-type recipe --record-id 3
openedge compliance signature-actions
openedge compliance signature-action-set tag.write --required --tags 12,13
openedge compliance retention policies|policy-save -f p.json|run 2|holds|hold-create -f h.json|hold-release 1|archives|archive-download 4 -o a.zip|archive-verify 4
openedge compliance proofs | proof-verify 9
openedge compliance access-reviews
openedge compliance validation-pack --format pdf -o iq-oq.pdf
openedge compliance haccp status|ccps|ccp-save -f ccp.json|deviations --status open|records --ccp 2|reading 2 3.5 --note "sonda"
```

Nothing in the CLI signs. MCP tools, all read-only: `verify_audit_chain`,
`list_audit_trail`, `list_signatures`, `list_signature_actions`,
`get_haccp_status`, `list_haccp_deviations`, `list_retention_policies`,
`verify_history_integrity`, `list_access_reviews`. **The MCP server never
signs**: no tool takes a signature or a password, a `signature` in a tool
call's arguments is dropped, and every request it makes carries
`X-OpenEdge-Client: mcp`, for which the core API refuses any signature
(tested: `TestMCPNeverSigns`, the acceptance run).

## Configuration

| Variable | Default | |
|---|---|---|
| `OPENEDGE_AUDIT_ANCHOR_DIR` | — | where the daily anchors are written (outside the database) |
| `OPENEDGE_AUDIT_ANCHOR_HOURS` | 24 | anchor interval |
| `OPENEDGE_AUDIT_VERIFY_HOURS` | 6 | chain verification interval |
| `OPENEDGE_COMPLIANCE_SIGNING_KEY_FILE` | — | Ed25519 seed (32 bytes, raw or base64); without it a key derived from `JWT_SECRET` |
| `OPENEDGE_COMPLIANCE_ARCHIVE_DIR` | — | where retention archives are written; without it, in the database |
| `OPENEDGE_HISTORY_PROOF_SETTLE_HOURS` | 6 | hours after midnight UTC before a day is proven |
| `OPENEDGE_COMPLIANCE_TICK_SECONDS` | 300 | how often the compliance jobs look for work |
| `OPENEDGE_HACCP_TICK_SECONDS` | 15 | HACCP monitoring interval |

## Tests

- `internal/compliance/chain`: the canonical form (lengths in bytes, NULL
  versus empty, no ambiguity), the walker pinpointing a changed record, a
  re-hashed one, a removed one, swapped ones, records removed at the end, a
  purged prefix; against Postgres (`OPENEDGE_TEST_DSN`): the Go canonical
  form equals the database's for every record, UPDATE/DELETE/TRUNCATE
  refused (and a user's deletion leaves the records alone), a row changed or
  deleted behind the triggers found at its sequence number, pre-existing
  rows chained after a genesis, anchors and a purge.
- `internal/compliance/esign`: the signing flow step by step (not
  interactive, shared account, meaning, two-person rule, re-authentication
  failures, the password asked last), password policy, session verdicts;
  against Postgres through the HTTP gate: 428, wrong password counted
  towards the lockout, MCP header and delegated tokens refused, a signature
  stored and chained, MFA required and a code used once, access reviews.
- `internal/compliance/retention`: purge intervals with holds (released,
  open-ended, other tags, all classes), the audit prefix, archives that
  verify and do not once changed, digests; against Postgres: history
  archived and deleted outside a hold, an audit prefix purged with the chain
  still verifying, a proof that names the changed tag.
- `internal/compliance/haccp`: limits (a value on the limit is within),
  monitoring gaps, due records and deviation delay; against Postgres: a cold
  room's excursion, deviation, alarm, corrective action, closing, a manual
  reading, the HACCP log rendered to PDF, the module switched off.
- `services/cli`: `TestMCPNeverSigns`.
- `test/acceptance/compliance.sh` (sourced by `test/acceptance/run.sh`): the
  OQ scripts of the validation pack, end to end on the real binaries.
