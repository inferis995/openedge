# Landing page

La pagina pubblica di OpenEdge: HTML e CSS semplici, poche righe di JavaScript
per il cambio di tema, nessuna fase di build, nessuna richiesta esterna,
nessun tracciamento.

```
site/
  index.html        italiano (principale)
  en/index.html     inglese
  assets/           style.css, site.js
  img/              screenshot (WebP), logo, immagine Open Graph
  favicon.svg, robots.txt, sitemap.xml
  vercel.json       hosting statico: URL puliti, header di sicurezza, cache
```

Anteprima in locale con un qualsiasi server statico:

```bash
npx http-server site -p 8080      # oppure: python3 -m http.server -d site 8080
```

Gli screenshot provengono dall'impianto dimostrativo
([scripts/demo](../scripts/demo/README.md)); sono copie di
`docs/img/screenshots/` ridimensionate a 1600 px, così la pagina si può
pubblicare da sola.

## Pubblicazione sul progetto Vercel esistente

La pagina attuale è su https://openedge-landing.vercel.app. Per servire questa
allo stesso indirizzo, collegare quel progetto Vercel a questo repository:

1. Vercel → il progetto `openedge-landing` → **Settings → Git**: collegare il
   repository GitHub `inferis995/openedge`, branch di produzione `master`.
2. **Settings → Build and Deployment**:
   - **Root Directory**: `site`
   - **Framework Preset**: Other
   - **Build Command**: vuoto (override, lasciare in bianco)
   - **Output Directory**: `.` (la root directory stessa)
   - **Install Command**: vuoto (override, lasciare in bianco)
3. Facoltativo: in **Ignored Build Step** usare
   `git diff --quiet HEAD^ HEAD -- .`, così solo i commit che toccano `site/`
   avviano una pubblicazione.
4. Ripubblicare. `vercel.json` in questa cartella aggiunge gli URL puliti e
   gli header di sicurezza.

Il dominio non cambia, quindi link, badge del README e URL Open Graph
continuano a funzionare.

## GitHub Pages (facoltativo)

`.github/workflows/pages.yml` pubblica `site/` su GitHub Pages. Si avvia solo a
mano (**Actions → Pages → Run workflow**) e richiede **Settings → Pages →
Source: GitHub Actions**. Se Pages diventa l'indirizzo principale, aggiornare
gli URL canonical, `hreflang` e Open Graph in entrambe le pagine, in
`robots.txt` e in `sitemap.xml`.

## Modifiche

- Tenere allineate le due lingue: ogni sezione di `index.html` ha la sua
  controparte in `en/index.html`.
- Contatto: i pulsanti "Scrivici / Write to us" aprono una issue su GitHub.
  Sostituirli con l'indirizzo o il modulo commerciale quando ci sarà (cercare
  i commenti `Contatto` / `Contact`).
- Nessun logo di terze parti: i nomi di protocolli e standard sono testo
  semplice.
