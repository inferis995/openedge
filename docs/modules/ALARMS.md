# Alarm management (ISA-18.2 / IEC 62682)

Alarms are part of the core (module `alarms` in `internal/modules`): always
on, for every organization. The drivers, the rules (`docs/modules/CALCULATED_TAGS.md`)
and the BACnet devices raise and clear them as before; on top of that the
platform runs the alarm lifecycle of ISA-18.2 / IEC 62682: acknowledgement
with a comment, shelving, out of service, suppression by design, priorities
with response times, the rationalization of each alarm, escalation with
on-call rotations, and the performance figures of the alarm system.

- Code: `internal/alarms` (the rules: `isa.go` state machine and settings,
  `escalation.go` timing, `oncall.go` rotations, `kpi.go` figures, all pure
  and tested on a fake clock), `internal/alarms/workflow` (the database and
  the worker), `internal/handlers/alarm_workflow.go` (API),
  `services/core-api/alarm_workflow.go` (wiring: namespace, WebSocket,
  webhooks, notification channels), `internal/db/alarm_workflow.go`
  (migration).
- UI: **Monitoraggio → Allarmi** (the console), **Impostazioni → Notifiche →
  Escalation e reperibilità** (`/settings/notifications/escalation`; the old
  `/alarm-escalation` redirects there), **Report e analisi → KPI allarmi**
  (`/alarm-kpis`), and the *Razionalizzazione* section of each alarm in the
  tag's alarm dialog.
- CLI: `openedge alarms console|ack|shelve|unshelve|show|kpi|oncall`; MCP
  tools below.

## States

One `alarm_events` row is one **occurrence**. Its `status` column keeps the
values it always had (`ACTIVE`, `ACKNOWLEDGED`, `CLEARED`) for every reader
and writer; the ISA-18.2 state is derived from `clear_time`, `ack_time`,
`ack_required` and `hidden_by`:

| State | Meaning | |
|---|---|---|
| `UNACK` | active, not acknowledged | status `ACTIVE` |
| `ACKED` | active, acknowledged | status `ACKNOWLEDGED` |
| `RTNUN` | back to normal, not acknowledged: stays on the console until someone acknowledges it | status `CLEARED`, `ack_time` NULL |
| `NORM` | back to normal and acknowledged (or never needing it) | status `CLEARED` |
| `SHLVD` | shelved: put aside by an operator for a while, with a reason | overlay |
| `DSUPR` | suppressed by design: its machine is not running, or a rule says so | overlay |
| `OOSRV` | out of service: removed by an administrator (maintenance) | overlay |

```
            raise                 ack                  clear
  NORM ───────────▶ UNACK ───────────────▶ ACKED ─────────────▶ NORM
                      │                                          ▲
                      │ clear                         ack        │
                      └────────▶ RTNUN ──────────────────────────┘
                                 (ack_required; otherwise NORM)

  close (administrator, with a note): any open state ──▶ NORM
```

The overlays belong to the **alarm point** — a definition, or a tag's alarm
of one type when no definition describes it (a rule's, a BACnet device's, an
SPC characteristic's, type `spc`, [MES.md](MES.md#spc); an HVAC fault's, type `fdd`,
[BUILDINGS.md](BUILDINGS.md); an AGL circuit's or a BHS line's, types `agl` and `bhs`,
[AIRPORT.md](AIRPORT.md)) —
not to one occurrence: a shelved point stays shelved when it clears and
raises again. Out of service beats shelved beats suppressed. While hidden an
occurrence keeps its core state (shown again when the overlay ends), is not
on the default console, is not notified and does not escalate. An occurrence
raised while hidden is recorded with `annunciated = false` and does not count
in the KPIs; one that comes back on screen still active is announced then
(the notification channels hear of it) and its escalation starts.

A comment is at most 500 characters. Acknowledging needs a comment for the priorities the organization lists
(`ack_comment_priorities`) and for the definitions that ask
(`ack_comment_required`): otherwise `400 comment_required`. An out-of-service
alarm cannot be acknowledged (`out_of_service`); a shelved one can.

`rtn_ack_required` (default on) is what makes `RTNUN`: off, an alarm back to
normal just ends. The setting is applied to new occurrences when they are
raised.

### Existing data

The migration (`MigrateAlarmWorkflow`, idempotent) adds the columns and maps
what is there: rows already back to normal and never acknowledged get
`ack_required = false` (they were finished under the old rules and must not
flood the console as `RTNUN`), every row gets its priority from its severity,
and the transition log starts with the raises, acknowledgements and clears of
the last 90 days.

Saving a tag's alarms (`PUT /api/tags/{id}/alarms`) now updates the
definitions **in place by id**: an alarm keeps its id, so its open
occurrence, its shelf, its history and the copy on an edge box stay attached.
Only the definitions left out are deleted, and their open alarms cleared
(`cleared_by` the user, `clear_note` "alarm definition deleted"). It used to
delete and re-create the whole set, clearing every open alarm of the tag.

## Who and when: the log

`alarm_transitions` records every transition with who did it, when and why:

| `action` | Written by |
|---|---|
| `raise`, `clear`, `ack`, `close` | a trigger on `alarm_events`, whoever writes the row (drivers, rules, BACnet devices, the comm-loss sweep, core-api) |
| `shelve`, `unshelve`, `out_of_service`, `return_to_service` | core-api (`by` the user, or `system` with `expired`) |
| `suppress`, `unsuppress` | core-api's worker (`by` system, the reason: `machine setup`, `rule "x" active`) |
| `escalate` | the worker, with the level, the policy and the recipients reached (`detail`) |
| `note` | a user (`POST /api/alarms/{id}/notes`) |

Acknowledgements, shelving, removals from service, closes and every
configuration change are also in the audit log (`alarm.ack`,
`alarm.shelve`, `alarm.out_of_service`, `alarm.close`, `alarm.settings`,
`alarm.escalation_policy.*`, `alarm.oncall_*`), the tamper-evident trail of
the Compliance pack ([COMPLIANCE.md](COMPLIANCE.md)). An organization may
require an electronic signature to close an alarm (`alarm.close`): the close
then answers 428 until the request carries one. A HACCP deviation raises a
critical alarm of type `haccp_ccp` on its control point's tag.

## Priorities and rationalization

Priority 1 (critical) to 4 (low). A definition sets its own or takes it from
its severity (critical 1, high 2, warning 3, info 4); a rule's alarm takes it
from its severity. Each priority has a **response time** (to acknowledge;
default 5, 15, 30, 60 minutes) and a **longest shelving** (default 1, 4, 8,
24 hours); a definition can set its own response time. The console marks an
alarm not acknowledged within its time as *overdue*.

The definitions carry the rationalization of ISA-18.2's master alarm database:
`cause`, `consequence`, `corrective_action`, `priority`, `response_time_s`,
`ack_comment_required`, `escalation_policy_id`, `suppress_when_not_running`,
`suppress_rule_id`. `GET /api/alarms/definitions` lists the organization's
whole database, with `rationalized` true when priority, cause, consequence
and corrective action are all set. The operator sees them in the alarm's
details and in every escalation message.

## Shelving, out of service, suppression

- **Shelve** (operators with the acknowledge permission): `POST
  /api/alarms/shelve {"ids": [..] | "targets": [{"tag_id", "definition_id"
  | "alarm_type"}], "minutes" | "duration_s", "reason"}`. A reason is
  required; longer than the priority's maximum is refused
  (`shelve_too_long`). The worker ends a shelf when its time is up
  (`unshelve` by `system`, `expired`). `POST /api/alarms/unshelve` ends it
  early.
- **Out of service** (administrators): `POST /api/alarms/out-of-service
  {"ids" | "targets", "reason", "until"?}`, `POST
  /api/alarms/return-to-service`. No time limit unless `until` is given.
- **Suppressed by design**, per definition:
  - `suppress_when_not_running`: while the **machine** of the alarm's tag
    (`assets`, the first one by id that holds the tag) is in any state but
    `running` — its state tag, or the state set through `PUT
    /api/uns/machines/{id}/state`, the same state the namespace publishes on
    `…/{machine}/_state`. A machine whose state nobody knows does not
    suppress: an alarm is never hidden on a guess.
  - `suppress_rule_id`: while that **rule** (`docs/modules/CALCULATED_TAGS.md`) is
    active — any expression over the organization's tags, with a duration
    and hysteresis, e.g. `velocita < 10 || tag("in avviamento") == 1`.

  The worker judges these every two seconds and at every raise.

## Escalation

An **escalation policy** of the organization: levels, each with a delay from
the moment the alarm came on screen and whom to tell — users (by email),
on-call schedules (whoever is on call then), notification channels
(`email`, `telegram`, `slack`, `teams`, `pagerduty`, the platform's) and
email addresses — repeated `repeat_count` more times, each
`repeat_interval_s` after the last level. It stops when the alarm is
acknowledged, and also when it returns to normal with `stop_on_clear`
(default); a shelved, suppressed or removed alarm stops escalating and starts
again from level 1 if it comes back on screen still unacknowledged.

An alarm escalates by its definition's policy, or else by the organization's
first enabled policy (by id) whose `priorities` contain its priority (an
empty list: all). An alarm no policy covers is only notified as before, on
the platform's channels. Level 1 with delay 0 adds the policy's recipients to
that notification.

The worker runs on the active server only (`internal/cluster`, observed: it
never takes the role) and claims each due escalation `FOR UPDATE SKIP
LOCKED`, so two servers never send a level twice. A server that was down
sends the level where the escalation stands, not every level it missed.
Emails go through the platform's SMTP relay (System → Notifications); a
maintenance window of the organization silences the channels.

```json
{"name": "Critici", "priorities": [1, 2], "enabled": true, "stop_on_clear": true,
 "repeat_count": 1, "repeat_interval_s": 1800,
 "levels": [
   {"delay_s": 0,   "schedule_ids": [1]},
   {"delay_s": 900, "user_ids": [4], "channels": ["slack", "pagerduty"]},
   {"delay_s": 2700, "emails": ["direttore@cliente.it"]}]}
```

## On-call

An **on-call schedule** rotates its participants (users of the organization,
in order) by day or by week, handing over at a local time (`handoff_time`,
and `handoff_weekday` for weekly, 0 Sunday … 6 Saturday) in its time zone,
from `start_date`. Days are counted on the zone's calendar, never as 24-hour
spans: across the change to and from summer time a handover at 08:00 stays at
08:00 and that shift is 23 or 25 hours long; a handover inside the hour the
clocks skip is one boundary all the same. **Overrides** put somebody else on
call for a while (a swap, a holiday); the latest one given wins.

`GET /api/alarms/oncall/now?schedule_id=&at=` says who is on call now (or at
an instant), with email, from and until.

## KPIs

`GET /api/alarms/kpi?from=&to=&site_id=&area_id=` (the last 24 hours by
default) over the alarms **raised** in the period and **annunciated**:

| Figure | |
|---|---|
| `avg_per_10min`, `avg_per_hour`, `avg_per_day` | per operator position (`operator_positions`); ISA-18.2: acceptable ~1 / 6 / 144, manageable ~2 / 12 / 288 |
| `max_per_10min`, `max_per_hour` | the peaks |
| `percent_time_in_flood` | % of the 10-minute intervals (from `from`) with more than `flood_threshold` (10) alarms; target < 1 % |
| `top`, `top10_percent` | the ten most frequent alarm points (bad actors) and their share; target < 5 % |
| `chattering` | points with `chatter_count` (3) activations within `chatter_window_s` (60 s) |
| `fleeting_count`, `fleeting` | back to normal within `fleeting_seconds` (2 s) |
| `stale_count`, `stale` | active now for more than `stale_hours` (24 h) |
| `standing_count` | active now (not hidden) |
| `mtta_s`, `mttr_s`, `acked_within_target_pct` | mean time to acknowledge and to return to normal; % acknowledged within the response time |
| `shelved_count`, `suppressed_count`, `out_of_service_count` | points off the screen now |

The thresholds are the organization's settings. The same figures go into a
scheduled report with the section type **`alarm_kpi`** (`docs/modules/REPORTS.md`):
tiles and the bad-actor and chattering tables, in PDF and Excel.

## Real time, namespace, webhooks

A webhook's URL follows the platform's outbound policy (docs/modules/MES.md
"Outbound connections"): not this server, a link-local address or a cloud
metadata service, nor a private network while `outbound_block_private` is
true; checked when it is saved and again at every delivery.

Every transition is published:

- on the realtime **WebSocket** (`/api/ws/realtime`), next to the tag values,
  as `{"kind": "alarm", …}` with the payload below (the console reloads on
  it; a message with a `kind` is never a tag value);
- on the **Unified Namespace**, `…/{machine}/_events/alarm`, not retained.
  The payload keeps every field it had (`event_id, tag_id, measure, status,
  previous, alarm_type, severity, message, value, threshold, by, ts`) and adds
  `state`, `previous_state`, `transition`, `priority`, `comment`, `until` (a
  shelf's end, ms), `escalation_level`, `definition_id`. Sparkplug B is
  unaffected;
- to the **webhooks** subscribed to `alarm.acknowledged`, `alarm.shelved`
  (shelved or out of service), `alarm.unshelved`, `alarm.escalated`, besides
  `alarm.active` and `alarm.cleared` as before.

```json
{"event_id": 812, "tag_id": 4, "measure": "temperatura", "status": "ACKNOWLEDGED", "previous": "ACTIVE",
 "state": "ACKED", "previous_state": "UNACK", "transition": "ack", "priority": 1,
 "by": "mrossi", "comment": "bypass aperto", "ts": 1765060000000}
```

## API

All under `RequireAuth` and the organization of the request
(`X-Organization-ID` for a global administrator); every query is scoped to
it. Reads for every member; acknowledging, notes and shelving need the
acknowledge permission (`can_ack_alarms`; administrators always); out of
service, closing and configuration need an administrator.

| Method | Path | |
|---|---|---|
| GET | `/api/alarms/console` | `state`, `priority`, `site_id`, `area_id`, `asset_id`, `tag_id`, `q`, `include_hidden` |
| GET | `/api/alarms/{id}` | one alarm: where it comes from (tag, unit, gateway, area, site — the mobile page and push deep links), its state, rationalization, shelf, escalation and log |
| POST | `/api/alarms/{id}/ack` | `{"comment"}` optional unless required; answers `state` |
| POST | `/api/alarms/ack` | `{"ids", "comment"}`, each alarm answers on its own |
| POST | `/api/alarms/{id}/notes` | `{"note"}` |
| POST | `/api/alarms/{id}/close` | `{"note"}` (administrators) |
| POST | `/api/alarms/shelve`, `/api/alarms/unshelve` | as above |
| POST | `/api/alarms/out-of-service`, `/api/alarms/return-to-service` | administrators |
| GET | `/api/alarms/shelved` | open shelves and removals |
| GET | `/api/alarms/definitions` | the master alarm database |
| GET | `/api/alarms/kpi` | the figures |
| GET/PUT | `/api/alarms/settings` | the organization's settings (PUT: only the fields given) |
| GET/POST, GET/PUT/DELETE | `/api/alarms/escalation-policies`, `…/{id}` | |
| GET/POST, GET/PUT/DELETE | `/api/alarms/oncall/schedules`, `…/{id}` | |
| POST, DELETE | `/api/alarms/oncall/schedules/{id}/overrides`, `…/{oid}` | `{"user_id", "starts_at", "ends_at", "reason"}` |
| GET | `/api/alarms/oncall/now` | `schedule_id`, `at` |

Errors are `400` with `code`: `comment_required`, `nothing_to_acknowledge`,
`out_of_service`, `shelve_too_long`, `reason_required`, `note_required`,
`invalid_policy`, `invalid_schedule`, `invalid_settings`; another
organization's alarm, policy or schedule is `404`. The i3X acknowledgement
(`POST /api/i3x/v1/alarms/{id}/acknowledge`) goes through the same path and
takes the same optional `comment`.

## CLI and MCP

```bash
openedge alarms console --state UNACK,RTNUN --priority 1,2
openedge alarms ack 812 813 --comment "bypass aperto"
openedge alarms shelve 812 --minutes 30 --reason "sensore in taratura"
openedge alarms show 812
openedge alarms kpi --hours 168
openedge alarms oncall
```

MCP tools: `list_alarms_by_state`, `get_alarm_details`, `acknowledge_alarms`,
`shelve_alarms`, `unshelve_alarms`, `get_alarm_kpis`, `get_oncall_now`;
`acknowledge_alarm` takes an optional `comment`.

## Limits

- Escalation reaches the users a level names (directly or on call) by email
  and, when Web Push is on (docs/modules/MOBILE.md), on the phones they subscribed,
  whatever their push preferences: the policy chose them. The platform has
  no per-user phone number or chat address. The channels (Telegram, Slack, Teams, PagerDuty) are the
  organization's, as configured in System → Notifications.
- An alarm closed by hand whose condition is still true in its driver is not
  raised again until it clears and comes back: the driver still tracks it.
- The KPIs work on the alarms of the period in memory (at most 500,000).
- `alarm_transitions` is kept like the audit log; it is not trimmed with the
  historian's retention.
