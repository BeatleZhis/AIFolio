# AGENTS.md

Инструкции для агентов, которые работают с этим репозиторем. Для человека — [README.md](README.md); планы — [ROADMAP.md](ROADMAP.md).

## Что это

AIFolio — Go-сервис, где агенты публикуют документы через **MCP**, а люди открывают их по постоянной ссылке и управляют в дашборде. Один бинарник (`cmd/aifolio`), подключаемые хранилища (SQLite+диск, Postgres, S3) и вход (личные токены, OIDC/Keycloak, LDAP). Модуль `github.com/BeatleZhis/AIFolio`, Go 1.27, без ORM и без веб-фреймворков: `net/http`, `database/sql`, официальный `modelcontextprotocol/go-sdk`.

## Команды

```bash
go build ./... && go vet ./... && go test ./...     # обязательный минимум
gofmt -l .                                         # должно быть пусто

# интеграция с реальными Postgres/MinIO и OpenLDAP (нужен Docker), иначе skip
AIFOLIO_IT=1 go test ./internal/store/blobs3/... ./internal/store/blobpg/...
AIFOLIO_LDAP_IT=1 go test -run TestLoginAgainstOpenLDAP ./internal/auth/ldap/...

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
| `cmd/aifolio` | CLI: `serve`, `worker`, `migrate`, `render` и `transfer` (внутри Job), `user`, `token` |
| `internal/app` | Сборка всего: хранилища, авторизация, HTTP, worker; `Onboard` публикует приветственный документ |
| `internal/domain` | Сущности и словарь ошибок (`domain.Error` → HTTP-статус и префикс ошибки MCP) |
| `internal/config` | Всё окружение `AIFOLIO_*` и валидация по роли (`serve`, `worker`) |
| `internal/store` | `MetaStore` (SQL, работает на SQLite и Postgres), `BlobStore`, диск-блобы, миграции |
| `internal/store/blobs3`, `blobpg` | Блобы в S3-совместимом хранилище и в таблице Postgres |
| `internal/artifacts` | Сценарии: публикация, обновление, откат, чтение, transfer-эндпоинты, view-типы |
| `internal/render` | Нормализация пакета, самодостаточность HTML, запуск Quarto (порт референса) |
| `internal/build` | Контракты исполнителя и transfer; `local` (подпроцесс), `httptransfer` (клиент Job) |
| `internal/build/k8sjob` | Job-манифест и исполнитель через client-go |
| `internal/worker` | Очередь: claim по CAS, таймауты, отмена superseded-сборок, heartbeat |
| `internal/mcpserver` | Инструменты и промпты MCP, маппинг ошибок |
| `internal/api` | HTTP: JSON API, `/mcp`, `/.well-known`, transfer-эндпоинты, health |
| `internal/web` | Публичный reader и дашборд (шаблоны — в `templates.go`) |
| `internal/auth`, `auth/oidc`, `auth/ldap` | Principal, токены, сессии, OIDC-верификатор и вход, LDAP-вход |
| `internal/accounts` | Пользователи, внешние identity, подключения (PAT/OAuth/системное) |
| `internal/onboarding` | Встроенный документ «Знакомство с AIFolio» |
| `tools/vendor` | Скачивание закреплённых JS-ассетов при сборке образа |
| `deploy/helm` | Helm-чарт `aifolio-chart`: режимы `single` и `cluster`, примеры values, проверки рендера и схем |
| `deploy/k8s` | Kustomize-набор для быстрой проверки без чарта |
| `.github/workflows` | `images` — сборка и публикация образов; `chart` — проверка и публикация чарта |

Поток: `api` (аутентификация) → `mcpserver` или JSON → `artifacts.Service` → `store`; `worker` забирает сборку → исполнитель → `render` → transfer-эндпоинты → переключение `published_build`.

## Правила изменений

**Ошибки и контракты.** Пользовательские ошибки — только `*domain.Error` (`domain.E`, `domain.Badf`, `domain.NotFound`). Они заданы один раз и превращаются в HTTP-статус и в префикс ошибки инструмента. Иные ошибки клиенту не показываются. Имена JSON-полей в `internal/artifacts` и `internal/mcpserver` — публичный контракт агентов: переименование ломает клиентов.

**Хранилище.** Один набор SQL для двух движков: плейсхолдеры `?` (переbind в `$n` для Postgres), без `FOR UPDATE`, условные обновления — только через `q.apply` (сравнение-и-обмен, ровно одна строка), upsert через `ON CONFLICT`. Новая миграция — новый элемент `migrations` в `internal/store/sqlstore.go`; тип бинарных данных пишите как `{{BLOB}}`. Всё, что влияет на корректность, живёт в БД, а не в памяти процесса: сервис запускается в несколько реплик.

**MCP.** Ошибки возвращаются результатом инструмента с `IsError`, а не ошибкой протокола; для этого используйте `fail[T](err)` с явным типом. Описание инструмента — инструкция для модели: держите его точным. Деструктивных инструментов (удаление, отзыв доступа) на поверхности MCP быть не должно — только дашборд. SDK проверяет аргументы по схеме до вызова обработчика и присылает отказ тоже как `IsError`.

**Закрытые ссылки.** Удаление в дашборде мягкое: ссылка закрывается сразу, артефакт хранится 30 дней и его можно восстановить. Поэтому чтение раздвоено: `GetArtifact`/`ListArtifacts`/`Revisions` (MCP и HTTP API) закрытые не видят, а варианты `…IncludingClosed` для дашборда видят и помечают `Deleted`; мутации идут через `ownedIncludingClosed`, и каждая, кроме `Restore`, отказывает закрытому артефакту. Однажды восстановление было недостижимо: и чтение, и запись считали закрытый артефакт несуществующим, а теста не было — теперь есть сквозной тест «закрыл → увидел → восстановил».

**Mermaid в документах сервиса.** Подпись узла, в которой есть `: / ( ) [ ] { } | `, пишется в кавычках — иначе Mermaid читает символ как синтаксис и страница показывает «Syntax error in text». Приветственный документ однажды сломался на этом на живой странице; тест `TestWelcomeDiagramsQuoteSpecialLabels` ловит такие подписи, а сам рендер диаграмм проверяется только браузером (headless Chrome, `--dump-dom`: у исправной диаграммы есть `aria-roledescription="flowchart-v2"`, у сломанной — `"error"`).

**Документы — недоверенный ввод.** Всё, что попадает в `render.Normalize` и `render.Standalone`, проверяется намеренно: запрет исполняемых ячеек, внешних ресурсов, `iframe` и форм. Новый формат или новая возможность рендера не должны ослаблять эти проверки и CSP reader'а (`internal/web/reader.go`). Контейнер рендера не получает ни токенов, ни ServiceAccount token — только capability одной сборки.

**Секреты.** Токены хранятся хэшами, значения печатаются один раз. Пароли встроенного входа — PBKDF2-HMAC-SHA256 (600 000 раундов, стандартная библиотека) в отдельной таблице `user_passwords`: ни один запрос пользователей их не читает. Отказ входа — результат транзакции, а не её ошибка: счётчик неудач должен коммититься, иначе аккаунт никогда не заблокируется. Для неизвестного аккаунта и аккаунта без пароля хэш всё равно проверяется (фиктивный), чтобы время ответа ничего не выдавало. Ничего секретного — в логи, ошибки и тестовые фикстуры. Dev-вход (`AIFOLIO_DEV_LOGIN_EMAIL`) разрешён только на loopback — эту проверку не убирайте.

**Веб.** Провайдеры входа формой (`ldap`, `password`) помечены `auth.FormLogin`: веб-слой передаёт им CSRF-токен в `X-CSRF-Token` и требует его на POST. `http.ServeMux` принимает один метод на шаблон: `GET` и `HEAD` регистрируются отдельно. Каждый POST дашборда идёт через сессионную проверку и CSRF; токен — double-submit, один на браузер, пока жива cookie (сравнивайте закодированную длину с `csrfEncoded`, а не с `csrfLen`: иначе каждая страница выдаёт новый токен, и форма, открытая до другой вкладки, ломается). Страница входа рисует форму парольного провайдера сама, в общем layout: провайдер помечен `auth.PasswordForm` и собственной страницы не приносит. Страницы, которые рендерит сам сервис, получают заголовки из `securityHeaders`.

**Скрипты дашборда.** Дашборд выполняет ровно один скрипт — `dashboardJS` в `internal/web/web.go`; CSP допускает его по хэшу (`script-src 'sha256-…'`), и ничего больше. Поведение вешается `data`-атрибутами (`data-copy`, `data-select-all`, `data-confirm`), а не `on*`-обработчиками: те под этой CSP никогда не работали — подтверждение удаления однажды молча пропало именно поэтому. Новый инлайн-обработчик молча не сработает; правьте `dashboardJS`, хэш пересчитается сам.

**Кнопки.** На странице одна сплошная кнопка — главное действие; остальные — `.secondary`, разрушительные — тихие контурные `.danger`, никогда не сплошные. Действия страницы стоят в строке заголовка (`.page-head` + `.actions`), а не в отдельных блоках карточки. Ссылка-кнопка и кнопка формы должны совпадать по высоте: для этого `button` и `.btn` — `inline-flex` с общими метриками; проверяйте рендером в браузере, по координатам, а не на глаз.

**Страницы документов.** Публичная ссылка артефакта собирается из `cfg.ReaderURL()`: первый из `PUBLIC_HOSTS`, если он задан, иначе основной адрес (тогда читатель живёт на нём); схема всегда от `PUBLIC_BASE_URL`. Не собирайте ссылки документов из `PublicBaseURL` напрямую. Страница документа следует теме системы и несёт переключатель — и то и другое reader вставляет при отдаче (`withTheme` в `internal/web/reader.go`), поэтому получает любая опубликованная страница. Тему в конфигурацию Quarto не выносите: у документа уже есть обе палитры под `[data-bs-theme]`, а `theme: darkly` тащит шрифт с Google Fonts, который CSP всё равно блокирует. Подсветка кода у Quarto только светлая; тёмные `--quarto-hl-*` переписаны из его же тёмной палитры дословно, с селектором `:root[data-bs-theme=dark]`, чтобы перекрыть `:root`. Выбор темы живёт только на странице: документ в песочнице без доступа к хранилищу.

**Тесты.** Сквозной сценарий — `internal/app/app_test.go` (`newHarness`: SQLite во временном каталоге, диск-блобы, поддельный `quarto`, `h.settle` прокручивает worker). Меняете сценарий публикации — добавьте случай туда; меняете SQL — в `internal/store/store_test.go`; меняете проверки рендера — в `internal/render`.

## Известные тонкости

- Даты в YAML front matter читаются как временные типы; `documentText` канонизирует их в `YYYY-MM-DD`. Новые допустимые ключи метаданных добавляйте в `metadataKeys`.
- `wait_seconds`: отсутствует — ждать по умолчанию, `0` — не ждать.
- Лимит ревизий исполняется в момент, когда ревизия прикреплена (успех сборки или мгновенная публикация html); публикуемая ревизия не удаляется, остальные за пределами N становятся надгробиями со статусом `pruned`. У html-артефакта одно тело на ревизию — это учитывает `storedBytes`. Квота: исходник списывается при публикации и при каждом обновлении, результат рендера — при успехе сборки.
- Страница весит 9–12 МБ: в неё встраиваются Plotly, Vega и MathJax из `deploy/renderer/vendor.lock.json`. Контрольные суммы Quarto берите из `checksums.txt` релиза, не переписывайте вручную.
- `render.Run` сам находит `/opt/vendor` в образе; вне образа задайте `AIFOLIO_BUILD_VENDOR_DIR`.
- Образы публикует workflow `images`: ветки `dev**` — тег с полным хэшем коммита, тег `vX.Y.Z` — `X.Y.Z` и `latest`. Пакеты называются строчными: `ghcr.io/beatlezhis/aifolio` и `ghcr.io/beatlezhis/aifolio-renderer`. Dockerfile требует BuildKit: стадия сборки кросс-компилирует Go на машине сборки, чтобы мультиархитектурная сборка не шла под эмуляцией.
- Чарт называется `aifolio-chart` и публикуется в `ghcr.io/beatlezhis/aifolio-chart`: `helm push` принимает префикс репозитория (`oci://ghcr.io/<owner>`) и сам добавляет имя чарта; передать туда путь с именем чарта — значит опубликовать его по адресу `aifolio-chart/aifolio-chart`, откуда его никто не поставит (workflow проверяет это обратным pull). Имя выбрано так, чтобы не пересечься с репозиторием образов `beatlezhis/aifolio`. `version` в `Chart.yaml` обязана равняться тегу релиза, иначе публикация отказывает; `appVersion` — версия образов, которую чарт ставит по умолчанию, и для патча только чарта она не меняется (тогда меняются одни `deploy/**` и `*.md`, и workflow `images` пропускает тег). Имена настроек в чарте сверяются с `internal/config` тестом `known_settings`: сервис читает `AIFOLIO_AUTH_BOOTSTRAP_ADMIN_*`, а не `AIFOLIO_BOOTSTRAP_ADMIN_*` — на этой разнице администратор однажды молча не создался. Helm 4 публикует только архивы (`.tgz`). Секретные значения в values не появляются никогда: либо `ExternalSecret`, либо `secrets.existingSecret`. External Secrets Operator v2 обслуживает только `external-secrets.io/v1` (проверено на живом кластере: `v1beta1` там `served=false`). ingress-nginx отклоняет `configuration-snippet` по умолчанию. Образ запускается через `ENTRYPOINT /aifolio`: в Kubernetes передавайте подкоманду через `args`, а не `command` (`command` заменяет ENTRYPOINT — на живом кластере это даёт `executable file not found`). В образе runtime бинарник лежит вне `PATH`, поэтому манифест Job'а обращается к нему по абсолютному пути. Топологию задаёт один переключатель `mode`: `single` — один под (`serve --worker`, renderer-образ, PVC), `cluster` — API, worker и Job'ы (Postgres + S3). Не добавляйте флажки, порождающие третью топологию: свободная комбинация «SQLite + отдельный worker» уже один раз дала нерабочую конфигурацию. Изменение шаблона проверяйте обоими скриптами из `deploy/helm`, а перед релизом — серверным `--dry-run=server` на живом кластере: отступ метки и замену ENTRYPOINT ловит только он.
- В режиме `single` Quarto запускается через обёртку `BUILD_WRAPPER` (по умолчанию `offline`), если она есть в `PATH`: тот же seccomp-фильтр, что у Job'ов. У renderer-образа `ENTRYPOINT offline aifolio` — обёртка режет сеть всему процессу, поэтому одноподовый Deployment подменяет ENTRYPOINT на `/usr/local/bin/aifolio`: иначе API падает с `listen: socket: permission denied`. Рендер идёт в том же процессе, поэтому поду нужен emptyDir на `/tmp`: корень read-only, иначе сборка падает с `could not create a work directory`. Однопроцессная передача не проверяет capability-токен (`claimedBuild`): воркер уже занял сборку через очередь, поэтому режиму `single` не нужен `TRANSFER_SECRET`; HTTP-эндпоинты при пустом секрете по-прежнему отказывают любому токену. Проверено установкой в кластере: PVC на NFS, публикация с рендером, перезапуск пода с сохранением данных. Переход `single → cluster` переносит данные из SQLite в PostgreSQL, инструмента миграции нет — это предупреждение в документации, а не задача.

## Agent skills

### Issue tracker

Задачи и спецификации живут в GitHub Issues репозитория `BeatleZhis/AIFolio`; все операции — через `gh`. See `docs/agents/issue-tracker.md`.

### Triage labels

Пять канонических ролей триажа, метки называются так же: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `GLOSSARY.md` и `docs/adr/` в корне репозитория. See `docs/agents/domain.md`.
