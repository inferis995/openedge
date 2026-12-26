package handlers

import (
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/brand"
)

// The sign-in and consent page.
//
// It is served from here rather than from the React app on purpose. This page
// is the one place a user is asked to grant a third party access to their
// plant, and it must not depend on a separate build being deployed, on routes
// the SPA might rename, or on a bundle loading at all. It is one self-contained
// document with no scripts and no external requests.
//
// Everything variable on it — the client's name above all, which whoever
// registered the client chose — goes through html/template, so a client called
// `<script>` renders as text.

type consentView struct {
	Request  *authzRequest
	Action   string
	Error    string
	Username string
	// Set once the password was accepted and only the second factor is left.
	MFAToken string
}

// Scopes describes, in plain words, what the client is asking for. The user is
// deciding, so the decision has to be legible without knowing what a scope is.
func (v consentView) Scopes() []string {
	var out []string
	for _, s := range strings.Fields(v.Request.Scope) {
		switch s {
		case ScopeRead:
			out = append(out, "Leggere la configurazione e i valori degli impianti")
		case ScopeWrite:
			out = append(out, "Scrivere: comandare i tag, creare gateway, tipi e sinottici")
		default:
			out = append(out, s)
		}
	}
	return out
}

// AsksWrite: the client asks for openedge:write, which the user may leave out.
func (v consentView) AsksWrite() bool {
	if v.Request == nil {
		return false
	}
	for _, s := range strings.Fields(v.Request.Scope) {
		if s == ScopeWrite {
			return true
		}
	}
	return false
}

// The look of the web interface, inside the page.
var brandFuncs = template.FuncMap{
	"brandCSS":   func() template.CSS { return brand.CSS },
	"brandNight": func() template.CSS { return brand.Night },
	"brandMark":  func() template.HTML { return brand.Mark },
}

var consentTmpl = template.Must(template.New("consent").Funcs(brandFuncs).Parse(`<!doctype html>
<html lang="it"><head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Autorizza {{.Request.ClientName}}, OpenEdge</title>
<style>
  :root { color-scheme: light dark; }
  {{brandCSS}}{{brandNight}}
  body { min-height:100vh; display:flex; align-items:center; justify-content:center; padding:24px; }
  main { width:100%; max-width:440px; background:var(--panel); border:1px solid var(--line); border-radius:6px; padding:28px; }
  .brand { padding-bottom:20px; margin-bottom:20px; border-bottom:1px solid var(--line); }
  h1 { font-size:26px; font-weight:600; line-height:1.2; margin:0; overflow-wrap:anywhere; }
  .sub { color:var(--muted); margin:4px 0 0; }
  ul { margin:20px 0; padding:0; list-style:none; border-top:1px solid var(--line); }
  li { padding:10px 0; border-bottom:1px solid var(--line); }
  label { display:block; font-weight:600; margin:16px 0 4px; }
  input[type=text], input[type=password] { width:100%; min-height:44px; padding:8px 12px; font:inherit;
          border:1px solid var(--field); border-radius:4px; background:transparent; color:inherit; }
  input:focus-visible, button:focus-visible { outline:2px solid var(--primary); outline-offset:2px; }
  label.opt { display:flex; gap:10px; align-items:flex-start; font-weight:400; margin-top:20px; }
  label.opt input { width:18px; height:18px; margin:3px 0 0; flex:none; accent-color:var(--primary); }
  .row { display:flex; gap:8px; margin-top:24px; }
  button { flex:1; min-height:44px; padding:8px 16px; border-radius:4px; font:inherit; font-weight:600; cursor:pointer;
           border:1px solid transparent; }
  .allow { background:var(--primary); color:var(--on-primary); }
  .deny { background:transparent; border-color:var(--field); color:inherit; }
  .err { background:var(--alarm-tint); color:var(--alarm); border:1px solid var(--alarm); padding:10px 12px;
         border-radius:4px; margin-top:20px; }
  .uri { font-size:14px; color:var(--muted); overflow-wrap:anywhere; margin:20px 0 0; }
</style>
</head><body>
<main>
  <div class="brand">{{brandMark}}OpenEdge</div>
  <h1>{{.Request.ClientName}}</h1>
  <p class="sub">chiede di accedere a OpenEdge per tuo conto.</p>

  {{if .Error}}<div class="err" role="alert">{{.Error}}</div>{{end}}

  <ul>{{range .Scopes}}<li>{{.}}</li>{{end}}</ul>

  <form method="post" action="{{.Action}}">
    <input type="hidden" name="client_id" value="{{.Request.ClientID}}">
    <input type="hidden" name="redirect_uri" value="{{.Request.RedirectURI}}">
    <input type="hidden" name="response_type" value="code">
    <input type="hidden" name="scope" value="{{.Request.Scope}}">
    <input type="hidden" name="state" value="{{.Request.State}}">
    <input type="hidden" name="code_challenge" value="{{.Request.Challenge}}">
    <input type="hidden" name="code_challenge_method" value="{{.Request.Method}}">
    <input type="hidden" name="resource" value="{{.Request.Resource}}">

    {{if .MFAToken}}
      <input type="hidden" name="mfa_token" value="{{.MFAToken}}">
      <label for="mfa_code">Codice di verifica</label>
      <input id="mfa_code" name="mfa_code" type="text" inputmode="numeric"
             autocomplete="one-time-code" autofocus required>
    {{else}}
      <label for="username">Utente</label>
      <input id="username" name="username" type="text" value="{{.Username}}"
             autocomplete="username" autofocus required>
      <label for="password">Password</label>
      <input id="password" name="password" type="password" autocomplete="current-password" required>
    {{end}}

    {{if .AsksWrite}}
      <label class="opt"><input type="checkbox" name="allow_write" value="1">
        Consenti anche la scrittura (senza spunta: solo lettura)</label>
    {{end}}

    <div class="row">
      <button class="deny" type="submit" name="action" value="deny">Annulla</button>
      <button class="allow" type="submit" name="action" value="allow">Autorizza</button>
    </div>
  </form>

  <p class="uri">Al termine verrai reindirizzato a<br>{{.Request.RedirectURI}}</p>
</main>
</body></html>`))

var authzErrorTmpl = template.Must(template.New("authzError").Funcs(brandFuncs).Parse(`<!doctype html>
<html lang="it"><head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Richiesta non valida, OpenEdge</title>
<style>
  :root { color-scheme: light dark; }
  {{brandCSS}}{{brandNight}}
  body { min-height:100vh; display:flex; align-items:center; justify-content:center; padding:24px; }
  main { width:100%; max-width:440px; background:var(--panel); border:1px solid var(--line); border-radius:6px; padding:28px; }
  .brand { padding-bottom:20px; margin-bottom:20px; border-bottom:1px solid var(--line); }
  h1 { font-size:26px; font-weight:600; line-height:1.2; margin:0; overflow-wrap:anywhere; }
  .sub { color:var(--muted); margin:4px 0 0; }
  p { margin:12px 0 0; }
</style>
</head><body>
<main>
  <div class="brand">{{brandMark}}OpenEdge</div>
  <h1>Non posso completare questa richiesta</h1>
  <p>{{.}}</p>
  <p class="sub">Non ti reindirizzo indietro: l'indirizzo di ritorno fa parte
     di ciò che non torna, e mandarti lì sarebbe il problema stesso.</p>
</main>
</body></html>`))

func renderConsent(c *gin.Context, view consentView) {
	// A page that asks for a password must not be cached or framed.
	c.Header("Cache-Control", "no-store")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; font-src data:; form-action "+consentFormAction(view))
	c.Status(http.StatusOK)
	c.Header("Content-Type", "text/html; charset=utf-8")
	if err := consentTmpl.Execute(c.Writer, view); err != nil {
		log.Printf("[OAUTH] render consent: %v", err)
	}
}

// Chromium applies form-action to the redirect after the post too: allow the
// origin of the (already validated) redirect URI alongside 'self'.
func consentFormAction(view consentView) string {
	if view.Request == nil {
		return "'self'"
	}
	u, err := url.Parse(view.Request.RedirectURI)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") ||
		strings.ContainsAny(u.Host, " ;'\"") {
		return "'self'"
	}
	return "'self' " + u.Scheme + "://" + u.Host
}

func renderAuthzError(c *gin.Context, message string) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Frame-Options", "DENY")
	c.Status(http.StatusBadRequest)
	c.Header("Content-Type", "text/html; charset=utf-8")
	if err := authzErrorTmpl.Execute(c.Writer, message); err != nil {
		log.Printf("[OAUTH] render error: %v", err)
	}
}
