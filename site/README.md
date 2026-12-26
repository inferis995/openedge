# Landing page

La pagina pubblica di OpenEdge: HTML e CSS semplici, un piccolo file
JavaScript, nessuna fase di build, nessuna richiesta esterna, nessun
tracciamento. L'aspetto è quello del programma
([docs/development/UI.md](../docs/development/UI.md)).

```
site/
  index.html        italiano (principale)
  en/index.html     inglese
  assets/
    style.css       colori (chiaro e scuro), caratteri, impaginazione
    site.js         gira nel <head>: tema prima del disegno, classe `js` su <html>
    page.js         differito: la linea simulata della prima schermata,
                    le schede delle immagini, il menu del telefono
    fonts/          Sofia Sans e Iosevka (OFL, licenze accanto)
  img/              screenshot (WebP, 1600 px più varianti -800), immagine Open Graph (la disegna services/web-ui/scripts/brand-icons.mjs)
  favicon.svg, robots.txt, sitemap.xml
  vercel.json       hosting statico: URL puliti, header di sicurezza, cache
```

Anteprima in locale con un qualsiasi server statico:

```bash
npx http-server site -p 8080      # oppure: python3 -m http.server -d site 8080
```

Gli screenshot provengono dall'impianto dimostrativo
([scripts/demo](../scripts/demo/README.md)); sono copie di
`docs/img/screenshots/` ridimensionate a 1600 px, con una variante da 800 px
(`-800.webp`) per `srcset`, così la pagina si può pubblicare da sola:

```bash
ffmpeg -i docs/img/screenshots/NN-nome.webp -vf scale=1600:-2 -c:v libwebp -quality 78 site/img/NN-nome.webp
ffmpeg -i site/img/NN-nome.webp -vf scale=800:-2 -c:v libwebp -quality 74 site/img/NN-nome-800.webp
```

## La linea simulata

La prima schermata è una linea di pastorizzazione che gira nel browser: si
chiude l'acqua calda, la temperatura scende sotto 72 °C, la valvola manda il
latte in ricircolo e lo si vede nel namespace, negli allarmi, nello storico,
nell'ordine e nell'OEE.

- Il disegno è SVG inline in due versioni, una larga e una alta per il
  telefono; `page.js` scrive negli elementi con `data-v`, `data-level` e
  `data-valve` di entrambe. I testi che cambiano sono negli attributi
  `data-t-…` di `#line-demo`, uno per lingua.
- Si ferma quando non è in vista. Con `prefers-reduced-motion: reduce` i valori
  cambiano ma nulla si muove.
- La CSP è `script-src 'self'; style-src 'self'`: niente script inline e
  niente attributi `style="…"`.

## Pubblicazione su Vercel

La pagina è su https://openedge-landing.vercel.app, collegata a questo
repository (branch di produzione `master`). Il `vercel.json` nella radice del
repository pubblica la cartella `site/` senza build, quindi non serve impostare
la Root Directory; se la si imposta a `site`, vale il `vercel.json` di questa
cartella. Entrambi aggiungono URL puliti e header di sicurezza.

Facoltativo: in **Ignored Build Step** usare
`git diff --quiet HEAD^ HEAD -- site vercel.json`, così solo i commit che
toccano la landing avviano una pubblicazione.

## GitHub Pages (facoltativo)

`.github/workflows/pages.yml` pubblica `site/` su GitHub Pages. Si avvia solo a
mano (**Actions → Pages → Run workflow**) e richiede **Settings → Pages →
Source: GitHub Actions**. Se Pages diventa l'indirizzo principale, aggiornare
gli URL canonical, `hreflang` e Open Graph in entrambe le pagine, in
`robots.txt` e in `sitemap.xml`.

## Modifiche

- Tenere allineate le due lingue: ogni sezione di `index.html` ha la sua
  controparte in `en/index.html`.
- Contatto: i pulsanti "Scrivi a / Write to" aprono un'e-mail a
  `giovanniaddeo95@gmail.com` (`mailto:`), in entrambe le lingue (commenti
  `Contatto` / `Contact`).
- Nessun logo di terze parti: i nomi di protocolli e standard sono testo
  semplice.

## Cache del browser

`vercel.json` fa tenere in cache i file di `assets/` e `img/` per una
settimana. Per questo i link a CSS e JS portano un'impronta del contenuto
(`style.css?v=…`): dopo ogni modifica a `site/assets/` eseguire

```bash
scripts/site/version-assets.sh
```

così chi ha la versione precedente in cache scarica subito quella nuova.
