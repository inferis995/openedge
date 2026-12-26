# CLI e skill per agenti

Tre modi per comandare OpenEdge senza la web UI. Si sommano: la CLI è un
client a riga di comando, il server MCP è lo stesso client che parla il Model
Context Protocol, e le skill sono ciò che insegna a un agente a usarlo bene.

Il server MCP ha una pagina propria: [MCP.md](MCP.md).

## La CLI

```bash
make install-cli                              # compila e installa in /usr/local/bin
openedge login --url https://your-openedge.com
```

Le credenziali vengono scambiate con un JWT salvato in
`~/.openedge/config.json`; `openedge logout` lo rimuove. Con un'installazione
on-prem che usa un certificato della CA interna di Caddy, installare prima la
CA radice esportata (`make export-root-ca`), altrimenti il client rifiuta la
connessione: è il comportamento corretto, non un bug da aggirare.

| Area | Comandi |
|---|---|
| Sessione | `login` · `logout` · `whoami` · `config show` · `config reset` |
| Tag | `tags list` · `tags get` · `tags write` · `tags history` · `tags shadows` |
| Allarmi | `alarms list` · `alarms ack` |
| Gateway | `gateways list` · `gateways get` · `gateways test` · `gateways lorawan` |
| Organizzazioni | `orgs list` · `orgs get` · `orgs invite` |
| Utenti | `users list` · `users create` (`--site`, `--area`) · `users limit` (i siti e le aree che un account vede) · `users unlock` · `users reset-mfa` (azzera la verifica in due passaggi a chi ha perso il telefono) |
| Chiavi API | `api-keys list` · `api-keys create "Calendario sale" --scope occupancy --expires 365d` · `api-keys revoke` ([API.md](API.md#chiavi-api)) |
| Flotta | `fleet status` · `fleet restart` · `fleet update` |
| Analisi | `aiops summary` · `aiops anomalies` · `aiops digest` |
| Diagnostica | `health` · `diagnostics` · `system problems` · `system schema` · `system notifications` · `system ha` |
| Backup | `system backups` · `system backup-now` (il ripristino resta a una persona: [BACKUP.md](../deploy/BACKUP.md)) |
| Impostazioni | `settings retain` · `settings publish-mode` · `settings write-max-age` |
| GIS | `gateways position` · `areas boundary` |
| Moduli | `orgs modules` |
| MES | `mes orders` · `mes ops` · `mes downtime` · `mes spc` · `mes lots` · `mes trace` · `mes erp` |
| Edifici, manutenzione | `fdd faults` · `fdd equipment` · `cmms work-orders` · `cmms kpis` |
| Risorse e prenotazioni | `resources list` · `resources plan` · `resources mode` · `resources save` · `resources actions` · `resources bookings` · `resources services` · `resources connectors` · `resources charges` · `resources savings` · `resources kpis` |
| Compliance | `compliance verify` · `compliance audit` · `compliance anchor` · `compliance signatures` · `compliance retention` · `compliance haccp` · `compliance validation-pack` |
| Sicurezza OT e NIS2 | `assessment` · `incidents` · `nis2 summary` · `nis2 deadlines` · `nis2 duties` · `nis2 suppliers-import` · `nis2 report` |
| MCP | `mcp`: vedere sotto |

Ogni percorso chiamato dalla CLI viene confrontato con le route che il server
registra davvero: vedere `TestEveryCLICallHasARoute` in
`test/config/routes_test.go`, e leggerne il commento per sapere cosa quel
controllo dimostra e cosa no.

## Le skill

Due skill che insegnano a un agente il vocabolario di questa piattaforma: la
struttura dei topic, le regole multi-tenant, l'ordine in cui vanno eseguite le
operazioni. Sono già nel repository in forma di cartella (scoperte
automaticamente da Claude Code **e** da OpenCode, senza contenuti duplicati):

```
.claude/skills/openedge/SKILL.md        # monitoraggio e controllo
.claude/skills/openedge-ops/SKILL.md    # installazione ed esercizio
```

Claude Code carica `.claude/skills/` automaticamente quando il repository è
aperto. Per installarle come plugin da qualsiasi posizione:

```bash
plugin marketplace add inferis995/openedge
plugin install openedge@openedge
```

OpenCode scopre le stesse cartelle quando il repository è aperto. Per l'uso
globale, copiare le cartelle nella sua cartella delle skill:

```bash
cp -r .claude/skills/openedge ~/.config/opencode/skills/
cp -r .claude/skills/openedge-ops ~/.config/opencode/skills/
```

### `openedge`: monitoraggio e controllo

La lettura, e le scritture che fa un operatore: valori correnti, allarmi,
storico, anomalie, OEE, tag shadow e l'interfaccia standard i3X. Sa che un
valore porta con sé una **qualità** e che un valore non aggiornato non va
presentato come buono.

```
"Leggi il valore corrente di tutti i tag del gateway PLC-1"
"Ci sono allarmi Critical attivi nell'org 3?"
"Rileva anomalie sul tag Pressione_Rete dell'ultima settimana"
"Genera un digest degli allarmi delle ultime 24 ore"
"Scrivi valore 1 sul tag Pompa_On (richiede i3x_write)"
"Quanti edge sono online per l'org Acme Corp?"
```

### `openedge-ops`: installazione ed esercizio

Quella da cui partire su una macchina nuova. **Chiede prima di agire**: quale
modalità di installazione, quale sistema operativo, se si vuole HTTPS, quale
hostname, se attivare il monitoraggio, e solo dopo esegue qualcosa. Copre
Linux e Windows self-hosted, VPS con Traefik, Coolify e il profilo edge, oltre
all'amministrazione di organizzazioni e utenti, alla modellazione
dell'impianto, ai backup, agli aggiornamenti OTA e alla risoluzione dei
problemi.

```
"Installa OpenEdge su questo VPS con Coolify"
"Crea una nuova organizzazione per il cliente Acme Corp"
"Invita mario@acme.com come admin dell'org 3"
"Importa questi tag S7: DB1_REAL4:REAL:DB1.DBD4, M0_0:BOOL:M0.0"
"Il driver del gateway non parte — diagnostica e risolvi"
"Configura il webhook su https://acme.com/hook per alarm.active"
```

Le due sono complementari e si possono installare insieme senza rischi:
`openedge` risponde a domande su un impianto in funzione, `openedge-ops`
modifica il sistema su cui gira.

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
