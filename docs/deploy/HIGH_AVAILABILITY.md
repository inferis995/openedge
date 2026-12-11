# High availability: an active/standby pair

Two OpenEdge servers, one **active** and one **standby**. The active server
runs the drivers, takes the users and the edge boxes, and writes the
database. The standby has a live copy of the database (Postgres streaming
replication) and takes over when the active server fails.

What this gives, and what it does not:

- **Survives** the loss of one server (hardware, OS, power, network): the
  standby becomes active in seconds with every committed write, and the
  drivers start there. Edge boxes buffer to disk (store-and-forward) while
  no server answers, and send the backlog once one does.
- **Does not** give two active servers. Only one drives the plant: two
  servers polling the same PLCs would double every command.
- **Does not** decide on its own when the network between the two servers
  breaks but both still run. Keepalived (or your load balancer) decides who
  holds the virtual address; the timeline check below stops the server that
  lost from driving the plant once it can see the other.

Checked by `test/ha/run.sh`: two Postgres clusters with streaming
replication, core-api on each, the primary killed, the replica promoted, the
old server brought back with its database still a primary.

## How the roles work

Each server sets `OPENEDGE_HA_MODE=replica`. A server is **active when its
own database is a primary**, and a standby while its database is a replica
in recovery. There is nothing else to tell: promoting the standby's
database (`pg_promote()`) makes that server active.

- `driver-manager` asks before every sync. On the standby it runs no driver,
  and stops any it finds running, including those Docker restarts at boot.
  On becoming active it starts them.
- `core-api` answers `GET /health/ha` with `200 {"role":"active"}` on the
  active server and `503 {"role":"standby"}` on the standby: point your load
  balancer's health check there so traffic only reaches the active one.
  `GET /api/system/ha` (global admin) shows the mode, the role, the
  replication state and its lag. `openedge system ha` prints it.
- The standby's core-api runs against its read-only database: dashboards
  can be read there, nothing can be changed.
- `engine-historian` evaluates the calculated tags and the rules
  (docs/modules/CALCULATED_TAGS.md) on the active server only. The standby keeps
  their latest input values warm; on becoming active it reads where each
  rule stood from the database, so an active rule clears its alarm there.
- Two core-api writing one database (shared mode during a switchover, or
  several behind a balancer) both run the MES runtime: an order's or an
  operation's counters are applied under a row lock (each piece counted
  once), each scheduled ERP run is claimed, and an automatic SPC sample is
  stored once per characteristic and sampling slot (a unique key on the
  slot, docs/modules/MES.md "SPC").
- The periodic jobs of the MES and its modules run each tick on one of the
  core-api sharing the database, whichever takes the job's advisory lock
  first (`cluster.Exclusive`): the non-conformities' reminders and
  escalations, the labor entries stopped at the end of the shift, the work
  orders of the maintenance plans (two would have made a plan's work order
  twice), the stops written to the OEE loss tree. The rest is safe by
  itself: the batch engine works each batch under `FOR UPDATE SKIP LOCKED`
  and claims each download; an ERP run and each confirmation are claimed;
  an NC opened automatically has a unique key per cause; a stop is opened
  once per machine (a unique index); labor entries stop on conditional
  updates. Checked by `internal/cluster` (two pools, one job) and the MES's
  two-runtime test.

**After a failover**, the old active server must come back as a standby
(rebuilt from the new primary, below). If it comes back with its database
still a primary (nobody demoted it), set `OPENEDGE_HA_PEER_DSN` on both
servers to the other's database: a server whose database is a primary but
was promoted *before* the other's (a lower timeline) declares itself
standby, so the plant is never driven twice.

`OPENEDGE_HA_MODE=shared` is for both servers on one database (a managed or
clustered Postgres behind one address): the active server is the one
holding a Postgres advisory lock; when it dies its session ends and the
standby takes the lock.

## Setup (replica mode, Docker)

On both servers, besides the usual `.env`:

```env
OPENEDGE_HA_MODE=replica
OPENEDGE_NODE_NAME=server-a           # server-b on the other
HA_PEER_IP=10.0.0.12                  # the other server
HA_REPLICATION_PASSWORD=<long random>
OPENEDGE_HA_PEER_DSN=postgres://industrial_user:<password>@10.0.0.12:5432/industrial_edge?sslmode=disable
POSTGRES_BIND=0.0.0.0                 # the peer must reach Postgres: firewall it to the peer only
```

Start with the overlay on both:

```bash
docker compose -f docker-compose.yml -f docker-compose.ha.yml up -d
```

On the **primary** (first time only) create the replication login:

```bash
deploy/ha/primary-init.sh
```

On the **standby**, turn its database into a replica of the primary (this
empties the standby's database volume):

```bash
deploy/ha/standby-init.sh
```

Then install keepalived on both hosts with `deploy/ha/keepalived.conf.example`
(the virtual address users and edge boxes use) and
`deploy/ha/ha-notify.sh`: when a server takes the virtual address it promotes
its own database, which makes it the active server.

## Failover and return

1. The active server fails. Keepalived on the standby takes the virtual
   address and runs `ha-notify.sh master`, which promotes the standby's
   database.
2. Within one driver-manager sync (a few seconds) the drivers start on the
   new active server; edge boxes reconnect to the virtual address and send
   what they buffered.
3. When the failed server is repaired, rebuild it as the new standby:
   `deploy/ha/standby-init.sh` on it (its old data is discarded and copied
   again from the new primary). Keepalived is configured `nopreempt`: it
   does not take the address back.

## Load

`test/load/run.sh` runs a whole stack natively (Postgres, Redis, Mosquitto,
core-api, engine-historian) and publishes the values of tens of thousands of
tags as drivers do. Measured on one 4-vCPU, 16 GB machine running the whole
stack *and* the load generator:

| Tags | Values/s | Stored | Backlog peak | Caught up after | Latency p50 / p95 |
|---:|---:|---:|---:|---:|---:|
| 50,000 | 1,000 | 60,000 / 60,000 | 284 | 0.2 s | 146 / 258 ms |
| 100,000 | 2,000 | 120,000 / 120,000 | 868 | 0.3 s | 202 / 347 ms |
| 100,000 | 3,000 | 179,998 / 179,998 | 1,676 | 0.3 s | 221 / 410 ms |
| 100,000 | 4,000 | 239,984 / 239,984 | 5,569 | 0.9 s | 524 / 1,271 ms |
| 100,000 | 5,000 | 300,000 / 300,000 | 64,914 | 6.7 s | (behind while publishing) |

Nothing lost at any rate; the sustained capacity of that machine is a little
over 4,000 values a second. A building of 100,000 points changing once a minute
each is about 1,700. Before the changes that came with this document, the
same machine stored about 11 values a second with 50,000 tags.

The values are published as the drivers publish them: on the Unified
Namespace (`uns/{org}/…`, docs/adr/0001-unified-namespace.md), **retained**.
The 5,000/s run also carried core-api's namespace sync publishing the
metadata of the 100,000 tags. On the same machine, before the namespace
(`data/…`, not retained, the historian resolving each value by its path in
Postgres), the same runs gave: 3,000/s backlog 9,784 and p50 1,395 ms;
4,000/s backlog 56,827, caught up after 7.8 s, p50 3,412 ms; 5,000/s backlog
111,302, caught up after 19.5 s — with Postgres at 70–90 % of a core against
5–9 % now, the values being resolved by tag id in memory.

With 10,000 calculated tags reading the first tags (docs/modules/CALCULATED_TAGS.md,
`100000:4000:60:10000`), nothing is lost at 4,000/s either; their own values
(about 300 a second here) are ingested on top, which raises the backlog and
the latency at this machine's limit (measurements there).
