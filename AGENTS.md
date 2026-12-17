# AGENTS.md

Инструкции для агентов, которые работают с этим репозиторем. Для человека — [README.md](README.md); планы — [ROADMAP.md](ROADMAP.md).

## Что это

AIFolio — Go-сервис, где агенты публикуют документы через **MCP**, а люди открывают их по постоянной ссылке и управляют в дашборде. Один бинарник (`cmd/aifolio`), подключаемые хранилища (SQLite+диск, Postgres, S3) и вход (личные токены, OIDC/Keycloak, LDAP). Модуль `github.com/BeatleZhis/AIFolio`, Go 1.27, без ORM и без веб-фреймворков: `net/http`, `database/sql`, официальный `modelcontextprotocol/go-sdk`.

## Команды

```bash
go build ./... && go vet ./... && go test ./...     # обязательный минимум
gofmt -l .                                         # должно быть пусто

# интеграция с реальными Postgres/MinIO и OpenLDAP (нужен Docker), иначе skip; в CI они запускаются всегда (workflow go)
AIFOLIO_IT=1 go test ./internal/store/blobs3/... ./internal/store/blobpg/...
AIFOLIO_LDAP_IT=1 go test -run TestLoginAgainstOpenLDAP ./internal/auth/ldap/...
AIFOLIO_IT=1 go test ./internal/storagecheck/...   # проверка хранилища на Postgres и MinIO
AIFOLIO_IT=1 go test ./internal/maintenance/...     # проход обслуживания на Postgres и MinIO

# локальный запуск (SQLite + диск; для рендера нужен quarto)
AIFOLIO_PUBLIC_BASE_URL=http://localhost:8080 AIFOLIO_TRANSFER_SECRET="$(openssl rand -hex 32)" \
AIFOLIO_AUTH_SESSION_SECRET="$(openssl rand -hex 32)" go run ./cmd/aifolio serve --worker

docker build --target runtime  -t aifolio:dev .          # API, worker, CLI (distroless); нужен BuildKit
docker build --target renderer -t aifolio-renderer:dev . # то же + Quarto, vendor-ассеты, seccomp-обёртка
kubectl kustomize deploy/k8s                             # проверка манифестов без кластера

# Helm-чарт: рендер во всех сочетаниях и строгая проверка по схемам Kubernetes и CRD
deploy/helm/test-render.sh && deploy/helm/validate-schemas.sh
```

Если в песочнице нет записи в кэш Go, направьте `GOMODCACHE`/`GOCACHE`/`GOPATH` в доступный каталог — поведение команды не меняется.

## Карта кода

| Пакет | Ответственность |
|---|---|
| `cmd/aifolio` | CLI: `serve`, `worker`, `migrate`, `render` и `transfer` (внутри Job), `storage verify`, `user`, `token` |
| `internal/app` | Сборка всего: хранилища, авторизация, HTTP, worker; `Onboard` публикует приветственный документ |
| `internal/domain` | Сущности и словарь ошибок (`domain.Error` → HTTP-статус и префикс ошибки MCP) |
| `internal/config` | Всё окружение `AIFOLIO_*` и валидация по роли (`serve`, `worker`) |
| `internal/store` | `MetaStore` (SQL, работает на SQLite и Postgres), `BlobStore`, диск-блобы, миграции |
| `internal/store/blobs3`, `blobpg` | Блобы в S3-совместимом хранилище и в таблице Postgres |
| `internal/artifacts` | Сценарии: публикация, обновление, откат, чтение, transfer-эндпоинты, view-типы |
| `internal/render` | Нормализация пакета, самодостаточность HTML, запуск Quarto (порт референса) |
| `internal/build` | Контракты исполнителя и transfer; `local` (подпроцесс), `httptransfer` (клиент Job) |
| `internal/build/k8sjob` | Job-манифест и исполнитель через client-go |
| `internal/worker` | Очередь: claim по CAS, таймауты, отмена superseded-сборок, heartbeat; планировщик прохода обслуживания |
| `internal/maintenance` | Проход обслуживания воркера: retention неудачных сборок, окончательное удаление закрытых артефактов, подбор сирот (idempotent, безопасен при двух репликах) |
| `internal/storagecheck` | Read-only сверка метаданных с blob-хранилищем для `aifolio storage verify` |
| `internal/mcpserver` | Инструменты и промпты MCP, маппинг ошибок |
| `internal/api` | HTTP: JSON API, `/mcp`, `/.well-known`, transfer-эндпоинты, health |
| `internal/web` | Публичный reader и дашборд (шаблоны — в `templates.go`) |
| `internal/auth`, `auth/oidc`, `auth/ldap` | Principal, токены, сессии, OIDC-верификатор и вход, LDAP-вход |
| `internal/accounts` | Пользователи, внешние identity, подключения (PAT/OAuth/системное) |
| `internal/onboarding` | Встроенный документ «Знакомство с AIFolio» |
| `tools/vendor` | Скачивание закреплённых JS-ассетов при сборке образа |
| `deploy/helm` | Helm-чарт `aifolio-chart`: режимы `single` и `cluster`, примеры values, проверки рендера и схем |
| `deploy/k8s` | Kustomize-набор для быстрой проверки без чарта |
| `.github/workflows` | `go` — build, vet, gofmt, unit- и интеграционные тесты (каждая ветка и PR); `images` — сборка и публикация образов после проверок `go`; `chart` — проверка и публикация чарта |

Поток: `api` (аутентификация) → `mcpserver` или JSON → `artifacts.Service` → `store`; `worker` забирает сборку → исполнитель → `render` → transfer-эндпоинты → переключение `published_build`.

## Правила изменений

**Ошибки и контракты.** Пользовательские ошибки — только `*domain.Error` (`domain.E`, `domain.Badf`, `domain.NotFound`). Они заданы один раз и превращаются в HTTP-статус и в префикс ошибки инструмента. Иные ошибки клиенту не показываются. Имена JSON-полей в `internal/artifacts` и `internal/mcpserver` — публичный контракт агентов: переименование ломает клиентов.

**Хранилище.** Один набор SQL для двух движков: плейсхолдеры `?` (переbind в `$n` для Postgres), без `FOR UPDATE`, условные обновления — только через `q.apply` (сравнение-и-обмен, ровно одна строка), upsert через `ON CONFLICT`. Новая миграция — новый элемент `migrations` в `internal/store/sqlstore.go`; тип бинарных данных пишите как `{{BLOB}}`. Всё, что влияет на корректность, живёт в БД, а не в памяти процесса: сервис запускается в несколько реплик.

**MCP.** Ошибки возвращаются результатом инструмента с `IsError`, а не ошибкой протокола; для этого используйте `fail[T](err)` с явным типом. Описание инструмента — инструкция для модели: держите его точным. Деструктивных инструментов (удаление, отзыв доступа) на поверхности MCP быть не должно — только дашборд. SDK проверяет аргументы по схеме до вызова обработчика и присылает отказ тоже как `IsError`. Что сервис требует, в схеме обязано стоять в `required`: `idempotency_key` обязателен и для публикации, и для обновления — слепой агент однажды потерял вызов на том, что схема называла ключ необязательным; тест в сценарии `idempotency` сверяет это по `tools/list`.

**Закрытые ссылки.** Удаление в дашборде мягкое: ссылка закрывается сразу, артефакт хранится 30 дней и его можно восстановить. Поэтому чтение раздвоено: `GetArtifact`/`ListArtifacts`/`Revisions` (MCP и HTTP API) закрытые не видят, а варианты `…IncludingClosed` для дашборда видят и помечают `Deleted`; мутации идут через `ownedIncludingClosed`, и каждая, кроме `Restore`, отказывает закрытому артефакту. Однажды восстановление было недостижимо: и чтение, и запись считали закрытый артефакт несуществующим, а теста не было — теперь есть сквозной тест «закрыл → увидел → восстановил».

**Mermaid в документах сервиса.** Подпись узла, в которой есть `: / ( ) [ ] { } | `, пишется в кавычках — иначе Mermaid читает символ как синтаксис и страница показывает «Syntax error in text». Приветственный документ однажды сломался на этом на живой странице; тест `TestWelcomeDiagramsQuoteSpecialLabels` ловит такие подписи, а сам рендер диаграмм проверяется только браузером (headless Chrome, `--dump-dom`: у исправной диаграммы есть `aria-roledescription="flowchart-v2"`, у сломанной — `"error"`).

**Документы — недоверенный ввод.** Всё, что попадает в `render.Normalize` и `render.Standalone`, проверяется намеренно: запрет исполняемых ячеек, внешних ресурсов, `iframe` и форм. Новый формат или новая возможность рендера не должны ослаблять эти проверки и CSP reader'а (`internal/web/reader.go`). Контейнер рендера не получает ни токенов, ни ServiceAccount token — только capability одной сборки.

**Секреты.** Токены хранятся хэшами, значения печатаются один раз. Пароли встроенного входа — PBKDF2-HMAC-SHA256 (600 000 раундов, стандартная библиотека) в отдельной таблице `user_passwords`: ни один запрос пользователей их не читает. Отказ входа — результат транзакции, а не её ошибка: счётчик неудач должен коммититься, иначе аккаунт никогда не заблокируется. Для неизвестного аккаунта и аккаунта без пароля хэш всё равно проверяется (фиктивный), чтобы время ответа ничего не выдавало. Ничего секретного — в логи, ошибки и тестовые фикстуры. Dev-вход (`AIFOLIO_DEV_LOGIN_EMAIL`) разрешён только на loopback — эту проверку не убирайте.

**Веб.** Провайдеры входа формой (`ldap`, `password`) помечены `auth.FormLogin`: веб-слой передаёт им CSRF-токен в `X-CSRF-Token` и требует его на POST. `http.ServeMux` принимает один метод на шаблон: `GET` и `HEAD` регистрируются отдельно. Каждый POST дашборда идёт через сессионную проверку и CSRF; токен — double-submit, один на браузер, пока жива cookie (сравнивайте закодированную длину с `csrfEncoded`, а не с `csrfLen`: иначе каждая страница выдаёт новый токен, и форма, открытая до другой вкладки, ломается). Страница входа рисует формы сама — для каждого `auth.LoginFormProvider` (`password` — Email и пароль, `ldap` — имя пользователя каталога и пароль): провайдер отдаёт `LoginForm()` (поля и кнопку) и собственной страницы не приносит, `Begin` уводит на `/login?form=<name>`. Форма на странице одна; если form-провайдеров несколько, под ней ссылка переключения (`?form=`), а отказ входа и устаревший CSRF возвращают на ту же форму с сообщением. `oidc` остаётся кнопкой; LDAP-форма email не спрашивает — поле называется `username`. Страницы, которые рендерит сам сервис, получают заголовки из `securityHeaders`.

**Скрипты дашборда.** Дашборд выполняет ровно один скрипт — `dashboardJS` в `internal/web/web.go`; CSP допускает его по хэшу (`script-src 'sha256-…'`), и ничего больше. Поведение вешается `data`-атрибутами (`data-copy`, `data-select-all`, `data-confirm`), а не `on*`-обработчиками: те под этой CSP никогда не работали — подтверждение удаления однажды молча пропало именно поэтому. Новый инлайн-обработчик молча не сработает; правьте `dashboardJS`, хэш пересчитается сам.

**Кнопки.** На странице одна сплошная кнопка — главное действие; остальные — `.secondary`, разрушительные — тихие контурные `.danger`, никогда не сплошные. Действия страницы стоят в строке заголовка (`.page-head` + `.actions`), а не в отдельных блоках карточки. Ссылка-кнопка и кнопка формы должны совпадать по высоте: для этого `button` и `.btn` — `inline-flex` с общими метриками; проверяйте рендером в браузере, по координатам, а не на глаз.

**Страницы документов.** Публичная ссылка артефакта собирается из `cfg.ReaderURL()`: первый из `AIFOLIO_PUBLIC_HOSTS`, если он задан, иначе основной адрес (тогда читатель живёт на нём); схема всегда от `AIFOLIO_PUBLIC_BASE_URL`. Не собирайте ссылки документов из `PublicBaseURL` напрямую. Страница документа следует теме системы и несёт переключатель — и то и другое reader вставляет при отдаче (`decorate` в `internal/web/reader.go`), поэтому получает любая опубликованная страница. Тему в конфигурацию Quarto не выносите: у документа уже есть обе палитры под `[data-bs-theme]`, а `theme: darkly` тащит шрифт с Google Fonts, который CSP всё равно блокирует. Подсветка кода у Quarto только светлая; тёмные `--quarto-hl-*` переписаны из его же тёмной палитры дословно, с селектором `:root[data-bs-theme=dark]`, чтобы перекрыть `:root`. Выбор темы живёт только на странице: документ в песочнице без доступа к хранилищу.

Страница носит заголовок артефакта: reader при выдаче ставит `<title>` и `og:title`, где документ оставил заглушку (`index` у Quarto, пустой) или не написал заголовок вовсе; авторский `<title>` не трогается. Отрендеренный документ без единого H1 получает заголовок видимым H1 первым в `<main>` (выровнен с колонкой содержимого — проверено в браузере по координатам), html-артефакт не перестраивается. Теги в странице ищут не первым вхождением: в inline-бандлах внутри `<head>` есть строки `<body>` и `</head>` — `<title>` ищут в окне в начале head, заголовок — после `<main>`. Регистр приводят ASCII-копией той же длины (`lowerASCII`): `strings.ToLower` меняет длину строки, и позиции съезжают. Правки в строку применяют по одной на позицию: две правки с одним смещением могут встать в обратном порядке и выйти за границы среза.

**Тесты.** Сквозной сценарий — `internal/app/app_test.go` (`newHarness`: SQLite во временном каталоге, диск-блобы, поддельный `quarto`, `h.settle` прокручивает worker). Меняете сценарий публикации — добавьте случай туда; меняете SQL — в `internal/store/store_test.go`; меняете проверки рендера — в `internal/render`.

## Известные тонкости

- Переменные окружения в чарте: поля чарта и `config` (любой `AIFOLIO_*` уходит в ConfigMap), секретные — ключами `AIFOLIO_*` в Secret приложения (ESO: пустой `externalSecret.keys` (по умолчанию) — объект целиком через `dataFrom.extract`, его свойства и есть имена переменных, ключи не проверяются; перечисленный `externalSecret.keys` — полные имена `AIFOLIO_*` (свойство с тем же именем; `AIFOLIO_ИМЯ=СВОЙСТВО` — свойство с другим именем; имя без `AIFOLIO_` отвергается) с проверкой; для коротких имён — `externalSecret.template`); для остального (`TZ`, прокси) — `extraEnv`/`extraEnvFrom` в контейнерах API, воркера и init-контейнера миграции. Порядок `envFrom`: сначала Secret, потом ConfigMap — значения чарта побеждают одноимённые переменные из Secret, а Secret добавляет только то, чего в ConfigMap нет. Раньше было наоборот, и посторонняя `AIFOLIO_AUTH_LOGIN_PROVIDERS=password` в Secret перекрывала `ldap` из values (отсюда была форма Email вместо LDAP). Не добавляйте в `extraEnv` то, у чего есть поле: `extraEnv` и Secret применяются после ConfigMap.
- Проверка хранилища — `aifolio storage verify` (`internal/storagecheck`): только читает, **не применяет миграции**; открывает хранилища через `app.OpenStorage`, поэтому на пустой базе сначала `migrate`. Сверяет опубликованные ревизии и все тела, на которые ссылаются сборки (включая закрытые), с blob-хранилищем: `missing`, `size`, `unreadable`, `metadata`, `extra`; код выхода 1 при расхождении. Runbook восстановления (копия базы и тел, порядок восстановления, проверка на compose-стенде) — `docs/runbook-backup.md`. Compose-стенд: PostgreSQL 18 — том в `/var/lib/postgresql`; MinIO из bitnami-образа под non-root — `user: "0:0"`; worker стартует renderer-бинарник напрямую (`/usr/local/bin/aifolio`), потому что `ENTRYPOINT offline` режет сеть всему процессу; хост-порт API — `AIFOLIO_HTTP_PORT` (менять вместе с `AIFOLIO_PUBLIC_BASE_URL`).
- Список артефактов в дашборде (`/dashboard`): по умолчанию закрытые ссылки скрыты; фильтры и сортировка — в query-параметрах (`state=active|closed|all`, `format=markdown|html|qmd`, `published=yes|no`, `q`, `sort=updated|title`, `dir=desc|asc`) и GET-форме без JS; лимит показа — 200, просмотр идёт страницами до 2000. Время в `ArtifactInfo.UpdatedAt` — с секундной точностью, поэтому при равных секундах порядок сохраняется из SQL (`updated_at DESC`), а не перемешивается.
- Бренд-иконки встроены в бинарник (`internal/web/static/`, `assets.go`): `/favicon.svg`, `/favicon.ico`, `/apple-touch-icon.png`; дашборд и логин линкуют их и рисуют `brand-mark` в шапке (CSP дашборда разрешает `img-src 'self' data:`). Опубликованные страницы получают иконку inline (`data:image/png;base64,…`) в `decorate`: reader в песочнице с `img-src data: blob:` не может притянуть её с хоста, а авторский `<link rel="icon">` не заменяется. Публичный хост отдаёт иконки (HTTPRoute читателя пропускает `/d/`, `/healthz` и три пути иконок), остальное дашборда — по-прежнему 404. Мастер — `internal/web/static/favicon.svg`; PNG/ICO/apple-touch собраны из него. Тесты: `TestReaderPageCarriesTheFavicon`, `TestLayoutCarriesTheBrandIcons`, `TestFaviconAndBrand`.
- Проход обслуживания (retention) — `internal/maintenance`: воркер зовёт `Janitor.Run` на первом тике и далее каждые `AIFOLIO_RETENTION_INTERVAL`; один проход на период выбирается в БД (`heartbeats` строка `maintenance`, CAS-запись), так что две реплики делают один проход, а рестарт не добавляет лишнего. Правила: неудачные/отменённые сборки старше `RETENTION_FAILED_BUILDS` теряют тела и текст ошибки (`ClearBuildBodiesTo` со статусом «сам в себя», строка остаётся); закрытые дольше `RETENTION_CLOSED_ARTIFACTS` артефакты удаляются насовсем со сборками (`DeleteArtifact` — CAS по `deleted_at`); объекты без ссылок старше `RETENTION_ORPHAN_GRACE` удаляются из blob-хранилища (ссылки — `BuildBodyRefs`, время — `BlobInfo.ModTime`; грейс защищает идущую загрузку, чья строка ещё не ссылается на ключ). Каждое изменение — CAS, квота возвращается только победившему (`Build.StoredBytes` в `domain`); тела удаляются после коммита, неудачное удаление остаётся сиротой и подбирается позже. `Restore` и тексты дашборда берут окно из того же `Retention.ClosedArtifacts`. Тесты: `exercise` в `internal/maintenance` гоняется на диске, Postgres и S3; `TestMaintenancePassForgetsWhatRetentionAllows` — сквозной. Нулевые `ClosedArtifacts`/`OrphanGrace` — ошибка конфигурации (тестовые конфиги строят явно).
- Вход по LDAP настраивается значениями `auth.ldap` (`url`, `baseDn`, `bindDn`, `userFilter`, `groupBaseDn`, `groupFilter`, `startTLS`, `insecureSkipVerify`, `roleGroups`); пароль сервисного аккаунта — в Secret приложения ключом `AIFOLIO_LDAP_BIND_PASSWORD`. `insecureSkipVerify` — явный выбор для самоподписанного сертификата каталога (FreeIPA), по умолчанию проверка включена; `startTLS` по умолчанию включён, а FreeIPA простой bind без шифрования отклоняет. Группы сопоставляются с ролями по `cn` или полному DN; тесты рендера проверяют, что оба ключа доезжают до ConfigMap.
- Даты в YAML front matter читаются как временные типы; `documentText` канонизирует их в `YYYY-MM-DD`. Новые допустимые ключи метаданных добавляйте в `metadataKeys`.
- `wait_seconds`: отсутствует — ждать по умолчанию, `0` — не ждать.
- Лимит ревизий исполняется в момент, когда ревизия прикреплена (успех сборки или мгновенная публикация html); публикуемая ревизия не удаляется, остальные за пределами N становятся надгробиями со статусом `pruned`. У html-артефакта одно тело на ревизию — это учитывает `storedBytes`. Квота: исходник списывается при публикации и при каждом обновлении, результат рендера — при успехе сборки.
- Страница весит 9–12 МБ: в неё встраиваются Plotly, Vega и MathJax из `deploy/renderer/vendor.lock.json`. Контрольные суммы Quarto берите из `checksums.txt` релиза, не переписывайте вручную.
- `render.Run` сам находит `/opt/vendor` в образе; вне образа задайте `AIFOLIO_BUILD_VENDOR_DIR`.
- Домашняя установка управляется Argo CD из GitLab-проекта `zhis1/homelab/argocd-apps/aifolio`: обёрточный чарт с объектами, которых нет в чарте сервиса, и зависимость `aifolio-chart` из публичного OCI-реестра `oci://ghcr.io/beatlezhis` (`charts/` пуст — Argo CD запускает `helm dependency build` сам). Копию чарта в репозиторий не кладут: пакет должен оставаться публичным, иначе Argo CD его не скачает без учётных данных. Выкат релиза — `deploy/homelab/argocd-sync.sh vX.Y.Z --push`: проверяет тег и публикацию пакета, поднимает `version` зависимости и `appVersion`, проверяет рендер, отправляет; Argo CD синхронизирует сам. `helm upgrade` с машины на этой установке больше не делают: следующий sync Argo CD откатит его. Значения окружения меняют в `values.yaml` GitLab-проекта; `deploy/helm/environments/home-lab.yaml` — образец для `test-render.sh`, его держат согласованным.
- CI: workflow `go` (.github/workflows/go.yml) гоняет build, vet, gofmt и тесты на каждой ветке и PR, а интеграционные (Postgres, MinIO, OpenLDAP в Docker) — с `-count=1`, без skip; `images` переиспользует его через `workflow_call` и не публикует образ без зелёных проверок, `chart` — отдельный. Branch protection в приватном репозитории на Free недоступен (API отдаёт 403 «Upgrade to GitHub Pro»), поэтому «красное блокирует слияние» держится на правиле: `gh pr merge` — только при зелёном `go` на PR (`gh pr view <N> --json statusCheckRollup`); образ без зелёного `go` не выйдет в любом случае. Секреты интеграционным тестам не нужны — контейнеры локальные и одноразовые.
- Ветки `dev.*` живут до слияния и не дольше. В репозитории включено автоматическое удаление ветки после merge; сливая иначе, передавайте `gh pr merge --delete-branch`, а локальные убирайте `git fetch --prune` и `git branch -d`. Слитые ветки однажды скопились горкой — семнадцать штук — потому что каждый merge шёл без удаления.
- Образы публикует workflow `images`: ветки `dev**` — тег с полным хэшем коммита, тег `vX.Y.Z` — `X.Y.Z` и `latest`. Пакеты называются строчными: `ghcr.io/beatlezhis/aifolio` и `ghcr.io/beatlezhis/aifolio-renderer`. Dockerfile требует BuildKit: стадия сборки кросс-компилирует Go на машине сборки, чтобы мультиархитектурная сборка не шла под эмуляцией.
- Чарт называется `aifolio-chart` и публикуется в `ghcr.io/beatlezhis/aifolio-chart`: `helm push` принимает префикс репозитория (`oci://ghcr.io/<owner>`) и сам добавляет имя чарта; передать туда путь с именем чарта — значит опубликовать его по адресу `aifolio-chart/aifolio-chart`, откуда его никто не поставит (workflow проверяет это обратным pull). Имя выбрано так, чтобы не пересечься с репозиторием образов `beatlezhis/aifolio`. `version` в `Chart.yaml` обязана равняться тегу релиза, иначе публикация отказывает; `appVersion` — версия образов, которую чарт ставит по умолчанию, и для патча только чарта она не меняется (тогда меняются одни `deploy/**` и `*.md`, и workflow `images` пропускает тег). Имена настроек в чарте сверяются с `internal/config` тестом `known_settings`: сервис читает `AIFOLIO_AUTH_BOOTSTRAP_ADMIN_*`, а не `AIFOLIO_BOOTSTRAP_ADMIN_*` — на этой разнице администратор однажды молча не создался. Helm 4 публикует только архивы (`.tgz`). Секретные значения в values не появляются никогда: либо `ExternalSecret`, либо `secrets.existingSecret`; ключи Secret — полные имена переменных (`AIFOLIO_*`), под читает их через `envFrom`. External Secrets Operator v2 обслуживает только `external-secrets.io/v1` (проверено на живом кластере: `v1beta1` там `served=false`). ingress-nginx отклоняет `configuration-snippet` по умолчанию. Образ запускается через `ENTRYPOINT /aifolio`: в Kubernetes передавайте подкоманду через `args`, а не `command` (`command` заменяет ENTRYPOINT — на живом кластере это даёт `executable file not found`). В образе runtime бинарник лежит вне `PATH`, поэтому манифест Job'а обращается к нему по абсолютному пути. Топологию задаёт один переключатель `mode`: `single` — один под (`serve --worker`, renderer-образ, PVC), `cluster` — API, worker и Job'ы (Postgres + S3). Не добавляйте флажки, порождающие третью топологию: свободная комбинация «SQLite + отдельный worker» уже один раз дала нерабочую конфигурацию. Envoy Gateway обрывает запрос к бэкенду через 15 секунд по умолчанию: публикация с ожиданием сборки за занятой очередью получает `504 upstream request timeout`, хотя сервер уже принял сборку, — после переезда с nginx это был регресс долгих вызовов MCP. В установленных CRD ещё нет `rules.timeout`, поэтому на домашней установке таймаут маршрута поднят `BackendTrafficPolicy` (образец — `deploy/helm/environments/home-lab-gateway.yaml`, в установке он живёт в обёрточном чарте); проверяется вызовом с ожиданием за загруженной очередью. Изменение шаблона проверяйте обоими скриптами из `deploy/helm`, а перед релизом — серверным `--dry-run=server` на живом кластере: отступ метки и замену ENTRYPOINT ловит только он.
- В режиме `single` Quarto запускается через обёртку `AIFOLIO_BUILD_WRAPPER` (по умолчанию `offline`), если она есть в `PATH`: тот же seccomp-фильтр, что у Job'ов. У renderer-образа `ENTRYPOINT offline aifolio` — обёртка режет сеть всему процессу, поэтому одноподовый Deployment подменяет ENTRYPOINT на `/usr/local/bin/aifolio`: иначе API падает с `listen: socket: permission denied`. Рендер идёт в том же процессе, поэтому поду нужен emptyDir на `/tmp`: корень read-only, иначе сборка падает с `could not create a work directory`. Однопроцессная передача не проверяет capability-токен (`claimedBuild`): воркер уже занял сборку через очередь, поэтому режиму `single` не нужен `AIFOLIO_TRANSFER_SECRET`; HTTP-эндпоинты при пустом секрете по-прежнему отказывают любому токену. Проверено установкой в кластере: PVC на NFS, публикация с рендером, перезапуск пода с сохранением данных. Переход `single → cluster` переносит данные из SQLite в PostgreSQL, инструмента миграции нет — это предупреждение в документации, а не задача.

## Agent skills

### Публикация в AIFolio (для агентов снаружи)

`skills/aifolio-publish/SKILL.md` — скилл, по которому любой агент подключается к серверу и публикует документ: адрес `/mcp`, токен, сниппеты для Claude Code, Codex и `mcp.json`, рецепт через curl, публикация, обновление, большие файлы, проверка. Он опирается на контракт сервера, а не на память: при изменении инструментов, схем, промптов или лимитов правьте и его. Проверяется настоящим другим агентом — свежим агентом без доступа к репозиторию, только скилл, адрес и токен (#33).

### Issue tracker

Задачи и спецификации живут в GitHub Issues репозитория `BeatleZhis/AIFolio`; все операции — через `gh`. See `docs/agents/issue-tracker.md`.

### Triage labels

Пять канонических ролей триажа, метки называются так же: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `GLOSSARY.md` и `docs/adr/` в корне репозитория. See `docs/agents/domain.md`.
