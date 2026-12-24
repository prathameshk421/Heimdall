package auth

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
)

// pageHTML is the one page the gate shows: a sign-in link, a sign-out form or a message. It holds no script, and its
// style comes from /auth/assets/login.css, so the strict page policy holds.
const pageHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>Heimdall · Sign in</title>
<link rel="stylesheet" href="/auth/assets/login.css">
</head>
<body>
<main class="card shine">
<div class="brand">
<svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M2 3h20v3H2zM4 7.5h6V9H4zM14 7.5h6V9h-6zM5.25 9h3.5v9.5h-3.5zM15.25 9h3.5v9.5h-3.5zM2 19.5h20v2H2z"/></svg>
<h1>Heimdall</h1>
</div>
{{- if .Message}}
<p class="copy">{{.Message}}</p>
<p class="act"><a class="button" href="/auth/login">Back to sign in</a></p>
{{- else if .CSRF}}
<p class="copy">End your current operations board session.</p>
<form method="post" action="/auth/logout" class="act">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<button type="submit">Sign out</button>
</form>
{{- else}}
<p class="copy">The board shows the changes Heimdall checks. Sign in to read it.</p>
<p class="act"><a class="button" href="{{.Start}}">{{.Label}}</a></p>
{{- end}}
</main>
</body>
</html>
`

// loginCSS matches Heimdall's monochrome + cobalt atmosphere + shine-border card design (site/css/site.css).
const loginCSS = `:root{color-scheme:light;--page:#fff;--ink:#000;--text:#1f1f1f;--muted:#666;--line:#eaeaea;--card:rgba(250,250,250,.86);--grid:rgba(0,0,0,.045);--shine:rgba(0,0,0,.45);--btn:#000;--btn-text:#fff}
@media (prefers-color-scheme:dark){:root{color-scheme:dark;--page:#000;--ink:#ededed;--text:#c7c7c7;--muted:#8f8f8f;--line:rgba(255,255,255,.09);--card:rgba(12,12,12,.8);--grid:rgba(255,255,255,.045);--shine:rgba(255,255,255,.65);--btn:#ededed;--btn-text:#000}}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px;font:400 15px/1.6 "Mona Sans",ui-sans-serif,system-ui,sans-serif;background:var(--page);color:var(--text);-webkit-font-smoothing:antialiased}
body::before{content:"";position:fixed;inset:0;z-index:-1;pointer-events:none;background:radial-gradient(70% 420px at 50% 0,color-mix(in srgb,#3965fa 18%,transparent),transparent 72%),linear-gradient(var(--grid) 1px,transparent 1px),linear-gradient(90deg,var(--grid) 1px,transparent 1px);background-size:100% 100%,56px 56px,56px 56px}
main.card{position:relative;width:min(420px,100%);padding:32px;background:var(--card);border:1px solid var(--line);border-radius:16px;-webkit-backdrop-filter:blur(16px);backdrop-filter:blur(16px);overflow:hidden}
@property --a{syntax:"<angle>";initial-value:0deg;inherits:false}
.shine::after{content:"";position:absolute;inset:0;border-radius:inherit;padding:1px;pointer-events:none;background:conic-gradient(from var(--a),transparent 0deg,transparent 300deg,var(--shine) 340deg,transparent 360deg);-webkit-mask:linear-gradient(#000 0 0) content-box,linear-gradient(#000 0 0);-webkit-mask-composite:xor;mask:linear-gradient(#000 0 0) content-box exclude,linear-gradient(#000 0 0);animation:spin 8s linear infinite}
@keyframes spin{to{--a:360deg}}
.brand{display:flex;align-items:center;gap:12px;color:var(--ink);margin-bottom:16px}
.brand svg{width:22px;height:22px;flex:none}
h1{margin:0;font:620 14px/1 "Mona Sans",ui-sans-serif,system-ui,sans-serif;letter-spacing:.24em;text-transform:uppercase;color:var(--ink)}
.copy{margin:0 0 24px;color:var(--muted);font-size:15px}
.act{margin:0}
a.button,button{display:inline-flex;align-items:center;justify-content:center;height:42px;padding:0 20px;border:1px solid var(--btn);border-radius:8px;background:var(--btn);color:var(--btn-text);font:600 14px/1 inherit;text-decoration:none;cursor:pointer;transition:opacity .2s}
a.button:hover,button:hover{opacity:.86}
`

// pages renders the gate's page.
type pages struct {
	tmpl  *template.Template
	label string
}

// pageData is what one render shows. Exactly one of Message, CSRF and Start drives the page.
type pageData struct {
	Message string
	CSRF    string
	Start   string
	Label   string
}

func newPages(label string) (*pages, error) {
	t, err := template.New("auth").Parse(pageHTML)
	if err != nil {
		return nil, fmt.Errorf("auth page: %w", err)
	}
	return &pages{tmpl: t, label: label}, nil
}

func (p *pages) login(w http.ResponseWriter, r *http.Request, log *slog.Logger, start string) {
	p.render(w, r, log, http.StatusOK, pageData{Start: start, Label: p.label})
}

func (p *pages) logout(w http.ResponseWriter, r *http.Request, log *slog.Logger, csrf string) {
	p.render(w, r, log, http.StatusOK, pageData{CSRF: csrf})
}

func (p *pages) message(w http.ResponseWriter, r *http.Request, log *slog.Logger, status int, msg string) {
	p.render(w, r, log, status, pageData{Message: msg})
}

func (p *pages) style(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	// A failed write means the client has gone away; there is no one left to tell.
	_, _ = io.WriteString(w, loginCSS)
}

// render runs the template into a buffer first, so a template error never leaves half a page.
func (p *pages) render(w http.ResponseWriter, r *http.Request, log *slog.Logger, status int, d pageData) {
	var buf bytes.Buffer
	if err := p.tmpl.Execute(&buf, d); err != nil {
		log.ErrorContext(r.Context(), "auth page render failed", "error", err)
		http.Error(w, "page unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	// A failed write means the client has gone away; there is no one left to tell.
	_, _ = buf.WriteTo(w)
}
