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

In uno script o in CI le variabili `OPENEDGE_URL`, `OPENEDGE_TOKEN`,
`OPENEDGE_ORG_ID` e `OPENEDGE_INSECURE` valgono più del file; le opzioni
`--url`, `--token`, `--org` e `--insecure` valgono più di tutto.

| Area | Comandi |
|---|---|
| Sessione | `login` · `logout` · `whoami` · `version` · `config show` · `config set` · `config reset` |
| Tag, valori | `tags list` · `tags get` · `tags values` · `tags write` · `tags force` · `tags unforce` · `tags release` · `tags history` (lo stesso di `history query`) |
| Tag, configurazione | `tags create` · `tags set` · `tags enable` · `tags disable` · `tags delete` · `tags export` · `tags import` · `tags alarms` · `tags usage` · `tags revisions` · `tags restore` |
| Storico | `history query` · `history stats` · `history export` · `history range` · `history events` · `history notes` · `history storage` (sotto) |
| Trend | `trends list` · `trends show` · `trends save` · `trends rename` · `trends delete` · `trends data` |
| Tag calcolati e regole | `calc` · `rules` · `interlocks` · `sequences` · `automation` |
| Allarmi | `alarms list` · `alarms console` · `alarms ack` · `alarms shelve` · `alarms kpi` · `alarms oncall` · `soe` |
| Gateway | `gateways list` · `gateways get` · `gateways diagnostics` · `gateways test` · `gateways create` · `gateways set` · `gateways copy` · `gateways enable` · `gateways disable` · `gateways delete` · `gateways configure` (molti insieme) · `gateways assign` · `gateways positions` |
| Punti dal dispositivo | `gateways browse` (OPC UA) · `gateways bacnet` · `gateways knx` · `gateways mbus` · `gateways wmbus` · `gateways snmp` · `gateways enip` · `gateways telecontrol` · `gateways lorawan` · `utility sunspec` |
| Impianto | `orgs` · `sites` · `areas` · `boxes` · `equipment` · `synoptics` · `uns` · `decoders` · `engineering` · `custom-fields` |
| Utenti | `users list` · `users create` (`--site`, `--area`) · `users limit` (i siti e le aree che un account vede) · `users unlock` · `users reset-mfa` (azzera la verifica in due passaggi a chi ha perso il telefono) |
| Chiavi API | `api-keys list` · `api-keys create "Calendario sale" --scope occupancy --expires 365d` · `api-keys revoke` ([API.md](API.md#chiavi-api)) |
| Flotta e server | `fleet status` · `fleet restart` · `fleet update` · `health` · `diagnostics` · `system problems` · `system schema` · `system notifications` · `system ha` |
| Backup | `system backups` · `system backup-now` (il ripristino resta a una persona: [BACKUP.md](../deploy/BACKUP.md)) |
| Impostazioni | `settings history-retention` · `settings history-max-interval` · `settings publish-mode` · `settings write-max-age` · `users` · `modules` · `maintenance` · `shifts` |
| Report e analisi | `reports` · `aiops summary` · `aiops anomalies` · `aiops digest` · `forecast` · `oee-profiles` · `oee recompute` |
| MES e qualità | `mes orders` · `mes ops` · `mes downtime` · `mes spc` · `mes lots` · `mes trace` · `mes erp` · `batch` · `articles` · `labor` · `shift-log` · `nc` · `capa` · `cmms` |
| Energia, edifici, utility | `energy` · `tenants` · `fdd` · `occupancy` · `special-systems` · `utility` · `resources` |
| Compliance e sicurezza OT | `compliance` · `assessment` · `ot` · `incidents` · `nis2` · `siem` |
| Collegamenti | `forwards` · `protocol-servers` |
| Il resto | `api GET /api/…`: qualsiasi endpoint con le stesse credenziali · `mcp`: vedere sotto · `completion` |

`--help` dopo un comando ne dà opzioni ed esempi.

### Risposte ed errori

- Senza opzioni la risposta è una tabella per chi legge: orari nell'ora
  dell'impianto, unità, nomi degli stati, qualità in parole (`good`,
  `uncertain`, `bad`).
- `--json` dà la risposta delle API **così com'è**, senza campi tolti o
  rinominati: è la forma per gli script.
- Un errore va su stderr, una volta, con il motivo dato dal server. Codice di
  uscita: 0 riuscito, 1 l'operazione è fallita (rifiutata, non trovata,
  server non raggiungibile), 2 il comando è scritto male (argomento mancante,
  opzione sconosciuta o in contraddizione con un'altra, un file che esiste già
  senza `--force`). `tags write` e `tags release` ne hanno due in più: 3
  mandato ma non confermato in tempo dal dispositivo, 4 non scritto.

### Lo storico

I tag si indicano per numero, per nome, per gateway e nome (`plc1/livello`) o
per percorso intero. I periodi con `--start` ed `--end`: un'ora ISO,
`"2026-12-24 18:00"`, `now-8h`, `today`, `yesterday`.

```bash
# le letture come sono state salvate, con il tempo dalla precedente
openedge history query analisi_8h --start now-3d

# un valore ogni quarto d'ora, pesato nel tempo
openedge history query temperatura livello --start today --interval 15m --functions average,min,max

# statistiche, tempo in ogni stato, tempo oltre una soglia, correlazioni
openedge history stats temperatura livello --start yesterday --end today --above 70

# un file: CSV, CSV per Excel in italiano, o Excel
openedge history export temperatura --start 2026-12-01 --end 2026-12-24 -o dicembre.csv
openedge history export temperatura livello --start yesterday --end today --lang it
openedge history export temperatura --start now-30d --interval 1h --functions average,max --format xlsx

# come viene salvato ogni tag, quante letture fa al giorno, quando è arrivata l'ultima
openedge history storage list
openedge history storage list --gateway 1 --search temp
openedge history storage set temperatura livello --deadband 0.2 --min-interval 1s

# note sul trend e viste salvate
openedge history notes add "Filtro cambiato" --tag temperatura --at "2026-12-24 08:30"
openedge history notes list --start now-7d
openedge trends save "Forno 1" temperatura livello --range 8h
openedge trends data "Forno 1"
openedge trends rename "Forno 1" "Forno A"

# quanto dura lo storico (giorni; 0 = per sempre)
openedge settings history-retention
openedge settings history-retention 730

# ogni quanto salvare un valore che non cambia, per i tag che non hanno un tempo proprio
openedge settings history-max-interval 5m

# rifare le ore dell'OEE dopo aver corretto un profilo, un turno o un fermo
openedge oee recompute --from 2026-12-01 --to 2026-12-15
```

Quando le letture sono più di quelle mostrate il comando lo dice e scrive il
comando per averne altre. L'esportazione scrive su disco mentre riceve, non
sovrascrive un file senza `--force`, e con `-o -` va su stdout. Che cosa
significano modi, banda morta e funzioni: [HISTORIAN.md](../modules/HISTORIAN.md).

### Tag e gateway

Si può fare tutto quello che si fa dalle pagine Gateway e Tag. `--help` di ogni
comando ha gli esempi, e quello di `gateways create` la connessione di ogni
driver.

```bash
openedge gateways create --area 3 --name PLC1 --driver S7 --host 192.168.1.20 --config '{"rack":0,"slot":1}'
openedge gateways copy 1 --name PLC2 --set host=192.168.1.21 --names P01=P02   # una macchina uguale
openedge tags export 1 --template --out tag.csv                                # poi: tags import 1 tag.csv --apply
openedge tags set $(openedge tags list --gateway 1 --ids) --scan-rate-ms 500   # tutti o nessuno
openedge tags values --not-good                                                # che cosa non va, e perché
openedge gateways diagnostics 1                                                # che cosa dice il driver
```

`tags set` e `gateways set` cambiano solo quello che si dà; `none` toglie
un'impostazione. `tags delete` prende anche molti tag: lascia quelli in uso e
dice da chi, e con `--force` cancella anche quelli.

`tags write` aspetta la conferma del dispositivo, fino a venti secondi, e lo
dice con il codice di uscita:

| Codice | |
|---|---|
| 0 | scritto: il dispositivo ha il valore riletto |
| 3 | mandato, senza conferma in tempo: può essere arrivato, va riletto |
| 4 | non scritto: rifiutato da una regola, dalle impostazioni del tag o dal dispositivo |
| 2 | comando scritto male |
| 1 | ogni altro errore |

`tags release` usa gli stessi codici.

Ogni percorso chiamato dalla CLI viene confrontato con le route che il server
registra davvero: vedere `TestEveryCLICallHasARoute` in
`test/config/routes_test.go`, e leggerne il commento per sapere cosa quel
controllo dimostra e cosa no. I comandi scritti in questa pagina, nelle guide
e nelle skill sono provati contro la CLI da `services/cli/cmd/docs_test.go`.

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
storico (letture, medie, statistiche, file, viste del trend), anomalie, OEE e
l'interfaccia standard i3X. Sa che un valore porta con sé una **qualità** e il
suo motivo, che un valore cattivo non va presentato come attuale, e che una
scrittura è riuscita solo se il dispositivo l'ha confermata.

```
"Leggi il valore corrente di tutti i tag del gateway PLC-1"
"Ci sono allarmi Critical attivi nell'org 3?"
"Quanto è stata sopra i 70 gradi la temperatura ieri, e per quanto tempo?"
"Esporta in Excel il mese di dicembre dei tag del forno, un valore ogni ora"
"Rileva anomalie sul tag Pressione_Rete dell'ultima settimana"
"Genera un digest degli allarmi delle ultime 24 ore"
"Quali tag non sono buoni adesso, e perché?"
"Scrivi valore 1 sul tag Pompa_On"
"Quanti edge sono online per l'org Acme Corp?"
```

### `openedge-ops`: installazione ed esercizio

Quella da cui partire su una macchina nuova. **Chiede prima di agire**: quale
modalità di installazione, quale sistema operativo, se si vuole HTTPS, quale
hostname, se attivare il monitoraggio, e solo dopo esegue qualcosa. Copre
Linux e Windows self-hosted, VPS con Traefik, Coolify e il profilo edge, oltre
all'amministrazione di organizzazioni e utenti, alla messa in servizio di
gateway e tag con le verifiche da fare prima della produzione, ai backup, agli aggiornamenti OTA e alla risoluzione dei
problemi.

```
"Installa OpenEdge su questo VPS con Coolify"
"Crea una nuova organizzazione per il cliente Acme Corp"
"Invita mario@acme.com come admin dell'org 3"
"Metti in servizio questo PLC: ecco l'elenco dei segnali"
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

```text
Claude Code (~/.claude/skills):
  ok: openedge -> ~/.claude/skills/openedge
  ok: openedge-ops -> ~/.claude/skills/openedge-ops
Fatto.
```
