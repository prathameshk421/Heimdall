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

// loginCSS matches Heimdall's luminous cobalt-sky light theme (site/css/site.css).
const loginCSS = `:root{color-scheme:light;--cobalt:#3965fa;--ink:#06123b;--muted:#52607a;--card:rgba(255,255,255,.94);--line:rgba(255,255,255,.7)}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px;font:400 15px/1.6 "Mona Sans",ui-sans-serif,system-ui,sans-serif;background:linear-gradient(125deg,#2148db 0%,#3965fa 50%,#6a8fff 100%);color:var(--ink);-webkit-font-smoothing:antialiased}
body::before{content:"";position:fixed;inset:0;z-index:-1;pointer-events:none;background:radial-gradient(60% 70% at 85% 15%,rgba(255,255,255,.26),transparent 65%),linear-gradient(rgba(255,255,255,.07) 1px,transparent 1px),linear-gradient(90deg,rgba(255,255,255,.07) 1px,transparent 1px);background-size:100% 100%,56px 56px,56px 56px}
main.card{position:relative;width:min(420px,100%);padding:36px;background:var(--card);border:1px solid var(--line);border-radius:18px;box-shadow:0 1px 0 rgba(255,255,255,.9) inset,0 28px 64px -24px rgba(6,18,59,.55);-webkit-backdrop-filter:blur(20px);backdrop-filter:blur(20px)}
.brand{display:flex;align-items:center;gap:12px;color:var(--ink);margin-bottom:16px}
.brand svg{width:22px;height:22px;color:var(--cobalt);flex:none}
h1{margin:0;font:640 14px/1 "Mona Sans",ui-sans-serif,system-ui,sans-serif;letter-spacing:.24em;text-transform:uppercase;color:var(--ink)}
.copy{margin:0 0 24px;color:var(--muted);font-size:15px}
.act{margin:0}
a.button,button{display:inline-flex;align-items:center;justify-content:center;height:44px;padding:0 22px;border:1px solid var(--cobalt);border-radius:10px;background:var(--cobalt);color:#fff;font:600 14px/1 inherit;text-decoration:none;cursor:pointer;box-shadow:0 10px 24px -10px rgba(57,101,250,.7);transition:background-color .18s,transform .18s}
a.button:hover,button:hover{background:#2752e8;transform:translateY(-1px)}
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
