# Landing page

The public page of OpenEdge: plain HTML and CSS, a few lines of JavaScript for
the theme switch, no build step, no external requests, no tracking.

```
site/
  index.html        Italian (primary)
  en/index.html     English
  assets/           style.css, site.js
  img/              screenshots (WebP), logo, Open Graph image
  favicon.svg, robots.txt, sitemap.xml
  vercel.json       static hosting: clean URLs, security headers, caching
```

Preview it locally with any static server:

```bash
npx http-server site -p 8080      # or: python3 -m http.server -d site 8080
```

The screenshots come from the demo plant ([scripts/demo](../scripts/demo/README.md));
they are copies of `docs/img/screenshots/` resized to 1600 px, so the page can
be deployed on its own.

## Deploying on the existing Vercel project

The current page lives at https://openedge-landing.vercel.app. To serve this
one at the same address, point that Vercel project at this repository:

1. Vercel → the `openedge-landing` project → **Settings → Git**: connect the
   GitHub repository `inferis995/openedge`, production branch `master`.
2. **Settings → Build and Deployment**:
   - **Root Directory**: `site`
   - **Framework Preset**: Other
   - **Build Command**: empty (override, leave blank)
   - **Output Directory**: `.` (the root directory itself)
   - **Install Command**: empty (override, leave blank)
3. Optionally, under **Ignored Build Step**, use
   `git diff --quiet HEAD^ HEAD -- .` so that only commits touching `site/`
   trigger a deployment.
4. Redeploy. `vercel.json` in this folder adds clean URLs and the security
   headers.

The domain does not change, so links, the README badge and the Open Graph
URLs keep working.

## GitHub Pages (optional)

`.github/workflows/pages.yml` publishes `site/` to GitHub Pages
(`https://inferis995.github.io/openedge/`) on every change of `site/` on
master, and by hand (**Actions → Pages → Run workflow**). It needs
**Settings → Pages → Source: GitHub Actions** once; until then its deploy
step fails and nothing else is affected. If Pages becomes the main address, update the
canonical, `hreflang` and Open Graph URLs in both pages, `robots.txt` and
`sitemap.xml`.

## Editing

- Keep the two languages in step: every section of `index.html` has its
  counterpart in `en/index.html`.
- Contact: the "Scrivici / Write to us" buttons open a GitHub issue. Replace
  them with the sales address or form when there is one (look for the
  `Contatto` / `Contact` comments).
- No third-party logos: protocol and standard names are plain text.
