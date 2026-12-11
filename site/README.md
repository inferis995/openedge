# Landing page

La pagina pubblica di OpenEdge: HTML e CSS semplici, un piccolo strato di
animazioni in JavaScript puro, nessuna fase di build, nessuna richiesta
esterna, nessun tracciamento.

```
site/
  index.html        italiano (principale)
  en/index.html     inglese
  assets/
    style.css       design token (chiaro/scuro), layout, cornici 3D, animazioni
    site.js         gira nel <head>: tema prima del rendering, classe `js` su <html>
    motion.js       differito: comparse, contatori, 3D legato allo scroll,
                    racconto a scorrimento del MES, schede dei moduli,
                    diagramma UNS, ancore
    vendor/         Lenis 1.1.20 (MIT, licenza accanto): scorrimento fluido
                    della rotella, caricato da motion.js solo con mouse/trackpad
  img/              screenshot (WebP, 1600 px più varianti -800), logo, immagine Open Graph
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

## Animazioni

- Ogni animazione muove solo `transform` o `opacity`; gli effetti legati allo
  scroll leggono `scrollY` una volta per frame e scrivono proprietà CSS
  personalizzate (`--tilt`, `--p`).
- Con `prefers-reduced-motion: reduce` si spengono scorrimento fluido,
  parallasse, rotazione automatica, la fascia scorrevole e i pacchetti del
  diagramma; il contenuto resta.
- La CSP è `script-src 'self'; style-src 'self'`: niente script inline e
  niente attributi `style="…"`. I valori per elemento (indici di sfalsamento)
  sono impostati da `motion.js` tramite il CSSOM, che la CSP consente.
- Il diagramma UNS è SVG inline (una versione larga e una alta, una per
  breakpoint); le sue etichette sono in entrambe le pagine e vanno tenute
  allineate.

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
- Contatto: i pulsanti "Scrivici / Write to us" aprono un'e-mail a
  `giovanniaddeo95@gmail.com` (`mailto:`), in entrambe le lingue (commenti
  `Contatto` / `Contact`).
- Comparsa allo scroll: aggiungere `data-reveal` a un elemento; `data-stagger`
  su un genitore sfalsa i figli che compaiono. Contatori: `data-count="N"` su
  un elemento il cui testo è già `N` (il valore finale è nell'HTML).
- Nessun logo di terze parti: i nomi di protocolli e standard sono testo
  semplice.

## Cache del browser

`vercel.json` fa tenere in cache i file di `assets/` e `img/` per una
settimana. Per questo i link a CSS e JS portano un'impronta del contenuto
(`style.css?v=…`): dopo ogni modifica a `site/assets/` eseguire

```bash
scripts/site/version-assets.sh
```

così chi ha la versione precedente in cache scarica subito quella nuova. Le
icone SVG hanno anche `width`/`height` di riserva, che il CSS sovrascrive.
