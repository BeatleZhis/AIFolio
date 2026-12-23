package web

// Templates are kept here, next to the handlers, so the binary stays a single
// static file. Every page shares one layout; nothing is loaded from outside.
const style = `
:root{color-scheme:light dark;--fg:#1b1f24;--bg:#f6f7f9;--card:#fff;--muted:#667085;--line:#e4e7ec;--accent:#2f6fed;--ok:#12805c;--warn:#b54708;--bad:#b42318}
@media (prefers-color-scheme:dark){:root{--fg:#e6e8eb;--bg:#111418;--card:#1a1f26;--muted:#98a2b3;--line:#2a313b;--accent:#7aa2f7}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
header{display:flex;align-items:center;gap:1rem;padding:.8rem 1.2rem;border-bottom:1px solid var(--line);background:var(--card)}
.brand{font-weight:700;text-decoration:none;color:var(--fg);font-size:1.1rem;display:inline-flex;align-items:center;gap:.45rem}.brand-mark{display:block;width:22px;height:22px}.who{color:var(--muted);margin-left:auto}.version{color:var(--muted);font-size:.8rem}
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
<html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="theme-color" content="#1d4ed8"><link rel="icon" type="image/svg+xml" href="/favicon.svg"><link rel="icon" href="/favicon.ico" sizes="any"><link rel="apple-touch-icon" href="/apple-touch-icon.png"><title>{{.Title}} · AIFolio</title><style>{{template "css" .}}</style></head>
<body><header><a class="brand" href="/dashboard"><img class="brand-mark" src="/favicon.svg" alt="" width="22" height="22">AIFolio</a>{{if .Version}}<span class="version" title="версия сборки">{{.Version}}</span>{{end}}{{if .User}}<span class="who">{{.User.Email}}</span><form class="inline" method="post" action="/logout"><input type="hidden" name="_csrf" value="{{.CSRF}}"><button class="secondary">Выйти</button></form>{{end}}</header>
<main>{{template "content" .}}</main></body></html>{{end}}`

const loginTmpl = `{{define "content"}}<h1>Вход</h1>
{{if .Flash}}<div class="card notice" role="alert">{{.Flash}}</div>{{end}}
{{if .User}}<div class="card"><p>Вы вошли как {{.User.Email}}.</p><p><a class="btn" href="/dashboard">К артефактам</a></p></div>{{else}}
{{if .Form}}<div class="card login"><form method="post" action="{{.Form.Action}}">
{{range .Form.Fields}}<label for="{{.Name}}">{{.Label}}</label><input id="{{.Name}}" name="{{.Name}}" type="{{.Type}}" autocomplete="{{.Autocomplete}}" required{{if .Autofocus}} autofocus{{end}}>
{{end}}<input type="hidden" name="next" value="{{.Next}}"><input type="hidden" name="_csrf" value="{{.CSRF}}">
<p><button>{{.Form.Button}}</button></p></form>
{{if .OtherForms}}<p class="muted switch">{{range $i, $o := .OtherForms}}{{if $i}} · {{end}}<a href="{{$o.URL}}">{{$o.Label}}</a>{{end}}</p>{{end}}</div>{{end}}
{{if or .Providers .DevLogin}}<div class="card login">{{if .Form}}<p class="muted">Или через аккаунт организации:</p>{{else}}<p>Вход в дашборд — через аккаунт организации.</p>{{end}}
{{range .Providers}}<p><a class="btn{{if $.Form}} secondary{{end}}" href="/login/{{.}}">Войти через {{label .}}</a></p>{{end}}
{{if .DevLogin}}<p><a class="btn secondary" href="/login/dev">Локальный вход без пароля (только для разработки)</a></p>{{end}}</div>{{end}}
{{if and (not .Form) (not .Providers) (not .DevLogin)}}<div class="card login"><p>Вход в дашборд выключен: способ входа не настроен.</p><p class="muted">Агентам дашборд не нужен: они публикуют документы через MCP с личным токеном. Токен создаёт администратор одной командой <code>aifolio token create --email &lt;email&gt; --label &lt;имя&gt;</code> — аккаунт заведётся сам, и ему опубликуется документ «Знакомство с AIFolio». Вход в дашборд включается одним из способов: встроенный пароль (<code>AUTH_LOGIN_PROVIDERS=password</code>, пароль задаёт <code>aifolio user set-password</code>), OIDC или LDAP.</p></div>{{end}}{{end}}{{end}}`

const listTmpl = `{{define "content"}}<h1>Мои артефакты</h1>
{{if .Flash}}<div class="card notice">{{.Flash}}</div>{{end}}
<div class="card"><form class="filters" method="get" action="/dashboard">
<div><label for="f-q">Поиск по названию</label><input id="f-q" name="q" type="search" value="{{.List.Query}}" placeholder="часть названия"></div>
<div><label for="f-state">Состояние</label><select id="f-state" name="state"><option value="active"{{if eq .List.State "active"}} selected{{end}}>Активные</option><option value="closed"{{if eq .List.State "closed"}} selected{{end}}>Закрытые</option><option value="all"{{if eq .List.State "all"}} selected{{end}}>Все</option></select></div>
<div><label for="f-format">Формат</label><select id="f-format" name="format"><option value="">Любой</option><option value="markdown"{{if eq .List.Format "markdown"}} selected{{end}}>Markdown</option><option value="html"{{if eq .List.Format "html"}} selected{{end}}>HTML</option><option value="qmd"{{if eq .List.Format "qmd"}} selected{{end}}>Quarto</option></select></div>
<div><label for="f-pub">Публикация</label><select id="f-pub" name="published"><option value="">Любая</option><option value="yes"{{if eq .List.Published "yes"}} selected{{end}}>Опубликован</option><option value="no"{{if eq .List.Published "no"}} selected{{end}}>Не опубликован</option></select></div>
<div><label for="f-sort">Сортировка</label><select id="f-sort" name="sort"><option value="updated"{{if eq .List.Sort "updated"}} selected{{end}}>По времени</option><option value="title"{{if eq .List.Sort "title"}} selected{{end}}>По названию</option></select></div>
<div><label for="f-dir">Порядок</label><select id="f-dir" name="dir"><option value="desc"{{if eq .List.Dir "desc"}} selected{{end}}>По убыванию</option><option value="asc"{{if eq .List.Dir "asc"}} selected{{end}}>По возрастанию</option></select></div>
<div class="filter-actions"><button>Показать</button>{{if .List.Reset}}<a class="btn secondary" href="/dashboard">Сбросить</a>{{end}}</div>
</form></div>
<div class="card">{{if .List.Matched}}<p class="muted list-summary">Найдено: {{.List.Matched}}{{if .List.Truncated}}, показаны первые {{.List.Shown}}{{end}}.{{if and .List.Closed (ne .List.State "closed")}} Закрытых: {{.List.Closed}}.{{end}}</p>{{end}}<table><tr><th>Заголовок</th><th>Формат</th><th>Сборка</th><th>Обновлён</th><th></th></tr>
{{range .Artifacts}}<tr><td><a href="/dashboard/artifacts/{{.ArtifactID}}">{{.Title}}</a></td><td>{{.Format}}</td>
<td><span class="badge {{if .LatestBuild}}{{.LatestBuild.Status}}{{else}}{{if .Published}}succeeded{{else}}queued{{end}}{{end}}">{{if .LatestBuild}}{{.LatestBuild.Status}}{{else if .Published}}succeeded{{else}}—{{end}}</span></td>
<td class="muted">{{.UpdatedAt}}</td><td>{{if .Published}}<a class="btn secondary" href="{{.URL}}" target="_blank" rel="noopener">Открыть</a>{{else if .Deleted}}<a class="muted" href="/dashboard/artifacts/{{.ArtifactID}}">закрыта</a>{{end}}</td></tr>{{end}}
{{if not .Artifacts}}<tr><td colspan="5" class="muted">{{if .List.Filtered}}{{if eq .List.State "closed"}}Закрытых артефактов нет.{{else}}Ничего не найдено по выбранным условиям.{{end}} <a href="/dashboard">Сбросить</a>{{else if .List.Closed}}Активных артефактов нет. Закрытых: {{.List.Closed}} — <a href="/dashboard?state=closed">показать закрытые</a>.{{else}}Пока пусто. Опубликуйте первый документ через MCP-инструмент <code>publish_artifact</code>.{{end}}</td></tr>{{end}}</table></div>
<p class="muted">Публикация: <code>POST {{.BaseURL}}/mcp</code> с заголовком <code>Authorization: Bearer &lt;токен&gt;</code>. Токены — на вкладке <a href="/dashboard/connections">Подключения</a>; журнал действий — <a href="/dashboard/audit">Аудит</a>.</p>{{end}}`

const detailTmpl = `{{define "content"}}<div class="page-head"><h1>{{.Artifact.Title}}</h1><div class="actions">{{if .Artifact.Published}}<a class="btn" href="{{.Artifact.URL}}" target="_blank" rel="noopener">Открыть</a>{{end}}{{if .Deleted}}<form class="inline" method="post" action="/dashboard/artifacts/{{.Artifact.ArtifactID}}/restore"><input type="hidden" name="_csrf" value="{{.CSRF}}"><input type="hidden" name="version" value="{{.Artifact.Version}}"><button class="secondary">Восстановить</button></form>{{else}}<form class="inline" method="post" action="/dashboard/artifacts/{{.Artifact.ArtifactID}}/delete" data-confirm="Закрыть публичную ссылку? Через {{.RetainDays}} дней документ будет удалён безвозвратно."><input type="hidden" name="_csrf" value="{{.CSRF}}"><input type="hidden" name="version" value="{{.Artifact.Version}}"><button class="danger">Удалить</button></form>{{end}}</div></div>
{{if .Flash}}<div class="card notice">{{.Flash}}</div>{{end}}
<div class="card"><p><span class="badge {{if .Artifact.Published}}succeeded{{end}}">{{if .Artifact.Published}}опубликовано{{else if .Deleted}}ссылка закрыта{{else}}не опубликовано{{end}}</span> <span class="badge">{{.Artifact.Format}}</span> <span class="muted">версия {{.Artifact.Version}}</span></p>
{{if .Artifact.Published}}<p class="muted">Публичная ссылка — клик по полю выделяет её целиком.</p><div class="copy"><input id="public-url" type="text" readonly value="{{.Artifact.URL}}" aria-label="Публичная ссылка" data-select-all><button type="button" class="secondary" data-copy="public-url">Копировать</button></div>{{else if .Deleted}}<p class="muted">Ссылка закрыта. Восстановление возможно в течение {{.RetainDays}} дней.</p>{{else}}<p class="muted">Публичная ссылка появится после успешной сборки.</p>{{end}}</div>
<div class="card"><h2>Ревизии</h2><table><tr><th>Сборка</th><th>Статус</th><th>Создана</th><th>Причина</th><th></th></tr>
{{range .Revisions}}<tr><td><code>{{short .BuildID}}</code></td><td><span class="badge {{.Status}}">{{.Status}}</span>{{if .Published}} <span class="muted">· published</span>{{end}}</td><td class="muted">{{.CreatedAt}}</td><td class="muted">{{.Error}}</td>
<td>{{if and (eq .Status "succeeded") (not .Published)}}<form method="post" action="/dashboard/artifacts/{{$.Artifact.ArtifactID}}/rollback"><input type="hidden" name="_csrf" value="{{$.CSRF}}"><input type="hidden" name="version" value="{{$.Artifact.Version}}"><input type="hidden" name="build_id" value="{{.BuildID}}"><button class="secondary">Откатить</button></form>{{end}}</td></tr>{{else}}<tr><td colspan="5" class="muted">Ревизий нет.</td></tr>{{end}}</table></div>
<p><a href="/dashboard">← Назад</a></p>{{end}}`

const connectionsTmpl = `{{define "content"}}<h1>Подключения</h1>
{{if .Flash}}<div class="card notice">{{.Flash}}</div>{{end}}
<div class="card"><h2>Новое подключение</h2><p class="muted">Токен показывается один раз. Агент передаёт его в заголовке <code>Authorization: Bearer</code>; доступа к дашборду токен не даёт.</p>
<form method="post" action="/dashboard/connections"><div class="row"><div><label for="label">Название</label><input id="label" name="label" required maxlength="100" placeholder="claude-code"></div>
<div><label for="ttl">Срок действия</label><select id="ttl" name="ttl"><option value="2160h">90 дней</option><option value="720h">30 дней</option><option value="4320h">180 дней</option><option value="8760h">365 дней</option></select></div>
<div><button>Создать токен</button></div></div><input type="hidden" name="_csrf" value="{{.CSRF}}"></form></div>
<div class="card"><table><tr><th>Название</th><th>Тип</th><th>Создан</th><th>Истекает</th><th>Последнее использование</th><th></th></tr>
{{range .Connections}}<tr><td>{{.Label}}</td><td>{{if eq .Kind "pat"}}токен{{else if eq .Kind "system"}}системное{{else}}OAuth{{end}}</td><td class="muted">{{.CreatedAt}}</td><td class="muted">{{.ExpiresAt}}</td><td class="muted">{{.LastUsedAt}}</td>
<td>{{if ne .Kind "system"}}<form method="post" action="/dashboard/connections/{{.ID}}/revoke"><input type="hidden" name="_csrf" value="{{$.CSRF}}"><button class="secondary">Отозвать</button></form>{{else}}<span class="muted">—</span>{{end}}</td></tr>
{{else}}<tr><td colspan="6" class="muted">Подключений нет.</td></tr>{{end}}</table></div><p><a href="/dashboard">← Артефакты</a> · <a href="/dashboard/audit">Аудит</a></p>{{end}}`

const createdTmpl = `{{define "content"}}<h1>Токен создан</h1><div class="card"><p>Скопируйте токен сейчас — повторно он не показывается:</p>
<p class="token">{{.Token}}</p><p class="muted">Подключение «{{.Label}}», действует до {{.ExpiresAt}}.</p>
<p>Для MCP-клиента: URL <code>{{.BaseURL}}/mcp</code>, заголовок <code>Authorization: Bearer</code> с этим токеном.</p>
<p><a class="btn" href="/dashboard/connections">Готово</a></p></div>{{end}}`

const auditTmpl = `{{define "content"}}<h1>Аудит</h1>
<div class="card"><form class="filters" method="get" action="/dashboard/audit">
<div><label for="f-action">Действие</label><select id="f-action" name="action"><option value="">Все</option>{{range .Audit.Options}}<option value="{{.Value}}"{{if eq $.Audit.Action .Value}} selected{{end}}>{{.Label}}</option>{{end}}</select></div>
<div class="filter-actions"><button>Показать</button>{{if .Audit.Filtered}}<a class="btn secondary" href="/dashboard/audit">Сбросить</a>{{end}}</div>
</form>
<p class="muted">Вход, удаление, восстановление, откат и токены записываются автоматически; чтение не записывается. Записи хранятся {{.Audit.RetainDays}} дней.</p></div>
<div class="card">{{if .Audit.Matched}}<p class="muted list-summary">Найдено: {{.Audit.Matched}}{{if .Audit.Truncated}}, показаны первые {{.Audit.Shown}}{{end}}.</p>{{end}}<table><tr><th>Время</th><th>Действие</th><th>Объект</th><th>Откуда</th><th>Детали</th></tr>
{{range .Audit.Entries}}<tr><td class="muted">{{.At}}</td><td>{{.Action}}</td><td>{{if .TargetID}}{{if .TargetURL}}<a href="{{.TargetURL}}"><code>{{short .TargetID}}</code></a>{{else}}<code>{{short .TargetID}}</code>{{end}}{{else}}<span class="muted">—</span>{{end}}</td><td class="muted">{{.Via}}</td><td class="muted">{{.Detail}}</td></tr>
{{else}}<tr><td colspan="5" class="muted">{{if .Audit.Filtered}}Ничего не найдено по выбранному условию.{{else}}Записей пока нет.{{end}}</td></tr>{{end}}</table></div>
<p><a href="/dashboard">← Назад</a></p>{{end}}`

const errorTmpl = `{{define "content"}}<h1>{{.Title}}</h1><div class="card"><p>{{.Message}}</p><p><a href="/dashboard">← Назад</a></p></div>{{end}}`
