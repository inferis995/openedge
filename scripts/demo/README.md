# Demo plant

`seed/` fills an OpenEdge server with a realistic demo plant, the one shown in
the screenshots of the README and of the landing page:

- **Caseificio Valpadana S.p.A.**, one site with three areas (production,
  utilities, office building), four gateways (S7, Modbus TCP, BACnet/IP) and
  29 tags placed on the Unified Namespace;
- four machines (pasteurizer, forming machine, packer, air handling unit),
  shifts, two OEE profiles;
- a week of history at 10-minute resolution, then a live phase that keeps the
  values moving, with a few of them out of range;
- alarms as rules (engine-historian judges them, so no driver is needed), one
  acknowledged with a comment;
- a synoptic with native widgets and an HTML widget;
- six production orders, two with a two-operation routing, one running, and a
  published finite-capacity plan;
- a master recipe (ISA-88) waiting for review;
- four non-conformities with their disposition and a CAPA;
- an energy meter tree, a tariff by F1/F2/F3 band and the daily balance;
- an air handling unit under fault detection, with two HVAC faults;
- an OT asset inventory, four IEC 62443 zones and their conduits;
- a NIS2 + quick check assessment, mostly answered.

It only uses the public REST API, plus MQTT for the values (the way a driver
delivers them). It is idempotent: what already exists, by name or code, is
reused.

## Run it

```bash
go run ./scripts/demo/seed \
  -url http://localhost:8081 -password "$OPENEDGE_INITIAL_ADMIN_PASSWORD" \
  -mqtt tcp://localhost:18830 -mqtt-user core-api -mqtt-password "$MQTT_ADMIN_PASSWORD" \
  -days 7 -live 5m
```

| Flag | Default | |
|---|---|---|
| `-url` | `http://localhost:8081` | core-api, without `/api` |
| `-user`, `-password` | `admin`, `$OPENEDGE_ADMIN_PASSWORD` | a global administrator |
| `-org` | `Caseificio Valpadana S.p.A.` | the demo organization (created if missing) |
| `-demo-user`, `-demo-password` | `demo`, `Demo-Plant-2026!` | its administrator, created for you to sign in |
| `-mqtt`, `-mqtt-user`, `-mqtt-password` | none, `core-api`, `$MQTT_ADMIN_PASSWORD` | a broker login that may publish on the organization's namespace; without `-mqtt` there are no values and no history |
| `-days` | `7` | days of history |
| `-live` | `90s` | how long to keep publishing live values at the end |

Then sign in as `demo`. The MQTT port is the one `docker-compose.yml`
publishes (18830 on the host); the platform login is `MQTT_ADMIN_USER` /
`MQTT_ADMIN_PASSWORD` from `.env`.

> A demo tool: never point it at a production organization. It writes values
> on the Unified Namespace exactly like a driver would.
