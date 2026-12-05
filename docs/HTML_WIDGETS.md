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
  t.style.color = cwidget.alarm('tMandata') === 'active' ? '#ef4444'
    : cwidget.quality('tMandata') === 'bad' ? '#64748b' : '#e2e8f0';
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
2. Pannello destro → **Importa file .html**: le properties vengono rilevate.
3. Per ogni property scegli il tag; per `ts` scegli **⏱ Timestamp automatico**.
4. Salva: in vista i valori arrivano live via socket come gli altri widget.

## Template di esempio

`docs/examples/monitor_2p.html` — pagina AVEVA a due pressioni + batteria
(quelle delle 22 PRV). Properties: `pressione1`, `pressione2`, `batteria`,
`ts`. Provala così:

```bash
openedge synoptics import-html --name "Prova PRV" --file docs/examples/monitor_2p.html \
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
