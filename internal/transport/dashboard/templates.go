package dashboard

// listHTML is the list page. It holds no inline script and no inline style: assets come from /assets under strict CSP.
const listHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Heimdall · Operations board</title>
<link rel="stylesheet" href="/assets/dashboard.css">
</head>
<body>
<div class="hero-band">
<div class="hero-art" aria-hidden="true">
<img src="/assets/temple-hero.webp" alt="">
</div>
<nav class="top" aria-label="Heimdall navigation">
<div class="wrap">
<a class="brand" href="/">
<svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M2 3h20v3H2zM4 7.5h6V9H4zM14 7.5h6V9h-6zM5.25 9h3.5v9.5h-3.5zM15.25 9h3.5v9.5h-3.5zM2 19.5h20v2H2z"/></svg>
<b>Heimdall</b>
</a>
<div class="top-nav">
<a href="/" class="nav-active">Changes</a>
{{- if .SignOut}}
<a href="{{.SignOut}}">Sign out</a>
{{- end}}
<button class="theme-btn" type="button" id="themeBtn" aria-label="Toggle color theme">
<svg class="moon" viewBox="0 0 24 24" aria-hidden="true"><path d="M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5z" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"/></svg>
<svg class="sun" viewBox="0 0 24 24" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><circle cx="12" cy="12" r="4"/><path d="M12 2.5v2M12 19.5v2M4.6 4.6l1.4 1.4M18 18l1.4 1.4M2.5 12h2M19.5 12h2M4.6 19.4L6 18M18 6l1.4-1.4"/></g></svg>
</button>
</div>
</div>
</nav>

<header class="page-head">
<div class="wrap">
<div class="head-row">
<div>
<p class="eyebrow">Operations board · Event log</p>
<h1>Heimdall changes</h1>
<p class="note">Read only. Projected deterministically from the hash-chained event log of each change.</p>
</div>
</div>
<ul class="telemetry" aria-label="Summary">
<li><span class="k">Tracked</span><span class="v num">{{.Stats.Total}}</span><span class="sub">Active changes in log</span></li>
<li><span class="k">Gate blocked</span><span class="v num v-bad">{{.Stats.Blocked}}</span><span class="sub">Proven blockers open</span></li>
<li><span class="k">Gate green</span><span class="v num v-ok">{{.Stats.Ready}}</span><span class="sub">Cleared to merge</span></li>
<li><span class="k">Open findings</span><span class="v num">{{.Stats.OpenFindings}}</span><span class="sub">Awaiting proof or ruling</span></li>
</ul>
</div>
</header>
</div>

<div class="workspace">
<main class="wrap">
<div class="toolbar">
<div class="tabs" role="group" aria-label="Filter changes by gate">
<button type="button" class="tab" data-filter="all" aria-pressed="true">All</button>
<button type="button" class="tab" data-filter="blocked" aria-pressed="false"><span class="tab-dot bad" aria-hidden="true"></span>Blocked</button>
<button type="button" class="tab" data-filter="active" aria-pressed="false"><span class="tab-dot active" aria-hidden="true"></span>In flight</button>
<button type="button" class="tab" data-filter="green" aria-pressed="false"><span class="tab-dot ok" aria-hidden="true"></span>Green</button>
</div>
<label class="search-box" aria-label="Filter changes">
<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="7" fill="none" stroke="currentColor" stroke-width="1.8"/><path d="M20 20l-3.6-3.6" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/></svg>
<input type="search" id="changeSearch" placeholder="Filter ticket, state, gate..." autocomplete="off">
<span class="search-kbd" aria-hidden="true">/</span>
</label>
</div>

<section class="card shine">
<div class="card-head">
<h2>Change ledger</h2>
<span class="card-meta mono" id="rowCount">{{.Stats.Total}} total</span>
</div>
<div class="card-body flush">
{{- if .Rows}}
<div class="scroll">
<table>
<thead>
<tr><th scope="col">Change</th><th scope="col">Stage</th><th scope="col">Merge gate</th><th scope="col">Open findings</th><th scope="col">Version</th><th scope="col" aria-label="Open"></th></tr>
</thead>
<tbody id="changeRows">
{{- range .Rows}}
<tr data-gate="{{.Gate}}" data-state="{{.State}}" data-search="{{.Ticket}} {{.State}} {{.Gate}}">
<td><a class="ticket-link" href="/changes/{{.ID}}">{{.Ticket}}</a></td>
<td><span class="stage-chip" data-status="{{.State}}">{{.State}}</span></td>
<td><span class="verdict-chip" data-status="{{.Gate}}"><span class="mark" aria-hidden="true">{{if eq .Gate "blocked"}}✕{{else if eq .Gate "green"}}✓{{else}}◔{{end}}</span>{{.Gate}}</span></td>
<td><span class="findings-count num" data-nonzero="{{gt .OpenFindings 0}}">{{.OpenFindings}}</span></td>
<td class="mono num">v{{.Version}}</td>
<td><a class="row-arrow" href="/changes/{{.ID}}" aria-label="Inspect {{.Ticket}}">→</a></td>
</tr>
{{- end}}
</tbody>
</table>
</div>
<p class="empty" id="noMatches" hidden>No changes match the current filter.</p>
{{- else}}
<p class="empty">No changes in the log yet.</p>
{{- end}}
</div>
</section>
</main>
</div>
<script src="/assets/dashboard.js" defer></script>
</body>
</html>
`

// reportHTML is the review report page. It holds no data: the script reads report.json next to this page and shows every
// value as text.
const reportHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Review report · Heimdall</title>
<link rel="stylesheet" href="/assets/report.css">
</head>
<body>
<div id="report"><p class="report-loading">Loading the report.</p></div>
<script type="module" src="/assets/report.js"></script>
</body>
</html>
`

// detailHTML is the change page. The live part reads /sse/changes/{id} and adds rows; the script is in /assets.
const detailHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.D.Ticket}} · Heimdall</title>
<link rel="stylesheet" href="/assets/dashboard.css">
</head>
<body>
<div class="hero-band">
<div class="hero-art" aria-hidden="true">
<img src="/assets/temple-hero.webp" alt="">
</div>
<nav class="top" aria-label="Heimdall navigation">
<div class="wrap">
<a class="brand" href="/">
<svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M2 3h20v3H2zM4 7.5h6V9H4zM14 7.5h6V9h-6zM5.25 9h3.5v9.5h-3.5zM15.25 9h3.5v9.5h-3.5zM2 19.5h20v2H2z"/></svg>
<b>Heimdall</b>
</a>
<div class="top-nav">
<a href="/">All changes</a>
<a href="/changes/{{.D.ID}}/report">Review report</a>
{{- if .SignOut}}
<a href="{{.SignOut}}">Sign out</a>
{{- end}}
<button class="theme-btn" type="button" id="themeBtn" aria-label="Toggle color theme">
<svg class="moon" viewBox="0 0 24 24" aria-hidden="true"><path d="M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5z" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"/></svg>
<svg class="sun" viewBox="0 0 24 24" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><circle cx="12" cy="12" r="4"/><path d="M12 2.5v2M12 19.5v2M4.6 4.6l1.4 1.4M18 18l1.4 1.4M2.5 12h2M19.5 12h2M4.6 19.4L6 18M18 6l1.4-1.4"/></g></svg>
</button>
</div>
</div>
</nav>

<header class="page-head">
<div class="wrap">
<div class="head-row">
<div>
<p class="eyebrow">{{.D.Repo}}</p>
<h1>{{.D.Ticket}}</h1>
</div>
<a class="hero-btn" href="/changes/{{.D.ID}}/report">Review report →</a>
</div>
<dl class="facts">
<div class="fact"><dt>Repository</dt><dd class="mono">{{.D.Repo}}</dd></div>
<div class="fact"><dt>State</dt><dd id="state">{{.D.State}}</dd></div>
<div class="fact"><dt>Gate</dt><dd><span class="verdict-chip" id="gate" data-status="{{.D.Gate.Status}}">{{.D.Gate.Status}}</span></dd></div>
<div class="fact"><dt>Version</dt><dd class="mono num" id="version">{{.D.Version}}</dd></div>
<div class="fact"><dt>Last event</dt><dd class="mono">{{.Updated}}</dd></div>
</dl>
{{- if .D.Problem}}
<p class="problem">The log does not replay in the state machine: {{.D.Problem}}</p>
{{- end}}
</div>
</header>
</div>

<div class="workspace">
<main class="wrap">
<p id="live" class="live" data-stream="{{.Stream}}" data-after="{{.D.Version}}"><span class="dot-live" aria-hidden="true"></span><span id="live-status">Live updates: connecting</span></p>

<div class="grid-2">
<section class="card shine">
<div class="card-head">
<h2>Gate and blockers</h2>
{{- if .D.Gate.SHA}}
<span class="pill mono">{{.D.Gate.SHA}}</span>
{{- end}}
</div>
<div class="card-body">
{{- if .D.Blockers}}
<ul class="list-clean blockers">
{{- range .D.Blockers}}
<li>{{.}}</li>
{{- end}}
</ul>
{{- else}}
<p class="note">No blockers in the latest gate.</p>
{{- end}}
{{- if .D.Gate.SHA}}
<p class="note">Head commit: {{.D.Gate.SHA}}</p>
{{- end}}
</div>
</section>

<section class="card">
<div class="card-head">
<h2>Reviewers</h2>
</div>
<div class="card-body flush">
{{- if .D.Reviewers}}
<div class="scroll">
<table>
<thead><tr><th scope="col">Reviewer</th><th scope="col">Status</th></tr></thead>
<tbody>
{{- range .D.Reviewers}}
<tr><td>{{.Name}}</td><td><span class="stage-chip" data-status="{{.Status}}">{{.Status}}</span></td></tr>
{{- end}}
</tbody>
</table>
</div>
{{- else}}
<p class="empty">No reviewers picked yet.</p>
{{- end}}
</div>
</section>
</div>

<section class="card">
<div class="card-head">
<h2>Findings</h2>
</div>
<div class="card-body flush">
{{- if .D.Findings}}
<div class="scroll">
<table>
<thead><tr><th scope="col">Finding</th><th scope="col">Tier</th><th scope="col">State</th><th scope="col">By</th></tr></thead>
<tbody>
{{- range .D.Findings}}
<tr>
<td class="mono">{{.Ref}}</td>
<td><span class="verdict-chip" data-status="{{.Tier}}">{{.Tier}}</span></td>
<td><span class="stage-chip" data-status="{{.State}}">{{.State}}</span></td>
<td>{{.By}}</td>
</tr>
{{- end}}
</tbody>
</table>
</div>
{{- else}}
<p class="empty">No findings.</p>
{{- end}}
</div>
</section>

<section class="card">
<div class="card-head">
<h2>Open questions</h2>
</div>
<div class="card-body">
{{- if .Asks}}
<ul class="list-clean">
{{- range .Asks}}
<li>{{.ID}} asked {{.Since}}</li>
{{- end}}
</ul>
{{- else}}
<p class="note">No open questions.</p>
{{- end}}
</div>
</section>

<section class="card">
<div class="card-head">
<h2>Timeline</h2>
</div>
<div class="card-body flush">
<div class="scroll">
<table>
<thead><tr><th scope="col">Version</th><th scope="col">At</th><th scope="col">Event</th><th scope="col">Actor</th><th scope="col">Note</th></tr></thead>
<tbody id="timeline">
{{- range .Timeline}}
<tr data-version="{{.Version}}"><td class="mono num">{{.Version}}</td><td class="mono">{{.At}}</td><td class="mono">{{.Type}}</td><td>{{.Actor}}</td><td>{{.Note}}</td></tr>
{{- end}}
</tbody>
</table>
</div>
</div>
</section>
</main>
</div>
<script src="/assets/dashboard.js" defer></script>
</body>
</html>
`
