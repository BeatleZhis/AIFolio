package web

// Templates are kept here, next to the handlers, so the binary stays a single
// static file. Every page shares one layout; nothing is loaded from outside.
// Every string the reader sees goes through the message table (i18n.go): the
// templates name keys, and the page carries the language.
const style = `
:root{color-scheme:light dark;--fg:#1b1f24;--bg:#f6f7f9;--card:#fff;--muted:#667085;--line:#e4e7ec;--accent:#2f6fed;--ok:#12805c;--warn:#b54708;--bad:#b42318}
@media (prefers-color-scheme:dark){:root{--fg:#e6e8eb;--bg:#111418;--card:#1a1f26;--muted:#98a2b3;--line:#2a313b;--accent:#7aa2f7}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
header{display:flex;align-items:center;gap:1rem;padding:.8rem 1.2rem;border-bottom:1px solid var(--line);background:var(--card)}
.brand{font-weight:700;text-decoration:none;color:var(--fg);font-size:1.1rem;display:inline-flex;align-items:center;gap:.45rem}.brand-mark{display:block;width:22px;height:22px}.version{color:var(--muted);font-size:.8rem}.right{margin-left:auto;display:flex;align-items:center;gap:.9rem}.who{color:var(--muted)}.lang-switch{display:inline-flex;gap:.3rem;font-size:.85rem}.lang-switch [aria-current]{color:var(--fg);font-weight:600;text-decoration:none}
main{max-width:960px;margin:1.5rem auto;padding:0 1rem}h1{font-size:1.35rem;margin:0 0 1rem}
.card{background:var(--card);border:1px solid var(--line);border-radius:10px;padding:1rem 1.2rem;margin-bottom:1rem}
table{width:100%;border-collapse:collapse}th,td{text-align:left;padding:.5rem .4rem;border-bottom:1px solid var(--line);vertical-align:top}
th{color:var(--muted);font-weight:500}a{color:var(--accent)}
button,.btn{font:inherit;line-height:1.25;display:inline-flex;align-items:center;justify-content:center;gap:.35rem;min-height:2.1rem;padding:.35rem .9rem;border:1px solid transparent;border-radius:6px;background:var(--accent);color:#fff;text-decoration:none;cursor:pointer;vertical-align:middle;white-space:nowrap}
button:hover,.btn:hover{filter:brightness(1.08)}
button:focus-visible,.btn:focus-visible,a:focus-visible,input:focus-visible,select:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
button.secondary,.btn.secondary{background:transparent;color:var(--accent);border-color:var(--accent)}
button.danger,.btn.danger{background:transparent;color:var(--bad);border-color:var(--bad)}
button.secondary:hover,button.danger:hover,.btn.secondary:hover,.btn.danger:hover,a.btn:hover{filter:none;background:color-mix(in srgb,currentColor 10%,transparent)}
input,select{font:inherit;padding:.4rem .6rem;border:1px solid var(--line);border-radius:6px;background:var(--bg);color:var(--fg);max-width:100%}
label{display:block;margin:.6rem 0 .25rem;color:var(--muted)}.row{display:flex;gap:.8rem;align-items:end;flex-wrap:wrap}.row>*{flex:1 1 12rem}
.filters{display:flex;gap:.8rem;align-items:end;flex-wrap:wrap}.filters>div{flex:1 1 8.5rem}.filters .filter-actions{flex:0 0 auto;display:flex;gap:.5rem;align-items:center}.filters input,.filters select{width:100%}.list-summary{margin:0 0 .5rem}
.badge{display:inline-block;padding:.1rem .55rem;border-radius:999px;font-size:.8rem;border:1px solid var(--line)}
.badge.succeeded{color:var(--ok);border-color:var(--ok)}.badge.failed,.badge.cancelled{color:var(--bad);border-color:var(--bad)}
.badge.queued,.badge.running,.badge.staging{color:var(--warn);border-color:var(--warn)}
.badge.pruned{color:var(--muted)}
code{background:var(--bg);padding:.1rem .35rem;border-radius:4px;word-break:break-all}
.token{font:1rem ui-monospace,SFMono-Regular,Menlo,monospace;background:var(--bg);border:1px dashed var(--accent);padding:.7rem;border-radius:8px;word-break:break-all}
.muted{color:var(--muted)}.inline{display:inline}.right{margin-left:auto}.notice{border-left:3px solid var(--warn);padding:.4rem .8rem;background:var(--card)}
form.inline{display:inline}nav.tabs a{margin-right:1rem}
.login{max-width:26rem}.login input{width:100%}.login p:last-child{margin-bottom:0}
.page-head{display:flex;align-items:center;gap:1rem;flex-wrap:wrap;margin:0 0 1rem}.page-head h1{margin:0;min-width:0}
.actions{display:flex;align-items:center;gap:.6rem;flex-wrap:wrap;margin-left:auto}
.copy{display:flex;align-items:center;gap:.6rem;flex-wrap:wrap}.copy input{flex:1 1 16rem;min-width:0;font:.9rem ui-monospace,SFMono-Regular,Menlo,monospace;color:var(--fg);cursor:text}
`

const layout = `{{define "base"}}<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="theme-color" content="#1d4ed8"><link rel="icon" type="image/svg+xml" href="/favicon.svg"><link rel="icon" href="/favicon.ico" sizes="any"><link rel="apple-touch-icon" href="/apple-touch-icon.png"><title>{{.Title}} · AIFolio</title><style>{{template "css" .}}</style></head>
<body><header><a class="brand" href="/dashboard"><img class="brand-mark" src="/favicon.svg" alt="" width="22" height="22">AIFolio</a>{{if .Version}}<span class="version" title="{{t .Lang "nav.version"}}">{{.Version}}</span>{{end}}<div class="right"><nav class="lang-switch" aria-label="{{t .Lang "lang.aria"}}"><a href="/lang?l=ru" hreflang="ru"{{if eq .Lang "ru"}} aria-current="true"{{end}}>Русский</a><span aria-hidden="true">·</span><a href="/lang?l=en" hreflang="en"{{if eq .Lang "en"}} aria-current="true"{{end}}>English</a></nav>{{if .User}}<span class="who">{{.User.Email}}</span><form class="inline" method="post" action="/logout"><input type="hidden" name="_csrf" value="{{.CSRF}}"><button class="secondary">{{t .Lang "nav.logout"}}</button></form>{{end}}</div></header>
<main>{{template "content" .}}</main></body></html>{{end}}`

const loginTmpl = `{{define "content"}}<h1>{{t .Lang "login.title"}}</h1>
{{if .Flash}}<div class="card notice" role="alert">{{.Flash}}</div>{{end}}
{{if .User}}<div class="card"><p>{{printf (t .Lang "login.signed_in_as") .User.Email}}</p><p><a class="btn" href="/dashboard">{{t .Lang "login.to_artifacts"}}</a></p></div>{{else}}
{{if .Form}}<div class="card login"><form method="post" action="{{.Form.Action}}">
{{range .Form.Fields}}<label for="{{.Name}}">{{.Label}}</label><input id="{{.Name}}" name="{{.Name}}" type="{{.Type}}" autocomplete="{{.Autocomplete}}" required{{if .Autofocus}} autofocus{{end}}>
{{end}}<input type="hidden" name="next" value="{{.Next}}"><input type="hidden" name="_csrf" value="{{.CSRF}}">
<p><button>{{.Form.Button}}</button></p></form>
{{if .OtherForms}}<p class="muted switch">{{range $i, $o := .OtherForms}}{{if $i}} · {{end}}<a href="{{$o.URL}}">{{$o.Label}}</a>{{end}}</p>{{end}}</div>{{end}}
{{if or .Providers .DevLogin}}<div class="card login">{{if .Form}}<p class="muted">{{t .Lang "login.or_org"}}</p>{{else}}<p>{{t .Lang "login.org_only"}}</p>{{end}}
{{range .Providers}}<p><a class="btn{{if $.Form}} secondary{{end}}" href="/login/{{.}}">{{printf (t $.Lang "login.sign_in_with") (label .)}}</a></p>{{end}}
{{if .DevLogin}}<p><a class="btn secondary" href="/login/dev">{{t .Lang "login.dev"}}</a></p>{{end}}</div>{{end}}
{{if and (not .Form) (not .Providers) (not .DevLogin)}}<div class="card login"><p>{{t .Lang "login.disabled.title"}}</p><p class="muted">{{t .Lang "login.disabled.agents"}} <code>aifolio token create --email &lt;email&gt; --label &lt;name&gt;</code> {{t .Lang "login.disabled.welcome"}}<code>AUTH_LOGIN_PROVIDERS=password</code>{{t .Lang "login.disabled.rest"}}<code>aifolio user set-password</code>{{t .Lang "login.disabled.tail"}}</p></div>{{end}}{{end}}{{end}}`

const listTmpl = `{{define "content"}}<h1>{{t .Lang "list.title"}}</h1>
{{if .Flash}}<div class="card notice">{{.Flash}}</div>{{end}}
<div class="card"><form class="filters" method="get" action="/dashboard">
<div><label for="f-q">{{t .Lang "list.q.label"}}</label><input id="f-q" name="q" type="search" value="{{.List.Query}}" placeholder="{{t .Lang "list.q.placeholder"}}"></div>
<div><label for="f-state">{{t .Lang "list.state"}}</label><select id="f-state" name="state"><option value="active"{{if eq .List.State "active"}} selected{{end}}>{{t .Lang "list.state.active"}}</option><option value="closed"{{if eq .List.State "closed"}} selected{{end}}>{{t .Lang "list.state.closed"}}</option><option value="all"{{if eq .List.State "all"}} selected{{end}}>{{t .Lang "list.state.all"}}</option></select></div>
<div><label for="f-format">{{t .Lang "list.format"}}</label><select id="f-format" name="format"><option value="">{{t .Lang "list.any_m"}}</option><option value="markdown"{{if eq .List.Format "markdown"}} selected{{end}}>Markdown</option><option value="html"{{if eq .List.Format "html"}} selected{{end}}>HTML</option><option value="qmd"{{if eq .List.Format "qmd"}} selected{{end}}>Quarto</option></select></div>
<div><label for="f-pub">{{t .Lang "list.published"}}</label><select id="f-pub" name="published"><option value="">{{t .Lang "list.any_f"}}</option><option value="yes"{{if eq .List.Published "yes"}} selected{{end}}>{{t .Lang "list.pub.yes"}}</option><option value="no"{{if eq .List.Published "no"}} selected{{end}}>{{t .Lang "list.pub.no"}}</option></select></div>
<div><label for="f-sort">{{t .Lang "list.sort"}}</label><select id="f-sort" name="sort"><option value="updated"{{if eq .List.Sort "updated"}} selected{{end}}>{{t .Lang "list.sort.updated"}}</option><option value="title"{{if eq .List.Sort "title"}} selected{{end}}>{{t .Lang "list.sort.title"}}</option></select></div>
<div><label for="f-dir">{{t .Lang "list.dir"}}</label><select id="f-dir" name="dir"><option value="desc"{{if eq .List.Dir "desc"}} selected{{end}}>{{t .Lang "list.dir.desc"}}</option><option value="asc"{{if eq .List.Dir "asc"}} selected{{end}}>{{t .Lang "list.dir.asc"}}</option></select></div>
<div class="filter-actions"><button>{{t .Lang "list.show"}}</button>{{if .List.Reset}}<a class="btn secondary" href="/dashboard">{{t .Lang "list.reset"}}</a>{{end}}</div>
</form></div>
<div class="card">{{if .List.Matched}}<p class="muted list-summary">{{t .Lang "list.found"}} {{.List.Matched}}{{if .List.Truncated}}{{t .Lang "list.first"}} {{.List.Shown}}{{end}}.{{if and .List.Closed (ne .List.State "closed")}} {{t .Lang "list.closed_count"}} {{.List.Closed}}.{{end}}</p>{{end}}<table><tr><th>{{t .Lang "th.title"}}</th><th>{{t .Lang "th.format"}}</th><th>{{t .Lang "th.build"}}</th><th>{{t .Lang "th.updated"}}</th><th></th></tr>
{{range .Artifacts}}<tr><td><a href="/dashboard/artifacts/{{.ArtifactID}}">{{.Title}}</a></td><td>{{.Format}}</td>
<td><span class="badge {{if .LatestBuild}}{{.LatestBuild.Status}}{{else}}{{if .Published}}succeeded{{else}}queued{{end}}{{end}}">{{if .LatestBuild}}{{.LatestBuild.Status}}{{else if .Published}}succeeded{{else}}—{{end}}</span></td>
<td class="muted">{{.UpdatedAt}}</td><td>{{if .Published}}<a class="btn secondary" href="{{.URL}}" target="_blank" rel="noopener">{{t $.Lang "list.open"}}</a>{{else if .Deleted}}<a class="muted" href="/dashboard/artifacts/{{.ArtifactID}}">{{t $.Lang "list.closed_badge"}}</a>{{end}}</td></tr>{{end}}
{{if not .Artifacts}}<tr><td colspan="5" class="muted">{{if .List.Filtered}}{{if eq .List.State "closed"}}{{t .Lang "list.no_closed"}}{{else}}{{t .Lang "list.no_match"}}{{end}} <a href="/dashboard">{{t .Lang "list.reset"}}</a>{{else if .List.Closed}}{{t .Lang "list.no_active"}} {{.List.Closed}} — <a href="/dashboard?state=closed">{{t .Lang "list.show_closed"}}</a>.{{else}}{{t .Lang "list.empty"}} <code>publish_artifact</code>.{{end}}</td></tr>{{end}}</table></div>
<p class="muted">{{t .Lang "list.publish_hint"}} <code>POST {{.BaseURL}}/mcp</code> {{t .Lang "list.with_header"}} <code>Authorization: Bearer &lt;token&gt;</code>. {{t .Lang "list.tokens_on"}} <a href="/dashboard/connections">{{t .Lang "nav.connections"}}</a>; {{t .Lang "list.audit_hint"}} <a href="/dashboard/audit">{{t .Lang "nav.audit"}}</a>.</p>{{end}}`

const detailTmpl = `{{define "content"}}<div class="page-head"><h1>{{.Artifact.Title}}</h1><div class="actions">{{if .Artifact.Published}}<a class="btn" href="{{.Artifact.URL}}" target="_blank" rel="noopener">{{t .Lang "art.open"}}</a>{{end}}{{if .Deleted}}<form class="inline" method="post" action="/dashboard/artifacts/{{.Artifact.ArtifactID}}/restore"><input type="hidden" name="_csrf" value="{{.CSRF}}"><input type="hidden" name="version" value="{{.Artifact.Version}}"><button class="secondary">{{t .Lang "art.restore"}}</button></form>{{else}}<form class="inline" method="post" action="/dashboard/artifacts/{{.Artifact.ArtifactID}}/delete" data-confirm="{{printf (t .Lang "art.delete.confirm") .RetainDays}}"><input type="hidden" name="_csrf" value="{{.CSRF}}"><input type="hidden" name="version" value="{{.Artifact.Version}}"><button class="danger">{{t .Lang "art.delete"}}</button></form>{{end}}</div></div>
{{if .Flash}}<div class="card notice">{{.Flash}}</div>{{end}}
<div class="card"><p><span class="badge {{if .Artifact.Published}}succeeded{{end}}">{{if .Artifact.Published}}{{t .Lang "art.published"}}{{else if .Deleted}}{{t .Lang "art.link_closed"}}{{else}}{{t .Lang "art.unpublished"}}{{end}}</span> <span class="badge">{{.Artifact.Format}}</span> <span class="muted">{{t .Lang "art.version"}} {{.Artifact.Version}}</span></p>
{{if .Artifact.Published}}<p class="muted">{{t .Lang "art.link_hint"}}</p><div class="copy"><input id="public-url" type="text" readonly value="{{.Artifact.URL}}" aria-label="{{t .Lang "art.link_aria"}}" data-select-all><button type="button" class="secondary" data-copy="public-url" data-copied="{{t .Lang "art.copied"}}">{{t .Lang "art.copy"}}</button></div>{{else if .Deleted}}<p class="muted">{{printf (t .Lang "art.closed_hint") .RetainDays}}</p>{{else}}<p class="muted">{{t .Lang "art.link_pending"}}</p>{{end}}</div>
<div class="card"><h2>{{t .Lang "art.revisions"}}</h2><table><tr><th>{{t .Lang "th.build"}}</th><th>{{t .Lang "th.status"}}</th><th>{{t .Lang "th.created"}}</th><th>{{t .Lang "th.reason"}}</th><th></th></tr>
{{range .Revisions}}<tr><td><code>{{short .BuildID}}</code></td><td><span class="badge {{.Status}}">{{.Status}}</span>{{if .Published}} <span class="muted">· published</span>{{end}}</td><td class="muted">{{.CreatedAt}}</td><td class="muted">{{.Error}}</td>
<td>{{if and (eq .Status "succeeded") (not .Published)}}<form method="post" action="/dashboard/artifacts/{{$.Artifact.ArtifactID}}/rollback"><input type="hidden" name="_csrf" value="{{$.CSRF}}"><input type="hidden" name="version" value="{{$.Artifact.Version}}"><input type="hidden" name="build_id" value="{{.BuildID}}"><button class="secondary">{{t $.Lang "art.rollback"}}</button></form>{{end}}</td></tr>{{else}}<tr><td colspan="5" class="muted">{{t .Lang "art.no_revisions"}}</td></tr>{{end}}</table></div>
<p><a href="/dashboard">{{t .Lang "nav.back"}}</a></p>{{end}}`

const connectionsTmpl = `{{define "content"}}<h1>{{t .Lang "nav.connections.title"}}</h1>
{{if .Flash}}<div class="card notice">{{.Flash}}</div>{{end}}
<div class="card"><h2>{{t .Lang "conn.new"}}</h2><p class="muted">{{t .Lang "conn.hint"}} <code>Authorization: Bearer</code>{{t .Lang "conn.hint2"}}</p>
<form method="post" action="/dashboard/connections"><div class="row"><div><label for="label">{{t .Lang "conn.label"}}</label><input id="label" name="label" required maxlength="100" placeholder="claude-code"></div>
<div><label for="ttl">{{t .Lang "conn.ttl"}}</label><select id="ttl" name="ttl"><option value="2160h">{{t .Lang "conn.ttl.90"}}</option><option value="720h">{{t .Lang "conn.ttl.30"}}</option><option value="4320h">{{t .Lang "conn.ttl.180"}}</option><option value="8760h">{{t .Lang "conn.ttl.365"}}</option></select></div>
<div><button>{{t .Lang "conn.create"}}</button></div></div><input type="hidden" name="_csrf" value="{{.CSRF}}"></form></div>
<div class="card"><table><tr><th>{{t .Lang "th.name"}}</th><th>{{t .Lang "th.type"}}</th><th>{{t .Lang "th.created"}}</th><th>{{t .Lang "th.expires"}}</th><th>{{t .Lang "th.last_used"}}</th><th></th></tr>
{{range .Connections}}<tr><td>{{.Label}}</td><td>{{if eq .Kind "pat"}}{{t $.Lang "conn.kind.pat"}}{{else if eq .Kind "system"}}{{t $.Lang "conn.kind.system"}}{{else}}OAuth{{end}}</td><td class="muted">{{.CreatedAt}}</td><td class="muted">{{.ExpiresAt}}</td><td class="muted">{{.LastUsedAt}}</td>
<td>{{if ne .Kind "system"}}<form method="post" action="/dashboard/connections/{{.ID}}/revoke"><input type="hidden" name="_csrf" value="{{$.CSRF}}"><button class="secondary">{{t $.Lang "conn.revoke"}}</button></form>{{else}}<span class="muted">—</span>{{end}}</td></tr>
{{else}}<tr><td colspan="6" class="muted">{{t .Lang "conn.none"}}</td></tr>{{end}}</table></div><p><a href="/dashboard">{{t .Lang "nav.artifacts"}}</a> · <a href="/dashboard/audit">{{t .Lang "nav.audit"}}</a></p>{{end}}`

const createdTmpl = `{{define "content"}}<h1>{{t .Lang "created.title"}}</h1><div class="card"><p>{{t .Lang "created.copy"}}</p>
<p class="token">{{.Token}}</p><p class="muted">{{printf (t .Lang "created.conn") .Label .ExpiresAt}}</p>
<p>{{t .Lang "created.mcp"}} <code>{{.BaseURL}}/mcp</code>{{t .Lang "created.mcp2"}} <code>Authorization: Bearer</code>{{t .Lang "created.mcp3"}}</p>
<p><a class="btn" href="/dashboard/connections">{{t .Lang "created.done"}}</a></p></div>{{end}}`

const auditTmpl = `{{define "content"}}<h1>{{t .Lang "nav.audit.title"}}</h1>
<div class="card"><form class="filters" method="get" action="/dashboard/audit">
<div><label for="f-action">{{t .Lang "audit.action"}}</label><select id="f-action" name="action"><option value="">{{t .Lang "audit.all"}}</option>{{range .Audit.Options}}<option value="{{.Value}}"{{if eq $.Audit.Action .Value}} selected{{end}}>{{.Label}}</option>{{end}}</select></div>
<div class="filter-actions"><button>{{t .Lang "list.show"}}</button>{{if .Audit.Filtered}}<a class="btn secondary" href="/dashboard/audit">{{t .Lang "list.reset"}}</a>{{end}}</div>
</form>
<p class="muted">{{printf (t .Lang "audit.intro") .Audit.RetainDays}}</p></div>
<div class="card">{{if .Audit.Matched}}<p class="muted list-summary">{{t .Lang "list.found"}} {{.Audit.Matched}}{{if .Audit.Truncated}}{{t .Lang "list.first"}} {{.Audit.Shown}}{{end}}.</p>{{end}}<table><tr><th>{{t .Lang "audit.th.time"}}</th><th>{{t .Lang "audit.action"}}</th><th>{{t .Lang "audit.th.object"}}</th><th>{{t .Lang "audit.th.via"}}</th><th>{{t .Lang "audit.th.detail"}}</th></tr>
{{range .Audit.Entries}}<tr><td class="muted">{{.At}}</td><td>{{.Action}}</td><td>{{if .TargetID}}{{if .TargetURL}}<a href="{{.TargetURL}}"><code>{{short .TargetID}}</code></a>{{else}}<code>{{short .TargetID}}</code>{{end}}{{else}}<span class="muted">—</span>{{end}}</td><td class="muted">{{.Via}}</td><td class="muted">{{.Detail}}</td></tr>
{{else}}<tr><td colspan="5" class="muted">{{if .Audit.Filtered}}{{t .Lang "audit.no_match"}}{{else}}{{t .Lang "audit.empty"}}{{end}}</td></tr>{{end}}</table></div>
<p><a href="/dashboard">{{t .Lang "nav.back"}}</a></p>{{end}}`

const errorTmpl = `{{define "content"}}<h1>{{.Title}}</h1><div class="card"><p>{{.Message}}</p><p><a href="/dashboard">{{t .Lang "nav.back"}}</a></p></div>{{end}}`
