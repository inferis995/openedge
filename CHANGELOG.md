# Changelog

All notable changes to OpenEdge will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

How this file is kept (docs/development/RELEASES.md):

- Every change that a customer, an operator or an integrator could notice adds
  an entry under **`## [Unreleased]`**, in the pull request that makes it,
  under one of `Security`, `Added`, `Changed`, `Changed (action may be
  needed)`, `Deprecated`, `Removed`, `Fixed`, `Dependencies`.
- Cutting a release renames `## [Unreleased]` to `## [X.Y.Z] - YYYY-MM-DD`
  (`- LTS` appended for a long-term-support release) and opens a new, empty
  `## [Unreleased]` above it. The release workflow publishes that section as
  the GitHub release notes.
- A security fix names the advisory (GHSA / CVE) once it is public.
- Releases from v3.6.0 to v3.20.1 were tagged without a section of their own;
  their changes are in the sections around them and in the git history.

## [Unreleased]

### Security

- **Stricter access checks.** The update is recommended for every
  installation. The details are published with the release's advisory.

- **Passwords of the gateways are no longer shown.** Passwords, passphrases,
  tokens and SNMP communities of a gateway's connection come back from the API
  as `********`, in the pages and in the configuration export. Saving them
  back unchanged keeps the stored value. A configuration copied into a new
  gateway needs its passwords typed again (`400` names the fields).

- **A driver can do only what a driver does.** It signs in to the database with
  a role of its own, made by itself at the first start, which sees no users,
  passwords or tokens; the only key it is given opens the secrets of its own
  gateway; and its container runs without root, without Linux
  capabilities and with a read-only disk, its queue aside. `DRIVER_DB_CREDENTIALS`
  goes back to the server's login
  ([docs/deploy/DEPLOYMENT.md](docs/deploy/DEPLOYMENT.md#che-cosa-può-fare-un-driver)).

- **Redis asks for a password.** `make setup-env` makes it, on an installation
  that had none too, at the next `make start` or `make update`. On Coolify set
  `REDIS_PASSWORD` before the next deploy, which now stops without it; Redis
  there is the same image as everywhere else, and its volume can be emptied if
  it does not start (it holds current values only).

- **Passwords in the database are encrypted.** The passwords of the devices in
  the gateways' connections, the organizations' MQTT logins, the secrets of
  two-step verification and of webhooks were stored as they are:
  they are now encrypted with `ENCRYPTION_KEY`, those already there at the first
  start; of an invitation's link only the digest is kept. What each of them
  does if that key is lost is in
  [docs/deploy/DISASTER_RECOVERY.md](docs/deploy/DISASTER_RECOVERY.md#se-la-encryption_key-è-persa).

- **The monitoring's images are up to date, and one is gone.** Prometheus
  3.17, Alertmanager 0.35 and the exporters of PostgreSQL, Redis and the host
  had known critical vulnerabilities; the MQTT broker's exporter had five and
  no maintainer since 2021. core-api now gives those metrics itself, with the
  same names (`broker_*`). `make monitoring-up` replaces them and stops the old
  container.

- **An account limited to some sites or areas is limited everywhere.** The
  sites and areas given to a user used to shorten the lists of sites and areas
  and nothing else. Now the server applies them to every request: tags, live
  values, history, alarms, synoptics, recipes, commands, bookings, phone
  notifications, i3X, the CLI and agents. Orders, maintenance, quality and registers stay
  shared by the organization; what is about the whole organization answers
  `403` with the code `plant_scope`, and the page says so. New `openedge users
  limit`, and `--site`/`--area` in `openedge users create`. A site or an area
  cannot be deleted while it is all that somebody is limited to
  ([docs/getting-started/ROLES_AND_ONBOARDING.md](docs/getting-started/ROLES_AND_ONBOARDING.md#account-limitati-ad-alcuni-siti-o-aree)).

- **Two-step verification can be reset** by an administrator for who lost the
  phone and the recovery codes: Users › the shield, or `openedge users
  reset-mfa`. It ends the user's sessions and is in the audit log. New also
  `openedge users unlock`.

- **An API key opens one thing, and can end.** A key is made for a calendar, for
  the system that sends the bookings of the resources, for a fire or access
  panel, or for an edge box, and opens nothing else; it lasts a year unless you
  say otherwise, and the organization's administrators are told 14 and 2 days
  before. Making and revoking one is in the audit log. In Settings › Security ›
  API keys, `openedge api-keys`, and for agents `list_api_keys` and
  `delete_api_key`. A key made through the API must now say what it is for
  (`scopes`). The page now shows the new key, which it did not
  ([docs/reference/API.md](docs/reference/API.md#chiavi-api)).

- **The web pages have a Content Security Policy** and the usual protective
  headers: scripts only from OpenEdge itself. Imported HTML widgets keep
  working, in a frame of their own without access to the session. The
  interface's fonts are now part of the application: browsers no longer ask
  Google Fonts for them, which also makes them right on a plant without
  internet.

- **Exports are text to a spreadsheet.** In every CSV, what a spreadsheet would
  read as a formula gets an apostrophe in front, also where a program with
  another list separator would cut the cell; numbers are untouched, and the tag
  import removes the apostrophe it wrote.

- **Every image is signed and has its SBOM**, the passive OT sensor and the
  forecaster included, and the CLI is among the release's files. An image with
  a known critical vulnerability that has a fix is not published, and a release
  starts only from a commit whose checks passed. The code goes through static
  analysis (CodeQL, gosec) and a search for secrets at every change; the nightly
  scan covers the images of others (PostgreSQL, Mosquitto, Redis, Grafana…)
  ([docs/development/DEPENDENCY-SECURITY.md](docs/development/DEPENDENCY-SECURITY.md)).

- **Mosquitto 2.1.4.** Versions 2.1.0 to 2.1.2 can be taken over without a
  password (CVE-2026-110486). `make update` says so when it finds one, and
  replaces it. Every third-party image now has a precise version; `.env` can
  override those of the database, the broker, Redis and the proxies.

- **Backups can be encrypted.** With an age public key in the settings only
  your private key, which OpenEdge never stores, opens them. The secret of the
  S3 copy is stored encrypted, and no key is written to the logs.

- Connections that never finish sending their headers are closed after 10
  seconds. Broker logins, webhook addresses and bot tokens no longer appear in
  the logs or in the errors of a notification.

### Fixed

- **Command line options that did not start from their default.**
  `openedge compliance export` asked for `md` instead of `csv`, `openedge fdd
  replay` for 0 hours instead of 24, `openedge assessment create` for no
  language instead of `it`.

- **A write is done when the device has the value.** A command used to be
  "done" when it left the server. Now the driver reads the value back, and the
  answer says which of three things happened: the device has it, it was sent
  and nobody confirmed in time (`202`), or it was not written and why. A command
  that waited too long, or that a restart left behind, is not given later, and
  none is given twice. One audit record per command.

- **A bad reading is no longer a zero.** A device that does not answer, a
  broken wire, a wrong address or a silent source could leave a zero, or the
  last value as if it were good. Every value now carries its quality and the
  reason, and a bad one keeps the last good value beside it.

- **Changing a tag no longer restarts its gateway.** The driver takes the
  change at once and keeps its connection to the device. Readings keep to the
  clock, and those that do not fit in their time are counted.

- **A tag is saved whole**, whichever way it is written: the import, the
  templates and the edge box each dropped some of its settings.

- **A tag under a legal hold cannot be deleted**, alone or with its gateway,
  area, site or organization, until the hold is released.

- **The history's own jobs always find a process to run in.** Rollups,
  compression and retention shared 8 processes with the parallel queries and
  could be put off under load; PostgreSQL now has 27 (`max_worker_processes`
  in `postgres/postgresql.conf`).

- **The history knows what a tag was worth at every moment, also when it sends
  one reading every eight hours.** The value in force when a period begins is
  part of it, a value lasts until the next one, and time without data is a gap
  that no line crosses and no average counts. Averages, minimums, totals and
  times in a state are weighted by time: before, they counted rows, and a
  value that did not change for a shift weighed as much as one that lasted a
  second. A counter's increase includes its resets and rollovers.

- **A jump is drawn as a jump.** When a tag that was steady changes, the
  reading held just before the change is stored too. Before, the line rose
  slowly from the last stored reading, up to ten minutes earlier, and the
  average was wrong with it.

- **When the whole server is off, the trend shows a gap.** After a power cut
  every curve went on at its last value until the server was back. Now each
  value ends when the broker was last seen and is taken up again when its
  gateway is back; the outage is among the events of the history (`OpenEdge
  was off`).

- **Readings with a wrong time.** Those older than what is kept, from a log
  that is being emptied, are left out and counted; those of a device whose
  clock is years behind, or drifts, are stored at the time they arrive.
  Corrections and late readings are stored at their own time and replace what
  they correct. The live value no longer stands still when a device's clock
  goes back.

- **The averages of a month or of a year are right.** Long periods were read
  from hourly rows averaged as if they were equal. The hour and the day of an
  upgrade are complete too.

- **The trend shows the figures of the period on screen.** After a zoom the
  pen table kept those of the period before until the answer came; choosing
  another organization opened the tags of the one before. The chart says when
  it is still reading, which period a comparison is of, between which two
  readings a value lies, and what could not be read, with a button to try
  again.

- **The OEE goes by time and by the plant's clock.** Overlapping shifts count
  once, time without data is left out and shown (`coverage`), and what a
  counter counted while its gateway was away is production. The quality is
  about the pieces that were checked, and says how many (`pieces_checked`).
  The expected OEE of the forecasts takes the shift so far from the OEE page.
  Custom KPIs measure consumption as the energy pages and the reports do.

- **A tenant pays what the meter counted.** When a counter goes silent before
  the end of the period, the statement bills what it read until then and
  estimates only the missing days. Water balances, the minimum night flow and
  the PV performance ratio compare the meters over the same hours: totalizers
  read once a day no longer look like a leak. Energy, water and PV pages show
  for how much of the period there is data, and a meter without readings is
  not a zero.

- **Shifts, days and reports follow the plant's clock**, not the server's: the
  current shift and its operators (also after midnight in a night shift), the
  seven days of alarms, the first run of a scheduled report, the dates of
  reports and statements. A shift from 06:00 to 06:00 is a whole day.

- **AI historian.** The usual values and the anomalies are weighted by time
  and leave out the outages; on/off tags have their usual time on. The
  predictions weeks ahead read the hours by time too, so a tag saved only when
  it changes is no longer taken for one without data.

- **Other fixes.** Settings of a calculated tag that a change does not mention
  are kept, and so are those of a tag that an import leaves out. Renaming a
  water district leaves its meters' tags alone. A tag that has never been read
  is unknown, not good. In reports a number of readings has no unit and an
  integral has its own (kWh for kW). Interconnection evidence and service
  reports count readings from the hourly summaries.
  The peak alarm of an energy meter ends when the meter is deleted or disabled,
  or when the peak forecast is switched off: it stayed active for ever.
  An organization with defects, batches, labour hours or tenant statements
  recorded can be deleted: it answered 500.

- `scripts/backup.sh` no longer fails, now and then, with "the tables could not
  be locked for the dump: ended" when a table is made in the moment it starts
  (a new chunk of the history, an update): it starts over, as it was meant to.

- **Seen while the pages were made again.** A site can be deleted. An alarm
  raised by a rule carries the tag's value, and a rule keeps its template when
  it is saved. The service no longer stops when a live update and a keep-alive
  leave at the same moment. A step of a sequence that failed or timed out is
  logged once. A calculated tag no longer counts as a connection without
  encryption, and LoRaWAN gateways show their server's address. Evidence files
  of an incident ask before they are deleted, and a download that fails says
  so. The figures at the top of the incidents no longer follow the filter. A
  room whose sensor only says whether somebody is there shows no degree of
  use instead of 0%. A page that could not read its data keeps the message in
  sight while it tries again. Photos of a work order and attachments of a
  non-conformity upload (they were always refused). Publishing the last values
  again to the broker works. Deleting the site, the area or the organization
  chosen at the top no longer leaves the pages on an error. A SIEM destination
  can be deleted while it is sending. The open actions of the assessments leave
  out those of the incidents, as their list does.

- **PDF report tables no longer cut a name or a header when there is room,
  and no longer break a word in two.** Every column after the first had the
  same width; now each takes what its words need.
- **Uploads over 1 MB pass the web server.** The page's nginx kept its default
  limit and answered 413 to files the API takes (inventories, sheets, evidence,
  a sensor's batches); it now lets 65 MB through, Zeek logs and archives up to
  1 GB, and the API's own limits hold.
- **MCP: every tool that acts on the plant says so.** `activate_scene`,
  `override_schedule`, `set_bacnet_schedule`, `set_resource_mode` and
  `confirm_batch_phase` lacked the destructive hint clients ask a confirmation
  for.
- **A setpoint that is signed is released with a signature too.** Where the
  Compliance pack asks for a signature on a tag's writes, giving back a BACnet
  command (`POST /api/tags/:id/release`) asks for it as well, and the audit
  trail names it.

- **A disabled gateway is no longer left in error.** Where its driver had
  never started, disabling it said nothing to the broker, which kept the last
  status: the gateway stayed "error" for good and every restart of the
  historian drew a gap in its tags' history. It is now "offline" within
  seconds, also after a restore.

- **An organization can be deleted whatever it holds.** With quality defects,
  batches, charges, hours or spare parts on work orders the answer was 500. An
  account that had sent an invitation or approved an update can be deleted too.

- **The links in the emails open.** An invitation and a password reset led to
  `https://localhost:3000` on every server without a proxy: `docker-compose.yml`
  did not pass on `OPENEDGE_PUBLIC_URL`, and the emails did not read it. Unset,
  they use the first address of `ALLOWED_ORIGINS`.

- **Every email has a date, an id and an encoded subject.** The alarms, the
  invitations and the password reset went without, which some relays refuse; an
  accented tag name could arrive unreadable, and one with a line break could
  change the message.

- **Sparkplug B: large and out-of-range integers.** An unsigned 32-bit value
  above 2,147,483,647 of another maker's device was stored as a negative one. A
  value its type cannot hold is sent as null, no longer as another number.

- **The log says which topic was published, not what**: a payload can be a
  configuration.

- **A server opened from another computer signs in and shows live values.**
  With the default settings the interface worked only on
  `http://localhost:3000`: from `http://<the server's address>:3000` the
  sign-in answered 403, and behind HTTPS live values never came. The pages a
  server serves may now call it whatever address they were opened with;
  `ALLOWED_ORIGINS` is only for pages served elsewhere.

- **No more holes in the history when PostgreSQL stops.** Values used to be
  thrown away after about 15 seconds without the database. They now wait on
  the historian's own disk and are written, in order and with their own time,
  when it is back. The broker keeps each value until it is stored, so a
  restart or an update of the historian loses nothing, and a value delivered
  twice is stored once. A database server that loses power or hangs, and closes
  no connection, is noticed within seconds: before, the services waited for it
  for as long as it lasted.

- **The drivers' offline buffer survives updates and restarts**, on a volume
  per gateway deleted with the gateway; `SPOOL_MAX_BYTES` in `.env` has an
  effect; and a full buffer no longer gets the driver killed for memory. The
  LoRaWAN driver signs in to the broker and has a buffer like the others.

- **Charts and reports tell the truth about bad data.** A tag its driver
  cannot read shows a gap, not a line across the outage (one empty row per
  outage, instead of one at every poll). Values of uncertain quality keep
  their value. Values up to 30 days late reach the averages, not only the raw
  history. A device with its clock ahead no longer puts values in the future.
  A value that changes and returns within a moment (5, 6, 5) is kept.
  Calculated tags lose their good quality when the gateway they read from
  goes away. The availability in the OEE goes by time, not by how many values
  were stored: a machine that is off for half the shift is available for half
  of it.

- **Sparkplug devices of other makers** that send metrics by number after
  their birth are stored, with the values of the birth; a birth that was
  missed is asked for again. A Modbus RTU gateway started by driver-manager
  gets its serial port.

- **Automatic backups now really run.** The System page showed them as
  active, but no installation ever made one. They run every night at 03:00
  (server time) unless you choose another time; one missed because the server
  was off starts a few minutes after it is back, and a failed or interrupted
  one is reported and tried again. The clean-up of the history waits for a
  backup to end instead of stopping data collection. The last good backup
  cannot be deleted ([docs/deploy/BACKUP.md](docs/deploy/BACKUP.md)).

- **A backup has every day of the history.** One that started while TimescaleDB
  was compressing the history could leave out the days being compressed,
  without an error. Restore the backups made before this version with that in
  mind, and make a new one after the update.

- **A failed restore no longer empties the database or says it succeeded.**
  From the browser and from `make restore`, the backup is loaded into a new
  database and checked while the plant keeps working on the current one, and
  only then takes its place; the previous one is kept until you delete it, on
  the same page. Files over 1 MB are no longer refused with error 413, and an
  upload continues after a dropped connection. The `.zip` files of earlier versions, and backups from an older
  TimescaleDB, restore too. Services reload by themselves afterwards.

- **`make update` updates OpenEdge.** It always stopped at its first step. It
  now takes a backup, installs the new version, checks that values reach the
  history, and goes back by itself if they do not. The database, the broker and
  the HTTPS proxy start again when a release changes their configuration files.
  The TimescaleDB extension follows its image, also with a plain
  `docker compose pull && up -d`.

- **An upgrade of the database completes, or says that it did not.** It could
  stop halfway, for example during a backup, while the server reported itself
  ready. It now waits, retries by itself, and `/ready` stays 503 with the
  reason until every change has succeeded. New indexes on large tables are
  built without blocking data collection.

- **A long audit log no longer breaks the upgrade.** With roughly 100,000
  records or more, the upgrade to the hash-chained audit trail could time out,
  and later changes left no audit record. Older records are now sealed in the
  background. Installations already affected are repaired at the first start
  and get an `audit.gap` record in each organization. An audit record that
  cannot be written is retried for a minute, then written in full to the
  server log, counted, and shown on the Security page.

- **OpenEdge starts and keeps working without the MQTT broker or Redis.** Live
  values, alarms, commands and Unified Namespace metadata come back by
  themselves. Before, a broker missing at start meant no live data until
  core-api was restarted. Changes made while the broker is down reach the
  drivers within a minute of its return, and MQTT logins are recreated from
  the database when the broker's data is lost.

- **Alarm notifications are not lost.** They wait in the database and are
  retried for four hours after an error or a restart; a slow or broken
  channel no longer holds up the others; alarms raised while the server was
  down are notified when it is back, if still open. Emails work with an SMTP
  password (it was sent encrypted), and so does "Send test".

- **One defect no longer stops the server or blanks the interface.** An error
  in a background job restarts the job, a slow browser is left behind instead
  of blocking the others, and a page that breaks leaves the menu and the other
  pages working. Wall displays retry by themselves.

- **The monitoring stack delivers its alerts.** With the shipped settings
  Alertmanager restarted forever and no alert was ever sent, not even for a
  stopped PostgreSQL, Redis or broker. `make monitoring-down` stops only the
  monitoring: it used to stop the whole installation. Dashboards no longer
  have panels that are always empty.

- **Container logs can no longer fill the disk**, drivers included, and
  containers get time to stop cleanly.

- **Windows: `openedge.bat` starts OpenEdge again** and generates every
  secret; it can back up, restore and update.

- **HA: a server whose database is down or full gives up the virtual
  address.**

- **Photos and files over 1 MB are accepted** in incidents, assessments, work
  orders, synoptics, tag sheets, a sensor's batches, network logs and the asset
  inventory. The web server in front refused them with error 413, whatever limit
  the page showed.

- **MQTT logins and permissions are checked against what the broker has** at
  every connection. A broker brought back with older files gets the current
  passwords and permissions within a minute, and a restart of core-api no
  longer disconnects everybody to set them again.

- **A tag that stops sending raises its "communication lost" alarm** also when
  it stops while core-api is off or restarting, and not when it is the server
  that was away.

- **Web interface.** The map draws its areas and lines again. The energy
  settings no longer show the name of a string instead of its text. After an
  update the browser no longer remembers a missing file for a year.

- Acknowledged alarms clear after a driver restart. Archived reports are
  deleted after the configured retention (the clean-up never ran).
  Organization administrators can manage their own webhooks and approve their
  own edge updates, and a failed edge update is no longer retried at every
  poll. A database read cut short is an error instead of an incomplete list,
  for alarms, settings, permissions and exports. Gateways show as unknown,
  not offline, while Redis is away.

- **PDF report tables no longer cut a name or a header when there is room.**
  Every column after the first had the same width; when something would be
  cut, each column now takes what its words need.

- **History is no longer cut to 90 days by mistake.** Two settings drove the
  same clean-up of `tag_history`. The **System** page sent the older one
  (`db_retention_days`, 90 days by default) on every save, whatever had been
  changed, and it was also applied for a moment at every start: in both cases
  values older than 90 days could be deleted even with a retention of 365
  days. There is now one setting, `historian_retention_days`. The first start
  after the update keeps the longer of the two values. Making the retention
  shorter now asks for confirmation, both in the page and in the API
  (`409 retention_reduction_unconfirmed` without
  `"confirm_retention_reduction": true`), because it deletes data. The 1-hour
  averages are kept three times longer than the raw values.

- **`openedge mcp` over stdio now works with standard MCP clients.** It wrote
  each reply with an LSP-style `Content-Length` header, which MCP clients do
  not read: the official SDKs never got past `initialize`. Replies are now one
  JSON message per line, and notifications are no longer answered. The
  server also declares the `prompts` capability, so clients see the five
  guided prompts.

- **The Security Center no longer says that OpenEdge does nothing for risk,
  incidents, suppliers and vulnerabilities.** The four entries now tell what
  is recorded for the organization: OT risk scenarios, open incidents and
  overdue reporting deadlines (drills left out), OT assets with the
  advisories to check, edge boxes with a version other than the latest
  published; or that the module is off. A link opens the page. They are still
  *not assessed*: a full register does not prove that the measure is
  adequate. `GET /api/security/compliance` has a new optional field `link`.

- **NIS2 assessment, question `NIS2-S-02`**: it asks for the whole yearly
  calendar of D.Lgs. 138/2024 (registration, the update of the information
  due from 15 April to 31 May, the list of activities and services from
  1 May to 30 June), with the paragraphs checked on the text in force.
  Catalog version `2026.2`; assessments already started keep their copy.

- **CLI: a refusal is said once.** Most commands printed the API's error
  twice, with the whole usage in between; the usage now appears only when the
  command itself was written wrongly.

- **MES: pieces are counted once.** A counter read as zero for a moment (a
  link that drops) no longer counts everything it shows a second time: a drop
  counts as a reset only when the next reading advances from it. A counter
  corrected down on the machine by up to a tenth adds nothing. With the total
  counter alone, scrap entered by hand comes out of the good pieces instead of
  adding to the total. A quantity sent again with the same `client_id` is
  recorded once; the operator panel and the order's page send it again by
  themselves until the server answers, say so, and hold that order's buttons
  meanwhile.

- **MES: one job per machine, also when two people start at the same moment.**
  The second start answers 409.

- **MES: a lot in quarantine stays there.** Saving a lot's notes, or its dates
  from the label dialog, no longer makes it available: a change of a lot keeps
  every field it does not name.

- **MES: a lot holds what is in it.** One filled in several times holds the sum,
  and deleting a movement, or the order that made it, takes its pieces out
  again. A lot made while it was being consumed no longer holds just what was
  consumed: it has the quantity received, asked when it is made, or an unknown
  one (0). A lot's quantity (received or made in all), unit and item can now
  be corrected on the Traceability page. What quality scrapped of it stays
  scrapped when a movement is deleted and recorded again. An order whose
  movements a batch recorded can no longer be deleted.

- **Quality: a disposition is applied to its lot once.** Two approvals at the
  same moment took the scrap out twice; an action on a non-conformity that
  changed meanwhile is now refused (409).

- **Batches: an order made in several batches is no longer completed by the
  first.** It is completed when its complete batches made its quantity and none
  is left, and a batch stopped or aborted no longer pauses it while another
  runs.

- **MES: changing an order before its start keeps its plan.** Its operations
  keep the planned times, the alternative machines, their custom fields and
  the machine the plan chose; before, they were made again from the routing.
  An operation its routing gives to another machine leaves the plan, with the
  dates the plan gave it; so does an order without a routing, and what the next
  plan has no place for. The end an ERP sends of an order already planned is
  its due date: it no longer overwrites the plan's dates, nor is it refused
  when the order is planned late.

- **Planning: an operation published on another machine counts with that
  machine's counters**, not with those of the machine it left, and the machine
  it left becomes one of its alternatives. The materials check no longer
  counts what an order consumed already, nor expired lots.

### Changed (action may be needed)

- **One set of endpoints for the history.** `/api/history/query`,
  `/analysis`, `/export`, `/events`, `/notes` and `/storage` replace the older
  ones, which are gone. The MCP tool `get_tag_history` is replaced by
  `query_history`. In `/api/dashboard/overview` the seven days of alarms have
  a `date`, and the answer has `tz`.

- **How often a steady value is stored has a setting**: every 10 minutes
  unless changed, for the whole installation or tag by tag (0 = only the
  changes). The dead band is in the unit of the tag.

- **A figure that is not known is `null`**, not 0, in the OEE, custom KPIs,
  energy, water and PV answers, and an empty cell in their files.

- **An export of readings that are no longer kept is refused** (`422`,
  `not_kept`) instead of being written short: ask for an interval, or for the
  part that is there.

- **Gateways: one name for each connection setting.** `host`, `port`,
  `username`, `password`, `tls` and `stale_after_s` on every driver. A setting
  the driver does not know, or an address it cannot read, is refused when it is
  saved, with the names it has. Scripts that create gateways or tags may need
  the present names ([docs/drivers](docs/drivers/README.md)).

- **Tags: the type is the device's, the conversion is one.** `data_type` is
  what the device holds, with `UINT`, `UDINT`, `LINT`, `ULINT` and `LREAL` too;
  scaling is linear, square root or by breakpoints, and says what happens
  beyond its limits ([docs/reference/EU_SCALING.md](docs/reference/EU_SCALING.md)).
  The sheet for the import has more columns, named in Italian or in English.

- **CLI: `openedge tags values`** takes the place of `tags shadows`, and a
  write exits with 3 when it was sent but not confirmed, with 4 when it was not
  written.

- **Automatic backups are on after the update**, even if they never ran
  before. They use the `backups` Docker volume: check the time and how many
  are kept under Settings → System → Backup. The backup you download is now
  `.sql.gz` instead of `.zip`, and `OPENEDGE_RESTORE_CONTAINERS` is no longer
  used.

- **`/health` answers as soon as the process starts**, also during an upgrade
  of the database. Scripts and monitors that used it to know when the server
  is ready must use `/ready`.

- **Changes are refused while an upgrade of the database is incomplete.**
  Reading, signing in, acknowledging alarms, what stops, holds, aborts or
  releases something in the plant, backup and restore keep working;
  `OPENEDGE_ALLOW_INCOMPLETE_SCHEMA=true` accepts changes anyway. core-api does
  not start on a database migrated by a newer major version, unless
  `OPENEDGE_ALLOW_NEWER_SCHEMA=true`.

- **`docker-compose.ghcr.yml` runs signed releases**, not the latest build of
  the development branch. Set `OPENEDGE_IMAGE_TAG` in `.env`.

- **With your own `mosquitto.conf`**, copy the queue and autosave settings of
  the new one: with the old ones values can still be lost. The broker holds up
  to 50,000 values for the historian (it was 1,000), and as many for every
  other client with a persistent session, so give it
  `MOSQUITTO_MEM_LIMIT=512m`; the historian's own buffer takes up to 2 GB of
  disk. A client's persistent MQTT session is forgotten after a day of
  absence.

- **`monitoring/alertmanager.yml` is no longer read.** Channels are set in
  `.env`; a configuration written by hand goes in
  `monitoring/alertmanager/custom.yml`. If `METRICS_TOKEN` is set, `/metrics`
  requires it: give it to any Prometheus of your own.

- **HA pairs**: install the new `keepalived.conf` and its two scripts, which
  now go outside the checkout (`deploy/ha/keepalived.conf.example`): where
  OpenEdge's folder belongs to an operator, keepalived was not running them.
  Update the standby first, then stop keepalived on it while the active server
  is updated.

- **`make` and `make install-service` use the compose files the installation
  runs with.** On a VPS, a pair or a server with a serial port, commands such as
  `make monitoring-up` or a start at boot used `docker-compose.yml` alone.
  `make vps-up` now writes `COMPOSE_FILE` in `.env`; on a pair add it by hand
  ([docs/deploy/HIGH_AVAILABILITY.md](docs/deploy/HIGH_AVAILABILITY.md)).

- **`backup-to-usb.sh` stops when the destination is on the server's own disk**,
  which is what a NAS that is not mounted looks like (`--same-disk` allows it),
  and deletes the copies older than `BACKUP_RETENTION_DAYS`.

- **Report retention now takes effect**: archived reports older than the
  configured days (365 by default) are deleted after the update. Raise it
  first to keep them.

- An edge update that failed must be approved again before it is retried.

- **MES: a lot is checked before it is consumed.** Consuming a lot in
  quarantine, blocked, used up or expired, or more than it has left, is
  refused (409, `code` `lot_not_available`, `lot_expired`, `lot_quantity`), and
  so is a code nobody received (400, `lot_not_found`): an integration that
  relied on the lot being made on the way sends `"create_lot": true`. Quality
  managers and administrators can record it all the same with the reason in
  `override`. Batches check the expiry date and what is left too.

- **MES: only quality releases a lot.** Taking a lot out of quarantine, blocked,
  scrapped or returned needs the quality manager role or an administrator
  (403), and a lot held by an open non-conformity leaves with its disposition
  (409). So does changing what a held lot is (its code, item, kind, quantity,
  unit or dates) and giving an expired lot more time. A link recorded by a
  batch can no longer be deleted, nor can its lot.

- **Batches: some orders are completed by hand.** An order whose quantity is in
  another unit than its batches, or not reached yet, no longer completes by
  itself; a batch of a completed or closed order is refused.

- **Planning: give the machines their counters** (Planning, Machines:
  *Counters*) if the plan may move operations between machines. An operation
  moved to a machine without counters is counted by hand. Operations moved
  before the upgrade and not started yet get the right counters when the
  machine is given its own, or when a plan is published again.

- **A reverse proxy on another machine must be listed in `TRUSTED_PROXIES`.**
  The client's address (login and API limits, audit log) is now the one that
  connects to OpenEdge; `X-Forwarded-For` is believed only from the proxies of
  the stack, from the server itself and from those listed. With a company proxy
  or load balancer in front, set its address: otherwise all its users count as
  one client, and share one limit. Caddy (`make onprem-tls`) and the Traefik of
  `docker-compose.vps.yml` read the same setting
  ([docs/deploy/ONPREM_OPERATOR_GUIDE.md](docs/deploy/ONPREM_OPERATOR_GUIDE.md)).

- **Other sites that show OpenEdge inside a page of theirs** (an intranet
  portal, a kiosk) must be listed in `FRAME_ANCESTORS`.

- **Connection test and OPC UA browse follow the outbound policy.** On a shared
  server (`docker-compose.vps.yml`, `docker-compose.coolify.yml`) private
  addresses are refused, as for webhooks and connectors. A cloud server that
  reaches a plant over a VPN lists its network in `OPENEDGE_OUTBOUND_ALLOW`,
  for example `10.8.0.0/24`. Drivers are not affected, and neither is an
  on-prem server.

- **Remote updates of an edge box need its organization.** A box obeys an
  update command only for its own organization, as it already did for restarts:
  set `ORG_ID` in its `.env` if it is empty. Boxes installed from
  *Edge agents* have it.

- **`openedge mcp` starts in code mode.** An agent now sees two tools,
  `search` and `execute`, instead of about 300, and `execute` only reads.
  To keep one tool per operation, run `openedge mcp --mode tools` (or set
  `OPENEDGE_MCP_MODE=tools`); to let scripts write, add
  `--code-allow-writes`.

- **MCP tool results are compact JSON, capped, and flag their errors.** No
  indentation (about a third fewer tokens), cut at 100,000 bytes with a note
  (`--max-output` / `OPENEDGE_MCP_MAX_OUTPUT`), and `isError: true` on a
  failed call. `org_id` is explained once in the server's `instructions`
  instead of in every tool. MCP protocol `2026-07-28`: `server/discover`,
  `resultType` on every result, `ttlMs` / `cacheScope` on the lists.
  `test_siem_destination` is no longer annotated read-only (it sends an
  event).

- **Single sign-on is now standard OpenID Connect.** The Google / Azure AD
  configurations are converted at start-up, keeping their callback URL
  (nothing changes at the provider). Azure AD without a tenant (`common`,
  any tenant) cannot be verified and is converted **disabled**: set the
  issuer `https://login.microsoftonline.com/<tenant>/v2.0`. Google without a
  domain keeps signing in existing users but no longer creates new ones until
  allowed domains are set. `/api/organizations/:id/sso-providers` is replaced
  by `/api/organizations/:id/sso` ([docs/modules/SSO.md](docs/modules/SSO.md)).

- **Documentation reorganized.** `docs/` is now split into `getting-started/`,
  `deploy/`, `modules/`, `drivers/`, `reference/`, `adr/` and `development/`,
  with an index in [docs/README.md](docs/README.md); the README is shorter and
  points there. Bookmarks to `docs/<NAME>.md` need the new folder (for
  example `docs/modules/MES.md`). The Swagger spec moved to
  `docs/reference/api/` (`make swagger`), is regenerated from the code and
  checked in CI; `/swagger` serves it as before.

### Changed

- An operation the ERP already has confirmed can be taken back: its new
  quantities are sent as a correction once it is completed again. The tables
  `erp_confirmations` and `erp_operation_confirmations` became
  `erp_messages`; what they held is carried over.

- **The history takes less space.** Fewer rows for tags that do not change, and
  the 1-minute summary is compressed after a week, about 50 bytes a row
  instead of 200. Late readings still reach it for 30 days.

- **A read-only token can ask what does not fit an address**: history query,
  analysis and export, the test of a calculated tag or of a rule, the link of
  a report, the previews. Everything else that is not a GET is still refused.

- **The command line** says an error once, on stderr, with exit code 1 for a
  failure and 2 for a wrong command line; its output is plain text when
  piped. Its days are the plant's. `openedge whoami` shows where it connects
  and does not print the token.

- Reading the history leaves no record in the audit log. Events and notes of
  the history take the plant's day when `tz` is not given.
- **A new look, on the web and on the phone.** Every page, dialog, wall screen,
  document and mail was drawn again with one set of colours, icons, buttons and
  words. Panels are neutral, as on a control room screen (ISA-101): colour is
  left for what asks for somebody (IEC 60073), and a state always has a word or
  a shape beside its colour. The fonts (Sofia Sans, Iosevka) come with the
  application. On a phone tables become cards, the actions of a row are in one
  menu and nothing scrolls sideways. Light and dark follow the device or the
  choice of the user. The logo is new too.

- **Synoptics: redrawn symbols and a new editor**, with the palette, the page
  and the properties side by side. Drawings that exist keep their layout and
  the colours chosen in them; what had no colour of its own takes the new ones.

- **The rules of the interface are written and checked**: tokens, components
  and words are in [docs/development/UI.md](docs/development/UI.md), and
  `npm run lint` refuses a colour, a size or a control outside of them.

- **What the server writes for people is in plain words.** The shift log names
  the tag, the machine and the order instead of the call that was made. Alarms
  of HACCP checks, statistical control, labour and equipment faults are written
  in the language of the plant, and the common refusals of the server are
  translated in the interface. An alarm is confirmed, everywhere with the same
  word.

- **Pages print as documents**: the menu stays out, and a row or a card is not
  cut between two pages.

- **A gateway can be created without starting it**: `enabled` in `POST
  /api/gateways` is respected, and `openedge gateways create` has `--disabled`.

- **The interface opens faster.** The first visit downloads 0.46 MB instead of
  1.7: each page, chart library and language is loaded when it is shown.

- **Faster with many tags and a long history.** With 22,000 tags in an
  organization and 50 million values, the slowest call of the interface (the
  live values of a whole organization) went from 13 seconds to 0.2. An index
  nobody read is gone, and new values are written about 16% faster. Small MQTT
  messages leave at once: 0.2 ms instead of about 10 under load.

- **`/ready` also reports the MQTT broker**: 200 with `"status": "degraded"`
  and the reason when it cannot be reached.

- The limit of notifications per minute is counted per organization, and
  critical alarms have their own.

- Backups are named `openedge_<database>_<date>_<time>.sql.gz`, with a
  `.sha256` next to them. `make preflight` no longer asks an on-prem server
  for a public domain; `make preflight-vps` does.

- Grafana Alloy replaces Promtail, which is no longer maintained. Logs are
  kept for 30 days, and can be searched by container name.

- Gateway events are written when the status changes, not at every heartbeat.

### Added

- **The exchange with the ERP, in the open** ([MES.md](docs/modules/MES.md)).
  Settings › Integrations › ERP connectors now lists what is to sort out:
  every confirmation the ERP refused or did not answer to, with its words,
  and every order that could not be taken, with the reason. One message can
  be sent again by itself, or marked as settled in the ERP by hand. Partial
  confirmations while an order runs (`partial_confirmations`), corrections
  when quantities change after the confirmation, reversals where the ERP takes
  them (SAP, or a REST `reversal_url`). A connection test that imports and
  books nothing. The same in `openedge mes erp test|messages|resend|settle|
  import-errors|dismiss` and in seven MCP tools.

- **Production orders changed, cancelled and taken back.** An order can be
  edited from its page (once started: quantity, dates, ideal cycle, notes),
  cancelled with its reason (it frees the machine and leaves the plan, the
  pieces made stay) and reopened; a pause can say why; an operation completed
  by mistake can be taken back. An order without counters of its own counts
  with its machine's, the ones imported from an ERP included
  ([docs/modules/MES.md](docs/modules/MES.md)).

- **Scrap with its reason, reworked pieces, a keypad on the operator panel.**
  The operator enters any quantity on large keys, picks why the scrap was
  scrapped, reports a stop nobody detected and starts an order by reading its
  code.

- **A production report**: good, scrap, reworked, quality and first-pass
  yield by shift, hour, day, order, item, machine, operator or scrap reason,
  with a CSV download and a section (`mes_production`) for the scheduled
  reports.

- **Stops corrected.** A production manager corrects when a stop began or
  ended, splits it in two or voids it, with the reason and the whole history
  of the changes; the OEE loss tree follows. Micro-stops are counted by
  machine.

- **Production roles by area**: production manager, planner and read-only,
  given in *Settings › Modules › Production*. Whoever has none is an operator,
  as before; administrators may do everything.

- All of it from the command line (`openedge mes orders update|cancel`,
  `mes report`, `mes scrap-reasons`, `mes roles`, `mes downtime
  record|correct|split|void|changes|micro-stops`) and for agents, with ten
  new MCP tools.

- **Every driver has the same abilities.** All fourteen share one foundation:
  a reading rate for each tag, dead band and filter, a limit to silence, values
  kept on disk while the broker is away, a second device to turn to when the
  first stops answering, a simulation to prepare the pages before the plant is
  there, the device's own time for the events that have one, and Sparkplug B.
  S7 reads every area and type, strings too, in requests as large as the
  controller accepts; Modbus has strings, 64 bits and several units behind one
  converter; OPC UA works by subscription and shows the certificate to trust;
  Redis can be created from the pages like the others
  ([docs/drivers](docs/drivers/README.md)).

- **A page for each gateway** says how its device is: since when it answers,
  or does not and why, how long the readings take, the tags with a problem and
  their reason, the writes that failed. Also `openedge gateways diagnostics` and
  the `get_gateway` tool.

- **Ten machines alike.** A gateway is copied with its tags, their alarms and
  its connection, saying only what differs (names, addresses, host), or moved to
  another area with its history.

- **Many tags at once.** An Excel or CSV sheet that says row by row what it
  will do before it does it, one change to thousands of tags, templates that
  hold the whole tag.

- **Tags: where one is used, who changed it, a value by hand.** Before a tag
  is deleted you see the pages, alarms, recipes and rules that name it; of
  many tags deleted together the ones in use stay, listed with what uses them
  (`POST /api/tags/bulk-delete`, `openedge tags delete`, `delete_tags`). Every
  change leaves a revision to go back to. A sensor under maintenance can have a
  value set by hand, with a reason and an end. Each tag has its write limits
  and who may write it.

- **A new trend page.** Up to 30 tags of any site, in lanes or overlaid, live
  or on any period in the plant's time. Two cursors with the difference and
  the slope between them; minimum, average and maximum of every pen, the time
  in each state and over a threshold, the distribution, two tags compared
  with the delay at which they resemble each other most; comparison with a
  period before; alarms, notes and gateway outages on the chart; saved views
  shared with the organization; a picture of the chart. On a phone the chart
  comes first ([docs/modules/HISTORIAN.md](docs/modules/HISTORIAN.md)).

- **Exports of the history to CSV and Excel**: the readings as they are
  stored, or values at an interval (average, minimum, maximum, increase of a
  counter, integral and others), in the plant's time and in the format an
  Italian or an international spreadsheet opens as it is. The workbook has a
  summary per tag, the outages and a chart per unit. Up to 5 million rows in
  CSV and 1 million in Excel; a file is whole or it is an error, never one
  that ends early.

- **A page of what is stored** (*Storicizzazione*): for every tag how it is
  stored, how many rows a day it makes and when the last one came, with
  changes to many tags at once; how much space the history takes and until
  when it is kept.

- **The history from the command line and for agents.** `openedge history`
  (`query`, `stats`, `export`, `range`, `events`, `notes`, `storage`),
  `openedge trends` (saved views), `openedge settings history-retention` and
  `history-max-interval`, `openedge oee recompute`, with the MCP tools for the
  same. Answers give the quality in words, times with their zone, and a
  bounded size.

- **Forecasts weeks and months ahead, in plain words.** *Forecasts → Coming
  up* answers two questions about any tag or energy meter: when it gets to a
  value (the tank empty, the filter clogged, 10,000 running hours) and how much
  it adds up to in a week, month, quarter, year or between two dates, with an
  optional limit. The answer shows before saving, with its range and how far
  off the same calculation was on the past; a saved question stays up to date
  and can notify the alarm channels once. It also lists what the plant's data
  predicts by itself: when production orders finish and how late, maintenance
  due by running hours, spare parts reaching their minimum stock, energy and
  its cost at the end of the month, alarm limits getting close. Also in the
  API (`/api/forecast/upcoming`, `/api/forecast/questions`), the CLI
  (`openedge forecast upcoming`, `ask`, `questions`) and the MCP server (six
  tools). See docs/modules/FORECASTING.md.

- **The licenses of what OpenEdge contains.** Every release carries
  `THIRD_PARTY_NOTICES.txt`, with the text of the license of each Go module and
  npm package; core-api's image has the first, the web interface serves the
  second (`/third-party-notices.txt`). A dependency under a license that would
  bind who installs OpenEdge (GPL, AGPL, SSPL) no longer passes the checks.

- **Servers without internet**: `make offline-bundle RELEASE=4.0.0` puts a
  release in one file, images included, and `install.sh` inside it installs
  OpenEdge, or updates the installation that is there with the usual backup,
  checks and way back
  ([docs/deploy/DEPLOYMENT.md](docs/deploy/DEPLOYMENT.md#su-un-server-senza-internet)).

- **The server's own state from the command line and for agents.** `openedge
  system problems`, `system backups` (`--files`), `system backup-now`, `system
  schema` and `system notifications`; the same as the MCP tools
  `get_server_state` and `run_backup`. For global administrators. Restoring
  and deleting backups are not offered to agents.

- **Backup status page**: last result, next run, list of files, progress of a
  backup or a restore. Off-site copy to S3-compatible storage with its own
  retention, a connection test and restore directly from the remote copy. Once
  a month OpenEdge restores its latest backup into a temporary database and
  reports the result ([docs/deploy/BACKUP.md](docs/deploy/BACKUP.md)).

- **`make backup-full` / `make restore-full`**: one encrypted archive with
  everything needed to rebuild a lost server (database, `.env` with its keys,
  broker users, certificates, Grafana). Also `make restore-test`,
  `restore-list`, `restore-undo`, `restore-drop-previous`, `update-rollback`
  and `make update TO=… YES=1`. The disaster recovery runbook has measured
  times and a monthly drill to sign
  ([docs/deploy/DISASTER_RECOVERY.md](docs/deploy/DISASTER_RECOVERY.md)).

- **OpenEdge checks itself**, also without the monitoring stack: database,
  broker, Redis, historian, lost values, disk space, backups and clock. It
  tells the operators on the alarm notification channels when a problem starts,
  again if at that moment nobody could be told (no channel yet, a maintenance
  window), and when it is over if notices of recovery are on; the Diagnostics
  page shows the current state, and a card for the last upgrade of the
  database.

- **Settings → System → Notifications shows what each channel delivered**:
  queued, sent, failed and the last error.

- **Alerts of the monitoring stack by email, Slack, Teams, Telegram, PagerDuty
  or webhook**, set in `.env`, with a heartbeat to an outside service that
  tells you when the whole server is down. 51 rules, each with its test and a
  guide of what to do ([docs/deploy/MONITORING.md](docs/deploy/MONITORING.md));
  `make monitoring-test-alert` says which channels received a test.

- Health check and Prometheus metrics for the historian, and metrics for
  backups, notifications, the database schema, the audit trail, live
  connections and caught defects. `HISTORIAN_SPOOL_MAX_BYTES` (2 GB) and
  `HISTORIAN_SPOOL_MAX_DAYS` (7).

- `test/load/outage.sh` stops the database, the broker and the historian under
  load, freezes the database, and counts every value: 319,859 of 319,859
  arrived.

- **`DB_MIGRATION_USER` and `DB_MIGRATION_PASSWORD`**: core-api can work with a
  database role that reads and writes but cannot change a table or switch off
  the triggers of the audit log; the owner's is used for upgrades and backups
  ([docs/modules/COMPLIANCE.md](docs/modules/COMPLIANCE.md)). The PostgreSQL
  extension `pg_trgm` is no longer required: without it some searches are
  slower.

- **Assessment catalog of the ACN baseline security measures** (`acn_base`,
  module `assessment`; [docs/modules/ASSESSMENT.md](docs/modules/ASSESSMENT.md)).
  One question per requirement of annexes 1 and 2 to ACN determination
  379907/2025, with the Italian text of the act (the English one is an
  unofficial translation): 87 requirements for important entities, 116 for
  essential ones. The entity type is proposed from the NIS2 profile and can
  be chosen (`--entity important|essential`, `entity_type` in the API and in
  the MCP tool `create_assessment`). Guidance, evidence and remediation are
  written for industrial plants; each requirement points to the pages of
  OpenEdge that may hold its evidence, of the active modules only. Reports
  have a new section, `assessment_requirements`: requirements met out of the
  total, and measure › requirement › status › evidence. It is a
  self-assessment, not a statement of conformity. The NIS2 catalog and its
  reports now say that their score does not measure the ACN baseline.
- **NIS2 registers** (pack Sicurezza OT e NIS2, module `nis2_registers`;
  [docs/modules/NIS2_REGISTERS.md](docs/modules/NIS2_REGISTERS.md)). What the
  Italian authority (ACN) can ask an entity to show, on one page with five
  tabs. **Duties**: the ACN calendar as a versioned data file (registration,
  annual update, categorisation of activities, changes within 14 days, CSIRT
  referent, and the 9 and 18 months from the notice of listing, with the dates
  set for the entities listed in 2026), each with its legal source, owner,
  state and receipt; plus the organization's own duties. **Documents** the
  management bodies approve: versions with SHA-256, approval with name, role
  and date, next review; an approved version cannot change, and with the
  Compliance pack its approval is an electronic signature (`record.approve`).
  **Suppliers**: relevance (ICT, non-fungible) with the reason, remote access,
  linked OT assets, contract clauses, risk reviews; CSV with the fields of the
  annual update, import from CSV or XLSX. **Training** log with coverage per
  role group. **Activities and services** with ACN macro-area, relevance
  category, RTO/RPO and the expected service levels of the NIS2 settings. One
  reminder a day with what falls due, to the incident team's contacts and to
  the owners; on by default only for essential and important entities, and
  nothing already overdue is sent after an upgrade.
  `GET /api/nis2-registers/evidence` gives the facts per ACN measure code.
  Report template `nis2-registers` (PDF/XLSX), `openedge nis2 …`, 13 MCP
  tools: an agent never closes a duty, attaches a receipt or approves a
  document. References not checked on an official text are marked "to be
  verified"; not legal advice, and using the registers does not make anyone
  compliant.

- **MES: the lots and the machines' counters from the CLI and the MCP server.**
  `openedge mes lots list|consume|produce|set` and `openedge mes schedule
  machines|counters`; MCP tools `list_lots`, `record_lot_movement`,
  `update_lot`, `list_schedule_machines` and `set_machine_counters` (332 tools
  in all). `--client-id`, or `client_id`, names the pieces entered by hand:
  sent again, they are recorded once.

- **MCP code mode** (`openedge mcp --mode code`; docs/reference/MCP.md).
  Two tools instead of about 300: `search` finds operations in the catalog,
  `execute` runs JavaScript (goja, in process: no network, files or timers)
  that calls them with `openedge.call` and returns only what the script
  returns. `tools/list` drops from about 50,000 tokens to about 650.
  `execute` is read-only unless the server runs with `--code-allow-writes`.
  `--mode all` offers both sets.

- **Tenant energy billing** (module `tenant_billing`, Energia pack, needs
  `energy`; [docs/modules/TENANT_BILLING.md](docs/modules/TENANT_BILLING.md)).
  Tenants (VAT number, fiscal code, contract period, billing cycle) and their
  units with the area in m²; the Energia pack's meters with the utility billed
  (electricity, heating, cooling, water, gas) and the register's rollover
  value; manual readings and meter replacements. Allocation rules are a
  formula of meters (main minus sub-meters is a virtual meter) divided by
  fixed shares, by area (vacant units optionally left to the owner) or by the
  tenants' own consumption. Tariffs are flat or by band (F1/F2/F3 ARERA or any
  report calendar) with the holidays of an automation calendar, a monthly
  fixed fee prorated by calendar month, and VAT. Consumption comes from the
  readings at the period's ends in the site's zone (rollovers and replacements
  handled, a missing reading estimated from the 30 days before and flagged),
  split by band from the interval data (or by the bands' hours). Statements
  are previewed, stored as drafts, issued with a number (`R-2026-0001`) and
  then frozen; a correction is a credit or debit note (`NC-`, `ND-`) with the
  difference against a new computation, plus hand adjustments. PDF in Italian
  (or English) and a CSV for accounting. **Not e-invoicing**: no FatturaPA,
  no SdI. Pages **Addebiti inquilini** and **Inquilini e regole**,
  `openedge tenants …`, MCP tools `list_tenants`, `list_tenant_statements`,
  `preview_tenant_statements` (the agent never issues nor corrects).
- **Space occupancy** (module `occupancy`, Edifici/BMS pack;
  [docs/modules/OCCUPANCY.md](docs/modules/OCCUPANCY.md)). Spaces with
  people counters, presence/PIR points, access-control counts and Wi-Fi/BLE
  counts from tags of any protocol, and bookings pushed by calendars with an
  API key (`/api/occupancy/ingest/bookings`); debounced occupied/vacant state
  and people count; on a change of state a scene is activated (or
  deactivated) and a time program overridden through building automation's
  engine (trigger `occupancy`). Hours of state per space give the
  utilization: occupancy over observed and working hours, average and peak
  people against capacity, no-shows, a weekday × hour heatmap, under-used
  spaces and kWh per occupant from an Energia meter. Pages **Occupazione
  spazi** and **Utilizzo degli spazi**, `openedge occupancy …`, MCP tools
  `get_occupancy`, `get_occupancy_analytics`.
- **Special systems supervision** (module `special_systems`, Edifici/BMS
  pack; [docs/modules/SPECIAL_SYSTEMS.md](docs/modules/SPECIAL_SYSTEMS.md)).
  Fire detection, intrusion, access control, CCTV/VMS, elevators, emergency
  lighting and any other system (`other`) in one model: points (zones,
  detectors, doors, cameras, lifts, lamps) whose state comes from a tag of any
  protocol or from events pushed to a webhook with a JSON mapping
  (`/api/special-systems/ingest/:key`, API key); states normalized to normal,
  alarm, fault, disabled, test, isolated (rules by value, bit or wildcard, and
  the common Italian and English words); ISA-18.2 alarms by priority (fire
  alarm critical, intrusion high, faults lower); a dashboard per site (active
  alarms and faults, excluded and isolated points, latest events) with each
  point's camera (snapshot and links to the VMS; no video here). Read-only by
  default: a panel command exists only when an administrator enables it, goes
  through the platform's write path (interlocks, driver acknowledgement) and is
  audited. Supervisory, not a certified fire system (EN 54 / UNI 9795 stay
  with the panel). Pages **Sistemi speciali** and **Configura sistemi
  speciali**, `openedge special-systems …`, MCP tools
  `get_special_systems_dashboard`, `list_special_system_events` (304 tools in
  all).
- **OpenEdge as a BACnet/IP device and an OPC UA server** (core module
  `protocol_servers`, service `protocol-server`, compose profile `servers`):
  other supervisors and BMS read the points an organization exposes, and
  command them where an administrator allows it. Each organization has its
  own BACnet device (instance, UDP port) and OPC UA endpoint (TCP port,
  certificate, users, client trust list). BACnet: Who-Is/I-Am, ReadProperty,
  ReadPropertyMultiple, WriteProperty on present-value with a priority array,
  SubscribeCOV with confirmed and unconfirmed notifications. OPC UA:
  Basic256Sha256 Sign & Encrypt (None only as a lab option), users of the
  endpoint, folders following the Unified Namespace, value, quality and
  source timestamp, subscriptions, Write. Points are generated from the tags'
  data type, value names, engineering writable flag and namespace path.
  Everything is off by default, writes off even with a server on; every
  write takes the platform's write path (interlocks, scaling, signatures,
  audit as `bacnet-server:org-N` / `opcua-server:org-N`) through
  `PROTOCOL_SERVER_TOKEN`. Only the active server of an HA pair serves.
  Settings › Integrations › BACnet and OPC UA servers; CLI
  `openedge protocol-servers`; two read-only MCP tools (299 in all)
  ([docs/modules/PROTOCOL_SERVERS.md](docs/modules/PROTOCOL_SERVERS.md)).

- **Bulk engineering for large buildings and plants** (module `engineering`,
  Edifici/BMS pack, needs `equipment`): point templates (role, name and
  address patterns with `{name}`, `{device}`, `{n:03}`, `{offset+1}`, type,
  unit, scaling, alarms, states, writable, Haystack markers; a draft from any
  equipment model) instantiated on hundreds of units from a CSV/XLSX instance
  sheet or a numeric range; BACnet EDE import (`;` or `,`, state texts, units,
  hi/low limits as alarms, one unit per device with model and roles
  recognized) and import of a gateway's last BACnet scan; Project Haystack 4
  markers from the equipment roles through a mapping that is data
  (overridable per organization, editable per point and unit), export as Zinc
  or JSON (Hayson), import of a grid, and a read-only Haystack API (`about`,
  `read` by filter). Every operation is previewed row by row (created,
  changed, unchanged, invalid and why) and applied by an administrator in one
  transaction; re-applying the same input changes nothing (tags are found by
  gateway and address, units by name), and bulk rename, retag and delete have
  their own preview. Units are the core's machines, so they land in the
  Unified Namespace. Page **Ingegneria massiva**, `openedge engineering …`,
  six read-only and preview MCP tools (293 in all)
  ([docs/modules/ENGINEERING.md](docs/modules/ENGINEERING.md)).
- **Shift logbook with shift handover** (module `shift_log`, Produzione pack;
  [docs/modules/SHIFT_LOG.md](docs/modules/SHIFT_LOG.md)). Operator entries
  per site by category (maintenance, alarm, event, handover, safety, note)
  linked to alarms, tags, machines, work orders and NCs; automatic entries
  that follow the audit trail and the alarms (critical alarms, acknowledgements,
  interlock trips/bypasses/resets, sequences, schedule overrides and scenes,
  manual writes), configurable per organization; the outgoing operator's
  handover with open items, acknowledged by the incoming operator (not its
  author, never through MCP, an API key or a delegated token). Entries are
  append-only (a trigger refuses UPDATE/DELETE), corrections are new linked
  entries, every entry is in a per-organization hash chain with a verify
  endpoint and its hash in the audit trail. Timeline per shift and day,
  filters, search, CSV and PDF export, report section `shift_log`. CLI
  `openedge shift-log`, MCP tools `list_shift_log`, `get_shift_log_entry`,
  `add_shift_log_entry` (notes and corrections, marked as the agent's).
- **Sequence of events (SOE)** (module `soe`, Utility pack;
  [docs/modules/SOE.md](docs/modules/SOE.md)). A per-tag `soe` flag; the state
  changes of the flagged tags and the alarm transitions in one ordered list
  at microsecond resolution, on the device's own time stamp where the
  protocol gives one and flagged as arrival time otherwise, with bursts and
  the first-out of each highlighted (configurable window). Viewer with
  filters by site and tag, CSV and PDF export, report section `soe`, CLI
  `openedge soe`, read-only MCP tool `list_soe_events`.
- **Device time stamp on the namespace.** The value payload has an optional
  `sts` field, the device's time in microseconds, sent by the IEC 104 (CP56Time2a),
  DNP3 (event time) and OPC UA (SourceTimestamp) drivers. Omitted when absent:
  older consumers and payloads from older drivers are unaffected.
- **Supervisory interlocks and start/stop sequences** (module `sequences`,
  Edifici/BMS pack; [docs/modules/SEQUENCES.md](docs/modules/SEQUENCES.md)).
  An interlock protects a command tag with permissives (all true to write
  anything but the safe value) and trips (held for their delay, they write
  the safe value and raise an alarm), latching with an operator reset, and a
  time-limited bypass with a reason that keeps an alarm open while it lasts.
  Every platform write to the tag — screens, API, CLI and MCP, i3X, recipes
  and batches, rules, the namespace's `_set`, MQTT, Sparkplug — is checked
  and refused with `409 interlock_blocked` naming the failing condition. A
  sequence is ordered steps (writes, delay, wait-until condition with a
  timeout and hold / abort / continue, operator confirmation) with
  start / hold / resume / abort, one run at a time, abort writes, an alarm on
  a timeout or a refused write, and a run log with each step's timing and
  results; runs are persisted and survive a restart or failover (hold, resume
  or abort, per sequence). The engine runs in core-api on the active server;
  writes are claimed under row locks and sent once. A new rule action
  `sequence` starts or aborts a sequence. Pages **Interblocchi** and
  **Sequenze**, CLI `openedge interlocks` / `openedge sequences`, five MCP
  tools (280 in all; reads, start and abort — reset and bypass stay with
  people). **This is not a safety system**: safety functions stay in the PLC
  or the safety PLC.
- **Schedules and scenes on points of any protocol** (module
  `building_automation`, Edifici/BMS pack): weekly time programs run by the
  server on Modbus, KNX, OPC UA, MQTT, BACnet… points, with holiday
  calendars (Italian national holidays preset, Easter Monday computed),
  exceptions with priorities, default value, effective dates and the site's
  time zone (daylight saving changes handled); the operator's override for
  some minutes, until the next event or until a time; scenes (ordered writes
  with delays, optional restore of the previous values) activated from the
  UI, the API, the CLI, MCP, a schedule or a rule (new rule action `scene`);
  an execution log with the result per tag and a notification on failure.
  Writes take the platform's write path (gateway check, scaling, driver
  acknowledgement, audit as `schedule:org-{id}` / `scene:org-{id}`); each
  event is claimed in the database so it is written once with several
  core-api, and the value in force can be written again at start or
  failover (`resync_on_start`). `openedge automation …`, 7 new MCP tools
  ([docs/modules/AUTOMATION.md](docs/modules/AUTOMATION.md)).
- **Enterprise single sign-on with any OpenID Connect provider** (Keycloak,
  Microsoft Entra ID, Google Workspace, Okta, Authentik, Auth0), one per
  organization, configured not coded: issuer with discovery, client secret
  stored encrypted and never returned, claim mapping, allowed e-mail domains,
  groups → roles re-synchronised at every sign-in, automatic provisioning,
  "SSO only" (password sign-in refused for the organization's users; platform
  administrators always keep it as the way back in). Authorization Code with
  PKCE, state and nonce; the ID token is verified against the provider's
  keys (cached, refreshed on rotation), issuer, audience and expiry; every
  request to the provider goes through the outbound policy. Sign-ins and
  refusals are audited; signing out also signs out of the provider when it
  offers it. Settings → Users → Access, "Sign in with SSO" on the login page
  ([docs/modules/SSO.md](docs/modules/SSO.md)).
- **ERP connectors for Microsoft Dynamics 365 and Odoo, presets for other
  ERPs** (docs/modules/MES.md): kind `dynamics` (Business Central and
  Finance and Operations, OData v4, Microsoft Entra ID client credentials)
  and kind `odoo` (JSON-RPC, manufacturing and work orders, Odoo 16 to 18);
  the REST connector gains OAuth2 (client credentials, password grant,
  `private_key_jwt`, tokens cached), basic, an API key header with a second
  encrypted secret, configurable paging (next link, offset, page), POST
  queries, URL templates and fixed fields on confirmations; presets for
  Oracle Fusion Cloud SCM, Oracle NetSuite, Infor M3 (ION API), Epicor
  Kinetic and Sage X3 (CSV), tested against mocks only
  (`GET /api/erp/presets`, `openedge mes erp presets|create`).
- **Demo plant** (`scripts/demo/seed`): a dairy with a week of history,
  alarms, OEE, orders and schedule, a master recipe, NCs, energy, HVAC faults,
  an OT inventory and a NIS2 assessment, through the API
  ([scripts/demo/README.md](scripts/demo/README.md)). New screenshots, a new
  landing page in `site/`, CONTRIBUTING, Code of Conduct, issue and pull
  request templates.

- **GS1: GTIN, lot labels with QR codes, scanning.** Articles carry their
  GTIN (8, 12, 13 or 14 digits, check digit verified, stored on 14, unique
  in the organization; column `gtin`/`ean` in the CSV import), lots their
  production and expiry dates. The label of an article or a lot shows a GS1
  Digital Link QR code and a GS1-128 barcode with the text under them
  (`(01)…(11)…(17)…(10)…`) and prints at 100 × 60 mm; `?format=qr` or
  `gs1-128` gives the PNG alone. A scanned GS1 code (Digital Link, GS1-128,
  DataMatrix, text in brackets) opens its lot on the Tracciabilità page
  (`POST /api/gs1/parse`). Impostazioni GS1 sets the company prefix and the
  resolver the QR codes point to (GS1's by default) ([docs/modules/GS1.md](docs/modules/GS1.md)).

### Security

- Web UI: es-toolkit 1.54.0 (via recharts), for GHSA-mc5p-3gj7-h877 (high,
  code injection in `compat/template`). recharts does not import that
  function, so the charts were not exposed.
- **The monitoring profile ran images with known advisories.** Prometheus
  v3.4.0 → v3.16.0 (GHSA-8rm2-7qqf-34qm remote-read denial of service,
  GHSA-wg65-39gg-5wfj Azure AD OAuth secret exposed via the config API,
  GHSA-vffh-x6r8-xx99 / GHSA-fw8g-cg8f-9j28 stored XSS), Grafana 12.0.2 →
  12.4.17 (CVE-2025-41115, reachable only with SCIM enabled), Loki 3.5.0 →
  3.7.11 and Promtail 3.5.0 → 3.6.11 (GHSA-497x-rrr9-68jp path traversal), in
  `docker-compose.yml` and `docker-compose.vps.yml`. Grafana's plugin is now
  installed through `GF_PLUGINS_PREINSTALL`, which replaces
  `GF_INSTALL_PLUGINS`. Apply with `docker compose --profile monitoring pull`
  and `up -d`.

- **Outbound connections could reach the server itself and the cloud
  metadata service (SSRF).** The ERP REST connector, the booking connectors,
  the webhooks, Slack, Teams and InfluxDB called any URL an administrator or an
  organization gave. They now share one policy (`internal/netguard`):
  loopback, link-local, multicast, unspecified and the metadata services
  (`169.254.169.254`, `fd00:ec2::254`) are always refused, private networks
  when `outbound_block_private` is true (`OPENEDGE_OUTBOUND_BLOCK_PRIVATE`:
  false on-prem, true in the SaaS compose files); every address a name
  resolves to is checked when the connection is dialled (DNS rebinding) and
  on every redirect; a URL is refused when saved (400). The operator's
  exceptions: `OPENEDGE_OUTBOUND_ALLOW` (docs/modules/MES.md "Outbound
  connections"). Impostazioni › Sicurezza shows and switches it, next to
  `mqtt_forward_block_private` (which the settings no longer read back as
  blank).

- **One organization could read another's Sparkplug B traffic, and a DCMD
  skipped every write check.** The Sparkplug group was `{org slug}-{site
  slug}`, which two organizations could share (`acme` + site `a-b`, `acme-a`
  + site `b`), and the drivers carried out a DCMD themselves, parsed as JSON,
  without the gateway's write setting, the range check, the engineering-unit
  conversion or the audit. The group is now `org-{org id}`, granted exactly,
  and a DCMD goes through core-api like a namespace `_set`
  (docs/adr/0002-sparkplug-on-every-driver.md).

- **Cloud sync sent its broker password encrypted.** core-api stores
  `cloud_mqtt_password` encrypted; the historian read it as stored and
  logged in with the ciphertext, and its container had no `ENCRYPTION_KEY`
  to decrypt it. It now decrypts it, and the compose files give it the key.

- **A live value was taken for whatever tag its payload named.** core-api
  stored a `data/` message under the payload's `tag_id` and sent it to the
  payload's `org_id` live channel; the broker only confines a login to its
  organization's topics. A login of one organization could publish another
  organization's tag id on its own topic and change what the other's
  screens showed. The tag must now be the topic's own (cached lookup), and
  the organization is the tag's.

- **An organization's administrator saw every organization's gateways** on
  the infrastructure page (`GET /api/infrastructure`), connection settings
  and their passwords included: the handler read the caller's organization
  from a context key nothing sets, and with no scope the query returned all
  of them. The Security Center's figures were empty for the same reason.

- **Release supply chain** (preparation for the EU Cyber Resilience Act).
  Every release image is signed keylessly with cosign by the release
  workflow and carries a CycloneDX SBOM attestation and SLSA build
  provenance; the GitHub release ships SBOMs for the Go modules, the npm
  packages and every image, with a signed checksum file. `SECURITY.md`
  states the supported versions, how to report a vulnerability, the response
  times and the CRA reporting procedure. Pull requests now fail on a
  CRITICAL vulnerability with a fix available in the lockfiles or in the
  core-api and web-ui images (Trivy); lower severities are reported.
  govulncheck is pinned instead of installed at `@latest`.
- **Signature verification on edge boxes**, opt-in:
  `OPENEDGE_VERIFY_SIGNATURES=true` makes driver-manager refuse a driver or
  OTA image that the release workflow did not sign (cosign, by digest). Off
  by default: locally built images are unsigned, and verification needs the
  public Sigstore services. The driver-manager image now includes cosign.

### Added

- **HTML widgets in synoptics: history and alarms.** A page can now read
  the history of a bound property (`cwidget.history(prop, {from: '-8h',
  step: '5m'})`), the open alarms of its tags (`cwidget.alarms()`: the same
  occurrences as the Alarms page, with ISA-18.2 state, priority and times),
  be told when they change (`cwidget.on('alarms', cb)`), and acknowledge one
  (`cwidget.ack(id, comment)`). The acknowledgement is the platform's own:
  the same occurrence as on the Alarms page, the user's *acknowledge alarms*
  permission, a comment where the settings ask for one, the audit trail and
  the BACnet forward; the operator confirms it in the platform's dialog,
  which the page cannot skip. A page sees only the tags bound to it. The
  synoptic now reloads its alarms as soon as they change (realtime socket),
  not only every 30 s (docs/modules/HTML_WIDGETS.md).

- **Passive OT monitoring (IDS) and OT risk assessment** (pack Sicurezza OT e
  NIS2, modules `ot_ids` and `ot_risk`, docs/modules/OT_IDS.md and docs/modules/OT_RISK.md).
  An optional sensor (`services/ot-sensor`, compose profile `ot-sensor`, off
  by default) listens on a mirror port or reads pcap files, never sends a
  packet, decodes Modbus/TCP, S7comm, EtherNet/IP-CIP, BACnet/IP, DNP3,
  IEC 104 and OPC UA functions with ARP/DHCP/LLDP, and ships per-minute
  summaries over HTTPS with its own token (optional mTLS) through a disk
  queue. core-api learns the expected behavior (7 days by default, per
  organization or zone), then detects new devices, talkers and protocols,
  write/program/stop/firmware commands from unexpected sources, cross-zone
  flows without a conduit, scans, address conflicts, silent sensors; as
  ISA-18.2 alarms (type `ot_ids`), and NIS2 incidents through a hook when an
  incident module registers. Acknowledge, "add to expected behavior", close,
  in bulk. The hosts seen join the inventory as the source `passive`
  (confidence 50) and their flows the inventory's flows. The risk
  assessment: threat scenarios per zone and conduit from a catalog of twenty
  OT threats (the organization adds its own), configurable likelihood and
  impact scales, inherent and residual risk with countermeasures checked
  against the assessments' answers, remediated vulnerabilities and the IDS's
  coverage, an explained SL-T suggestion to apply, acceptance by electronic
  signature (`ot_risk.accept`) or approval — never by the MCP server —,
  treatment actions (`remediation_actions.source = risk`), heat map,
  register, reviews and trend, report `ot-risk-assessment` and two sections
  in the assessment's technical report. CLI `openedge ot ids|detections|ack|
  accept-expected|sensors|learn|risks|risk-create|risk-sl|heatmap|…`, ten MCP
  tools (275 in all with the NIS2 incidents and SIEM export).

- **NIS2 incidents** (pack Sicurezza OT e NIS2, module `nis2_incidents`,
  docs/modules/NIS2_INCIDENTS.md). An incident register with detection and
  awareness times, the ENISA RSIT taxonomy (replaceable per organization),
  impact, IoCs, affected assets (ready for the OT asset inventory), timeline,
  evidence, response actions (in the generic `remediation_actions`, source
  `incident`) and lessons learned linked to an assessment. The reporting
  timeline of NIS2 Art. 23(4) and D.Lgs. 138/2024 art. 25 is worked out from
  awareness — early warning 24 h, notification 72 h, intermediate report on
  request, final report one month after the notification (calendar month on
  the organization's time zone, clamped to the month's end), a progress
  report every month while still ongoing — with two notices that go to
  somebody else: a personal data breach to the data protection authority
  within 72 h (GDPR Art. 33), due also when the incident is not significant,
  and the notice to the recipients of the services. Countdowns, warnings to
  the incident team at
  configurable thresholds (default 6 h and 1 h, and when a deadline passes)
  through e-mail, push, Telegram, Slack, Teams, PagerDuty, a significance
  helper (Art. 23(3), the baseline significant incidents of ACN's
  determinazione 379907/2025 with the expected service levels the
  organization set, and Implementing Regulation 2024/2690 as guidance), a
  "what to send now" panel and drafts of each stage in Italian and English as
  PDF (report registry) and JSON with the organization's identity (entity
  type, sector, ACN code, CSIRT referent and substitutes). OpenEdge does not
  submit: the user records the submission and its protocol, and the draft is
  frozen with its SHA-256 in the audit chain. "Crea incidente" on an alarm.
  Security officers are members of the organization's incident team (no new
  role); an assigned assessor reaches incidents only as a team member.
  Drills run the clocks and stay out of the KPIs. CLI `openedge incidents`,
  eight MCP tools (none records a submission or decides significance).
- **SIEM export** (module `siem_export`, docs/modules/SIEM.md). Audit trail
  (sign-ins and failures, permissions, configuration, writes to the plant,
  signatures, incident changes), lockouts and alarm states queued by the
  database in the writer's transaction and delivered to syslog RFC 5424 over
  UDP, TCP or TLS (RFC 5424, CEF, LEEF, JSON) or HTTPS (JSON lines, Splunk
  HEC, Elastic/OpenSearch bulk): per-organization and platform-wide
  destinations, filters by category and severity, at-least-once delivery with
  backoff, one sender per destination across servers, a bounded queue that
  drops and counts beyond it, health and last error per destination, a test
  button; outbound connections through the outbound policy. CLI
  `openedge siem`, two MCP tools (265 in all).
- **OT asset inventory, vulnerabilities, zones and conduits** (pack
  Sicurezza OT e NIS2, modules `ot_assets` and `ot_zones`, docs/modules/OT_ASSETS.md).
  One inventory of the OT assets (role, vendor, model, order number,
  firmware, serial, addresses, protocols and ports, criticality, zone,
  lifecycle, end of support, owner, custom fields, photos), linked to the
  gateways, maintenance assets and machines OpenEdge has. Discovery from the
  gateways' configuration and the drivers' findings, from the devices' own
  identity (a new read-only **identify** step of the S7, EtherNet/IP,
  BACnet, SNMP, OPC UA and Modbus drivers, off per gateway, at most once a
  minute), from CSV/XLSX files with the columns mapped in a preview and from
  uploaded Zeek/Malcolm/ICSNPP logs (hosts merged by MAC and IP, flows
  between assets); every value keeps its source and confidence, and a value
  a person set is never overwritten (a different one waits to be accepted).
  CSAF 2.0 advisories from files or from URLs (off until switched on,
  through the outbound policy) and CISA's KEV catalog, matched to the assets
  by vendor, product identity and firmware range with a confidence and its
  reasons, for a person to confirm or dismiss; CVSS v3/v4, KEV, an exposure
  score per asset and zone; a confirmed vulnerability becomes a remediation
  action. IEC 62443-3-2 zones (SL-T, scope) and conduits (direction, allowed
  service/port/transport, enforcing device) on a drag-and-drop diagram with
  automatic layout and SVG/PNG export; the flows of the logs that cross
  zones outside the conduits are findings; an assessment's zones can be
  taken from the inventory, the SL-T passing either way on request. Report
  sections (inventory, vulnerabilities by zone, zone diagram and
  conformance) in their own template and in the assessment's technical
  report; `openedge ot` commands and 14 MCP tools (255 in all).

- **OT security assessments: NIS2 and IEC 62443** (pack Sicurezza OT e NIS2,
  module `assessment`, docs/modules/ASSESSMENT.md). Versioned catalogs loaded at
  start-up (NIS2 Art. 20/21/23 with the Italian D.Lgs. 138/2024 and the ACN
  baseline determinations at the level the catalog states; IEC 62443-3-3
  SR/RE per zone and target security level; a 30-question quick check), each
  question with references, weight, guidance, evidence expected,
  remediation, effort and cost; the organization's own questions. A
  question-by-question interview made for the keyboard and for a tablet
  without network (answers and photos kept on the device and sent when it
  is back), several assessors, comments and evidence; compliance and maturity
  per domain, SL-A against SL-T per FR and zone, gaps by risk with a roadmap
  and an effort estimate; review and sign-off (an electronic signature,
  `assessment.approve`, when the Compliance pack is on) that freezes the
  assessment into a snapshot hash-chained per organization and recorded in
  the audit trail; re-assessment with the delta; executive and technical PDF
  reports through the report registry (also Excel), CSV/XLSX/JSON exports;
  remediation actions (owner, due date, status); a dashboard per customer.
  A new user role `assessor` works in the organizations it is assigned to,
  through the assessment routes only. CLI `openedge assessment` and nine MCP
  tools (none signs). The report engine draws radar charts and tables whose
  cells wrap, and can leave the period out of a record's report header.

- **MES load test** (`test/load/mes.sh`, docs/development/MES_PERFORMANCE.md): a plant
  of 200 machines with a year of production (50,000 orders, a million
  genealogy links, 2 million SPC subgroups, 100,000 NCs, 500,000 labor
  entries, 2,000 batches), 50 users and 200 machine counters, p50/p95/p99 of
  every MES endpoint before and after.
- **Lists a page at a time**: orders, stops, lots, non-conformities, CAPA and
  labor entries answer `X-Next-Cursor` on a full page, `?cursor=` continues;
  the pages offer "Carica altri".

- **Non-conformities and CAPA** (module `quality_nc`, docs/modules/QUALITY_NC.md).
  NCs opened by hand (operator, customer, supplier, audit) or by themselves
  from an SPC subgroup out of control, a sample out of specification and a
  lot put in quarantine, one open NC per cause; a defect catalog with 6M
  categories; the disposition (use as is, rework, repair, scrap, return to
  supplier) approved with an electronic signature under the Compliance pack
  (`nc.disposition`, required by default) and applied to the lot (scrap and
  returns leave it, rework holds it until the NC closes; lots gain the
  states `scrapped` and `returned`); CAPA after 8D with 5 Whys, Ishikawa,
  actions with evidence, effectiveness check, signed closing (`capa.close`)
  and the 8D report as a PDF; owners, due dates, email and push reminders
  and escalation; KPIs, Pareto and cost of poor quality; pages, operator
  panel card, the lot's state on Tracciabilità, report sections, namespace
  events (`…/_events/nc`), CLI and MCP.
- **Operator labor time** (module `labor`, docs/modules/LABOR.md). Clocking in and
  out of orders, operations and indirect activities from the operator
  panel, the phone and badge or QR codes; several operators per operation
  and one operator on several machines under a configurable split rule;
  entries stopped at the shift's end with a warning; corrections by
  supervisors and administrators with a reason (append-only, audited);
  efficiency against the routing's standard, cost by the operator's or the
  role's rate (administrators only); CSV, labor hours on the ERP
  confirmations when mapped, hours on CMMS work orders; operators see only
  their own time, supervisors their areas'.
- **ISA-88 batch control** (module `batch`, Produzione pack, docs/modules/BATCH.md):
  equipment classes whose units are the plant's machines, master recipes
  with procedure (unit procedures, operations, phases in sequence or in
  parallel, transition conditions), formula with limits and materials,
  versions with review, approval signed under Part 11 and comparison;
  batches executed phase by phase on the units through the platform's tag
  writes (the driver's acknowledgement for each), completed on a tag
  condition, a timer or the operator's confirmation, with the ISA-88
  states and commands (start, hold, restart, pause, resume, stop, abort),
  deviations, materials against lots and the order's genealogy; the
  electronic batch record append-only and chained by hash, its PDF and
  its signed release; `_batch` and `_events/batch` on the namespace; the
  operator panel's batch card; `openedge batch` and 13 MCP tools.

- **Production scheduling** (module `scheduling`, pack Produzione, on by
  default, docs/modules/SCHEDULING.md): a finite-capacity scheduler for the open
  production orders and their routings — machine calendars from the shifts
  in the site's time zone, less holidays, maintenance windows, CMMS work
  orders, the planner's blocks and open stops; alternative machines and work
  centers, sequence-dependent setups by family (setup matrix), transfer
  times, priorities, due and release dates, pinned operations; rules EDD,
  priority and shortest setup, forward and backward (just in time); 5,000
  operations on 50 machines in under a second. Draft plans compared side by
  side, moves checked against calendar, capacity and routing (refused with
  their conflicts), publishing that writes the planned start and end on the
  orders and operations, the operator panel's queue and `…/_order`; the
  published plan checked against the floor (operations behind, overruns,
  stopped machines) and replanned from now. A virtualized Gantt by machine
  or by order with zoom, drag and drop and keyboard moves, colours by order,
  status or custom field; planners named per organization; material
  availability as a warning. CLI `openedge mes schedule …` and six MCP tools.

- **Custom fields** (docs/modules/CUSTOM_FIELDS.md). An organization adds its own
  fields to production orders, the operations of a routing, lots, machines,
  articles, maintenance assets and work orders, stops and quality samples —
  text, long text, number with unit and decimals, integer, yes/no, date,
  date and time, single and multiple choice with colours, link to an order,
  a lot, a machine or an article, web address, e-mail — with required,
  default, min/max, format, help, sections, visibility and editing by role
  and a lock after a state (Impostazioni › Moduli › Campi personalizzati,
  with a live preview, drag to reorder, deletion that keeps the values,
  restore, versions). Starter sets for food, automotive, plastics, pharma
  and a general one, added with a click. The fields show in every create and
  edit dialog, on the records' pages and the operator panel; lists take them
  as columns, filters, sort and search (server side, indexed: 100,000
  orders with 20 fields filtered or sorted in 4–65 ms); CSV export and
  import; the report section `custom_records` and custom columns in
  `mes_orders`; `…/_order` and the work order events on the namespace; the
  ERP mapping (`custom.<key>`, REST, CSV and SAP); CLI `openedge
  custom-fields`, `openedge articles`; MCP tools `list_custom_fields`,
  `create_custom_field`, `delete_custom_field`, `list_custom_field_presets`,
  `apply_custom_field_preset`, `get_custom_values`, `set_custom_values`,
  `list_articles`, `create_article`. Every writer checks the values the same
  way (`internal/customfields`).
- **Articles** (Produzione › Articoli, `/api/articles`): a minimal item
  master — code, name, description, unit — with its custom fields and a CSV
  import that creates the articles it does not know.

- **MES: routings executed step by step** (docs/modules/MES.md "Routing"). An
  order's routing becomes operations with their machine, work center, setup
  and run time standards and quantity, moving pending → ready → running ⇄
  paused → completed (sequential, or in parallel when the routing says so);
  each counts its pieces from its machine's counters, its stops and OEE are
  its own, the next stage becomes ready when one completes and the last
  completes the order. API `/api/production-orders/:id/operations…`, the
  order's detail and the operator panel, the namespace (`_order` with the
  operation, `operation.*` events), CLI `openedge mes ops`, MCP
  `list_order_operations`, `set_operation_status`,
  `add_operation_quantity`. ERP connectors import a routing with the order
  and confirm each operation once (`confirm_operations`,
  `mapping.operation_confirmations`, `export.csv?kind=operations`), keeping
  the id the ERP gives.
- **MES: SAP connector** (kind `sap`, docs/modules/MES.md "SAP"): production orders
  and confirmations over OData v2 or v4, basic or OAuth2 client
  credentials, the CSRF token fetched and its session cookie kept, fetched
  again on a 403; entity sets and mapping configurable, with the PP services
  as documented examples; each confirmation posted once. A connector's
  secret without `ENCRYPTION_KEY` answers 409.
- **Time zone of the organization and of each site** (Impostazioni ›
  Organizzazione › Generale, and the site's edit dialog): an IANA name,
  checked by the server (`PUT /api/organizations/:id` and `PUT /api/sites/:id`
  take `timezone`; `""` clears it). Reports fall back to them after their
  own settings (schedule → report site → report organization → site →
  organization → server), and so do the energy days, the MES shifts and
  planned time and the ERP imports without a zone of their own. Unset, the
  server's zone applies exactly as before. Migration: two nullable columns,
  `organizations.timezone` and `sites.timezone`.
- **Users page**: search, role and status filters, a locked badge with the
  time the lock ends and an **Unlock** action (`POST /api/users/:id/unlock`,
  scoped like the other user actions), whether two-step verification is on,
  the last login; the permissions editor groups the permissions and says what
  each one allows.

- **HVAC fault detection and diagnostics** (module `fdd` in the Edifici/BMS
  pack, requires `equipment`, docs/modules/BUILDINGS.md): a library of 18 rules for
  air handling units, fan coils, VAV boxes, chillers, boilers and groups of
  zones (valve without effect, simultaneous heating and cooling, economizer,
  damper stuck, fan outside its BACnet schedule, supply deviation, filter
  clogged, sensor flatline and out of range, zone off setpoint, VAV airflow,
  setpoint overridden outside occupancy, chiller and boiler basics), each
  written into the rules engine for a unit's tags with its persistence and
  parameters; a fault carries its severity, an estimated hourly energy cost
  (the Energia pack's tariff in the band of the moment, or a configured
  price), the recommended action and the evidence, and is an ISA-18.2 alarm
  of type `fdd`. A learning detector models each unit on its own history
  (robust regression, robust z-scores, confidence) and flags deviations.
  Replay of a unit's rules on its history. New equipment templates: fan
  coil, VAV box, boiler.
- **Resources and bookings** (module `resources` in the Edifici/BMS pack,
  docs/modules/RESOURCES.md): anything a site books, such as meeting rooms,
  loading bays, hotel rooms, labs, berths or gates. Bookings are entered by
  hand, read by a connector (CSV file or REST pull, with a field mapping,
  identifiers joined from several columns and lists with one row per event) or
  sent with an organization's API key; the same list again changes nothing, and
  overlaps are told, not refused. Each resource is switched on before its
  bookings and off after them on a point of any protocol (or released, on
  BACnet) through the platform's audited write path, with an override by hand
  for who may write tags. The services used (power, air, any running or power
  tag) are charged to the booking's customer by energy and time, a use that
  spans two bookings split between them. Saving against the hours and days the
  resource would keep without bookings, utilization, availability, kWh per
  person.
- New equipment templates: serviced bay (climate, air, power), lighting
  circuit, conveyor line. New synoptic symbol for a lighting circuit; it and
  the conveyor show a system's warning and fault states (read only).
- **CMMS** (module `cmms` in the Produzione pack, requires `maintenance`,
  docs/modules/CMMS.md): an asset registry linked to machines, HVAC units and
  booked resources; work orders from alarms, FDD faults, plans and by hand,
  with states, priority, assignee, checklist, spare parts with stock, labor
  hours and costs, photos stored on the server (size limited); plans by
  calendar, run hours or cycles; the technician's flow in the PWA
  (`/m/work-orders`); MTBF, MTTR and backlog.
- With the Compliance pack: closing a work order can require an electronic
  signature (`workorder.close`, two-person rule against whoever completed
  it; record type `cmms_work_order`); the booking-driven commands and releases
  of a resource are refused and audited on a tag whose writes need a
  signature, and a resource cannot be saved on one.
- Namespace: `…/{machine}/_faults` (retained), `…/_events/fault`,
  `…/_events/workorder` (ADR 0001). Report sections `fdd_faults`,
  `resource_kpis`, `resource_charges`, `resource_savings`, `cmms_summary` and
  the templates `fdd-faults-by-cost`, `resources-monthly`, `cmms-monthly`. CLI
  `openedge fdd|resources|cmms`, 19 MCP tools (186 in all).

- **Compliance pack** (`compliance`: modules `data_integrity`, `esignature`
  — which requires `data_integrity` — and `haccp`, on by default;
  docs/modules/COMPLIANCE.md). For 21 CFR Part 11, EU GMP Annex 11 and HACCP; a set
  of technical controls, not a certification.
  - **Tamper-evident audit trail.** `audit_logs` is chained per organization
    by the database: a trigger stamps each row with its sequence number, the
    previous record's hash and `sha256(prev_hash || canonical record)`,
    whoever writes it; UPDATE, DELETE and TRUNCATE are refused. Existing rows
    are sealed once, in order, after a genesis record marked "pre-existing".
    Verification (job every 6 hours, `POST /api/compliance/audit/verify`,
    `openedge compliance verify`, MCP `verify_audit_chain`) names the first
    broken link; a daily Ed25519-signed anchor of each head is stored and
    written to `OPENEDGE_AUDIT_ANCHOR_DIR`, with the offline procedure to
    check it. The trail now records every change made through the API (by
    route) and every export, report generation, signatures, retention runs.
  - **Electronic signatures** on the actions an organization chooses
    (recipe release and load, GxP setpoint writes, alarm close, order
    completion, HACCP corrective actions, record approval, access reviews):
    428 `signature_required` until the request carries one; password and
    TOTP re-entered within the action, a meaning, an optional reason, the
    two-person rule; printed name, UTC and local time, record hash;
    append-only and in the chain. One signature dialog for the whole web UI.
    Writes from MQTT, rules, the namespace, Sparkplug and i3X to a tag that
    needs a signature are refused. The MCP server can never sign.
  - **Account policy**: password length, classes and maximum age, idle
    session timeout and re-authentication interval, shared accounts that
    cannot sign; **periodic access review** signed off by an administrator.
  - **Retention** per data class (history per tag group, audit trail,
    reports) with **legal holds**; a signed archive with manifest and
    checksums is made before anything is deleted. **History integrity
    proofs**: a signed digest per tag group and day, verifiable later.
  - **HACCP**: critical control points on tags or read by hand (a phone
    form), limits and monitoring frequency, automatic records, deviations as
    critical ISA-18.2 alarms with a mandatory corrective action (signed),
    verifications, monitoring gaps, the `haccp_log` report section and the
    `haccp-daily-log` template.
  - **IQ/OQ validation pack** template (PDF/Markdown): system description,
    configuration snapshot, IQ checklist, OQ scripts referencing the
    automated tests, Part 11/Annex 11/HACCP traceability matrix.
  - UI (Italian and English), CLI `openedge compliance …`, 9 MCP tools (167
    in all), acceptance `test/acceptance/compliance.sh`.
- **IEC 60870-5-104 driver** (`driver-iec104`, driver type `IEC_104`,
  docs/drivers/DRIVERS.md): one controlled station per gateway, reached at one or
  two addresses of a redundancy group (the other address takes over when
  the connection fails). STARTDT/STOPDT, TESTFR, the k/w windows and the
  t1/t2/t3 timers; general and counter interrogation at every connection
  and at their intervals; M_SP, M_DP, M_ME_NA/NB/NC, M_IT and their
  CP56Time2a variants; spontaneous events published with the station's time,
  which the namespace, the history and the spool keep; the quality
  descriptor (IV, NT, SB, BL, OV) as the tag's quality. Commands C_SC, C_DC,
  C_SE (normalized, scaled, float) with select-before-operate, activation
  confirmation and termination, only with `writes_enabled`, audited
  (`iec104.command`). Tag code `CA/IOA[:type][>command IOA]`.
- **DNP3 driver** (`driver-dnp3`, driver type `DNP3`): the master of one
  outstation over TCP. Integrity poll at connection, after a restart and at
  its interval, class 1/2/3 event polls, unsolicited responses (confirmed),
  time synchronization (LAN or non-LAN) when the outstation asks; binary,
  double-bit, counter, frozen counter, analog inputs and outputs with their
  flags as quality and their events with their own time. CROB (latch,
  pulse, trip/close) and analog outputs (int16, int32, float, double),
  select-then-operate or direct, every step checked against the echoed
  status, only with `writes_enabled`, audited (`dnp3.command`). Tag code
  `group/index[:option][>output]`.
- Both written from the standards in pure Go (`internal/iec104`,
  `internal/dnp3`) and checked against independent implementations: c104
  (lib60870-C) as the IEC 104 station and dnp3py as the DNP3 outstation.
  `POST /api/gateways/:id/telecontrol/discover`, `GET …/telecontrol/points`
  (every point the station reported, with type, flags, cause and source
  time), `POST …/telecontrol/import`; CLI `openedge gateways telecontrol`;
  MCP `interrogate_telecontrol_station`, `list_telecontrol_points`,
  `import_telecontrol_points`; the gateway form's section and a Points
  panel.
- **Utility pack** (docs/modules/UTILITY.md), modules `grid`, `water`,
  `renewables`, on by default:
  - **Remote sites** (`/remote-sites`, `GET /api/utility/sites`): per site
    and gateway the communication status, last contact, tags by quality,
    the delay between source time and arrival, the store-and-forward
    backlog and, for IEC 104 and DNP3, the link (address in use, events).
  - **Water** (`/water`): districts metered at inputs and outputs with a
    calculated net inflow tag, the water balance of a period, the minimum
    night flow of every night with a leak alarm (`mnf_leak`) in the ISA-18.2
    workflow, pump specific energy (kWh/m³) as a calculated tag, and the
    water library of equipment templates (well, tank, pumping station,
    treatment plant).
  - **Renewables** (`/pv`): SunSpec discovery of a Modbus device's model
    chain (common, 101-103, 111-113, 120-124, 201-204) and import of its
    points as Modbus tags with their scale factors; PV plants with the
    performance ratio, reference and specific yield and availability of IEC
    61724-1 (basic), day by day; a `pv_performance` report section (registered
    with the report engine's section registry) and the `pv-monthly` template; the
    weather station template.
  - CLI `openedge utility …`, 13 MCP tools (158 in all).
- **Single-line diagram symbols** in the synoptics (IEC 60617 style):
  circuit breaker, disconnector, transformer, busbar, line, meter, coloured
  energized / de-energized / unknown from their tag (double points
  understood).
- The Modbus driver reads six-digit addresses (`440084`, `340070`): the
  whole 0-65535 range of holding and input registers.
- **MES-lite (docs/modules/MES.md)**: two new modules in the Produzione pack and a new
  Qualità pack, on by default.
  - **Production orders** (`production_orders`): ISA-95 states (planned,
    released, running, paused, completed, closed), one active order per
    machine, good and scrap pieces from the machine's counter tags (resets and
    rollovers handled, nothing counted while paused) and entered by hand,
    each order's OEE and process values, the current order retained on
    `…/{machine}/_order` and its changes on `…/_events/order`, an **operator
    panel** for a 10" tablet.
  - **ERP connectors**: REST (JSON pull of orders, POST of confirmations) and
    CSV (upload/download or a directory read and written by a scheduled job),
    with a field mapping, idempotent imports and one confirmation per order;
    how to add SAP OData later is documented.
  - **Downtime** (`downtime`): stops detected from the machine's state or a
    run tag with a minimum duration, a reason tree per organization
    (planned/unplanned, OEE loss category), operator justification, Pareto by
    reason, machine, shift, category or loss, MTBF/MTTR; stops feed the OEE
    loss tree (unjustified ones as their own loss) and planned stops leave the
    OEE's planned time.
  - **SPC** (`quality`, pack Qualità): X̄-R, X̄-S, I-MR, p, np and c charts,
    limits from a baseline window, Cp/Cpk/Pp/Ppk, Nelson and Western Electric
    rules raising ISA-18.2 alarms (type `spc`), manual samples or automatic
    ones from tags.
  - **Lot traceability** (`traceability`, pack Qualità): lots, consumption and
    production per order, forward and backward genealogy with the orders'
    process values.
  - **Reports**: section types `mes_oee`, `mes_orders`, `mes_downtime`,
    `mes_spc`, `mes_interconnection`, `mes_energy_savings` (the Energia
    module's EnPI and year-over-year sections when the organization has it on),
    on the report engine's section registry, with an optional ownership check
    of the section's params (`SectionKind.Check`); shipped templates for the shift/production report and the
    Industria 4.0 / Transizione 5.0 interconnection evidence.
  - `GET /api/uns/machines` (core): the organization's machines with their
    state. CLI `openedge mes …`; 13 MCP tools (142 in all, with the Energia pack).
- **Energia pack: ISO 50001 energy management** (module `energy`, on by
  default; docs/modules/ENERGY.md). A meter tree per site — general meters,
  sub-meters and virtual meters bound to calculated tags — read from tags
  (an energy counter's growth or a power's integral) with an automatic
  balance and the unmetered share of every meter with sub-meters; carriers
  (electricity, gas, water, heat, compressed air, steam) with conversion to
  kWh, primary energy and TEP and CO₂ factors per year, seeded with Italian
  defaults and their sources and overridable per organization; tariffs by
  band on the report calendars (ARERA F1/F2/F3) with validity and a fixed
  part, costs per meter and cost center, 15-minute profiles; EnPIs (energy
  per piece, m², visitor, passenger, degree-day…) and ISO 50006 baselines
  fitted by linear or multivariable regression on degree-days from an outdoor
  temperature tag, production or typed-in series, with R², CV(RMSE),
  acceptance thresholds, daily deviation and CUSUM; Scope 1 and 2 CO₂
  (location- and market-based) exported as CSV or Excel for CSRD; a
  forecast of the current quarter hour's average power that raises an
  ISA-18.2 alarm before the contracted threshold is reached, and the
  history of peaks. A daily aggregation (`energy_daily`, per meter, band
  and carrier, in the site's time zone across DST) runs on the active
  server every 15 minutes, with backfill on demand. Report section types
  (`energy_cost`, `energy_balance`, `energy_co2`, `enpi`, `energy_yoy`,
  `energy_peaks`) and shipped templates: the monthly report per cost
  center, the energy diagnosis summary (D.Lgs. 102/2014), year over year.
  Site and area summaries retained on `uns/{org}/{site}[/{area}]/_energy`.
  Pages Cruscotto energia, Contatori energia, Tariffe e fattori; API under
  `/api/energy`; `openedge energy …`; 14 MCP tools (129 in all).
- **Report section types from a pack** (`internal/reports`
  `RegisterSection`, `RegisterTemplate`): a vertical pack adds sections with
  their own `params`, rendered into the same PDF and Excel.

- **SNMP driver** (`driver-snmp`, driver type `SNMP`, docs/drivers/DRIVERS.md):
  UPS, PDUs, switches and electrical panels, one agent per gateway; v1,
  v2c and v3 (USM: MD5, SHA, SHA-2; DES, AES-128/192/256). Tags are object
  instances by OID with the MIB's factor (`1.3.6.1.2.1.33.1.2.5.0*0.1`),
  read by GET many to a request (one at a time on a v1 agent's
  `noSuchName`). A walk (GETBULK) of system, ifTable, UPS-MIB (RFC 1628)
  and ENTITY-SENSOR-MIB, or of any OID, names what it finds — interfaces
  by `ifDescr`, sensors by `entPhysicalName` with their own scale,
  precision and unit — for import by preset or object. Traps and informs
  (v1, v2c, v3; informs answered) on the gateway's `trap_port` become
  alarms by rules — linkDown/linkUp, UPS-MIB alarm entries with their
  severity, UPS on battery, restarts, the gateway's own — kept on
  `trap:<rule>/<instance>` tags and in a trap log. SET when the gateway
  allows writes. Checked against pysnmp. UI (gateway form, "Objects"
  panel with the traps), `openedge gateways snmp walk|objects|import|traps`,
  MCP `scan_snmp_agent`, `list_snmp_objects`, `import_snmp_points`,
  `list_snmp_traps`.

- **EtherNet/IP driver** (`driver-enip`, driver type `ETHERNET_IP`):
  Rockwell ControlLogix/CompactLogix by tag name — controller and program
  scope, UDT members by path, array elements, bits of integers, every
  atomic type, STRING — and any CIP device by attribute
  (`@class/instance/attribute`, Get/Set_Attribute_Single). One connection
  (Forward Open), every scan's reads packed in Multiple Service Packets;
  writes (Write Tag with the controller's type, Read-Modify-Write for a
  bit) when the gateway allows them. The controller's tag list, with each
  structure's members, uploaded for import. Checked against cpppo's Logix
  simulator. UI ("Tags" panel), `openedge gateways enip upload|tags|import`,
  MCP `upload_enip_tags`, `list_enip_tags`, `import_enip_tags`.

- **Wireless M-Bus driver** (`driver-wmbus`, driver type `WMBUS`): the
  meters a USB stick on the box hears (IMST iM871A HCI; modes T1, C1, S1),
  decrypted with each meter's AES-128 key — security mode 5 (CBC) and the
  extended link layer's CTR — the records decoded as for wired M-Bus. The
  meters heard (manufacturer, id, type, RSSI, whether they decrypt) are
  listed for import (`12345678/0`); keys are stored encrypted with
  `ENCRYPTION_KEY` (409 without one) and never shown back. driver-manager
  maps the stick's port into the container. Checked against telegrams built
  and encrypted in Python (pycryptodome) on a pseudo-terminal, and the OMS
  mode-5 example. UI ("Meters" panel with the keys),
  `openedge gateways wmbus meters|key|import`, MCP `list_wmbus_meters`,
  `set_wmbus_key`, `import_wmbus_points`.

- **Alarm management per ISA-18.2 / IEC 62682** (`internal/alarms`,
  `internal/alarms/workflow`, `docs/modules/ALARMS.md`), in the core. Alarms have
  the lifecycle states of the standard — unacknowledged, acknowledged,
  back to normal unacknowledged (stays on the console until acknowledged),
  normal, shelved, suppressed by design, out of service — derived from the
  existing alarm rows, whose status keeps its old values. Acknowledgement
  with a comment, mandatory for the priorities an organization chooses and
  for the alarms that ask; closing with a note; every transition recorded
  with who, when and why (`alarm_transitions`, a trigger covers every
  writer) and in the audit log. Shelving with a reason, at most the
  priority's limit, ended automatically; out of service; suppression while
  the alarm's machine is not running or while a rule is active. Priorities
  1–4 with response times; the rationalization of each alarm (cause,
  consequence, corrective action). Escalation policies per organization:
  levels with a delay to users, on-call schedules, channels and addresses,
  repeated, stopped by the acknowledgement. On-call rotations by day or
  week in a time zone, with overrides, and "who is on call now". The KPIs
  of ISA-18.2 — alarms per operator per 10 min / hour / day, % of time in
  flood, the top 10 bad actors, chattering, fleeting, stale and standing
  alarms, MTTA/MTTR — by API, on a dashboard page and as the `alarm_kpi`
  section of scheduled reports. A new alarm console in the web UI (filters
  by state, priority, area, machine; bulk acknowledgement with a comment;
  shelve dialog; details with the log), escalation and on-call pages,
  real time over the existing WebSocket (`{"kind": "alarm"}` messages).
  The namespace's `…/_events/alarm` keeps its payload and adds `state`,
  `previous_state`, `transition`, `priority`, `comment`. Webhooks
  `alarm.acknowledged`, `alarm.shelved`, `alarm.unshelved`,
  `alarm.escalated`. CLI `openedge alarms console|ack --comment|shelve|
  unshelve|show|kpi|oncall`; MCP tools `list_alarms_by_state`,
  `get_alarm_details`, `acknowledge_alarms`, `shelve_alarms`,
  `unshelve_alarms`, `get_alarm_kpis`, `get_oncall_now` (105 tools). `GET /api/alarms/:id`
  (the mobile alarm page) answers the same detail with the state, priority,
  `comment_required`, shelf, escalation and log; the mobile page asks for
  the comment where one is required, and an escalation also reaches the
  phones (Web Push) of the users it names.

- **Mobile app (PWA) with push notifications of alarms** (`docs/modules/MOBILE.md`),
  in the core. The web UI installs on a phone's home screen (manifest, icons
  in every size, light/dark status bar) and opens on a mobile home (`/m`):
  alarms to acknowledge, favorite values live, favorite machines with their
  state, gateway status. Phone layouts for sign-in (MFA and SSO), the alarm
  list, a new alarm page (`/alarms/:id`) with acknowledgement and a comment,
  favorites, the plant explorer; a bottom bar replaces the sidebar under
  768 px. A service worker keeps the app shell for offline start, never
  caches the API, and installs a new release only when the user taps
  *Reload*. **Web Push**: a new notification channel `push` honours each
  user's lowest severity and quiet hours and the alarm's organization, sends
  to each device the user turned on (Profile → Push notifications), opens the
  alarm on a tap and deletes subscriptions the push service reports gone
  (410). VAPID keys are generated at the first start and kept encrypted with
  `ENCRYPTION_KEY`; without it push is off and says why. Only the browsers'
  push services are accepted as endpoints (`OPENEDGE_PUSH_ALLOWED_ENDPOINTS`
  adds others). New API: `/api/push/*` (config, devices, unsubscribe, test,
  preferences), `/api/favorites`, `GET /api/alarms/:id`; `POST
  /api/alarms/:id/ack` takes an optional `{"comment": "..."}`. New tables
  `push_vapid`, `push_subscriptions`, `push_preferences`, `user_favorites`;
  new column `alarm_events.ack_comment`. Push needs HTTPS, and on iPhone/iPad
  iOS 16.4+ with the app added to the home screen.

- **Calculated tags and rules** (`internal/calc`, `docs/modules/CALCULATED_TAGS.md`),
  in the core. A calculated tag is an expression over the organization's
  other tags — math, conditionals, `avg/min/max/delta(tag, "15m")`,
  `integral(power, "15m")` (kW → kWh), `counter_delta(counter, "1h")` across
  rollovers and resets — in a sandboxed language (expr, MIT: no builtins but
  the listed ones, no loops, a memory budget). It is an ordinary tag on the
  area's new `CALCULATED` gateway, so it has its namespace topic, history,
  trend, synoptics, forwards, i3X and alarm rules. engine-historian evaluates
  it when an input changes (or every period), sharded by connected
  component, chains in topological order, bad input → bad output, only on
  the active server of a pair, and publishes it retained on its own topic
  and as a Sparkplug B metric of the gateway's edge node (ADR 0002).
  A dependency cycle is refused when saved (`400 dependency_cycle`); a tag of
  another organization cannot be named. Rules: a condition with a duration
  (`for`), a clear condition (hysteresis), a throttle and actions — open and
  clear an alarm, write a tag through the audited write path (`rule:org-N`),
  notify (per channel), call a webhook (`rule.active` / `rule.cleared`);
  state inactive → pending → active → cleared, every transition recorded with
  what its actions did. API `/api/calculated-tags` (with `/test` and
  `/dependencies`) and `/api/rules`; pages **Tag calcolati** and **Regole**
  with an expression editor, tag picker and live preview; `openedge calc` and
  `openedge rules`; 12 new MCP tools (98 in all with the other changes of this release). Acceptance and a load run
  with 10,000 calculated tags (docs/modules/CALCULATED_TAGS.md).
- **Scheduled reports** (core, `internal/reports`, `docs/modules/REPORTS.md`,
  Report → Report programmati). Per-organization templates (JSON: tables of
  tags × aggregates, line/bar charts, KPI tiles, alarm summary, text; header
  with organization, site and logo) rendered server-side to PDF (pure Go,
  vector charts) and Excel (real numbers, native charts) over a day, week,
  month or chosen dates in the organization's or site's time zone, also by
  time band: configurable calendars of bands and holidays, with the Italian
  ARERA F1/F2/F3 as a preset. Aggregates include a counter's growth
  (`delta`, energy meters) and a rate's integral (kW → kWh); they read the
  historian's hourly aggregates. Cron schedules per report, a job queue in
  Postgres with retries and backoff that runs each job on one server only
  (`FOR UPDATE SKIP LOCKED`, standby servers idle), an archive with
  retention, delivery by email to users and other addresses, with a signed
  expiring download link instead of attachments above a size threshold.
  New permission `can_manage_reports` for editing and running; everyone in
  the organization reads and downloads. CLI `openedge reports …` and eight
  MCP tools (`list_report_templates`, `save_report_template`,
  `save_report_schedule`, `run_report`, `list_report_archive`,
  `get_report_link`, …). Links in emails need `OPENEDGE_PUBLIC_URL`.
- **Sparkplug B on every driver, on by default** (Modbus, S7, OPC UA, MQTT,
  Redis, BACnet, KNX, M-Bus, LoRaWAN): each gateway is an edge node,
  `spBv1.0/org-{org}/…/{gateway}_{id}/{machine}`, its machines are devices
  and its measures metrics aliased by tag id, born with unit, range and type
  (NBIRTH/DBIRTH), reported by exception, dead with its PLC (DDEATH) and with
  its driver (NDEATH, as the will of its own MQTT session, and on a stop),
  born again on `Node Control/Rebirth`. A host with the write grant writes
  with DCMD, checked and audited like every write. `SPARKPLUG_ENABLED=false`
  turns it off for a driver; the publish mode still applies. Tested against
  an independent host (Eclipse Tahu's schema, pysparkplug) in the acceptance
  run.
- **Unified Namespace explorer** (web UI *Unified Namespace*, core): the
  organization's tree site → area → line → machine → measure, opened level by
  level, with live values, metadata (unit, description, limits, type, tag
  id), last update, alarms, the machine's state and every topic with a copy
  button; search. `GET /api/uns/tree`, `GET /api/uns/node`;
  `openedge uns tree|node`; MCP `browse_uns`.
- **Machine state, OEE and shift on the namespace**: `…/{machine}/_state`
  (from its state tag, or `PUT /api/uns/machines/{id}/state` for a machine
  without one), `…/{machine}/_oee` (organizations with the OEE module),
  `…/{site}/{area}/_state` with the running shift, and the events
  `_events/state`, `_events/shift`, `_events/recipe`.
- The machine form chooses the machine's **area** (or the area of its first
  tag), with the line and the equipment type suggested from the existing
  ones and the equipment templates.

- **Module catalog: one core, vertical packs** (`internal/modules`,
  `docs/reference/MODULES.md`). The core is always on and can no longer be switched
  off: edge, every driver, plant, alarms, history, trend, synoptics,
  reports, MQTT, i3X, integrations, users. Trend, synoptics, reports and i3X
  were gateable and are core now (stored rows for them are ignored). The
  vertical packs — Produzione (oee, shifts, recipes, maintenance, kpis),
  Edifici/BMS (equipment, schedules: new keys) and Analisi avanzata
  (forecast) — are switched per organization by a global administrator, on
  a new Modules section with one switch per pack and per module;
  dependencies follow (`oee` requires `shifts`). All modules are free and on
  by default; switching one off keeps its data. `GET /api/modules/catalog`
  feeds the menu filter and the settings page; `PUT
  /api/organizations/:id/modules` takes `enable`/`disable` and is global
  admin only. Equipment templates are no longer gated by `synoptics`; BACnet
  schedules and tag forecasts are gated by their own modules. Background
  jobs (forecasts, OEE snapshots, losses and alert rules, maintenance
  silencing) skip organizations with the module off; the dashboard leaves
  out their blocks. CLI `openedge modules catalog`, `openedge orgs modules
  --enable/--disable` with pack keys; MCP `list_module_catalog`,
  `get_org_modules`, `set_org_modules`; a switched-off module's command or
  tool says so instead of answering with nothing. A test walks every API
  route and fails when one belongs to no module or is gated wrongly.
- **Versions you can see.** SemVer from `vX.Y.Z` tags is linked into every
  binary and the web UI at build time: `core-api --version`,
  `openedge version` (CLI and server), `GET /api/system/version`, the
  `version` field of `/api/health/detailed`, the Settings page header, and a
  start-up log line in every service. driver-manager reports its own build
  version when the installer left `AGENT_VERSION` at a placeholder.
- **Release channels** as image tags: `:X.Y.Z`, `:X.Y`, `:stable`/`:latest`
  (the newest release), `:lts`/`:X.Y-lts` (releases marked LTS, security
  fixes for 12 months). See docs/development/RELEASES.md.
- **Upgrade test in CI** (`test/upgrade/run.sh`, `make upgrade-test`): the
  previous release installs and fills a database through its own API, this
  version starts on it, and the test checks that logins, organizations,
  tags, history and module settings read back, that no table lost rows or
  columns, that a restart changes nothing, and that the upgraded schema has
  every column a fresh install has.

- **Forwarding per organization** (`org_mqtt_forwards`): an organization's
  administrator sends its tag values to brokers of somebody else's (a MES,
  an energy platform, a customer), from the organization's settings, the
  API (`/api/organizations/:id/mqtt-forwards`) or `openedge forwards`. Only
  that organization's values, optionally only some sites (areas and
  gateways through the API), as plain JSON
  (`{"tag","tag_id","v","ts","q","unit"}`) on `{prefix}{site}/{area}/
  {gateway}/{tag}`: the receiver learns nothing of BACnet, KNX or the PLCs.
  Outbound only. TLS, login, connection test, status (connected, values
  sent, last error), password stored encrypted. A forward may not point at
  this server or at link-local addresses (cloud metadata);
  `mqtt_forward_block_private=true` also refuses private networks on a
  shared server. Sent by engine-historian; unlike the platform-wide cloud
  sync, safe on a server several organizations share.

- **Active/standby servers** (`OPENEDGE_HA_MODE`, docs/deploy/HIGH_AVAILABILITY.md):
  two servers, the standby's Postgres a streaming replica of the active's.
  A server is active when its database is the primary: promoting the
  standby's (keepalived's notify script does it with the virtual address)
  makes it active. driver-manager runs drivers only on the active server and
  stops them on the standby (also those Docker restarts at boot); core-api
  answers `GET /health/ha` 200/503 for load balancers and
  `GET /api/system/ha` (role, replication, lag); with
  `OPENEDGE_HA_PEER_DSN` a server that comes back after a failover with its
  database still a primary steps down (timeline check), so the plant is
  never driven by two. Shared-database mode elects with an advisory lock.
  `docker-compose.ha.yml`, `deploy/ha/` (replication setup, standby
  rebuild, keepalived example), `openedge system ha`. Checked by
  `test/ha/run.sh` with two real Postgres clusters: replication, failover,
  and the old primary coming back.

- **Load test** (`test/load/run.sh`, `test/load/loadgen`): a whole stack run
  natively and the values of 50,000-100,000 tags published as drivers do;
  it reports what reached the history, the backlog, the catch-up time, the
  publish-to-history latency and each process's CPU and memory.

- **M-Bus driver** (`driver-mbus`, driver type `MBUS`): the meters of a
  building's wired M-Bus (heat, water, gas, electricity) through a level
  converter, serial-over-TCP or the box's serial port (driver-manager maps
  the device into the container). The bus is scanned for meters by primary
  address and by the secondary address search (masks narrowed on
  collisions, for meters left at address 0); each meter's answer (every
  telegram of a multi-telegram one) is decoded: identity, and records with
  quantity, function, storage, tariff, value and unit (kWh, MJ, m³, W,
  m³/h, °C, K, bar, V, A, h; BCD, integers, reals, dates). A tag is a
  record: `5/0`, or `12345678/0` by secondary address. Read only. Checked
  against pyMeterBus, an independent implementation. UI (gateway form,
  "Meters" panel), `openedge gateways mbus scan|meters|import`, MCP
  `scan_mbus_network`, `list_mbus_meters`, `import_mbus_points`.

- **KNX/IP driver** (`driver-knx`, driver type `KNX_IP`): a building's
  KNX bus through a KNX/IP interface (tunnelling, with acknowledgements,
  L_Data confirmations, heartbeat and reconnection) or a KNX/IP router
  (multicast routing). A tag is a group address in a datapoint type
  (`1/1/1:9.001`, or `1/2/1:1.001>1/2/0` when commands go to another
  address than the status); DPT 1, 5, 6, 7, 8, 9, 12, 13, 14, 17 and 20.
  Values come from the bus as devices send them, and are asked for on
  connecting. Group addresses are imported from the ETS project export (CSV
  or XML, UTF-8/UTF-16/Latin-1) with names, groups, types and units; a bus
  monitor (`knx_group_seen`) lists the addresses seen on the bus for those
  the export lacks. Commands (GroupValueWrite) are off unless
  `writes_enabled`, confirmed by the bus and read back from the status
  address, audited. Checked against xknx, an independent KNX stack.
  UI (gateway form, "Group addresses" panel), `openedge gateways knx
  import|seen`, MCP `import_knx_group_addresses`, `list_knx_bus`.

- **History recovered from the controllers' trend logs**: when a BACnet
  device answers again after an outage (of the device, the network or the
  driver), the driver reads with ReadRange the Trend Log objects that record
  its tags' points and stores the values of the hole in `tag_history` with
  their own time stamps (source `bacnet_trendlog`): from the last value
  stored to the moment the device answered, nothing twice. On by default
  (`trend_recovery`, at most `trend_recovery_h` hours back, default 72).
  `GET /api/gateways/:id/bacnet/trendlogs`, `openedge gateways bacnet
  trendlogs`, MCP `list_bacnet_trendlogs`.

- **BACnet schedules and calendars**: a device's Schedule objects (week,
  exceptions by date, range or calendar, default) and Calendar objects
  (dates) are read on request and shown readable ("07:00" → 21.5,
  "2026-12-25", "*-12-25" every year). Changing one is a command: the write
  permission, `writes_enabled` on the gateway, an audit entry; the driver
  writes it in the value type the controller has and reads it back. In the
  BACnet panel ("Schedules", with a week and exceptions editor),
  `openedge gateways bacnet schedules|schedule-set`, MCP
  `list_bacnet_schedules`, `set_bacnet_schedule`.

- **Equipment templates** (`internal/equipment`): air handling unit, chiller,
  pump, electrical panel, fire zone (read only) and generator/UPS, each a set
  of roles. `POST /api/equipment/match` reads a unit's tags (by code or name
  prefix: `1001/` for a BACnet device) and proposes which plays which role,
  from Desigo abbreviations (TSu, TRa, FanSu, Flt…), Italian and English
  names, units and kinds; `POST /api/equipment/synoptic` draws the unit's
  synoptic from the confirmed roles. In the BACnet panel ("Create synoptic"),
  `openedge equipment templates|match|synoptic`, MCP `list_equipment_templates`,
  `match_equipment`, `create_equipment_synoptic`.

- **Building services symbols for synoptics**: damper and coil (position from
  a tag in %, or open/closed), filter (red when clogged), heat recovery wheel,
  humidifier, chiller, boiler and air duct (supply/extract, moving air). A
  value widget shows a tag's state text instead of the number; a setpoint on
  a BACnet point offers Release.

- **HTML widgets command and show state.** A page's property marked
  *commandable* writes its tag through `cwidget.write(prop, v)`,
  `cwidget.release(prop)` or an AVEVA-style assignment, after the operator
  confirms in the platform's dialog, with the permission, checks and audit of
  every write. Each property also carries its quality, alarm state (active /
  acknowledged) and value name (`cwidget.quality/alarm/text/timestamp`).
- **Value labels** (`value_labels` on tags): names for a tag's values. A
  BACnet scan reads the state texts of multi-state and binary points and the
  import copies them; `PUT /api/tags/{id}` sets them.

- **BACnet alarms**: the devices' own alarms (event notifications sent to
  the gateway, and GetEventInformation every `alarm_poll_s`) are OpenEdge
  alarms — raised on leaving normal, cleared on return, severity from the
  BACnet priority. Acknowledging one in OpenEdge (web, API, i3X, CLI, MCP)
  sends AcknowledgeAlarm to the device; an acknowledgement given in the
  building's own station shows in OpenEdge. `GET .../bacnet/alarms`,
  `openedge gateways bacnet alarms`, MCP `list_bacnet_alarms`.
- **BACnet commands** (off unless `writes_enabled`): a write is a
  WriteProperty of the present value at `write_priority` (8–16, default 10),
  read back with the priority array, so the result says when a higher
  priority holds the point. `POST /api/tags/{id}/release` (web "Release",
  `openedge tags release`, MCP `release_bacnet_command`) gives the slot back.
  Only outputs and values: inputs and life-safety objects are refused (409).

- **BACnet/IP driver** (`BACNET_IP` gateways), read only: one gateway is one
  building network. Devices are found by Who-Is (broadcast, directed to
  addresses in other subnets, or through a BBMD as a foreign device, and
  behind BACnet routers), read with ReadPropertyMultiple in batches that fit
  each device (segmented answers, ReadProperty for devices without RPM), and
  optionally by change of value (COV, renewed, with a safety poll). Status
  flags set the quality (fault bad, out of service or overridden uncertain).
  Tag code: `device/type:instance[/property]`, e.g. `1001/AI:3`.
- **BACnet network scan and point import**: the driver lists every device and
  its points (name, description, unit) in a catalog; the gateway's
  Devices panel, `openedge gateways bacnet scan|devices|import` and the MCP
  tools `scan_bacnet_network`, `list_bacnet_devices`, `import_bacnet_points`
  turn them into tags named after the objects, typed by kind, with units.
  Writes to BACnet tags are refused (409).
- A BACnet gateway's driver runs on the host network by default, to hear the
  building network's broadcasts (`network_mode: bridge` opts out); it reaches
  the database and broker through the loopback ports (`HOST_NET_*`). Edge
  installers publish those on 127.0.0.1:15432 and :11883.

- **Payload decoders for MQTT gateways.** A device that does not send JSON —
  binary, base64 or hex frames, several readings in one message — is read
  through a decoder: a JavaScript `decode(msg)` function, or a preset that
  ships with OpenEdge. It returns readings with the time the device took them;
  each tag picks its value with its JSON path. Scripts run sandboxed (fresh
  runtime per message, 0.5 s limit, no file, network or module access), are
  checked when the gateway is saved, and can be tried on a pasted message in
  the gateway form before they are relied on (`POST /api/decoders/test`).
- **MiDo data logger preset** (UP/IS data frames and AN announce frames,
  protocol v3): every input as `in<N>` at its reading time, battery, RSSI,
  SQI, and status and per-input alarm bits as separate true/false values.
  Checked against the manufacturer's decoder on field frames and 500 random
  frames of every data type.
- `stale_after_minutes` on MQTT gateways: how long without data before the
  gateway's tags are marked bad. A gateway with a decoder and no value is not
  checked (the scan-rate rule marked a device reporting every few hours bad a
  minute after each message).
- **Alarms on history** (`alarms_on_history` on MQTT gateways with a
  decoder): the alarm rules run over every reading of a message, in order,
  with delays measured between readings. An excursion that began and ended
  between two reports is recorded with its real start and end and is not
  notified; what is still active at the newest reading is, and so is the end
  of an alarm notified earlier. Off by default: only the newest reading is
  evaluated.

### Changed (action may be needed)

- **Operator panel**: what asks the operator something now comes first (a
  stop to justify, a sample due), then who is clocked, then the work; an
  order with a routing has its buttons and counts on its current operation
  only. The menu groups SPC and lot traceability with the non-conformities
  under Qualità; the platform's tag-value recipes are "Ricette macchina".
- Labor entries still open on an operation or an order are stopped when it
  completes (`operation_completed`, `order_completed`).
- `GET /api/production-orders/current` no longer carries the order's events,
  process values and lots (the order's page does).

- **MES: an order's routing cannot change once the order has started** (it
  is being executed), and an order with a routing is completed by its last
  operation, not by hand. Overlapping shifts count once in the OEE's planned
  time.

- **The audit trail is append-only.** `UPDATE`, `DELETE` and `TRUNCATE` on
  `audit_logs` now fail (the Compliance pack's hash chain): a script that
  pruned the table must use a retention policy instead (archived, signed,
  outside legal holds). Deleting a user no longer sets `user_id` to NULL on
  their records (the foreign key is gone). The existing rows are sealed in
  the background after the first start (about a minute per million rows). A
  `pg_dump`/restore keeps the chain (triggers are restored after the data).
- **Electronic signatures may be required.** With the `esignature` module
  on (the default), HACCP corrective actions, record approvals and access
  review sign-offs need a signature; other actions only when an
  organization asks for it. API clients that perform them get 428
  `signature_required` and must send `{"signature": {...}}`; the MCP
  server, API keys and delegated OAuth tokens cannot sign.

- **Alarms back to normal wait for an acknowledgement.** An alarm that clears
  before anyone acknowledged it now stays on the console as "back to normal,
  unacknowledged" until somebody does (ISA-18.2's RTNUN); `rtn_ack_required:
  false` in `PUT /api/alarms/settings` restores the old behaviour. Alarms
  already cleared when upgrading are not affected. Saving a tag's alarms
  keeps the ids of the definitions sent back with their `id` and clears only
  the open alarms of the definitions removed (it used to recreate them all
  and clear every open alarm of the tag). Where an organization requires a
  comment, `POST /api/alarms/{id}/ack` without one answers `400
  comment_required`.

- **Sparkplug B identities changed**: group `org-{org id}` (was
  `{org}-{site}`), edge node `{gateway}_{gateway id}` (was
  `{area}-{gateway}`), device = the machine (was the gateway), metric = the
  namespace measure with the tag id as alias. Births are no longer retained:
  a host asks for them with `NCMD Node Control/Rebirth` (Ignition and Tahu
  hosts do). A host that writes needs an external login with the write
  grant. The historian stores the drivers' Sparkplug values only with
  `publish_mode = sparkplug_only` (otherwise the namespace carries the same
  values). The acceptance run needs `pysparkplug` in
  `$OPENEDGE_BACNET_PYTHON`.

### Changed

- **The settings look like one product.** Every page in Impostazioni has the
  same header (the menu's name, the settings trail, the actions on the
  right), the same width and spacing; the settings menu is lighter and no
  longer repeats the section's icon. Forms saved as a whole (notification
  channels, backup, InfluxDB, KPI targets, energy calculation, the
  organization's name/colour/time zone) show their changes, check fields as
  you type with the message under the field, warn before leaving with
  unsaved changes, and report the outcome as a toast. Status colours come
  from the design tokens and read in both themes. Empty lists (API keys,
  webhooks, MQTT forwards, connected apps, ERP connectors) say what goes
  there and how to add one.
- **OEE profiles moved to Impostazioni › Moduli › Profili OEE**
  (`/settings/modules/oee-profiles`): they configure how OEE is computed.
  Recipes and the shifts calendar stay in Produzione. The **i3X explorer**
  moved to Impostazioni › Sistema › Strumenti sviluppatore
  (`/settings/system/developer`, administrators); Integrazioni › i3X now
  shows its status, address, credentials and documentation. `/oee-profiles`,
  `/i3x` and `/i3x/explorer` redirect (docs/reference/MODULES.md, "Where a module's
  pages live").

- **The web interface has a new structure.** The menu is grouped by what
  you do — Panoramica, Monitoraggio, Impianto, Produzione e qualità,
  Energia, Edifici, Utility, Manutenzione, Compliance, Report e analisi —
  with groups that fold (remembered), an unacknowledged-alarm count next to
  Allarmi and the pages of switched-off modules left out.
  Every setting is in one **Impostazioni** area (`/settings`) with its own
  menu: Organizzazione, Utenti e permessi, Moduli, Notifiche, Sicurezza,
  Integrazioni, Sistema. The old addresses (`/system?tab=…`, `/users`,
  `/organizations/:id/settings`, `/security`, `/audit`, `/fleet`,
  `/releases`, `/infrastructure`, `/diagnostics`, `/mqtt-monitor`, `/i3x`,
  `/connected-apps`, `/erp-connectors`, `/alarm-escalation`,
  `/energy/settings`, `/compliance/retention`) redirect to their new place.
  The header has the search (Ctrl/Cmd+K, now also finding tags, machines,
  gateways and active alarms), the organization switcher, an alarm bell and
  a user menu with profile, language, theme (light, dark, as the system)
  and logout. API paths are unchanged.
- **The first namespace sync of a large plant takes half the time**: the
  metadata and the clears are published in batches instead of one PUBACK at
  a time — 100,000 tags from 18.7 s to 9.7 s (`loadgen -sync`,
  docs/adr/0001-unified-namespace.md).
- **The historian keeps up with large plants.** A tag was found with one
  query per tag every minute that compared slugged names with no index, so
  each lookup read the whole tags table: with 50,000 tags it stored about
  11 values a second. Now a gateway's tags load in one query into memory,
  values are written in batches (one INSERT per 200 ms or 5,000 rows), and
  they are handled on eight workers, one tag always on the same one. core-api
  handles live values the same way and no longer logs every Sparkplug
  message.

### Fixed

- The remediation actions list failed when an action had no due date (an
  action made by hand without one): such an action is now simply not
  overdue.
- **MES at scale**: a lot trace read the organization's whole genealogy
  into memory (the server was killed under load); the downtime Pareto and
  MTBF/MTTR counted the newest 5,000 stops of the period only; a report's
  orders section could miss every order of the period; ERP confirmations of
  a connector could never be sent once other orders outnumbered them; the
  machines' counters dropped readings under load. List, detail and
  dashboard times at that size went from up to 7 s (p95) to under 300 ms
  (docs/development/MES_PERFORMANCE.md).
- **Several core-api on one database**: the NC reminders, the labor
  shift-end stops, the maintenance plans' work orders (made twice) and the
  loss tree now run on one server a tick.
- An order run by a batch can no longer be completed by hand while its batch
  runs; a disposition on a lot already consumed leaves it consumed (it was
  released and could be consumed again).

- **OEE: a planned stop inside a maintenance window was left out of the
  planned time twice.** The planned production time is now the window less
  the union of the time outside the shifts, the maintenance windows and the
  stops justified as planned. A maintenance window titled as a changeover
  stays planned time (the loss tree counts it as a setup loss), and a
  stop's loss leaves out its part inside a maintenance window.
- **MES: two core-api took every automatic SPC sample twice.** Each sample
  now belongs to a sampling slot, stored once per characteristic and slot,
  and judged once.

- **Sparkplug B: a gateway's health applied out of order.** An edge node
  applied each `sys/health` message of its gateway on a goroutine of its
  own, so an `offline` could run after the `online` that followed it and
  leave the devices dead (DDEATH, no DBIRTH) on a link that was up until
  the next health message: ten seconds for the drivers that repeat it, the
  next change of the link for the others. The latest status is now applied,
  in order.

- **A scaled INT tag of the Modbus driver was published in raw counts.**
  The driver reads a register as a 16-bit integer, which the
  engineering-unit conversion did not take as a number: the value went out
  unscaled (a frequency of 5001 for 50.01 Hz). 8- and 16-bit integers are
  scaled now.

- **In shared-database high availability, opening the HA status could stop
  the drivers.** `/api/system/ha`, `/health/ha` and the report scheduler in
  core-api asked for the role the way driver-manager does, which takes the
  advisory lock: a core-api asked first became the lock holder and its own
  server's driver-manager a standby. They now observe the role
  (`cluster.Observe`), as engine-historian does.

- A setpoint or button on a synoptic wrote a scaled tag wrongly: the page
  converted the value to raw counts and the server converted it again (50 bar
  on a 0..27648 ↔ 0..100 tag was refused as out of range). It also went
  through i3X, which wants the i3X permission instead of the write one.
  Synoptic writes now go to `POST /api/tags/{id}/write` in engineering units.
- An HTML widget imported through MCP (`import_html_widget`) had every
  property unbound: the bindings were stored as `tag_id`, and the page reads
  `tagId`.

- The fleet status (`GET /api/fleet/status`, `openedge fleet status`, MCP
  `get_fleet_status`) answered 500 every time: it counted gateways through a
  `gateways.org_id` column that does not exist. It counts them through the
  organization's sites and areas.
- Logging out answered 401 and was never audited, and an administrator could
  delete their own account: both read the user from context keys nothing
  sets. They read the session's claims now (`middleware.GetUsername`).
- Alarm webhooks (`alarm.active`, `alarm.cleared`) were never delivered: the
  organization was looked up in a `gateways.org_id` column that does not
  exist.
- Acknowledging an alarm on the Alarms page recorded "System Admin" as the
  user, whoever acknowledged it.

- Importing tags from LoRaWAN devices failed every time: the insert named
  columns the tags table does not have (`display_order`, `updated_at`) and an
  `ON CONFLICT (gateway_id, code)` with no unique constraint behind it.
- Editing an OPC UA gateway in the web UI saved it without its security
  mode, policy and pinned server certificate: the API client rebuilt the
  connection settings from a few fields instead of sending the form's.

- **Tags page counts said the wrong thing.** "N with alarms" counted tags
  with an alarm *configured*, and "good quality" lumped values marked stale
  together with tags that never received one. The bar now reads up to date
  · not valid · no data · active alarms · with alarms configured, each a
  filter on the table, with a hint on what it counts.

- **History resolution follows the chart.** `POST /api/history/batch` takes
  `points` (about the chart's width): a window with fewer samples comes back
  as the samples themselves; otherwise buckets are sized to it, read from
  the narrowest continuous aggregate that fits, and carry each bucket's min
  and max. Fixed levels used to turn 24 hours into 24 hourly averages and
  30 days into 30 daily ones, averaging spikes away. The trend draws the
  min/max envelope, shows each pen's data age and its gateway's last
  contact, and no longer offers "first", which the server never accepted.
- **Trend export.** CSV of what is drawn, an Excel workbook from the server
  (`POST /api/history/export.xlsx`, export permission: the period's samples,
  or buckets with min and max past 200,000 rows, times in the user's zone,
  an Info sheet) and a PNG of the chart with its legend.

- **Trend.** On a phone the tag list and the pen panel took the whole width
  and left the chart none; they now float over it, closed by default. The
  x axis showed the data's extent instead of the chosen window (a single
  sample put "2027 2028 2029" under it), and a logger's lone sample in the
  window drew nothing: the axis is the window, sparse series get markers.
  Each unit has its own y axis (bar, l/s and V were squeezed onto one),
  units come from the tag, a stretch with no data breaks the line instead
  of being bridged, and one finger reads values while two pinch-zoom.
- **Trend live mode** slides continuously (one pixel at a time) instead of
  jumping 10 s, draws values as they arrive over the realtime socket, and
  fetches the window's history once plus a 2-minute tail every 30 s — it
  re-downloaded the whole window every 10 s. The badge shows the time of
  the last value, or that the realtime channel is down.
- **Trend view kept.** Pens (colours, hidden ones), window, aggregation and
  live are in the page address: a reload no longer empties the chart, the
  address is a link to the view, and the last view comes back from the
  menu. The last value of each pen is held (dashed) up to now or the window
  edge, and BOOL tags are drawn as steps.

- **Drivers started by driver-manager could not reach the internal broker.**
  driver-manager put them on a network of its own ("industrial-network",
  which no compose file defines) while mosquitto is on openedge-net (or the
  project's default network on an edge box or Coolify). Docker isolates
  bridge networks, so a driver read its device and could not publish a
  value. Drivers now join the manager's own network (or `DRIVER_NETWORK`).
- **Coolify:** `docker-compose.coolify.yml` had no `engine-historian` (no
  history or trends) and, with the `edge` profile, built none of the driver
  images driver-manager starts. Both are there now, checked by a test.

- **Only a global admin can create organizations.** `POST /api/organizations`
  checked the admin role alone, so a customer's org admin could open new
  tenants on the platform. Renaming, deleting and MFA settings were already
  limited to their own organization.
- `make vps-up-edge` builds the driver images: with driver-manager on the
  server, the first gateway created could not start its driver.

- **Tag sheet with several tags on one MQTT topic.** Import refused them as
  duplicate addresses and export kept only one of them. A tag in the sheet is
  now its address plus its JSON path; a row without a path on a topic several
  tags read is refused as ambiguous, and changing the path of the only tag on
  a topic updates it.

- Readings delivered late or in a batch keep their own time end to end. The
  MQTT driver stamped every value with its arrival time; the historian's
  periodic floor was measured on the server clock, so of a batch of
  quarter-hourly readings arriving together all but the first unchanged one
  were dropped; an older reading replaced a newer current value (historian and
  core-api); a resent batch was written twice; alarms raised from a reading
  were stamped with its arrival.
- Two tags reading different fields of the same JSON message on one MQTT
  topic: only the first was ever updated.

### Dependencies

- Updates of December 2026: Traefik v3.8.3 (`docker-compose.vps.yml`),
  `gin-contrib/cors` v1.7.12, `klauspost/compress` v1.21.0, `signintech/gopdf`
  v0.40.0; in the web UI the patch and minor releases of axios, mqtt.js,
  i18next, MapLibre, TanStack Query and Table, react-hook-form, zustand and
  Vite; in the forecaster numpy 2.5.5, huggingface_hub 2.8.0 and urllib3
  2.8.1; Alpine 3.25 under the OT sensor.
- `github.com/gopacket/gopacket` v1.8.1 (BSD-3-Clause): the passive OT
  sensor's frame decoding, pcap/pcapng reading and AF_PACKET capture, pure Go.

- Added `github.com/signintech/gopdf` v0.38.7 (MIT, pure Go; with
  `phpdave11/gofpdi`) for the PDF reports. `golang.org/x/image` (BSD,
  already indirect through excelize) is now direct — the Go fonts embedded in
  the PDFs, the WebP decoder for organization logos — and goes from v0.44.0
  to v0.45.0, which fixes GO-2026-6222 (excessive memory in the VP8L/WebP
  decoder, which the logo path would otherwise reach).
- `github.com/expr-lang/expr` v1.18.1 (MIT), the expression language of the
  calculated tags and rules: no dependencies of its own.
- `github.com/SherClockHolmes/webpush-go` v1.4.0 (MIT) for Web Push (RFC 8291
  encryption, VAPID): it needs only `golang-jwt/jwt/v5` and `x/crypto`,
  already in the module, and OSV lists no advisory for it. The service
  worker is built by a small Vite plugin of our own
  (`services/web-ui/vite-sw-plugin.ts`) rather than vite-plugin-pwa/Workbox,
  whose build toolchain added some 250 npm packages with open moderate
  advisories (glob, minimatch) to the image build: no npm package added.
- `github.com/gosnmp/gosnmp` v1.47.0 (BSD-2-Clause, no dependencies) for the
  SNMP driver; `github.com/danomagnum/gologix` v0.44.0-beta (MIT, with
  `npat-efault/crc16`, BSD) for the EtherNet/IP driver's session, Forward
  Open and tag list. govulncheck finds nothing in either.

## [3.5.0] - 2026-10-06

### Security

- Signed-in sessions can now be retired before they expire. Every request
  checks the token's `token_version` against the user's: a password change or
  reset ends the user's other sessions (the session that made the change gets
  a new token), a change of role, organization or i3X write permission ends
  all of them, and a deleted user's token stops working at once. The version
  was written on every token and bumped on reset, but never checked: a
  demoted admin, or whoever held a password since changed, kept access for up
  to 24 hours. Applications authorized through OAuth lose their refresh
  tokens on a password change or reset.
- Web UI build tooling: source-map-js 1.2.2 (GHSA-68fv-2mgg-jv7q, development
  dependency only, not shipped to the browser).

### Fixed

- An OEE profile with no pieces or good-pieces tag showed 100% performance
  and 100% quality as if measured: the "automatic" estimate read a column
  `tag_history` does not have, the error was dropped, and the default was
  100. They are now reported as not measured (`"none"`, shown as "—"); the
  value stays 100 as a neutral factor, so the OEE is what is measured. The
  automatic availability counted every critical alarm on the platform; it
  now counts the profile's gateway, else its area, else its organization.
- SCADA synoptics, after a full review of the editor, viewer, widgets and API:
  - The second save in an editor session was always refused as "modified by
    somebody else"; a rename without a layout erased the drawing; leaving the
    editor dropped unsaved changes without asking.
  - A momentary (jog) button could leave a PLC output on: the OFF write was
    lost when the press ended by cancel or lost focus. A toggle button wrote
    while the tag's state was unknown.
  - Symbols drawn from a bad, uncertain or frozen reading (socket down) looked
    normal: a pump fed bad data spun as RUN. They are now greyed and marked.
  - A decimals value out of range crashed the whole page; pipe flow never
    animated and label `{{value}}` was never filled in the viewer; a state tag
    with onValue other than 1 matched any higher value; navigation buttons
    without a tag could not be clicked; button and setpoint widgets could not
    be added from their palette preview or selected on the canvas.
  - Undo missed typed edits and nudges and lost redo on a plain click;
    shortcuts fired inside menus; locked widgets could be deleted; widgets
    could be dragged off the canvas; one page's error or data could show on
    the next.
  - The API now checks layouts (a JSON array), names, colours, canvas size
    (100–10,000 px), body size, and that site and area are the caller's own;
    a duplicate name is a 409, not a 500.

- The dashboard's status bar said "0/N gateways online" on every plant: the
  overview counted every gateway as unknown, expecting the page to fill in
  their health from another call it never made. It now reads each gateway's
  health from Redis, as the gateways page does, and lists the offline ones.

## [3.4.0] - 2026-10-03

### Changed (action may be needed)

- **Write commands from the cloud broker are refused unless enabled.** Cloud
  sync is one connection for the whole platform, and its write path
  (`{prefix}/sys/write/{org_id}/…`) took the organization from the topic,
  which anybody able to publish on the cloud broker chooses: they could drive
  any organization's PLCs. The platform administrator now picks, in System →
  Cloud sync → Writes from the cloud, which organizations accept them
  (`cloud_write_org_ids`). The list starts empty: an installation that sends
  commands from the cloud must tick its organization after upgrading.
- **An account still on the default password `admin123` must change it at
  the next sign-in.** Until then the session can only read who it is, change
  the password and sign out; the web UI shows nothing but the change-password
  screen. This applies to a new installation started without
  `OPENEDGE_INITIAL_ADMIN_PASSWORD`, and at startup to every existing global
  admin whose password is still the default (it used to be a log warning
  only). The password itself is not rotated, so nobody is locked out. Sessions
  opened before the upgrade keep working until they expire (24 h).

### Dependencies

- Web UI lint on eslint 10, @eslint/js 10, eslint-plugin-react-hooks 7 (with
  the React Compiler rules) and globals 17. The code was brought in line with
  the new rules rather than the rules switched off: state copied from props
  into effects is set during render or derived, data loads start from effects
  and set state when the response arrives (`lib/startLoad`), components are
  no longer created inside render.
- Go 1.27.1 (builder images golang:1.27-alpine, runtime alpine:3.24),
  golangci-lint 2.14, gin-contrib/cors 1.7.9.
- Web UI on vitest 5 with coverage-v8 5, and minor updates of react-query,
  react-i18next, prettier and typescript-eslint.
- Web UI on Tailwind CSS 4: the configuration moved from `tailwind.config.js`
  into `src/index.css` (`@theme`), PostCSS uses `@tailwindcss/postcss` and
  autoprefixer is gone. Class names were renamed by the official upgrade tool
  (`shadow-sm` → `shadow-xs`, `outline-none` → `outline-hidden`, …), with its
  rewrite of the button variant `outline` undone. Screens were compared with
  version 3 page by page and dialog by dialog, element positions identical:
  buttons keep the pointer cursor, borders their colour, and form labels
  their distance from the field (v4 spaces `space-y-*` with a bottom margin,
  which an inline label ignored).

### Security

- An organization without OEE profiles was shown the "legacy" OEE, computed
  from the platform's `oee_*` settings — tag ids that may be another
  company's line. Those settings now belong to the platform administrator,
  and to the organization only when it is the platform's only one (the rule
  the hourly OEE history already followed); everybody else has no OEE until
  they create a profile.
- Editing a user accepted any password length; it now requires 12
  characters, as creating one did.
- Web UI: ip-address 10.7.3 (via mqtt → socks), for GHSA-rpw4-54j3-4h4q,
  GHSA-2vr4-cq9g-pvrc, GHSA-j6r3-76f7-8jcv and GHSA-h3mg-xc3c-68pw.

### Fixed

- Editing an existing user reset the sites and areas they were restricted to
  as soon as the dialog opened; saving removed the restriction.
- In getting started, choosing "+ New organization" when one already existed
  was undone on the next render.
- The trend page fetched history twice after a manual refresh.
- Removed an unused trend dashboard component.

## [3.3.0] - 2026-09-27

> **Read before upgrading a multi-organization server.**
> The broker now denies receiving by default; a client receives only what a
> role grants it. That is what every organization's role was written for, but
> the plugin's stock default allowed everything, so until now any broker
> login — an edge box's, and the read-only one every browser gets —
> received every organization's data. The broker applies the new default at
> its next start. Shift times are now read on the plant's clock (`TZ`,
> default Europe/Rome) instead of UTC: shifts start and end at the times
> written, and OEE planned time and per-shift reports move with them.

### Added

- **Tags from Excel or CSV.** Tags → Import takes an .xlsx or .csv signal
  list, with the columns named in Italian or English (Nome/Name,
  Indirizzo/Address, Tipo/Type, plus history, deadband, unit, decimals,
  scaling, invert, JSON path). Before anything is written it shows, row by
  row on the spreadsheet's own line numbers, what would be created, what
  updated and which fields change, and what is wrong and why; one wrong row
  and nothing is written. A column that is absent leaves existing tags alone.
  Decimal commas, a BOM, semicolons and title rows above the table — what
  Excel in an Italian locale produces — are read. A template per gateway
  (addresses in that driver's format, a drop-down for the type, an
  instructions sheet) can be downloaded from the same dialog.
  `POST /api/tags/import/file`, `GET /api/tags/import/template`.
- **Six more synoptic symbols** — fan, conveyor, mixer, compressor and heater,
  animated while their tag says they run, and a silo with its level.
- **Synoptic page templates:** a new page can start from a line overview, a
  machine detail or a tanks-and-pumps layout, with the symbols in place and
  labelled, ready to bind to tags.
- **Shifts on a week calendar**, with night shifts drawn across midnight, the
  current time, the days nobody covers, and ready-made patterns (3 or 2 shifts
  Monday–Friday, day shift, continuous 3×8 and 2×12) created in one click.
- **Getting started** (`/setup`): from an empty installation to the first
  values read from a PLC in four steps on one page — organization, site and
  area; the PLC (Siemens S7, Modbus TCP, OPC UA) with a connection test that
  says what to check when it fails; the tags, imported from Excel or added by
  hand; and where to go next. The dashboard offers it while there is no PLC.
- **MQTT logins for external systems.** Organizations → Infrastructure → MQTT
  creates a read-only broker login for a SCADA, Node-RED or a MES: it reads
  that organization's tag data and alarms, publishes nothing, and can be
  revoked on its own. The password is shown once. Until now the only way in
  was editing Mosquitto's dynamic-security file.
  `GET/POST/DELETE /api/organizations/:id/mqtt-clients`.
- **"Test connection" for the external broker and the cloud sync,** before
  saving, with the reason in words (address not found, port closed, firewall,
  TLS, password). `POST /api/system/mqtt/test`.
- The MQTT settings explain how another system reads the data: broker
  address, topic layout, message content, Sparkplug, gateway state. The
  system page's tabs can be linked to (`/system?tab=backup`).
- **Tags export as Excel or CSV** with every column
  (`GET /api/tags/export?format=xlsx|csv`), alongside the PLC declaration text.
- **The web UI in Italian and English, all of it.** Until now the sidebar and
  the system tabs were translated and the other forty pages had text fixed in
  the source, in one language or the other or both.
- **A menu grouped by what you are doing** (Overview, Plant, Operations,
  Analysis, Integrations, Administration) and a quick search, Ctrl+K, that
  finds a page by name or by what it is for.
- Confirmations in the application's own dialog, saying what will happen,
  instead of the browser's; empty lists that say what the thing is and offer
  the next step.

### Fixed

- Creating, renaming or deleting a site, area, gateway or tag that failed said
  nothing: the error went to the browser console. A failed write of a value to
  the PLC from the tag list said nothing either, and a non-numeric value was
  sent as NaN.
- A straight synoptic pipe was drawn in a square fitted into its box, so a
  long thin pipe showed as a stub in the middle. It runs the whole length now,
  at the same thickness.
- Error messages replaced the server's explanation with a fixed "Server Error"
  or "Not Found" in English.
- The tag export refused a global administrator who had not picked an
  organization (400, "X-Organization-ID header required").
- Password hints said six characters; the server requires twelve.
- **Security:** the MQTT broker let any login receive any organization's
  messages: the dynamic-security plugin allows receiving by default and every
  per-organization grant assumed the opposite. Found by the new test for
  external logins; it affected the browsers' own login too.
- **Security:** the dashboard showed every organization's alarms, tag names,
  logins, PLC writes, recipe loads, OEE lines and custom KPIs to any signed-in
  user; the OEE overview, hierarchy and profile export listed every
  organization's lines. They show the caller's organization.
- **Security:** shifts belonged to nobody — one company's admin could change
  or delete the shifts every other company's OEE was planned on, and see who
  worked them. Shifts belong to an organization now; the existing ones go to
  the organization when there is only one, otherwise they stay as platform
  defaults, which apply to an organization until it creates its own. Only
  people of the same organization can be assigned.
- **Security:** a maintenance window created by one organization silenced
  every organization's alarm notifications while it ran, removed the hours
  from every organization's OEE and was recorded as a setup loss on every
  organization's lines. A window belongs to its organization now (one with no
  organization is the platform's and applies to all). Custom KPIs are listed,
  computed and editable only on the organization's own tags.
- **Security:** OEE history, the factory rollup, loss analysis, exports and
  alert rules were shared across organizations: the history export without a
  profile returned every organization's rows, any profile id could be read,
  rollups averaged every organization's lines, and an OEE profile could be
  built on another organization's tags to read its production. All are scoped
  to the organization now; rollups are written per organization, attributed to
  that organization's shifts, and no longer duplicated when the job re-runs.
  Not yet scoped: the fallback OEE for profiles without tags (it counts
  alarms and data quality across the installation) and the legacy single-OEE
  mode's settings.
- Shift times were read in UTC: a 06:00 shift started at 08:00 in summer in
  Italy, and OEE counted the wrong hours as planned. Deleting the default
  "Pomeriggio" or "Notte" shift brought it back at the next restart.
- **Security:** an organization's administrator could read and change the
  platform settings — broker, cloud sync, retention, notification channels —
  which belong to the whole installation: pointing the cloud sync at a broker
  of their own sent every organization's data there. Settings, reload and the
  notification test are for the global administrator only.
- The cloud sync always connected in plain TCP, so a cloud broker that speaks
  only TLS on 8883 — nearly all of them — never connected. Port 8883 now uses
  TLS, in the historian and in core-api.
- Deleting an organization left its web UI login active on the broker.
- **Security:** the trend chart's tooltip put the tag alias and a STRING
  tag's value into HTML unescaped: anyone able to name a tag could run script
  in the browser of whoever hovered the chart. Both are escaped.
- **Security:** the MFA enrolment QR code was fetched from api.qrserver.com
  with the TOTP secret in the URL, handing the second factor to a third party
  (and showing nothing on a plant network without internet). The server now
  draws it.
- Clicking a tag in the trend page's tag list only said "select a chart
  first": the page never has one, so tags could not be added from the list.
- Switching an OEE profile on or off turned "respect shifts" and "respect
  maintenance" back on.
- The loss/Pareto tab stayed empty when it opened before the profiles loaded.
- The dashboard showed the current shift's times in UTC.
- Dates picked in the trend and history pages could fall on the day before
  (a UTC date next to a local time).
- Saving a user's permissions ignored the server's answer: a refused change
  closed the dialog as if saved. Setting up MFA failed silently on an error.
- Removing an SSO provider, deleting a webhook and restarting a plant's edge
  box now ask first; the SSO removal also reports a failure.
- The gateway list's columns shifted for non-admins; the tag list reloaded the
  whole page after reordering; the organizations page counted "active"
  organizations, a state they do not have.
- Synoptic editor: bringing a widget forward or back can be undone; a setpoint
  widget's decimals no longer become NaN; its confirmation stays inside it.
- The audit report card is shown only to the global administrator, the only
  one the server serves it to. The cloud MQTT password and the broker password
  have separate show/hide buttons.

## [3.2.0] - 2026-09-26

> **Read this before upgrading an installation that is already running.**
> Several changes alter what an existing plant does, and none of them raises
> an error to tell you — each shows up as a value, an alarm, a topic or a
> machine that behaves differently from the day before. The most dangerous is
> the first one below. The checklist is in `docs/development/RELEASE-ACCEPTANCE.md`,
> section 6c.
>
> 3.1.0 has a section below but was never tagged or published. Everything in
> it is part of this release.

### Changed — behaviour an existing installation will notice

- **External writes now reach every driver — check who sends them before
  upgrading.** Writes arriving on `sys/write/{org}/...` (cloud, apps,
  third-party systems) were published on a topic only the OPC UA driver
  listened to. To an S7, Modbus or MQTT gateway they were logged as sent and
  went nowhere. They now reach every driver, converted to device units like
  every other write. **A system that has been publishing writes for months
  without effect will start moving machines the moment this is installed.**
  Find out which systems publish on `sys/write/#` before upgrading.

- **Write commands expire.** A command carries the moment it was issued and a
  driver refuses one older than the configured validity (30 s by default,
  System → MQTT, or `openedge settings write-max-age`), answering the operator
  with the reason. It stops setpoints given while a box's link was down — and
  every retry of them — from all running when the link returns. It needs the
  clocks of the server and of any box roughly in sync: a command dated more
  than the validity in the future is refused as a clock problem. **Run NTP.**

- **Each gateway is polled by its box, or by the server — never two, never
  none.** The server used to poll every gateway, including those given to a
  box; the only box of an organization used to take every gateway. Now the
  server skips gateways assigned to a box, and a new box takes nothing until a
  gateway is assigned to it. An organization that had exactly one box keeps it
  taking everything (its scope is set to "all" on upgrade); where the server
  also polled those gateways, it stops — which removes duplicated values from
  history.

- **Engineering-unit scaling now happens in the driver, so alarm thresholds
  finally mean what was typed.** Scaling used to be applied only in core-api,
  on the way to Redis and the WebSocket. The historian and the alarm engine
  both saw the raw value: a gauge read 25.3 bar while the trend of the same tag
  read 6912, and a high alarm at 80 bar was compared against raw counts —
  on a 0..27648 transmitter it was exceeded on the first reading and stayed
  active. From this release every consumer sees engineering units.

  On a tag with `scaling_enabled`, therefore: some alarms that were always
  active clear, some that never fired start firing, some trip at a different
  point of the range; `historize_deadband` starts filtering in engineering
  units; the trend shows a step at the moment of the upgrade, because rows
  already in `tag_history` stay raw. **Before upgrading, run
  `scripts/eu-scaling-alarm-review.sql`** (read-only) — it lists every alarm
  that changes and how. Converting the stored history is left to you, with the
  SQL in `docs/reference/EU_SCALING.md`, because it is an irreversible rewrite of a
  hypertable. Payloads now carry `"eu": true`, and core-api converts only those
  without it, so drivers and core-api can be upgraded in either order.

- **driver-mqtt: one vocabulary for true and false, and a refusal instead of
  "off".** The same word read differently depending on packaging: `on` inside
  `{"v":"on"}` was false, a bare `on` was true. Worse, any word outside the list
  — `OPEN`, `RUNNING`, `abilitato`, `null` — read as **false**, reporting a valve
  shut or a pump stopped. Now `true/1/on/yes/t/y`, `false/0/off/no/f/n` and any
  number (non-zero is on) are accepted; anything else produces **no value**
  and a log line. A BOOL tag that used to sit at false forever will now go
  quiet instead — check the log after upgrading.

- **A `/` in an organization, site, area, gateway or tag name no longer adds a
  topic level.** "Linea 1/2" used to publish on a seven-level topic that the
  historian could not resolve, so the tag was never historised. Those names
  now reduce to `linea-1-2`. Such tags start being historised, and **their MQTT
  topic changes**: an external subscriber (Ignition, a third-party host) bound
  to the old topic stops receiving until it is re-pointed.

### Fixed

- **Driver failures never reached the gateway event log, and other events were
  filed against the wrong gateway.** engine-historian read the health topic on
  its own: it took the third segment as the gateway — the organization, since
  the topic became `sys/health/{org}/{gateway}` — and stored the payload as the
  status, so driver-manager's JSON overflowed the column and was lost. It now
  shares core-api's parser, checks the gateway belongs to the organization in
  the topic, ignores the empty payload of a deleted gateway, and marks a gateway
  in error's tags BAD as it does an offline one's.
- **Reading a gateway did not say which box polls it.** The assignment was read
  from the database and dropped when the response was built.
- A failing TimescaleDB job is reported with the table it works on.

- **The edge box could never start from an installation.** Its compose pulled
  `ghcr.io/inferis995/openedge/driver-manager:latest`; the release publishes
  `openedge-driver-manager:<version>`, and four of the six drivers were not
  published at all. The box stopped at its first `docker compose pull`. All
  drivers and the historian are published now; a box is pinned to the version
  of the core-api that generated its installer.
- **Commands never reached a box.** Its bridge carried no `cmd/write` in and no
  result out: a setpoint to a PLC behind a box never arrived.
- **Two boxes of one organization knocked each other off the broker.** They
  shared one MQTT client id.
- **Removing a box left its key working** — as a key with no box behind it,
  which polls every gateway. Removal now revokes the key in the same step.
- **Gateway reads never returned the box a gateway is assigned to**, so the web
  UI showed every gateway as unassigned and saving an edit could move it back
  to the server; **creating a gateway ignored the box chosen in the form.**
- **`TZ` never reached the box's driver-manager**, which fell back to
  Europe/Rome whatever the plant's timezone.
- **The vulnerability gate reported "clean" when it had not checked.**
  govulncheck prints its preamble before fetching the database, so a failed
  fetch exited 1 with output already written, the guard (`-z "$OUTPUT"`) did
  not fire, and the gate printed "No call-reachable vulnerabilities". Any exit
  other than 0 or 3 now fails the build. Closing it showed that removing
  `toolchain go1.25.13` had moved the build backwards: go1.26.0 carries 25
  reachable stdlib advisories. The toolchain is pinned to **go1.26.8**.
- **The historian refuses NaN, infinities and non-positive timestamps.** FLOAT8
  stores NaN without complaint, and Postgres sorts it above every value, so one
  uninitialised float register made AVG, MIN and MAX over its window NaN. A
  negative timestamp buried the row before 1970, where retention deleted it.
- **Modbus reports tags it can never read.** An address that does not parse,
  or a type the driver cannot decode (STRING), was skipped in silence on every
  poll; it is now logged once per tag.

### Security

- Go toolchain **1.26.8** (see above); Docker base images `golang:1.26-alpine`,
  `alpine:3.24` (core-api held on 3.22 — it needs `postgresql16-client`, whose
  presence in 3.24 was not verified; `apk upgrade` still applies 3.22's
  patches), `node:26-alpine`, `nginx:1.31-alpine`.
- golangci-lint **v2.13.2**: v2.5.0 was built with go1.25 and panics on a 1.26
  module instead of linting it.

### Dependencies

- React 19 with react-dom and their types; the APIs removed in 19 were checked
  one by one and none is used. `zod` removed — nothing imported it.
- 12 Go modules, 31+ frontend packages, 11 GitHub Actions.

### Added

- **Who polls which PLC, from the web UI and the CLI.** Organization → Edge
  shows what the server polls, every box with its state, scope and number of
  gateways, and warns when a gateway is polled by nobody; boxes can be renamed,
  given a scope, removed. Gateways get "Who polls it: the server / a box".
  CLI: `openedge boxes list|scope|rename|remove`, `openedge gateways assign`,
  `openedge settings write-max-age`.

- **The edge box, for plants with no internet.** A self-contained installer
  (drivers, broker with bridge to the platform, `cleansession false` so values
  queue across a link drop) that pulls its configuration from core-api and
  applies it transactionally. Each box knows which gateways are its own, sends
  its own heartbeat, accepts only commands addressed to it, and gateways are
  assigned to a box from the web UI.
- **Communication-loss and frozen-value alarms.** Judged on the clock, not on
  an incoming sample — a dead PLC sends nothing, and an alarm that waits for a
  sample to evaluate never fires.
- **A gateway that stops answering says so**, as an alarm and a notification.
  Its health topic now carries the organization (`sys/health/{org}/{gateway}`);
  the old shape is still accepted during a rollout.
- **Database health**: failing TimescaleDB jobs, pool saturation and stuck
  queries raise an alert.
- **Monthly service report** (availability per gateway, outages merged) and
  **device inventory** with CSV export.
- **Backup failures notify**, the scheduled backup checks it can write and
  warns before the disk runs out.

- **Modbus RTU on a serial line, and RTU over TCP.** The driver spoke Modbus TCP
  and nothing else — the URL was `fmt.Sprintf("tcp://%s:%d", ...)`, hardcoded.
  On the plants this platform is meant to reach that leaves out most of what is
  actually installed: inverters, energy meters and older instrumentation speak
  Modbus RTU over RS-485 and have no Ethernet port at all. Every one of those
  jobs needed a serial-to-Ethernet gateway bought and wired for it.

  `simonvetter/modbus` already supported RTU, and the client already carried
  `Speed`, `DataBits`, `Parity` and `StopBits` next to a comment reading
  "Default for RTU, ignored for TCP" — somebody saw this coming and stopped
  there.

  Three transports now: `tcp` (unchanged, and what a configuration that names
  none still means), `rtu` (a serial device), and `rtuovertcp` (RTU framing over
  a socket, which is what a serial gateway in transparent mode gives you —
  confusing it with plain TCP produces a connection that opens and then answers
  nothing). The web UI grew a transport selector and, for RTU, the device, baud
  rate, parity, data bits and stop bits; the IP field disappears rather than
  sitting there empty and required.

  The RTU timeout defaults to one second rather than the TCP five: on a serial
  bus one slave that is switched off would otherwise hold the poll loop for five
  seconds every scan, and every other device on the line would go stale waiting
  for it.

  **`docker-compose.serial.yml`** carries the device passthrough, because a
  `devices:` entry naming a port that does not exist makes `docker compose up`
  fail for the whole stack — and most installations have no serial adapter. Set
  `MODBUS_SERIAL_DEVICE` and add the file. It documents the trap that
  `/dev/ttyUSB0` is assigned in enumeration order, so a second adapter or a
  reboot renumbers it and the gateway then polls the wrong port;
  `/dev/serial/by-id/...` follows the adapter instead.

  The connection-test endpoint no longer answers "No IP address configured" to a
  serial gateway. It says what is true: a serial port belongs to the machine
  running the driver container, this handler runs in core-api, and a check that
  opened the device here would be reporting on the wrong computer.

  Eight tests, each verified by reintroducing the defect. One of them was added
  *because* the verification found the first version wanting: the
  backward-compatibility test went through `NewClientFromConfig`, which sets the
  transport explicitly, so it passed with the fallback inside `transport()`
  deliberately changed to RTU — it asserted the behavior of one path while
  claiming the behavior of both. There are two defaults; there are now two
  tests.

### Fixed

- **The backup button in the web UI produced a file with no history in it.**
  `GET /api/system/backup` ran pg_dump with `--exclude-table=_timescaledb_internal.*`.
  In TimescaleDB a hypertable's rows do not live in the table they are named
  after: they live in chunk tables under exactly that schema, and the parent is
  an empty routing shell. So the export threw away every sample ever recorded
  while producing a dump that looks complete — the CREATE TABLE for
  `tag_history` is right there, and so is every configuration row. An operator
  pressing that button got a file that restores an empty historian, and until
  this release `validateRestoreIntegrity` called that success.

  This was not deduced: `TestTheInAppBackupContainsTheHistory` seeded one row
  with a value unique to the run and found the schema present and the row
  absent, on a real TimescaleDB, in CI.

  The exclusions are gone from the export and from the pre-restore safety
  backup — a safety backup that cannot restore the history is not a safety
  backup, and it is taken at the one moment it will ever be needed, immediately
  before `DROP SCHEMA public CASCADE`. `ImportRestore` now wraps the replay in
  `timescaledb_pre_restore()` / `timescaledb_post_restore()`, which is what
  makes dumping the catalog safe and is the sequence `scripts/restore.sh` has
  always used. `post_restore` runs whatever the replay did: leaving the
  extension suspended is worse than a failed restore, because from then on
  nothing ages or compresses and nothing says so.

  `scripts/backup.sh` never excluded anything and was correct throughout. Only
  the in-app path was affected.

- **A tag import that failed halfway left the gateway half configured, and
  reloaded the driver onto it.** The import walked the lines writing as it went,
  collected failures into a list, and then sent the reload command whatever had
  happened. A thousand-line file failing at line five hundred left 499 tags
  written, 501 missing, and a driver restarted onto that gateway polling
  addresses that no longer matched the tag list. That does not present as a
  failed import; it presents as a plant reading wrong.

  Every line is now parsed before anything is written. A single unparseable line
  means nothing is written and the errors come back with created and updated at
  zero. What does get written goes in one transaction, and the reload only
  follows a commit. The web UI says explicitly that nothing landed, because
  "Created: 0" next to a list of errors otherwise reads as a half-done import.

- **The import parser accepted three data types the column refuses.** It allowed
  UINT, UDINT and WORD; `tags.data_type` carries a CHECK listing INT, REAL,
  BOOL, DINT and STRING. Those lines parsed, reached the INSERT, and were
  rejected there — the operator got a Postgres constraint message naming a
  column instead of a sentence naming the types the import accepts. They are
  now rejected at parse time, and rejected rather than mapped onto INT or DINT:
  widening a WORD into a signed INT changes what the value means (40000 in a
  WORD is 40000; in an INT16 it is −25536), and an import is exactly the moment
  nobody would notice. `TestTheParserAcceptsOnlyWhatTheColumnStores` reads the
  CHECK out of the schema rather than restating it, so widening one side
  without the other fails there instead of at somebody's first import.

- **The import set a change filter nobody asked for.** It hardcoded
  `historize_deadband = 0.1` while the column default is 0 and a tag created
  through the UI gets 0. On a temperature living inside a narrow band that
  silently drops the readings the tag was imported to show. It now defaults to 0
  and accepts an explicit `historize_deadband` in the request.

- **`tag_history` and `system_events` could exist without their foreign keys.**
  `EnsureTimescaleDBStructures` created both without `REFERENCES`, while
  `migrations/20250308_schema.sql` declared them with `ON DELETE CASCADE`: the
  same table had two shapes depending on which path created it. And
  `ensureCriticalConstraints`, which repairs foreign keys after a restore,
  covered `tags`, `alarm_definitions` and `alarm_events` but neither of these
  two. Without the cascade, every tag an operator deletes leaves its samples
  behind — invisible, unreachable from the UI, and still aged and compressed as
  if they mattered. Both definitions now carry the key, and both are repaired
  after a restore.

- **`validateRestoreIntegrity` reported success over an empty database.** It
  checked that eight tables EXISTED and then printed "All 8 critical tables
  verified". Table existence is the one thing a restore cannot really fail at:
  the schema is at the top of the dump and lands long before any data. It now
  counts rows, puts the numbers in front of the operator, and says so
  explicitly when `tag_history` comes back empty — without turning that into a
  failure, because a restore into a new installation legitimately has no
  history, and a check that cries wolf gets switched off within a week.

### Added

- **A test for the backup button in the web UI.** `scripts/backup.sh` and
  `scripts/restore.sh` are covered end to end by `TestBackupCanActuallyBeRestored`.
  `GET /api/system/backup` is a different route — it runs pg_dump with
  `--exclude-table=_timescaledb_internal.*`, and in TimescaleDB the rows of a
  hypertable physically live in chunk tables under exactly that schema — and
  nothing was checking it. `TestTheInAppBackupContainsTheHistory` seeds one
  history row with a value unique to the run, calls the endpoint, and reads the
  dump back out of the ZIP looking for that row. It answers the question without
  restoring anything: restoring into the live database to find out would be a
  destructive test of a destructive path.

- **Two tests for the tag import**, covering the two fixes above: a file with one
  bad line must leave the database untouched, and a clean file must land whole
  with `historize_deadband` at 0.

- **Store-and-forward on every driver.** A driver reads the PLC on a fixed tick
  and publishes over MQTT. When the broker was unreachable — network down,
  container restarted, maintenance — that sample went into paho's in-memory
  queue, which starts from a volatile store, and on process restart it was gone.
  What remained in the historian was a hole, and a hole in the history is the
  first thing a shift supervisor notices and the one thing there is no excuse
  for.

  Samples that fail to publish now go to an append-only file on a Docker volume
  and are resent, in order, on reconnect. Set per driver via `SPOOL_DIR` and
  `SPOOL_MAX_BYTES` (64 MB default, roughly a day for a mid-sized gateway).

  Replay works because of a property the platform already had: the driver stamps
  the timestamp when it READS the PLC and carries it in the payload, and the
  historian writes that value into the `time` column. A sample held for twenty
  minutes lands at the instant it was read, not the instant it was resent —
  otherwise store-and-forward would draw a wrong curve instead of a gap, which
  is worse than the gap.

  When the ceiling is reached the OLDEST records are dropped, because when the
  link returns the first thing anyone needs is the state of the plant now. The
  lost stretch is counted and logged, so the gap is declared rather than
  discovered from a chart. A line truncated by a crash is skipped and counted.
  A failed resend stops the replay and leaves the remainder on disk; the file is
  rewritten only after a send succeeds, so a crash mid-replay produces
  duplicates rather than losses — for a time series a point written twice with
  the same timestamp is harmless, a missing point is not.

  Eight tests, each verified by reintroducing the defect and watching it fail:
  replay order, survival across a process restart, the remainder staying on disk
  after a failed send, oldest-dropped-and-counted when full, a corrupt line
  skipped rather than fatal, draining an absent spool, and — at the client
  level, with no broker running — that a publish with the broker down queues
  instead of losing, while a client with no `SpoolPath` still returns the error
  as it did before.

### Fixed

- **`Publish` did not check whether it was connected.** It handed the message to
  paho and reported whatever came back. `publishNow` now fails explicitly when
  the client is nil or disconnected, which is what makes the spool decision
  possible at all.

### Removed

- `Client.connectOnce`, a `sync.Once` nothing had used.

## [3.1.0] - 2026-09-05

> **No breaking change. Nothing to do on upgrade.** `nis2_checks_passed`,
> `nis2_checks_total` and `passed` are all still served — a client written
> against 3.0.0 keeps working untouched. What changed is the values behind them,
> which are now true. `nis2_checks_total` carries the number of checks actually
> *evaluated* rather than a fixed twelve, so a client printing "X/Y" prints a
> fraction that means something instead of a denominator nobody could reach.

### Fixed

- **The security posture screen reported checks it had never performed.** Twelve
  checks were shown as an NIS2 compliance figure; eight of them were constants
  in the source — five hardcoded `true`, three hardcoded `false`. A deployment
  saw 8/12 and could not raise that number by fixing anything, because three of
  the twelve fail unconditionally, and five points were awarded without anything
  being looked at. A boolean has no way to say "I don't know", so it was wrong in
  both directions at once.

  Six checks are real platform state and are read for real: business continuity
  (backup freshness), network security (MQTT TLS), MFA, access control, audit
  logging, account security. The other six — risk management, incident handling,
  supply chain, cryptography, vulnerability management, data protection — are
  organizational measures that depend on company procedure outside this process.
  They now report `not_assessed`, and the denominator counts only what was
  actually evaluated.

- **A detail line that contradicted its own verdict.** The network security row
  read "MQTT non cifrato (TLS assente)" next to a green tick whenever TLS *was*
  enabled: the detail string was a constant independent of the outcome. Each
  check now carries the text of the branch it is in.

### Changed

- **The historian keeps up with large plants.** A tag was found with one
  query per tag every minute that compared slugged names with no index, so
  each lookup read the whole tags table: with 50,000 tags it stored about
  11 values a second. Now a gateway's tags load in one query into memory,
  values are written in batches (one INSERT per 200 ms or 5,000 rows), and
  they are handled on eight workers, one tag always on the same one. core-api
  handles live values the same way and no longer logs every Sparkplug
  message.

- **The product stopped claiming NIS2 compliance in the interface.** The Terms
  of Service already stated the platform does not provide or substitute NIS2
  compliance, while the Security Center header said "conformità NIS2" and the
  report was titled "Stato conformità NIS2 Art. 21" — the UI promised what the
  contract denied. The screens now say what the feature is: a self-assessment of
  automated checks modelled on the Article 21 measures. The exported JSON is
  `SECURITY_POSTURE_SELF_ASSESSMENT`, carries an explicit disclaimer for whoever
  opens it out of context months later, and is named `security-posture-*.json`.

- **NIS2 is no longer named on the security screens at all.** The box is called
  "Controlli di sicurezza", each row shows the check and its verdict, and the
  article reference next to it is gone — a legal citation beside a row of green
  ticks reads as "compliant" whatever the heading says. The exported report
  carries the checks without it too, because that file is what somebody ends up
  handing to a customer. `article` is still served by the API for compatibility
  and is deprecated for removal in 4.0.0.

  The provenance stays in `internal/handlers/security.go`, where a developer
  reads it and a customer does not. The Terms of Service still name the
  directive, and must: the sentence there is "non fornisce, né sostituisce, gli
  adempimenti previsti dalla direttiva NIS2", which is the disclaimer that
  protects the seller.

### Deprecated

- **`nis2_checks_passed` and `nis2_checks_total`** on `GET /api/security/overview`,
  and **`passed`** on `GET /api/security/compliance`. Superseded by
  `checks_passed` / `checks_evaluated` / `checks_not_assessed` and by a
  three-valued `state` (`pass` / `fail` / `not_assessed`) — a boolean has no way
  to say "not assessed", which is what half these checks honestly are. The old
  fields keep being served and keep agreeing with the new ones: both
  representations are computed in one place (`SecurityOverview.setChecks`), and
  `TestTheDeprecatedFieldsMirrorTheCurrentOnes` fails if they ever drift. A
  compatibility field that quietly stops matching the thing it mirrors is worse
  than no compatibility at all. `passed` is `false` for a check that was never
  assessed — an old client understates its posture rather than overstating it,
  which is the safe direction to be wrong in. Scheduled for removal in 4.0.0.

### Added

- **Three tests over the security checks**, all verified the same way — by
  reintroducing the defect and watching them fail.
  `TestTheDeprecatedFieldsMirrorTheCurrentOnes` catches the deprecated fields
  drifting from the current ones. `TestOnlyMeasuredChecksAreCounted` catches a
  constant put back where a measurement belongs: with every platform measure
  off, no check may report as passed. `TestEachComplianceDetailFollowsItsVerdict`
  catches a detail string shared between the pass and fail branches — the exact
  shape of the "MQTT non cifrato (TLS assente)" line that sat next to a green
  tick. `securityChecks` and `complianceChecks` were extracted as pure functions
  so all three run without a database.

## [3.0.0] - 2026-09-05

> **Breaking — the NIS2 compliance module is gone.** Thirty-eight endpoints
> under `/api/compliance/*` no longer answer, six pages are removed, and the
> Terms of Service no longer state that the platform provides NIS2/IEC 62443
> compliance. Anything integrating with those endpoints must be updated. If you
> need the module, stay on 2.3.0 or `git revert 235885f` — the code is in
> history, not deleted from the world.
>
> **Upgrading an existing installation is safe and needs no action.** The
> migrations stop *creating* the ten tables; nothing drops them. Existing rows —
> including `csirt_incidents`, which holds incident records with statutory
> filing deadlines somebody may be required to retain — stay where they are and
> are simply no longer read. Removing them is an operator's deliberate act.

### Removed

- **The NIS2 / OT compliance module.** Six pages, five handlers, ten tables, the
  whole `internal/sync` package, and an hourly background worker that walked
  every organization on every installation whether or not anyone had ever opened
  those pages. The directive binds companies in regulated sectors; every
  deployment carried the weight, most have no obligation under it.

  What remains, deliberately: `GET /api/security/compliance` still runs its
  twelve checks against the deployment's own data — MFA on admins, audit
  logging, MQTT over TLS, edge versions — mapped to NIS2 Art. 21(2) points, and
  still feeds the Security and Reports pages. It reads users and settings, never
  the removed tables. It is a posture report, not a compliance suite: no asset
  register, no incident filing workflow, no supplier scoring, and README and the
  Terms of Service now say exactly that.

### Security

- **Four CVEs were compiled into every Go binary this project ships.** Found on
  the first run of the rebuilt image scan (see *Changed*), which looks at the
  artifact instead of the base image it started from. The Alpine layer came back
  clean; the binary did not.

  | module | fixed in | advisory |
  |---|---|---|
  | `golang.org/x/crypto` | v0.55.0 | CVE-2026-56854 — **CRITICAL**, `ssh`: authentication bypass, source-address restrictions not enforced |
  | `golang.org/x/mod` | v0.40.0 | CVE-2026-56864 — a malicious GOSUMDB could serve arbitrary module content |
  | `golang.org/x/mod` | v0.40.0 | CVE-2026-56865 — `sumdb/tlog`: supply-chain compromise via tile verification bypass |
  | `golang.org/x/text` | v0.41.0 | CVE-2026-56852 — denial of service on invalid UTF-8 |

  No scan of a base image could ever have seen these. `govulncheck` did not
  report them either, and is right not to: it reports what the code can *reach*,
  and it passes on this tree. Trivy reports what is *present* — which is what a
  customer's own scanner will find in the image and ask about.

- **Shipped images now take OS security patches at build time.** Not one runtime
  stage ran `apk upgrade`, so every image froze whatever its base tag happened to
  hold on build day. The nightly scan found openssl 3.5.7-r0 (CVE-2026-14456,
  HIGH) while Alpine had already published 3.5.8-r0, and the only remedy on offer
  — "bump the FROM tag" — does not exist until somebody else rebuilds one. All
  eleven runtime stages now upgrade their OS packages themselves.

- **Frontend advisories.** `browserslist` (HIGH, unbounded memory growth) and
  `@humanfs/node` (symlink traversal in recursive copy), both taken by
  `npm audit fix` without touching `package.json`.

### Changed

- **The image scan looks at the product, not at its base.** It scanned the base
  image *reference* — `alpine:3.22` as it stood on the registry. With the
  upgrade above in place those two answers diverge: the artifact a customer
  receives can be clean while the tag it started from is not, and the job would
  have stayed red over a finding that no longer applied to anything shipped. The
  runtime matrix now builds each service and scans what came out.

- **Builder images report, and only CRITICAL stops the build.** `golang:1.25-alpine`
  and `node:22-alpine` carried the same openssl with no tag to move to, turning
  the whole nightly scan red with no action available — the state that teaches
  people to ignore a job. Nothing in a builder reaches a customer, so what is in
  there is always printed and only a CRITICAL halts.

- **CI runs on every branch.** The push trigger listed `[main, master, develop,
  "claude/*"]` — the branch naming one tool happened to use. A branch called
  anything else got no CI until somebody opened a pull request.

- **Accepted findings now carry an expiry.** `.trivyignore` holds seven
  util-linux CVEs in the web-ui image: fixed in `libuuid 2.42.3-r0`, which is not
  in the Alpine 3.24 branch that image builds on, so `apk upgrade` has nothing
  newer to install. They are privilege escalations through `mount(8)`, `nsenter`
  and X-mount hooks, and this container runs nginx as a non-root user under
  `no-new-privileges` and mounts nothing — present on the filesystem, unreachable
  by anything the image executes. **The exception expires 2026-12-01**, after
  which the build goes red again on purpose.

### Fixed

- `services/web-ui/dist/` was in `.gitignore` and tracked anyway — `.gitignore`
  does not untrack what git already knows. `tsconfig.tsbuildinfo` was tracked and
  not ignored at all, so any `tsc` run dirtied the working tree and the file kept
  being swept into unrelated commits.

## [2.3.0] - 2026-08-19

### Security

- **The web UI's MQTT connection was anonymous, and on the cloud deployment that
  meant the broker was on the public internet.** The browser watches live values
  over a WebSocket straight to Mosquitto (`mqtt-client.ts` → nginx `/mqtt` →
  `mosquitto:9001`) and sent no credentials at all. To make that work the broker
  config had been switched to `per_listener_settings true` with
  `allow_anonymous true` on 9001 — which also detached the dynamic-security
  plugin from that listener, leaving it with no ACLs whatsoever. nginx is
  published by Traefik on 443, so anyone who could open the site could subscribe
  to `#` and read every tenant's live plant data, and publish
  `cmd/write/{gateway_id}`, which the S7 and Modbus drivers execute as a
  setpoint write on real machinery.

  The broker is authenticated again on both listeners, with one global policy and
  the plugin governing both. The UI now signs in: `GET /api/mqtt/ui-credentials`
  issues a per-organization identity to an already-authenticated session, bound
  to a new role (`org-{id}-ui-role`, `uiViewerACLs`) that is **read-only by
  construction** — subscribe and receive, not one `publishClientSend`. It is
  deliberately NOT the organization's existing MQTT role: that one is an edge
  identity and may publish tag data, so handing it to a browser would let any
  signed-in user, including a read-only one, inject readings indistinguishable
  from a PLC's. Command traffic (NCMD/DCMD, `cmd/`, `sys/command/`) is not
  readable by the viewer either — reading a setpoint discloses what is about to
  be written.

  Existing organizations are provisioned on first use, so no backfill is needed.
  The three places that opened MQTT connections separately — the client service,
  `useSparkplugListener` and `MqttMonitorPage` — now go through one
  `connectAuthenticatedMqtt`, because a rule written in three places is one that
  gets missed in the fourth.

- **One tenant could watch another tenant's Sparkplug data.** Sparkplug puts the
  organization and the site in a single topic level
  (`spBv1.0/{org-slug}-{site-slug}/…`) and MQTT wildcards match whole levels, so
  `+` cannot prefix-match `acme-*`: an organization's namespace can only be
  granted by naming each of its sites. Both broker roles were built once, at
  organization creation, when no site exists yet — and never rebuilt. So every
  deployment ran on the fallback grant, whose group level is a `+`, which is
  every other tenant's group as well. The code said the hole "closes as soon as
  siteNames is supplied"; nothing ever supplied them.

  `refreshOrgMQTTRoles` now rebuilds both roles from the organization's actual
  sites whenever a site is created, renamed or deleted, and when the
  organization itself is renamed — which previously called `UpdateOrgRole` with
  no sites and quietly widened the grant back on every rename. A test asserts
  the wildcard is present without sites and gone with them, in both roles, so it
  cannot pass by granting nothing.

## [2.2.0] - 2026-08-18

### Security

> **One behaviour change for anything that calls the API.** `POST /api/users`,
> `POST /api/auth/accept-invite`, `POST /api/auth/change-password` and
> `POST /api/auth/reset-password` now refuse a password shorter than 12
> characters with `400`. Scripts or integrations that create accounts with
> shorter ones need updating. Nobody is locked out: existing passwords keep
> working, and login is not affected.

- **A spent invite blamed the username.** `POST /api/auth/accept-invite` read
  the invite on the pooled connection, decided it was unused, hashed the
  password — bcrypt at the default cost, tens of milliseconds — and only then
  opened the transaction that inserted the user and marked the invite consumed.
  Two requests carrying the same token both passed that check and both drove on.
  No duplicate account was ever created: both insert the invite's own email
  address, so the unique index on `users(email)` refuses the second — the
  database was holding the line the handler had let go. What the user got was
  that constraint surfacing as `409 username already taken`. The username was
  fine. Someone was told to pick another one, it failed again, and nothing in
  the response or the logs pointed at the invite. The lookup now runs inside the
  transaction with `FOR UPDATE`, so the loser waits for the winner to commit and
  is told the truth: the invite is spent.
- **A six-character password was enough to hold an account.** Every path that
  sets a password — accepting an invite, creating a user, changing your own,
  resetting by email — declared `binding:"required,min=6"` separately. Six
  characters is a short offline guessing run against the bcrypt hash beside it,
  and the invite endpoint is public. There is now one rule,
  `auth.MinPasswordLength` = 12, matching what `scripts/preflight.sh` already
  demanded of the initial admin, with a test that fails if any handler
  reintroduces a minimum of its own. Existing sessions and logins are
  unaffected: every path changed is one that STORES a password, never one that
  checks an existing one. The security dashboard's `strong_password_policy`,
  hardcoded `false` because the old minimum did not deserve better, is now true.

### Fixed

- **The web UI's health probe had never passed, and it cost the whole site
  behind a proxy.** The container runs as `USER nginx`, so the base image's
  `10-listen-on-ipv6-by-default.sh` cannot rewrite a config it does not own —
  it says so at every start — and nginx listens on `0.0.0.0:80` only. The probe
  asked `http://localhost/nginx-health`; `localhost` resolves to `::1` ahead of
  `127.0.0.1`, so it was refused every time. nginx served perfectly throughout
  and the only symptom was the word `(unhealthy)` in `docker ps`, which nothing
  read. The bill came due on the deployments with a reverse proxy: **Traefik
  skips unhealthy containers**, so `make vps-up` produced a site that answered
  **404 to every request**, and `make onprem-tls` never started Caddy, which
  waits for this container to be healthy. Fixed by probing `127.0.0.1`; both
  end-to-end jobs now fail if any container reports unhealthy.

- **The cloud overlay published every internal service to the internet.**
  `docker-compose.vps.yml` removed the host port bindings with `ports: []`,
  which does nothing: Compose *concatenates* `ports` across overlay files, so an
  empty list merges with the base one and leaves it intact. A VPS started with
  `make vps-up` was therefore serving `0.0.0.0:3000` — the web UI's nginx, and
  through it the whole API, in plaintext with none of Traefik's security
  headers — plus `0.0.0.0:18830` and `0.0.0.0:9001`, unencrypted MQTT and
  MQTT-over-WebSocket. PostgreSQL, Redis and core-api were spared only by the
  `127.0.0.1` bind defaults in the base file. The `ufw` rules in
  `deploy/cloud-init.sh` did not help: Docker's iptables rules are consulted
  before ufw's. Fixed with `ports: !override []` (Compose 2.24+, checked by
  `scripts/preflight.sh`), and asserted on every push by
  `test/config/compose_overlay_test.go`, which reads the merged configuration
  rather than either file.
- **`preflight.sh` refused a correctly filled cloud configuration.** It compared
  `ALLOWED_ORIGINS` against `PUBLIC_HOST` as raw text, so the template's own
  `ALLOWED_ORIGINS=https://${PUBLIC_HOST}` — the line an operator is meant to
  leave alone — failed the check that gates `make vps-up`, with a message
  claiming CORS was broken when it was not.

### Added

- **CI runs the acceptance suite against the cloud deployment.** The existing
  end-to-end job proves the application in the on-prem shape only: every service
  published on the host. `docker-compose.vps.yml` — Traefik in front, host ports
  removed, everything arriving through the proxy — had never been brought up by
  anything. The new `e2e-vps` job assembles it, runs `scripts/preflight.sh`
  against a `.env` built from `.env.cloud.example`, and runs the whole suite
  through Traefik and the nginx behind it, plus assertions only that deployment
  has: the redirect off port 80, the security headers, the OAuth issuer, MQTT
  over TLS on 8883, and every internal port being shut. It does not prove
  certificate issuance, which needs a public domain and a real CA.
- `ACME_CA_SERVER` — point Traefik at the Let's Encrypt staging directory while
  DNS is still moving, instead of burning the production failed-validation rate
  limit on a domain that does not resolve yet.

## [2.1.0] - 2026-06-22

### Added

- **MFA / Two-Factor Authentication (TOTP)**
  - TOTP-based 2FA compatible with Google Authenticator, Authy, and any RFC 6238 app
  - QR code setup flow in Profile → Security section
  - 8 single-use recovery codes generated at activation (format `XXXX-XXXX-XXXX`, bcrypt-hashed)
  - Recovery code fallback at login (when phone is unavailable)
  - `POST /api/auth/mfa/recovery-codes` — regenerate codes (invalidates old ones)
  - Org-level MFA enforcement: `PUT /api/organizations/:id/mfa-required` — blocks login for users without MFA configured
  - SSO users (Google/Azure AD) bypass TOTP — MFA delegated to identity provider
  - CLI `openedge login` handles MFA step automatically (TOTP or recovery code prompt)

- **NIS2 Compliance Suite (Art. 21/23/18)**
  - **OT Asset Inventory** — auto-sync from configured gateways (hourly worker), risk score 0–10 based on protocol type, TLS, online status
  - **Risk Posture** — 30-item NIS2 checklist covering Art.21(a–j) with auto-assessment from real org data
  - **CSIRT Incident Management (Art.23)** — create/track incidents with legal deadline countdown: 24h early warning, 72h notification, 30d final report
  - **Vendor Risk (Art.18)** — supplier scoring 0–100 (ISO27001/SOC2/IEC62443/audit/access level/country), auto-import from gateway `connection_config`
  - **Threat Monitor** — log and track security threats, auto-link to CSIRT incidents
  - **Compliance Reports** — generate audit-ready PDF/CSV reports for NIS2 and IEC 62443
  - 6 new UI pages: Asset Discovery, Risk Posture, CSIRT Art.23, Vendor Risk, Threat Monitor, Compliance Reports
  - `GET /api/compliance/auto-assess` — auto-values 12 requirements from live org data
  - `POST /api/compliance/sync-assets` — on-demand asset sync from gateways

- **GDPR / Legal Pages**
  - Cookie consent banner (localStorage, shown once, links to privacy/terms)
  - Privacy Policy page at `/privacy` (GDPR Art.13 compliant, Italian)
  - Terms of Service page at `/terms` (Italian, SLA tiers, limitation of liability)
  - Support/Privacy/Terms links in Sidebar footer

- **UX & Production Hardening**
  - React `ErrorBoundary` wraps the entire app — friendly crash page instead of blank screen
  - Favicon updated from Vite default to OpenEdge logo
  - Full SEO/OG/Twitter meta tags in `index.html` (`lang=it`, description, og:image)
  - `INFLUX_*` env vars documented in `.env.example`

- **SCADA Widget Editor Improvements**
  - Clock widget: `clockFormat` (24h/12h AM-PM), `showDate` toggle, text color picker
  - Setpoint widget: `unit` label, `decimals`, `spMin`/`spMax` range limits (validated on write), `spStep` increment, `confirmWrite` confirmation dialog

### Fixed

- **Sparkplug B JSON decoder** was a stub returning an error — replaced with `encoding/json` (breaks Sparkplug B JSON mode in all previous versions)
- **Docker resource limits** (NanoCPUs/Memory) were commented out — re-enabled; driver containers now have per-type CPU/RAM caps
- **Health stats handler** silently discarded `rows.Scan` errors — now logs and continues
- Debug `console.log` removed from `TagSearch` and `App.tsx`

---

## [1.0.0] - 2026-03-08

### Added
- **Multi-Protocol Drivers**
  - Modbus TCP driver with configurable scan rates
  - Siemens S7 driver supporting S7-200/300/400/1200/1500
  - OPC UA driver with secure encryption support
  - MQTT driver for message consumption
  - Redis driver for cache synchronization

- **Real-Time Data Historian**
  - High-performance data ingestion from MQTT topics
  - TimescaleDB integration with automatic compression
  - Configurable retention policies (1-3650 days)
  - Real-time value caching with Redis
  - Deadband filtering to reduce storage

- **Advanced Alarm System**
  - Per-tag threshold alarms (High/Low limits)
  - Configurable alarm delays (0-86400 seconds)
  - Hysteresis support to prevent alarm chatter
  - Real-time alarm notifications via WebSocket
  - Complete alarm history and audit trail
  - Alarm severity levels (Critical, Warning, Info)

- **Cloud Synchronization**
  - Sparkplug B protocol support (dual format: JSON + Sparkplug)
  - Configurable topic prefix for cloud forwarding
  - Bidirectional command forwarding (Cloud → Edge)
  - Automatic reconnection with exponential backoff
  - Support for multiple cloud brokers

- **Security Features**
  - AES-256 encryption utilities for sensitive credentials
  - Built-in user authentication system
  - Password masking in logs and exports
  - CORS configuration

- **Web Interface**
  - Modern React dashboard with shadcn/ui components
  - Dark/Light theme support
  - Real-time tag browser with tree view
  - Advanced trend chart with offline gap detection
  - Alarm configuration and monitoring
  - System configuration pages
  - Responsive design for desktop and tablet

- **Production Features**
  - Automatic retry logic for all connections (30 attempts, 2s-30s backoff)
  - Graceful degradation on service failures
  - Health monitoring for all services
  - Docker Compose deployment with health checks
  - Structured logging with production format
  - Auto-reconnection for cloud MQTT (background retry every 30s)

- **Documentation**
  - Comprehensive README with quick start
  - Environment configuration template
  - Deployment scripts with full automation
  - API documentation
  - Architecture diagrams

### Changed
- Renamed Docker images from `ralph-wiggum-claude-code--main-*` to `openedge-*`
- Updated alarm system with improved race condition handling
- Enhanced error handling across all services
- Improved MQTT client with better connection management

### Fixed
- **Critical** - Race condition in alarm manager's tickDelays() function
- **Critical** - SQL injection risk in retention policy handlers
- **Critical** - All services now use retry logic instead of crashing on connection failure
- Fixed Sparkplug B death message handling
- Fixed tag ordering with drag-and-drop
- Fixed historical data quality codes (STALE data now marked correctly)
- Fixed Web UI build artifacts

### Security
- Added input validation for retention policy (1-3650 day range)
- Implemented parameterized queries to prevent SQL injection
- Added AES-256 encryption for credential storage
- Improved password masking in logs and exports

### Performance
- TimescaleDB compression enabled by default
- Configurable deadband filtering reduces storage by up to 90%
- Redis caching reduces database load
- Optimized Sparkplug B parsing

### Removed
- Removed Claude Code development artifacts
- Removed temporary documentation files
- Removed unused branches
- Cleaned up development utilities

## [2.0.0] - 2026-06-20

### Added

- **Enterprise Identity & Access**
  - SSO / OIDC support — Google (OAuth2) and Azure AD (Microsoft Entra) with automatic user provisioning by email domain
  - Granular RBAC — per-user permission flags: `write_tags`, `ack_alarms`, `export_data`, `manage_recipes`, `manage_shifts`, `view_audit`, `download_installer`
  - Permissions embedded in JWT to avoid per-request DB queries
  - Account lockout after 5 failed attempts (30-min lock), last-login IP tracking

- **Tag Shadows / Digital Twin**
  - `GET /api/tags/:id/shadow` — last-known value always available even when edge is offline
  - `GET /api/tags/shadows?gateway_id=X` — batch endpoint for all tags of a gateway
  - `source` field: `"live"` (edge online) | `"historic"` (edge offline, value from Redis/DB)
  - Dashboard and trend UI show `LIVE` / `HISTORIC` badge per tag

- **Enterprise Notifications**
  - Slack — webhook HTTP POST with Block Kit rich messages
  - Microsoft Teams — Incoming Webhook with Adaptive Card (Teams 2.0 compatible)
  - PagerDuty — Events API v2 with severity mapping (critical/error/warning/info)
  - Test button per channel in System → Settings → Notifications

- **OTA Fleet Management**
  - `POST /api/organizations/:id/edge-update` — publish OTA update to org edge via MQTT
  - `POST /api/organizations/:id/edge-restart` — remote restart all org drivers
  - `GET /api/fleet/status` — global admin fleet view: all orgs with edge online/offline, last ping, agent version
  - driver-manager subscribes to `sys/update/#` and `sys/restart/#`; SHA256 checksum verify before apply; auto-rollback on health check failure

- **InfluxDB v2 Export Connector**
  - Continuous push of tag values to InfluxDB using line protocol
  - Watermark-based (zero data loss, no duplicates) via Redis key `influx_watermark:{org_id}`
  - Configurable batch size (default 500) and flush interval (default 10 s)
  - System → Integrations → InfluxDB with config form and last-push indicator

- **Professional Observability**
  - Prometheus + Grafana + AlertManager + Loki + Promtail stack
  - 4 exporters: postgres-exporter, redis-exporter, node-exporter, mosquitto-exporter
  - 10 alert rules (CoreAPIDown, APIHighLatency, DiskSpaceCritical, MQTTBrokerDown, …)
  - 2 auto-provisioned Grafana dashboards: OpenEdge Operations + Infrastructure
  - VPS compose: monitoring always on; on-prem: `make monitoring-up`

- **Deployment Flexibility**
  - `--profile edge` on VPS and Coolify composes — adds driver-manager for all-in-one deployments
  - `make vps-up-edge` / `make coolify-up-edge` for single-machine cloud deployments
  - LoRaWAN driver included in all builds (no separate compose file)
  - 3 compose files total: `docker-compose.yml` · `docker-compose.vps.yml` · `docker-compose.coolify.yml`

- **Security Hardening**
  - Security Center: NIS2 Art. 21 compliance dashboard, 0–100 security score, 12-point checklist
  - Infrastructure Dashboard: real-time inventory with IP, port, TLS status per gateway
  - Full audit log with IP, user-agent, action, success/failure (filterable)
  - MQTT DynSec per-org provisioning — isolated credentials and ACL topic prefix per organization
  - Rootless containers, no root processes in production

- **Operational Tools**
  - `make setup-env` — auto-generates JWT_SECRET, POSTGRES_PASSWORD, MQTT_ADMIN_PASSWORD, GRAFANA_ADMIN_PASSWORD with `openssl rand`
  - `make update` — safe upgrade: snapshot → pull → build → health check → optional rollback
  - `make backup-now` / `make backup-to-usb` / `make restore BACKUP=...`
  - Windows Service installer (`windows/install-service.ps1`) with WinSW, SHA256 verified
  - Linux systemd installer (`sudo make install-service`)
  - HMI kiosk mode for operator workstations (`make kiosk-linux URL=...`)

- **CESMII i3X v1 API**
  - Vendor-neutral REST interface: equipment hierarchy, properties, live values, write commands, alarms
  - Quality codes: 192 (Good) / 64 (Uncertain) / 0 (Bad)

- **AI-Ops Endpoints**
  - `GET /api/aiops/summary` — org-wide snapshot: tag stats, alarm counts, gateway totals
  - `GET /api/aiops/anomalies` — Z-score anomaly detection (threshold: |z| ≥ 2.5)
  - `GET /api/aiops/alarms/digest` — alarm digest grouped by severity

- **Multi-Tenant Self-Service**
  - Email invite flow with one-time link (7-day TTL) — no admin involvement after initial setup
  - Password reset via email (1-hour token)
  - HMAC-SHA256 signed webhooks on 5 event types (alarm.active, alarm.cleared, tag.write, edge.online, edge.offline)
  - Edge Installer ZIP — pre-configured docker-compose + .env per org, downloadable from UI

### Changed
- Renamed all Docker container names and volumes from `industrial-*` to `openedge-*`
- Renamed Docker network from `industrial-network` to `openedge-net`
- Consolidated from 6 compose files to 3

### Removed
- `docker-compose.monitoring.yml` — merged into main compose as `--profile monitoring`
- `docker-compose.build.yml` — merged into main compose as `--profile drivers`
- `docker-compose.onprem-tls.yml` — merged into main compose as `--profile tls`
- Stale planning docs, migration archive, deprecated Windows Task Scheduler installer

---

## Version Summary

| Version | Date | Status | Key Features |
|---------|------|--------|--------------|
| 2.1.0 | 2026-06-22 | Production | MFA TOTP + recovery codes, NIS2 full suite (CSIRT/Vendor/Assets), GDPR pages, SCADA improvements |
| 2.0.0 | 2026-06-20 | Production | Enterprise: SSO, RBAC, Tag Shadows, InfluxDB, Fleet, Monitoring, Notifications |
| 1.0.0 | 2026-03-08 | Production | First stable release — drivers, historian, alarms, multi-tenant SaaS |
| 0.x | 2024-2025 | Development | Development versions (not documented) |
