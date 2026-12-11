# Landing page

The public page of OpenEdge: plain HTML and CSS, a small vanilla motion layer,
no build step, no external requests, no tracking.

```
site/
  index.html        Italian (primary)
  en/index.html     English
  assets/
    style.css       design tokens (light/dark), layout, 3D frames, animations
    site.js         runs in <head>: theme before paint, `js` class on <html>
    motion.js       deferred: reveals, counters, scroll-linked 3D, MES
                    scrollytelling, module tabs, UNS diagram, anchors
    vendor/         Lenis 1.1.20 (MIT, license next to it): smooth wheel
                    scrolling, loaded by motion.js on mouse/trackpad only
  img/              screenshots (WebP, 1600 px plus -800 variants), logo, OG image
  favicon.svg, robots.txt, sitemap.xml
  vercel.json       static hosting: clean URLs, security headers, caching
```

Preview it locally with any static server:

```bash
npx http-server site -p 8080      # or: python3 -m http.server -d site 8080
```

The screenshots come from the demo plant ([scripts/demo](../scripts/demo/README.md));
they are copies of `docs/img/screenshots/` resized to 1600 px, with an 800 px
variant (`-800.webp`) for `srcset`, so the page can be deployed on its own:

```bash
ffmpeg -i docs/img/screenshots/NN-name.webp -vf scale=1600:-2 -c:v libwebp -quality 78 site/img/NN-name.webp
ffmpeg -i site/img/NN-name.webp -vf scale=800:-2 -c:v libwebp -quality 74 site/img/NN-name-800.webp
```

## Motion

- Every animation moves `transform` or `opacity`; scroll-linked effects read
  `scrollY` once per frame and write CSS custom properties (`--tilt`, `--p`).
- `prefers-reduced-motion: reduce` turns off smooth scrolling, parallax,
  auto-rotation, the marquee and the diagram packets; the content stays.
- The CSP is `script-src 'self'; style-src 'self'`: no inline scripts and no
  `style="…"` attributes. Per-element values (stagger indexes) are set from
  `motion.js` through the CSSOM, which the CSP allows.
- The UNS diagram is inline SVG (a wide and a tall version, one shown per
  breakpoint); its labels are in both pages and must stay in step.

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

`.github/workflows/pages.yml` publishes `site/` to GitHub Pages. It runs only
by hand (**Actions → Pages → Run workflow**) and needs **Settings → Pages →
Source: GitHub Actions**. If Pages becomes the main address, update the
canonical, `hreflang` and Open Graph URLs in both pages, `robots.txt` and
`sitemap.xml`.

## Editing

- Keep the two languages in step: every section of `index.html` has its
  counterpart in `en/index.html`.
- Contact: the "Scrivici / Write to us" buttons are `mailto:` links (look for
  the `Contatto` / `Contact` comments).
- Reveal on scroll: add `data-reveal` to an element; `data-stagger` on a
  parent staggers its revealed children. Counters: `data-count="N"` on an
  element whose text is already `N` (the final value is in the HTML).
- No third-party logos: protocol and standard names are plain text.
