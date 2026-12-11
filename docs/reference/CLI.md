# CLI and agent skills

Three ways to drive OpenEdge without the web UI. They stack: the CLI is a
command-line client, the MCP server is that same client speaking the Model
Context Protocol, and the skills are what teach an agent to use it well.

The MCP server has its own page: [MCP.md](MCP.md).

## The CLI

```bash
make install-cli                              # builds and installs to /usr/local/bin
openedge login --url https://your-openedge.com
```

Credentials are exchanged for a JWT and stored in `~/.openedge/config.json`;
`openedge logout` removes it. Against an on-prem deployment with a certificate
from Caddy's internal CA, install the exported root CA first (`make
export-root-ca`) or the client will refuse the connection — which is the correct
behaviour, not a bug to work around.

| Area | Commands |
|---|---|
| Session | `login` · `logout` · `whoami` · `config show` · `config reset` |
| Tags | `tags list` · `tags get` · `tags write` · `tags history` · `tags shadows` |
| Alarms | `alarms list` · `alarms ack` |
| Gateways | `gateways list` · `gateways get` · `gateways test` · `gateways lorawan` |
| Organizations | `orgs list` · `orgs get` · `orgs invite` |
| Fleet | `fleet status` · `fleet restart` · `fleet update` |
| Analytics | `aiops summary` · `aiops anomalies` · `aiops digest` |
| Diagnostics | `health` · `diagnostics` |
| Settings | `settings retain` · `settings publish-mode` · `settings write-max-age` |
| GIS | `gateways position` · `areas boundary` |
| Modules | `orgs modules` |
| MES | `mes orders` · `mes ops` · `mes downtime` · `mes spc` · `mes trace` · `mes erp` |
| Buildings, airport, maintenance | `fdd faults` · `fdd equipment` · `airport flights` · `airport gates` · `airport chargeback` · `cmms work-orders` · `cmms kpis` |
| Compliance | `compliance verify` · `compliance audit` · `compliance anchor` · `compliance signatures` · `compliance retention` · `compliance haccp` · `compliance validation-pack` |
| MCP | `mcp` — see below |

Every path the CLI calls is checked against the routes the server actually
registers — see `TestEveryCLICallHasARoute` in `test/config/routes_test.go`, and
read its comment for what that check does and does not prove.

## The skills

Two skills that teach an agent this platform's vocabulary — its topic
layout, its multi-tenant rules, the order operations must happen in. Already in
the repo in directory form (auto-discovered by Claude Code **and** OpenCode,
no content duplicated):

```
.claude/skills/openedge/SKILL.md        # monitor and control
.claude/skills/openedge-ops/SKILL.md    # deploy and operate
```

Claude Code picks up `.claude/skills/` automatically when the repository is
open. To install them as a plugin from anywhere:

```bash
plugin marketplace add inferis995/openedge
plugin install openedge@openedge
```

OpenCode auto-discovers the same directories when the repo is open. For global
use, copy the directories into its skills folder:

```bash
cp -r .claude/skills/openedge ~/.config/opencode/skills/
cp -r .claude/skills/openedge-ops ~/.config/opencode/skills/
```

### `openedge` — monitor and control

Reading, and the writes an operator makes: current values, alarms, history,
anomalies, OEE, tag shadows, and the i3X standard interface. It knows that a
value carries a **quality** and that a stale one must not be presented as good.

```
"Leggi il valore corrente di tutti i tag del gateway PLC-1"
"Ci sono allarmi Critical attivi nell'org 3?"
"Rileva anomalie sul tag Pressione_Rete dell'ultima settimana"
"Genera un digest degli allarmi delle ultime 24 ore"
"Scrivi valore 1 sul tag Pompa_On (richiede i3x_write)"
"Quanti edge sono online per l'org Acme Corp?"
```

### `openedge-ops` — deploy and operate

The one to start with on a fresh machine. It **asks before it acts** — which
deployment mode, which operating system, whether you want HTTPS, which
hostname, whether to enable monitoring — and only then runs anything. It covers
self-hosted Linux and Windows, VPS with Traefik, Coolify, and the edge profile,
plus organization and user administration, plant modelling, backups,
OTA updates and troubleshooting.

```
"Installa OpenEdge su questo VPS con Coolify"
"Crea una nuova organizzazione per il cliente Acme Corp"
"Invita mario@acme.com come admin dell'org 3"
"Importa questi tag S7: DB1_REAL4:REAL:DB1.DBD4, M0_0:BOOL:M0.0"
"Il driver del gateway non parte — diagnostica e risolvi"
"Configura il webhook su https://acme.com/hook per alarm.active"
```

The two are complementary and safe to install together: `openedge` answers
questions about a running plant, `openedge-ops` changes the system it runs on.

### Installazione skill (`install-skills.sh`)

Quando il repo è aperto, Claude Code e OpenCode scoprono già `.claude/skills/`
da sole. Per averle globali (fuori dal repo):

```bash
./install-skills.sh                  # Claude Code + OpenCode
./install-skills.sh --claude-only    # solo ~/.claude/skills
./install-skills.sh --opencode-only  # solo ~/.config/opencode/skills
```

Da qualsiasi terminale, senza clonare il repo:

```bash
curl -sSL https://raw.githubusercontent.com/inferis995/openedge/master/install-skills.sh | bash
```

![install-skills.sh in azione](../img/install-skills-terminal.png)
