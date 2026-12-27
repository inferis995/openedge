# Impianto dimostrativo

`seed/` popola un server OpenEdge con un impianto dimostrativo realistico,
quello mostrato negli screenshot del README e della landing page:

- **Caseificio Valpadana S.p.A.**, un sito con tre aree (produzione, servizi,
  palazzina uffici), quattro gateway (S7, Modbus TCP, BACnet/IP) e 31 tag
  collocati sullo Unified Namespace;
- quattro macchine (pastorizzatore, formatrice, confezionatrice, unità di
  trattamento aria), turni, due profili OEE;
- una settimana di storico a risoluzione di 10 minuti, poi una fase dal vivo
  che mantiene i valori in movimento, alcuni fuori range;
- allarmi come regole (li valuta engine-historian, quindi non serve alcun
  driver), uno confermato con un commento;
- un sinottico con widget nativi e un widget HTML;
- sei ordini di produzione, due con un ciclo di due operazioni, uno in corso,
  e un piano a capacità finita pubblicato;
- una ricetta master (ISA-88) in attesa di revisione;
- quattro non conformità con la loro disposizione e una CAPA;
- un albero di contatori energia, una tariffa per fasce F1/F2/F3 e il bilancio
  giornaliero;
- un'unità di trattamento aria sotto diagnostica guasti, con due guasti HVAC;
- un inventario degli asset OT, quattro zone IEC 62443 e i loro condotti;
- un assessment NIS2 + quick check, in gran parte compilato.

Usa solo le API REST pubbliche, più MQTT per i valori (come li consegna un
driver). È idempotente: quello che esiste già, per nome o codice, viene
riutilizzato.

## Esecuzione

```bash
go run ./scripts/demo/seed \
  -url http://localhost:8081 -password "$OPENEDGE_INITIAL_ADMIN_PASSWORD" \
  -mqtt tcp://localhost:18830 -mqtt-user core-api -mqtt-password "$MQTT_ADMIN_PASSWORD" \
  -days 7 -live 5m
```

| Flag | Predefinito | |
|---|---|---|
| `-url` | `http://localhost:8081` | core-api, senza `/api` |
| `-user`, `-password` | `admin`, `$OPENEDGE_ADMIN_PASSWORD` | un amministratore globale |
| `-org` | `Caseificio Valpadana S.p.A.` | l'organizzazione dimostrativa (creata se manca) |
| `-demo-user`, `-demo-password` | `demo`, `Demo-Plant-2026!` | il suo amministratore, creato per poter accedere |
| `-mqtt`, `-mqtt-user`, `-mqtt-password` | nessuno, `core-api`, `$MQTT_ADMIN_PASSWORD` | un login al broker che possa pubblicare sul namespace dell'organizzazione; senza `-mqtt` non ci sono valori né storico |
| `-days` | `7` | giorni di storico |
| `-live` | `90s` | per quanto continuare a pubblicare valori dal vivo alla fine |

Poi accedere come `demo`. La porta MQTT è quella pubblicata da
`docker-compose.yml` (18830 sull'host); il login della piattaforma è
`MQTT_ADMIN_USER` / `MQTT_ADMIN_PASSWORD` da `.env`.

> È uno strumento dimostrativo: non puntarlo mai su un'organizzazione di
> produzione. Scrive valori sullo Unified Namespace esattamente come farebbe
> un driver.

## Gli screenshot

Con l'impianto dimostrativo acceso e i valori in movimento (`-live 30m`):

```bash
node scripts/demo/screenshots.mjs --url http://localhost:3000            # tutti
node scripts/demo/screenshots.mjs --url http://localhost:3000 --only 03  # solo questo
```

Riscrive `docs/img/screenshots/` (README e documentazione, in italiano) e
`site/img/` (landing page, in italiano e in inglese), poi aggiorna le impronte
nei link della landing. Serve Playwright con il suo Chromium: `npm i -g playwright && npx playwright install chromium`.
