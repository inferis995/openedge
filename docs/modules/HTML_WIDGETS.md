# Widget HTML nei sinottici

Pagine HTML5 importate nei sinottici, con custom properties collegate ai tag.
Stesso modello dei custom widget AVEVA: la pagina dichiara le proprietà,
la piattaforma le alimenta con i valori live.

## Creare una pagina

Singolo file `.html` (CSS e JS inline). Struttura minima:

```html
<meta name="oe-props" content="pressione1, batteria, ts">
<script>
cwidget.on('pressione1', () => render());
function render() {
  document.getElementById('p').textContent = Number(cwidget.pressione1 ?? 0).toFixed(2);
}
</script>
```

Regole:

- Dichiara le proprietà con `<meta name="oe-props" content="a, b, ts">`
  (oppure un commento `<!-- oe-props: a, b, ts -->`). Senza dichiarazione,
  vengono lette dalle chiamate `cwidget.on('x')` / `cwidget['x']` nel codice.
- Gli `<script src=".../resources/apis/...">` di AVEVA vengono rimossi
  all'import: il bridge li sostituisce e parla lo stesso dialetto.
- La pagina gira in `iframe` isolato (`sandbox="allow-scripts"`): niente
  navigazione, niente accesso al resto della piattaforma.

## API nella pagina

| Chiamata | Cosa fa |
|---|---|
| `cwidget[prop]` | Il valore attuale (in unità ingegneristiche) |
| `cwidget.on(prop, cb)` / `cwidget.off(prop, cb)` | `cb` quando cambia il valore **o** il suo stato (qualità, allarme, testo) |
| `cwidget.quality(prop)` | `'good'`, `'uncertain'` (fuori servizio, forzato), `'bad'` (guasto, nessuna comunicazione) |
| `cwidget.alarm(prop)` | `'active'`, `'acknowledged'` o `null`: lo stesso stato della pagina Allarmi, BACnet compresi |
| `cwidget.text(prop)` | Il nome del valore, se il tag ne ha (stati BACnet: `"Comfort"`, `"In marcia"`) |
| `cwidget.timestamp(prop)` | Ora del campione (unix secondi) |
| `cwidget.write(prop, valore)` | Comando: `Promise<{ok, message}>` |
| `cwidget.release(prop)` | Rilascia il comando BACnet (lo slot di priorità torna libero) |
| `cwidget.writable(prop)` | Se la proprietà è comandabile |
| `cwidget.prop = valore` | Come AVEVA: su una proprietà comandabile è un comando, altrimenti resta nella pagina |

### Storico e allarmi

| Chiamata | Cosa fa |
|---|---|
| `cwidget.history(prop, opzioni)` | Lo storico della proprietà: `Promise<[{t, v, q}]>` con `t` in unix secondi, `v` il valore (il testo per un tag STRING, `null` = buco), `q` `'good'`/`'uncertain'`/`'bad'` |
| `cwidget.alarms(prop?)` | Gli allarmi aperti dei tag collegati (o di una sola proprietà): `Promise<[allarme]>`, priorità più alta prima |
| `cwidget.on('alarms', cb)` | `cb` quando un allarme dei tag collegati cambia: nuovo, riconosciuto (anche dalla pagina Allarmi), rientrato, accantonato. Rileggi con `cwidget.alarms()`; può arrivare più di una volta per lo stesso cambio |
| `cwidget.ack(id, commento)` | Riconosce l'allarme: `Promise<{ok, message}>` come `write` |

Opzioni di `history` (tutte facoltative):

- `from` / `to`: `'-8h'`, `'-30m'`, `'-2d'`, `'now'`, unix secondi, una data ISO o un `Date`. Di default l'ultima ora. Al massimo 366 giorni per chiamata.
- `step`: `'30s'`, `'5m'`, `'1h'`, `'1d'`: un punto per intervallo. Senza, le letture come sono arrivate (la prima è il valore con cui il periodo comincia) o, quando sono troppe, intervalli scelti dalla piattaforma come nel Trend.
- `agg`: `'mean'` (default, la media nel tempo), `'min'`, `'max'`, `'last'`: cosa dare di ogni intervallo.

Un allarme di `cwidget.alarms()`:

```js
{ id: 812, prop: 'pressione1', message: 'Pressione alta', priority: 1, severity: 'critical',
  state: 'UNACK',      // UNACK, ACKED, RTNUN (rientrato da riconoscere)
  unacked: true,       // da riconoscere (UNACK o RTNUN)
  value: 7.4, raisedAt: 1765271400, clearedAt: null, ackedAt: null, ackedBy: null,
  commentRequired: false }
```

Gli allarmi accantonati, soppressi o fuori servizio non sono in elenco,
come nella vista normale della console. La pagina gira in sandbox senza
finestre del browser (`prompt`, `alert` non funzionano): per il commento
usa un campo della pagina.

`history` e `alarms` falliscono (`reject`) con il messaggio della
piattaforma: proprietà non collegata, opzioni sbagliate, nessun permesso.

**Riconoscere** è lo stesso riconoscimento della pagina Allarmi, sulla
stessa occorrenza (ISA-18.2): l'allarme diventa *riconosciuto* ovunque,
in console, nel mobile e nelle altre pagine, con il nome dell'utente.
Un allarme attivo resta in elenco come `ACKED` finché non rientra; uno già
rientrato (`RTNUN`) esce dall'elenco. Prima di inviarlo la piattaforma
apre la propria conferma con il tag e il messaggio: la pagina non può
saltarla. Poi valgono le stesse regole: permesso *riconoscere allarmi*
dell'utente, commento obbligatorio dove le impostazioni lo chiedono
(`commentRequired`), audit, inoltro al dispositivo BACnet. Una pagina può
riconoscere solo gli allarmi dei tag collegati a lei.

```html
<meta name="oe-props" content="pressione1, pressione2">
<input id="nota" placeholder="Commento"> <div id="lista"></div> <canvas id="trend" width="600" height="160"></canvas>
<script>
async function aggiornaAllarmi() {
  const lista = await cwidget.alarms();
  document.getElementById('lista').innerHTML = '';
  for (const a of lista) {
    const riga = document.createElement('div');
    riga.textContent = `${a.message} (${a.state})`;
    if (a.unacked) {
      const b = document.createElement('button');
      b.textContent = 'Riconosci';
      b.onclick = async () => {
        const r = await cwidget.ack(a.id, document.getElementById('nota').value);
        if (!r.ok) console.log('non riconosciuto:', r.message);
      };
      riga.append(' ', b);
    }
    document.getElementById('lista').append(riga);
  }
}
cwidget.on('alarms', aggiornaAllarmi);
aggiornaAllarmi();

cwidget.history('pressione1', { from: '-8h', step: '5m' }).then(punti => {
  // punti = [{ t, v, q }, ...]: disegnali come preferisci
});
</script>
```

Nell'editor e nelle anteprime queste chiamate sono rifiutate, come i
comandi: funzionano nella vista del sinottico. `alarms` è un nome
riservato e non viene proposto come proprietà da collegare.

### Comandi

Una proprietà comanda il suo tag **solo** se nel sinottico è segnata
*Comandabile dalla pagina* (editor → widget → proprietà; CLI `--writable prop`;
MCP `"writable": true` nel binding). Ogni comando apre la conferma della
piattaforma con il nome del tag e il valore: la pagina non può saltarla.
Poi segue la strada di ogni altra scrittura: permesso di scrittura
dell'utente, controllo di tipo e range, conversione in unità grezze, audit,
e per BACnet la priorità del gateway (mai ingressi né antincendio).

Il valore mostrato cambia quando l'impianto lo riporta, non quando lo si
chiede: una scrittura rifiutata non lascia un numero falso a schermo.

```html
<meta name="oe-props" content="tMandata, setpoint, modo, ventilatore">
<button id="piu">+0.5 °C</button> <button id="rel">Rilascia</button>
<script>
function render() {
  const t = document.getElementById('t');
  t.textContent = Number(cwidget.tMandata ?? 0).toFixed(1) + ' °C';
  t.style.color = cwidget.alarm('tMandata') === 'active' ? '#c62828'
    : cwidget.quality('tMandata') === 'bad' ? '#8f9b9f' : '#1b2428';
  document.getElementById('m').textContent = cwidget.text('modo') ?? cwidget.modo;
}
['tMandata', 'modo'].forEach(p => cwidget.on(p, render));
document.getElementById('piu').onclick = async () => {
  const r = await cwidget.write('setpoint', Number(cwidget.setpoint) + 0.5);
  if (!r.ok) console.log('non inviato:', r.message);
};
document.getElementById('rel').onclick = () => cwidget.release('setpoint');
</script>
```
- `ts` non è un tag: la piattaforma passa l'ora dell'ultimo campione
  (unix secondi) senza configurazione.

## Importare e collegare (UI)

1. Sinottico → modifica → aggiungi widget **Pagina HTML** (ridimensionabile).
2. Pannello destro → **Importa un file .html**: le properties vengono rilevate.
3. Per ogni property scegli il tag; per `ts` scegli **⏱ Timestamp automatico**.
4. Salva: in vista i valori arrivano live via socket come gli altri widget.

## Template di esempio

`docs/modules/examples/monitor_2p.html` — pagina AVEVA a due pressioni + batteria
(quelle delle 22 PRV). Properties: `pressione1`, `pressione2`, `batteria`,
`ts`. Provala così:

```bash
openedge synoptics import-html --name "Prova PRV" --file docs/modules/examples/monitor_2p.html \
  --bind pressione1=310 --bind pressione2=311 --bind batteria=312 --ts-prop ts
```

## Dashboard e TV

- Spillo 📌 dalla lista sinottici o dalla vista: la pagina appare in
  dashboard, live, click per ingrandire.
- **Modalità TV** (`/tv/synoptics`): rotazione a tutto schermo ogni 15 s,
  come il kiosk OEE.

## CLI

```bash
openedge synoptics list
openedge synoptics import-html --name "Centrale P-8" --file monitor_p1.html \
  --bind pressione1=331 --bind batteria=333 --ts-prop ts \
  --width 1280 --height 720 --site 2

# Una UTA con setpoint comandabile
openedge synoptics import-html --name "UTA 1" --file uta.html \
  --bind tMandata=410 --bind setpoint=411 --writable setpoint
```

## MCP (agenti)

- `list_synoptics` — elenca le pagine.
- `import_html_widget` — crea una pagina da `html_source` + `bindings`
  (`[{prop, tag_id, writable}]`) + `ts_prop` opzionale.
