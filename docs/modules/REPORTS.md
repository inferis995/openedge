# Report programmati

I report fanno parte del nucleo (`reports` in
[`MODULES.md`](../reference/MODULES.md)): ogni organizzazione li ha, nulla da
attivare. Accanto agli export CSV e al report di servizio mensile,
un'organizzazione può definire **modelli**, farli generare secondo una
**pianificazione** in **PDF ed Excel**, conservarli in un **archivio** e
inviarli via **email** — come allegato, o come link firmato quando sono
grandi.

Codice: [`internal/reports`](../../internal/reports) (periodi, fasce, cron,
aggregati, generazione PDF ed Excel, coda), handler in
[`internal/handlers/scheduled_reports.go`](../../internal/handlers/scheduled_reports.go),
tabelle in [`internal/db/reports.go`](../../internal/db/reports.go), UI in
**Report** (schede Modelli, Programmazioni, Archivio, Impostazioni).

## Modelli

Un modello è un documento JSON, salvato per organizzazione
(`report_templates.definition`). È volutamente generico: il report
energetico mensile con colonne F1/F2/F3, un report OEE di turno e un registro
temperature HACCP sono tutti un'intestazione e un elenco di sezioni, così un
pacchetto verticale può fornire un modello senza nuovo codice.

```json
{
  "title": "Report energia mensile",
  "language": "it",
  "orientation": "portrait",
  "header": { "show_organization": true, "show_logo": true, "site_id": 1, "subtitle": "Stabilimento Nord" },
  "calendar": "it-arera-f123",
  "sections": [
    { "type": "kpi", "title": "Consumi", "tiles": [
        { "label": "Energia F1", "tag_id": 12, "aggregate": "delta", "band": "F1", "unit": "kWh" } ] },
    { "type": "table", "title": "Per fascia", "tags": [12, 13], "aggregates": ["delta"], "by_band": true, "decimals": 1 },
    { "type": "chart", "title": "Consumo giornaliero", "tags": [12], "chart": "bar", "aggregate": "delta", "interval": "day" },
    { "type": "alarms", "title": "Allarmi", "severities": ["critical"], "top": 10, "list": true, "limit": 50 },
    { "type": "text", "title": "Note", "text": "Report di {{organization}}, {{period}}." }
  ]
}
```

| Sezione | Cosa mostra |
|---|---|
| `table` | una riga per tag, una colonna per aggregato; con `by_band` anche una colonna per fascia e una riga con le ore di ciascuna fascia |
| `chart` | `line` o `bar` (`stacked`), una serie per tag (al massimo 12), un punto per ora o per giorno (`interval`: `auto` sono ore fino a due giorni, giorni oltre); la sezione di un pacchetto può anche disegnare un `radar` (un asse per etichetta) |
| `kpi` | riquadri: l'aggregato di un tag sull'intero periodo o su una fascia |
| `alarms` | conteggi per gravità, riconosciuti e ancora attivi, i tag con più allarmi (`top`), l'elenco (`list`, al massimo `limit`) |
| `alarm_kpi` | le prestazioni del sistema di allarme nel periodo (ISA-18.2, [ALARMS.md](ALARMS.md)): allarmi per operatore ogni 10 minuti, picco, % di tempo in flood, quota dei primi 10, MTTA, MTTR, stale, standing, accantonati, fuori servizio, fleeting come riquadri; i bad actor e gli allarmi chattering come tabelle |
| `text` | testo libero; `{{organization}}`, `{{site}}`, `{{period}}`, `{{title}}` vengono compilati |
| `mes_oee`, `mes_production`, `mes_orders`, `mes_downtime`, `mes_spc`, `mes_interconnection`, `mes_energy_savings` | le sezioni MES ([MES.md](MES.md#report)): OEE, pezzi per turno e scarti per causale, ordini, Pareto dei fermi con MTBF/MTTR, riepilogo SPC, le evidenze di interconnessione delle macchine per il credito d'imposta, e la sezione dei risparmi energetici; `params` `{"machines": […], "characteristics": […]}` le restringono |
| `fdd_faults` | i guasti HVAC attivi nel periodo, dal più costoso, con quanto è costato ciascuno nel periodo e le azioni raccomandate ([BUILDINGS.md](BUILDINGS.md)); `params` `{"equipment_id": n}` la restringe |
| `resource_kpis`, `resource_charges`, `resource_savings` | i KPI delle risorse prenotate (prenotazioni, persone, utilizzo, disponibilità, kWh per persona), i servizi addebitati per cliente, il risparmio per risorsa rispetto all'orario fisso ([RESOURCES.md](RESOURCES.md)) |
| `cmms_summary` | ordini di lavoro, backlog, costo di manodopera e ricambi, MTBF e MTTR per cespite ([CMMS.md](CMMS.md)) |
| `quality_8d` | una disciplina (`params` `{"capa_id": n, "d": 1..8}`) del report 8D di una CAPA; il modello fornito `capa-8d` le contiene tutte e otto ([QUALITY_NC.md](QUALITY_NC.md)) |
| `quality_nc_summary` | non conformità, il Pareto dei difetti, il costo della non qualità per mese, CAPA in tempo ([QUALITY_NC.md](QUALITY_NC.md)) |
| `assessment_overview`, `assessment_summary`, `assessment_domains`, `assessment_requirements`, `assessment_sl`, `assessment_gaps`, `assessment_roadmap`, `assessment_delta`, `assessment_method`, `assessment_answers`, `assessment_evidence` | un assessment di sicurezza OT (`params` `{"assessment_id": n, "limit": n, "brief": bool}`): copertina e perimetro, la sintesi, i punteggi per dominio, i requisiti di base ACN soddisfatti (misura, requisito, stato, evidenza), SL-A contro SL-T per zona (radar), le carenze per rischio, il piano di rientro, il confronto con il precedente, metodo e fonti, gli allegati di risposte ed evidenze; i modelli forniti `assessment-executive` e `assessment-technical` ([ASSESSMENT.md](ASSESSMENT.md)) |
| `nis2_incident_report` | la notifica di una fase di un incidente NIS2 (`params` `{"incident_id": n, "stage": "early_warning\|notification\|intermediate\|progress\|final\|gdpr\|recipients", "report_id": n}`): l'identità del soggetto e i campi della fase compilati dal record con ciò che manca, le scadenze; con `report_id`, l'istantanea congelata di ciò che è stato inviato con la sua impronta; il modello fornito `nis2-incident-report` ([NIS2_INCIDENTS.md](NIS2_INCIDENTS.md)) |
| `nis2_incident_kpis` | gli incidenti NIS2 dell'organizzazione nel periodo del report, esercitazioni escluse: totali, per categoria e gravità, scadenze rispettate per fase |
| `nis2_registers_duties`, `nis2_registers_documents`, `nis2_registers_suppliers`, `nis2_registers_training`, `nis2_registers_services` | i registri NIS2 dell'organizzazione com'erano al momento del report: adempimenti con fonte e stato, documenti con approvazione e riesame, fornitori rilevanti, copertura e registro della formazione, attività e servizi; il modello fornito `nis2-registers` ([NIS2_REGISTERS.md](NIS2_REGISTERS.md)) |
| `ot_asset_inventory`, `ot_vulnerabilities_by_zone`, `ot_zones_conduits` | l'inventario degli asset OT (`params` `{"assessment_id": n, "limit": n, "brief": bool}`: le zone a cui fanno riferimento le zone di un assessment, o l'intero inventario): gli asset con le loro fonti, le vulnerabilità per zona con esposizione e KEV, il diagramma di zone e condotti (disegnato nel PDF) con i flussi non conformi; il modello fornito `ot-security-inventory`, e le tre sezioni in `assessment-technical` ([OT_ASSETS.md](OT_ASSETS.md)) |
| `ot_risk_heatmap`, `ot_risk_register` | l'analisi del rischio OT (`params` `{"assessment_id": n, "limit": n}`): le mappe di calore intrinseca e residua (disegnate nel PDF, colorate per fascia) con lo SL-T suggerito per zona, e il registro dei rischi; il modello fornito `ot-risk-assessment`, ed entrambe in `assessment-technical` dopo quelle dell'inventario ([OT_RISK.md](OT_RISK.md)) |
| `labor_summary` | ore operatore (dirette, di attrezzaggio, indirette) per attività e l'efficienza degli ordini del periodo ([LABOR.md](LABOR.md)) |

Un pacchetto verticale aggiunge i propri tipi di sezione (`RegisterSection`
in [`internal/reports/sections.go`](../../internal/reports/sections.go)): il
tipo è accettato nei modelli, verificato e generato dal pacchetto nelle
stesse tabelle, riquadri e grafici, con le sue impostazioni nei `params`
della sezione. Il pacchetto Energia aggiunge `energy_cost`,
`energy_balance`, `energy_co2`, `enpi`, `energy_yoy` ed `energy_peaks`
([ENERGY.md](ENERGY.md)); il MES aggiunge le sezioni `mes_*` sopra
([MES.md](MES.md#report)); FDD, le risorse e il CMMS aggiungono
`fdd_faults`, `resource_*` e `cmms_summary` con i modelli forniti
`fdd-faults-by-cost`, `resources-monthly` e `cmms-monthly`; il pacchetto
Compliance aggiunge `haccp_log`, il registro HACCP per le ispezioni
(registrazioni di monitoraggio, deviazioni con le loro azioni correttive e
firme elettroniche, verifiche, lacune di monitoraggio; `params`
`{"ccps": […], "records": "all"|"deviations"}`), e fornisce il modello
`haccp-daily-log` ([COMPLIANCE.md](COMPLIANCE.md#haccp)). Ogni report
generato è registrato nell'audit trail (`report.generate`) con lo SHA-256
dei suoi file. Una sezione può anche verificare, al salvataggio del modello,
che ciò che indicano i suoi `params` appartenga all'organizzazione
(`SectionKind.Check`).

**Aggregati**:

| | |
|---|---|
| `avg` | media pesata nel tempo: un valore rimasto otto ore conta otto ore |
| `min`, `max` | estremi, compreso il valore in vigore quando il periodo comincia |
| `last` | il valore alla fine |
| `sum`, `count` | somma e numero delle letture (pezzi per evento, pesate) |
| `delta` | l'incremento di un contatore: il punto di partenza è il registro all'inizio del periodo; azzeramenti e giri del registro sono contati e scritti in nota |
| `integral` | valore × ore di una grandezza di portata: kW in ingresso, kWh in uscita |

Ciò che non è noto è un trattino, mai uno zero. Quando una parte del periodo
non è nota (gateway scollegato, letture cattive) la tabella ha una colonna
**Dati %**, e sotto il 95 % una nota che lo dice: un totale è di ciò che è
noto.

Ogni tag di un modello deve appartenere all'organizzazione; un tag cancellato
in seguito compare come `tag #N (rimosso)` senza valori. Limiti: 40 sezioni,
50 tag per sezione, 24 riquadri.

Punti di partenza forniti (`GET /api/reports/meta`, pulsanti nella UI):
panoramica giornaliera, energia mensile F1/F2/F3, registro temperature
HACCP. I tag sono lasciati da scegliere all'utente. Un pacchetto fornisce i
propri (`RegisterTemplate`): il report mensile per centro di costo del
pacchetto Energia, la sintesi della diagnosi energetica (D.Lgs. 102/2014) e
il confronto anno su anno, che non richiedono tag.

## Periodi e fusi orari

Una pianificazione (o un'esecuzione) copre un periodo: `day`, `week` (da
lunedì a domenica), `month` o `custom` (`from`/`to`, date o RFC 3339, `to`
escluso, al massimo 400 giorni). `offset` è 0 per il periodo corrente, -1
per quello appena concluso — ciò che un report programmato vuole quasi
sempre.

I periodi sono unità di calendario nel fuso orario del report, costruite dal
calendario (mai aggiungendo ore): il giorno del cambio di primavera ha 23
ore, quello d'autunno 25, marzo 743 ore a Roma. Il fuso è, nell'ordine:
quello della pianificazione, quello del sito dell'intestazione
(`site_timezones` nelle impostazioni), quello dell'organizzazione
(`timezone` nelle impostazioni), poi il fuso proprio del sito e
dell'organizzazione (`sites.timezone`, `organizations.timezone`, impostati in
Impostazioni › Organizzazione e nella finestra di modifica del sito), quello
del server. Se nessuno è impostato è il fuso del server, come prima che gli
ultimi due esistessero.

## Fasce orarie

Un **calendario** suddivide il tempo in fasce: regole su giorno della
settimana e ora locale (vince la prima che copre un minuto), una fascia
predefinita, festività (date fisse `MM-DD`, date singole `YYYY-MM-DD`,
Pasqua, Lunedì dell'Angelo) che sono una fascia a sé (`holiday_band`) o
seguono le regole di un giorno della settimana (`holiday_as`, domenica per
impostazione predefinita). Le regole sono applicate giorno per giorno in ora
locale, così "08:00–19:00" sono undici ore in ogni giorno dell'anno.

Preimpostazioni fornite: `it-arera-f123` (ARERA F1 lun–ven 08–19; F2 lun–ven
07–08 e 19–23, sabato 07–23; F3 il resto, domeniche e festività nazionali
incluso il Lunedì dell'Angelo) e `peak-offpeak`. Un'organizzazione ne copia
una e la modifica (Impostazioni → Calendari), e un modello la indica come
`calendar:<id>`.

```json
{
  "bands": [{"key": "F1"}, {"key": "F2"}, {"key": "F3"}],
  "rules": [
    {"days": [1,2,3,4,5], "from": "08:00", "to": "19:00", "band": "F1"},
    {"days": [1,2,3,4,5], "from": "07:00", "to": "08:00", "band": "F2"},
    {"days": [1,2,3,4,5], "from": "19:00", "to": "23:00", "band": "F2"},
    {"days": [6], "from": "07:00", "to": "23:00", "band": "F2"}
  ],
  "default_band": "F3",
  "holiday_band": "F3",
  "holidays": {"fixed": ["01-01","01-06","04-25","05-01","06-02","08-15","11-01","12-08","12-25","12-26"], "easter_monday": true}
}
```

## Come vengono calcolati i numeri

Li calcola il motore dello storico ([HISTORIAN.md](HISTORIAN.md#come-si-calcola)),
lo stesso del trend e delle esportazioni: i numeri coincidono. Un periodo può
essere tagliato in qualunque punto (una fascia alle 07:30, un fuso sfasato di
mezz'ora, un turno a cavallo della mezzanotte): ogni fascia riceve
esattamente il proprio tempo, anche del valore che la attraversa. Il motore
legge le letture dove servono e le sintesi per i periodi lunghi, con lo
stesso risultato. Del periodo in corso conta solo ciò che è già passato.

## Generazione

- **PDF**: `signintech/gopdf` (MIT, Go puro, niente CGO, niente browser
  headless), font Go da `golang.org/x/image` (BSD). I grafici sono disegni
  vettoriali; piè di pagina con pagina n di N; numeri all'italiana o
  all'inglese (`1.234,56`).
- **Excel**: `excelize`. Il foglio del report contiene numeri veri con un
  formato numerico (chi legge può sommare e filtrare); ogni grafico è un
  grafico Excel nativo sui suoi dati, che stanno in un foglio a parte.

## Pianificazioni, coda e alta disponibilità

Una pianificazione ha un cron a 5 campi (`0 6 * * *`, `0 7 1 * *`,
`*/15 * * * *`, `@daily`…) valutato nel suo fuso orario: un orario dentro il
buco del passaggio all'ora legale viene saltato quel giorno, uno nell'ora
ripetuta d'autunno viene eseguito una sola volta.

Ogni 30 secondi ogni server: accoda le pianificazioni scadute
(`SELECT … FOR UPDATE SKIP LOCKED`, così con due server sullo stesso
database ogni pianificazione viene accodata una sola volta), poi prende in
carico i job allo stesso modo (`report_jobs`, un lease di 15 minuti: un
server che muore a metà job lo lascia all'altro). Un server in standby
(`internal/cluster`) non fa né l'una né l'altra cosa. Un'esecuzione fallita
viene ritentata dopo 1, 2, 4, 8 minuti, cinque tentativi in tutto. Un report
viene generato e archiviato una sola volta: se è fallita solo l'email, il
nuovo tentativo invia di nuovo i file archiviati. Una pianificazione che ha
saltato esecuzioni (il server era spento) viene eseguita una volta, per il
suo ultimo orario saltato.

## Archivio

Ogni report generato viene conservato con i suoi file **nel database**
(`report_archive`, `report_files`), così entrambi i server di una coppia
vedono lo stesso archivio e un backup lo comprende. `retention_days` (365
per impostazione predefinita) rimuove i più vecchi una volta all'ora.

## Invio

Via email, tramite il relay SMTP delle notifiche di allarme (Impostazioni →
Notifiche → Email, `notif_email_enabled` deve essere attivo). I destinatari
sono utenti dell'organizzazione (il loro indirizzo — gli utenti arrivati
tramite invito ne hanno uno) e altri indirizzi. Senza un relay il report
resta in archivio marcato `not_sent`.

Sopra `link_threshold_kb` (5 MB per impostazione predefinita; 0 = sempre)
l'email porta un **link di download firmato** per file invece degli
allegati: `/api/reports/download/<token>`, valido `link_ttl_hours` ore (168
per impostazione predefinita). Il token indica un file archiviato e una
scadenza, firmati con HMAC-SHA256 con una chiave derivata da `JWT_SECRET`;
nulla viene memorizzato e non serve accedere. Cancellare il report lo
revoca. I link richiedono `OPENEDGE_PUBLIC_URL` (l'indirizzo con cui i
destinatari raggiungono il server); senza di esso le email allegano sempre i
file. Un utente può anche creare un link dall'archivio
(`POST …/archive/:id/link`).

## Permessi

Tutti nell'organizzazione elencano e scaricano l'archivio, visualizzano
l'anteprima dei modelli salvati e leggono modelli e pianificazioni. Creare,
modificare, cancellare ed eseguire richiedono il permesso
`can_manage_reports` (Utenti → Permessi), che gli amministratori hanno. Ogni
query è limitata all'organizzazione del token: gli id di un'altra
organizzazione rispondono 404.

## API

Tutto sotto `/api/reports`, con `RequireAuth` e il contesto di
organizzazione.

| Metodo | Percorso | Chi | Cosa |
|---|---|---|---|
| GET | `/meta` | tutti | tipi di sezione, aggregati, calendari preimpostati, modelli forniti |
| GET / PUT | `/settings` | tutti / gestione | fuso orario, fusi dei siti, conservazione, soglia e durata dei link |
| GET | `/recipients` | gestione | gli utenti dell'organizzazione e il loro indirizzo |
| GET / POST | `/calendars` | tutti / gestione | calendari delle fasce (e le preimpostazioni) |
| GET / PUT / DELETE | `/calendars/:id` | tutti / gestione / gestione | |
| GET / POST | `/templates` | tutti / gestione | |
| GET / PUT / DELETE | `/templates/:id` | tutti / gestione / gestione | la cancellazione rimuove le sue pianificazioni, non il suo archivio |
| POST | `/templates/:id/preview` | tutti | `{period, format}` → il file, nulla archiviato |
| POST | `/preview` | gestione | `{definition, period, format}`: un modello non salvato |
| POST | `/templates/:id/run` | gestione | `{period, formats, recipients}` → job accodato (202) |
| GET / POST | `/schedules` | tutti / gestione | |
| GET / PUT / DELETE | `/schedules/:id` | tutti / gestione / gestione | |
| POST | `/schedules/:id/run` | gestione | esecuzione immediata → job accodato (202) |
| GET | `/jobs`, `/jobs/:id` | tutti | la coda |
| GET | `/archive`, `/archive/:id` | tutti | |
| GET | `/archive/:id/files/:format` | tutti | download (`pdf`, `xlsx`) |
| POST | `/archive/:id/link` | tutti | `{format, ttl_hours \| ttl_seconds}` → `{path, expires_at}` |
| DELETE | `/archive/:id` | gestione | |
| GET | `/download/:token` | chiunque abbia il link | 410 se scaduto o alterato |

Corpo di una pianificazione:

```json
{ "template_id": 3, "name": "Energia mensile", "cron": "0 7 1 * *", "timezone": "Europe/Rome",
  "period": {"kind": "month", "offset": -1}, "formats": ["pdf", "xlsx"],
  "recipients": {"user_ids": [4], "emails": ["energy@cliente.it"]}, "enabled": true }
```

## CLI e MCP

```bash
openedge reports presets                         # sections, aggregates, calendars, shipped templates
openedge reports templates                       # list
openedge reports template-save -f energia.json   # create ({name, description, definition}); --id N replaces
openedge reports preview 3 --period month --offset -1 -o energia.pdf
openedge reports schedules
openedge reports schedule-save -f schedule.json
openedge reports run --schedule 2                # now: archived and emailed
openedge reports run --template 3 --period day --email a@x.it
openedge reports archive
openedge reports download 15 --format xlsx -o report.xlsx
openedge reports link 15 --format pdf --ttl-hours 48
```

Strumenti MCP: `list_report_templates`, `get_report_template`,
`save_report_template`, `list_report_schedules`, `save_report_schedule`,
`run_report`, `list_report_archive`, `get_report_link`.

## Test

- `internal/reports`: periodi a cavallo dell'ora legale e dei fine mese,
  fasce ARERA (giorno feriale, sabato, domenica, festività, Lunedì
  dell'Angelo, i giorni da 23 e 25 ore, i totali di un mese), una fascia a
  cavallo dell'ora mancante, date di Pasqua, cron (buco dell'ora legale
  saltato, ora ripetuta una volta, campi del giorno), aggregati (media
  pesata, contatore con azzeramento, per fascia), un intero documento
  generato in PDF ed Excel con i numeri riletti; su Postgres
  (`OPENEDGE_TEST_DSN`): due server su una coda eseguono ogni job una sola
  volta e accodano una pianificazione scaduta una sola volta, nuovo
  tentativo con backoff dai file archiviati, lo store limitato per
  organizzazione, link che scadono.
- `test/acceptance/run.sh`: una pianificazione giornaliera impostata per il
  minuto successivo invia, tramite un server SMTP di test, un PDF e un Excel
  i cui numeri sono quelli dello storico del giorno (riletti con pypdf e dalla
  cartella di lavoro); sopra la soglia l'email porta link che si scaricano
  senza accedere, un link alterato è rifiutato, uno breve scade;
  l'amministratore di un'altra organizzazione non vede e non scarica nulla.
