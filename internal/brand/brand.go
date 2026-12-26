// Package brand holds what the pages and the documents written by the server
// need to look like the web interface (docs/development/UI.md): its letters,
// its mark and its colors.
package brand

import (
	_ "embed" // the fonts
	"encoding/base64"
	"html/template"
)

// SofiaSansRegular and SofiaSansSemiBold are Sofia Sans (OFL, fonts/OFL.txt)
// with the Latin letters and figures of one width.
var (
	//go:embed fonts/SofiaSans-Regular.ttf
	SofiaSansRegular []byte
	//go:embed fonts/SofiaSans-SemiBold.ttf
	SofiaSansSemiBold []byte
)

// Mark is the logo without the name, in the color of the text around it.
const Mark template.HTML = `<svg class="mark" viewBox="0 0 32 32" fill="none" stroke="currentColor" stroke-width="4.5" aria-hidden="true">` +
	`<path d="M23.6 7.4A11.5 11.5 0 1 0 23.6 24.6"/><path d="M12.5 16H30"/></svg>`

// CSS is the start of the style of a page that stands alone: the letters,
// inside the page because it asks nothing of the network, and the colors of
// the day. Night adds the others. A page with a Content-Security-Policy needs
// font-src data:.
// #nosec G203 -- fonts and constants of this package, nothing from outside.
var CSS = template.CSS(`
  @font-face { font-family:"Sofia Sans"; font-weight:400; src:url(data:font/ttf;base64,` + b64(SofiaSansRegular) + `) format("truetype"); }
  @font-face { font-family:"Sofia Sans"; font-weight:600; src:url(data:font/ttf;base64,` + b64(SofiaSansSemiBold) + `) format("truetype"); }
  :root { --page:#eceeee; --panel:#fff; --ink:#1b2428; --muted:#545f64; --line:#cfd4d3; --field:#97a0a4;
          --primary:#0b5189; --on-primary:#fff; --alarm:#b51f16; --alarm-tint:#f8e9e8; }
  * { box-sizing:border-box; }
  body { margin:0; font:17px/1.45 "Sofia Sans","Segoe UI",system-ui,sans-serif; background:var(--page); color:var(--ink); }
  .mark { width:28px; height:28px; flex:none; }
  .brand { display:flex; align-items:center; gap:10px; font-size:21px; font-weight:600; line-height:1; }
`)

// Night is the dark theme of CSS, for who asks for it.
const Night template.CSS = `
  @media (prefers-color-scheme: dark) {
    :root { --page:#181d20; --panel:#22282b; --ink:#e6eaea; --muted:#a5afb2; --line:#3c4549; --field:#69757b;
            --primary:#57b1ea; --on-primary:#0a1a25; --alarm:#ff9d94; --alarm-tint:#3d2322; }
  }
`

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
