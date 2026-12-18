# AIFolio

Сервис публикации артефактов работы ИИ. Агент публикует документ через **MCP** и получает постоянную публичную ссылку; человек открывает её без входа и управляет артефактами в дашборде. Один бинарник на Go, подключаемые хранилища (SQLite/диск, Postgres, S3) и вход (личные токены, OIDC/Keycloak, LDAP).

```
агент ──Bearer──▶ /mcp  (Streamable HTTP, stateless) ──▶ очередь builds ──▶ render (Quarto) ──▶ standalone HTML
человек ───────▶ /d/<uuid>/   публичный reader: CSP sandbox, без внешних запросов
админ   ──────▶ /dashboard    список, ревизии, откат, удаление, токены подключений
```

## Гарантии

| Ситуация | Результат |
|---|---|
| Повтор запроса с тем же `idempotency_key` | та же сборка, не дубль |
| Тот же ключ, другое содержимое | `conflict` (HTTP 409) |
| Изменение с устаревшим `base_version` | `version_conflict` (412) с номером текущей версии |
| Новая ревизия не собралась | предыдущая страница остаётся по ссылке |
| Устаревшая сборка закончилась позже новой | отменяется, указатель не переключается |
| В документе iframe, форма, внешний ресурс, `{python}`-ячейка | отклоняется до рендера |
| Удаление | ссылка закрывается сразу; восстановление — `AIFOLIO_RETENTION_CLOSED_ARTIFACTS` (по умолчанию 30 дней), затем артефакт удаляется насовсем вместе с ревизиями и телами |
| Неудачная или отменённая сборка старше `AIFOLIO_RETENTION_FAILED_BUILDS` (7 дней) | теряет тело и текст ошибки, строка в истории остаётся, квота возвращается |
| Объект в хранилище без ссылок старше `AIFOLIO_RETENTION_ORPHAN_GRACE` (1 час) | подбирается проходом обслуживания воркера |
| Ревизий больше `AIFOLIO_MAX_VERSIONS_PER_ARTIFACT` | старые освобождают место: тела удаляются, квота возвращается; публикуемая ревизия остаётся |

Через MCP нет деструктивных инструментов (удаление, откат, отзыв доступа) — только в дашборде, куда комментарий агента не достанет.

## Быстрый старт

```bash
cp deploy/.env.example deploy/.env        # задайте два секрета и пароли
docker compose -f deploy/compose.yaml up -d --build
docker compose -f deploy/compose.yaml run --rm api user create --email you@example.com --name "Вы"
docker compose -f deploy/compose.yaml run --rm api token create --email you@example.com --label claude-code
```

Подключение агента (заголовок `Authorization: Bearer <токен>`, URL `http://localhost:8080/mcp`):

```bash
claude mcp add --transport http aifolio http://localhost:8080/mcp --header "Authorization: Bearer afp_..."
```

Без Docker — пресет по умолчанию (SQLite + диск), рендер в процессе воркера:

```bash
export AIFOLIO_PUBLIC_BASE_URL=http://localhost:8080 AIFOLIO_TRANSFER_SECRET="$(openssl rand -hex 32)"
export AIFOLIO_AUTH_SESSION_SECRET="$(openssl rand -hex 32)"
go run ./cmd/aifolio user create --email you@example.com
go run ./cmd/aifolio token create --email you@example.com --label dev
go run ./cmd/aifolio serve --worker
```

Для рендера нужен установленный `quarto` (`AIFOLIO_BUILD_QUARTO_BIN`).

## Знакомство нового пользователя

Каждому новому аккаунту — при первом входе, создании через CLI или обратной заливке при обновлении — автоматически публикуется документ «Знакомство с AIFolio»: обзор продукта и инструкция по подключению агента, с адресом этого инстанса в примерах. Это обычный артефакт: его можно править, откатывать и удалить. Исходник — `internal/onboarding/overview.md`, публикует его системное подключение аккаунта.

## Инструменты MCP

| Инструмент | Назначение |
|---|---|
| `publish_artifact` | `content, format, title?, idempotency_key?, wait_seconds?` → артефакт, сборка, ссылка |
| `update_artifact` | то же плюс `artifact_id, base_version`; ссылка сохраняется |
| `get_artifact` | метаданные, версия, последняя сборка; опц. опубликованный HTML |
| `list_artifacts` | артефакты аккаунта, `limit, offset` |
| `get_build` | статус сборки и причина отказа |
| `whoami` | какой аккаунн и подключение аутентифицированы |

Промпты: `publish_artifact` (выбор формата и правила самодостаточности), `upload_large_artifact` (curl-рецепт для файлов, которые модель не может напечатать в одном вызове). Ошибки приходят результатом инструмента с префиксом `not_found`, `version_conflict`, `precondition_required`, `conflict`, `quota_exceeded`, `busy`, `invalid`.

## Форматы и лимиты

| Формат | Что происходит |
|---|---|
| `markdown` | Quarto рендерит в один самодостаточный HTML: код, Mermaid, $формулы` |
| `qmd` | то же, плюс тема/оглавление из front matter; исполняемые ячейки запрещены |
| `html` | публикуется сразу; должен быть самодостаточным (всё inline, картинки `data:`) |

Загрузка 20 MiB, распаковка 100 MiB / 500 файлов, HTML 50 MiB, сборка 120 с, очередь 20 → `busy` с `Retry-After`. Лимиты настраиваются (`AIFOLIO_MAX_*`).

## Скилл для ИИ-агентов

Чтобы агент в другом проекте умел публиковать, ему нужен один файл — [skills/aifolio-publish/SKILL.md](skills/aifolio-publish/SKILL.md): подключение к серверу, публикация, обновление, большие файлы и проверка результата. Скилл написан на английском: его читают модели.

Положите папку `skills/aifolio-publish` в папку скилов вашего агента — `~/.claude/skills/`, `~/.codex/skills/`, `~/.agents/skills/` или в проект — либо одной командой из репозитория: `skills/install-global.sh`. Она копирует скилл в каждую из папок `~/.agents/skills/`, `~/.claude/skills/`, `~/.codex/skills/`, которая существует, на уровне пользователя — тогда агент предлагает его в любом проекте. После релиза, меняющего скилл, команду повторяют. Затем задайте агенту два значения: адрес сервера и личный токен со страницы «Подключения».

Скилл проверен на агенте без доступа к этому репозиторию и без MCP-клиента: только скилл, адрес и токен — документ опубликован, ссылка открыта (#33).

## HTTP API (для скриптов и CLI)

| Запрос | Заметки |
|---|---|
| `POST /api/v1/artifacts` | JSON `{content, format, title, idempotency_key}` или multipart (`file`); 202 |
| `PUT /api/v1/artifacts/{id}` | нужен `If-Match: "<version>"` (428 без него, 412 при несовпадении) |
| `GET /api/v1/artifacts`, `GET …/{id}`, `GET …/{id}/revisions` | чтение |
| `POST …/{id}/rollback`, `DELETE …/{id}`, `POST …/{id}/restore` | управление (не через MCP) |
| `GET /api/v1/builds/{id}` | статус сборки |
| `GET /.well-known/oauth-protected-resource/mcp` | RFC 9728: где брать OAuth-токен для `/mcp` |

## Авторизация

| Способ | Для кого | Настройка |
|---|---|---|
| Пароль (email) | люди | `aifolio user set-password --email <email> --password-stdin`; в чарте — `auth.admin` |
| Личный токен (`afp_…`) | агенты | страница «Подключения» или `aifolio token create`; хранится только sha256 |
| OIDC (любой IdP, вкл. Keycloak) | вход в дашборд и OAuth 2.1 для `/mcp` | `AIFOLIO_AUTH_LOGIN_PROVIDERS=oidc`, `AIFOLIO_OIDC_ISSUER`, `AIFOLIO_OIDC_CLIENT_ID`, `AIFOLIO_OIDC_CLIENT_SECRET` |
| LDAP / AD | вход в дашборд | `AIFOLIO_AUTH_LOGIN_PROVIDERS=ldap`, `AIFOLIO_LDAP_URL`, `AIFOLIO_LDAP_BASE_DN`, … |

Сервис выступает resource server: MCP-клиент получает токен у IdP (PKCE), сервис проверяет подпись, `iss`, `aud` и срок. Роли берутся из claim `groups` (настраивается; вложенные `realm_access.roles` Keycloak understood). Админы перечисляются в `AIFOLIO_AUTH_ADMIN_EMAILS`.

## Хранилище

| Пресет | Переменные | Когда |
|---|---|---|
| SQLite + диск (по умолчанию) | `AIFOLIO_META_DRIVER=sqlite`, `AIFOLIO_BLOB_DRIVER=disk` | разработка, один узел |
| Postgres (метаданные) + S3 | `AIFOLIO_META_DRIVER=postgres`, `AIFOLIO_BLOB_DRIVER=s3` | прод; исходники и HTML в бакете |
| Всё в Postgres | `AIFOLIO_BLOB_DRIVER=postgres` | нет S3, modest объёмы |

Тела меньше `AIFOLIO_BLOB_INLINE_MAX` (256 KiB) лежат в строке метаданных, остальные — в blob-сторе; ключи неизменяемые (`documents/<артефакт>/<сборка>/source.qmd`, `results/<сборка>/index.html`).

## Конвейер сборки

- `AIFOLIO_BUILD_EXECUTOR=local` — воркер рендерит сам (разработка, compose). Изоляции от рендера нет.
- `AIFOLIO_BUILD_EXECUTOR=k8sjob` — воркер создаёт Job: init `fetch` → `render` (образ с Quarto под seccomp-фильтром без сети) → sidecar `upload`. Контейнеры общаются с внутренним API по HMAC-capability одной сборки (`/internal/builds/{id}/…`, 410 после дедлайна); рендер не получает ни токенов, ни ServiceAccount token.

## Образы и релизы

Оба образа собирает GitHub Actions (`.github/workflows/images.yml`) и публикует в GitHub Packages:

| Событие | Образы | Теги |
|---|---|---|
| push в ветку `dev…` | `ghcr.io/beatlezhis/aifolio`, `ghcr.io/beatlezhis/aifolio-renderer` | хэш коммита |
| push тега `vX.Y.Z` | те же | `X.Y.Z` и `latest` (у пре-релизов `latest` не бывает) |

Сборка идёт под `linux/amd64` и `linux/arm64`; Go кросс-компилируется на машине сборки, под эмуляцией выполняются только шаги Debian. Ничего не публикуется, пока оба образа не пройдут дымовую проверку: версия в бинарнике, наличие Quarto, обёртки и ассетов, рендер пробного документа и отказ в сети у рендера.

Пакеты публичные: `docker pull` работает без входа в ghcr.io. В форке с приватными пакетами понадобятся токен с `read:packages` и `imagePullSecret`.

Локальная сборка (нужен BuildKit):

```bash
docker build --target runtime  -t aifolio:dev --build-arg VERSION="$(git rev-parse --short HEAD)" .
docker build --target renderer -t aifolio-renderer:dev --build-arg VERSION="$(git rev-parse --short HEAD)" .
```

## Kubernetes

### Helm-чарт

Чарт публикуется в GitHub Packages как OCI-артефакт `ghcr.io/beatlezhis/aifolio-chart`; его версия равна тегу релиза, а образы по умолчанию берутся версии `appVersion`.

```bash
helm upgrade --install aifolio oci://ghcr.io/beatlezhis/aifolio-chart \
  --version 0.1.30 --namespace aifolio --create-namespace -f values.yaml
```

Топологию выбирает один переключатель `mode`, как `VMSingle` и `VMCluster` у Victoria Metrics. Остальное — производное от него: чарт отказывается рендерить настройки, которые режиму противоречат.

| | `mode: single` (по умолчанию) | `mode: cluster` |
|---|---|---|
| Поды | один: API, worker и рендер в одном процессе (`serve --worker`) | API × N, worker × M, Job'ы рендера |
| Состояние | SQLite и файлы на одном PVC | PostgreSQL + S3 (или блобы в Postgres) |
| Образ | renderer: бинарник + Quarto | runtime для API и worker, renderer для Job'ов |
| Изоляция рендера | Quarto под seccomp-обёрткой `offline` — без сети | Job + seccomp + capability-токен |
| Отказоустойчивость | перезапуск пода | реплики, PDB, отказ узла |
| Секреты | не нужны, пока выключен вход в дашборд; с входом — `AIFOLIO_AUTH_SESSION_SECRET` и пароль администратора | `AIFOLIO_TRANSFER_SECRET` и ключи хранилища |

**Переход между режимами переносит данные из SQLite в PostgreSQL. Инструмента миграции нет:** нужно новое пространство имён и повторная публикация артефактов. Если рост ожидаем, начинайте сразу с `cluster`.

Готовые наборы значений: [single.yaml](deploy/helm/examples/single.yaml) — один под с PVC, вход через IdP и оба вида входа; [cluster.yaml](deploy/helm/examples/cluster.yaml) — всё включено; [single-ingress.yaml](deploy/helm/examples/single-ingress.yaml) — один под за Ingress, сертификат от cert-manager, DNS от external-dns; [cluster-minimal.yaml](deploy/helm/examples/cluster-minimal.yaml) — внешние база и S3, свои секреты, только Ingress.

| Флаг | Что создаёт | Режим |
|---|---|---|
| `single.persistence` | PVC под данные | single |
| `cluster.postgres.enabled` | кластер CloudNativePG; строка подключения из его Secret `<release>-pg-app` | cluster |
| `secrets.externalSecret.enabled` | `ExternalSecret` → Secret `<release>-env` | оба |
| `secrets.existingSecret` | вместо этого используется готовый Secret | оба |
| `ingress.enabled` | Ingress для приложения и для публичного reader'а | оба |
| `httpRoute.enabled` | `HTTPRoute` для обоих хостов (Gateway API) | оба |
| `httpRoute.gateway.create` | `Gateway` с двумя HTTPS-слушателями | оба |
| `networkPolicy.enabled` | `NetworkPolicy` | оба |
| `serviceMonitor.enabled` | `ServiceMonitor` для Prometheus Operator | оба |

**Секреты и External Secrets Operator.** Секретные значения никогда не попадают в values. Чарт либо создаёт `ExternalSecret`, который собирает Secret из одного объекта хранилища (`secrets.externalSecret.remoteKey`), либо берёт готовый Secret. Запись в `keys` — полное имя переменной окружения, например `AIFOLIO_AUTH_SESSION_SECRET`: из объекта берётся свойство с тем же именем, а `AIFOLIO_ИМЯ=СВОЙСТВО` — свойство с другим именем. Имя без `AIFOLIO_` чарт отвергает. Он также отказывается рендериться, если включённой возможности не хватает ключа — например, OIDC без `AIFOLIO_OIDC_CLIENT_SECRET`. Если объекты в хранилище уже хранят переменные окружения целиком (как `-envs`-объекты других сервисов), перечислять ключи не нужно: пустой `secrets.externalSecret.keys` (по умолчанию) берёт объект через `dataFrom.extract`, его свойства становятся ключами Secret, а поды читают их через `envFrom` — имена должны быть `AIFOLIO_*`. Для коротких имён свойств есть `secrets.externalSecret.template` (это `target.template.data` ESO, например `AIFOLIO_AUTH_SESSION_SECRET: '{{ .AUTH_SESSION_SECRET }}'`). По умолчанию используется API `external-secrets.io/v1`: оператор версии 2 обслуживает только его; для оператора линейки v0.x задайте `secrets.externalSecret.apiVersion: external-secrets.io/v1beta1`. Опционально из того же объекта собирается `imagePullSecret` — для приватных форков пакета. Secret подключается к поду раньше ConfigMap, поэтому значения чарта перекрывают одноимённые переменные из Secret: в Secret держите только секреты, а не настройки вроде `AIFOLIO_AUTH_LOGIN_PROVIDERS`.

**Вход в дашборд.** Люди входят одним из способов в `auth.loginProviders`:

- `password` — встроенный вход по email и паролю, без внешнего провайдера. Пароль задаёт администратор: `read -rs AIFOLIO_PASSWORD` , затем `kubectl -n aifolio exec -i deploy/aifolio -- /usr/local/bin/aifolio user set-password --email <email> --password-stdin <<< "$AIFOLIO_PASSWORD"`. Пароль хранится как PBKDF2-HMAC-SHA256 (600 000 раундов), пять неудач подряд блокируют аккаунт на 15 минут.
- `oidc`, `ldap` — через ваш провайдер удостоверений.

Страница входа показывает **одну форму за раз**: если включено несколько form-провайдеров (`password`, `ldap`), под формой стоит ссылка переключения («Войти через LDAP» / «Войти с паролем»); `/login/ldap` сразу открывает форму LDAP. У LDAP-формы поля «Имя пользователя» (то, что ищет `userFilter`, обычно `uid`) и «Пароль» — email не нужен. `oidc` — отдельная кнопка.

Администратор создаётся сам при старте сервиса — как начальный админ Argo CD: `auth.admin.enabled`, `auth.admin.email` и пароль либо в Secret, который вы создали (`auth.admin.existingSecret`, ключ `password`) — это продакшен, либо прямо в `auth.admin.password` — только для разработки. Пароль всегда равен указанному; после смены Secret перезапустите под. Узнать его: `kubectl -n aifolio get secret aifolio-admin -o jsonpath='{.data.password}' | base64 -d`.

**Вход по LDAP, в том числе FreeIPA.** Каталог ищет пользователя по `userFilter` (именно это значение вводят в поле «Имя пользователя»), группы — по `groupFilter`, и отдаёт роли по `roleGroups` (ключ — имя группы или её полный DN). Сессия привязана к DN пользователя, поэтому смена схемы подключения (`ldap://` + StartTLS на `ldaps://`) вход не ломает.

Для FreeIPA: ваш домен даёт base DN (`dc=example,dc=com`), пользователи лежат в `cn=users,cn=accounts,<base>`, группы — в `cn=groups,cn=accounts,<base>`, участники — в `member`; для поиска нужен сервисный аккаунт с правом читать пользователей и группы (в FreeIPA для этого заводят системную запись в `cn=sysaccounts,cn=etc,<base>`), а его пароль кладут в Secret приложения ключом `AIFOLIO_LDAP_BIND_PASSWORD`.

```yaml
auth:
  loginProviders: [password, ldap]
  ldap:
    url: ldaps://ipa.example.org:636          # или ldap://ipa.example.org:389 с startTLS: true
    baseDn: cn=users,cn=accounts,dc=example,dc=com
    bindDn: uid=svc-aifolio,cn=sysaccounts,cn=etc,dc=example,dc=com
    userFilter: "(uid=%s)"
    groupBaseDn: cn=groups,cn=accounts,dc=example,dc=com
    groupFilter: "(member=%s)"
    startTLS: false
    insecureSkipVerify: true                  # сертификат каталога подписан собственным CA FreeIPA
    roleGroups:
      admins: admin                           # cn группы → роль AIFolio
```

`insecureSkipVerify: true` отключает проверку сертификата каталога — это осознанный выбор для самоподписанного сертификата во внутренней сети; по умолчанию проверка включена, а `startTLS` включён. FreeIPA по умолчанию не принимает простой bind без шифрования: `ldap://` без StartTLS он отклонит, поэтому ему нужен `ldaps://` или `startTLS: true`. Список админов можно вести и по атрибуту почты (`auth.adminEmails`), роли из групп дополняют его.

**Ссылки на документы.** Публичная ссылка артефакта — `url` в ответе MCP и кнопка «Открыть» в дашборде — ведёт на читательский хост, если он задан (`hosts.reader`, `AIFOLIO_PUBLIC_HOSTS`); без него читательским хостом становится основной. Схема всегда та же, что у основного адреса.

**Вход: Ingress и HTTPRoute.** Включаются вместе или по отдельности:

- `ingress.enabled` — два Ingress: приложение и reader. На reader'е сервис сам отвечает только на `/d/*`, `/healthz` и `/readyz`, а cookie сессии host-only. Срезание `Cookie` и `Authorization` на краю — опция: ingress-nginx по умолчанию отклоняет `configuration-snippet`, поэтому эту аннотацию добавляют, включив snippets на контроллере.
- `httpRoute.enabled` — два `HTTPRoute` с `parentRefs` на ваши Gateway. Читательский хост может выходить через другой Gateway, чем приложение: например, документ — через публичный, дашборд — через внутренний (`httpRoute.readerParentRefs`). Публичный Gateway, который принимает маршруты только из отмеченных пространств, требует метки на пространстве релиза (`kubectl label namespace aifolio envoy-gateway/expose=public`).

Долгие вызовы MCP (публикация с ожиданием сборки — до 120 секунд) переживает не всякий шлюз: Envoy Gateway обрывает запрос через 15 секунд ответом `504 upstream request timeout`, хотя сервер уже принял сборку. Поля `rules.timeout` в установленных CRD Gateway API ещё нет, поэтому таймаут маршрута поднят политикой самого Envoy Gateway — `BackendTrafficPolicy`; образец лежит в [`deploy/helm/environments/home-lab-gateway.yaml`](deploy/helm/environments/home-lab-gateway.yaml).

**Прочие переменные окружения.** Всё, что читает сам сервис, задаётся полями чарта; любой `AIFOLIO_*` можно задать и через `config` (уходит в ConfigMap), секретные — ключами `AIFOLIO_*` в Secret приложения. Для того, у чего настройки нет — `TZ`, прокси, — есть `extraEnv`: список переменных как в описании контейнера (со `value` или `valueFrom`), и `extraEnvFrom`: дополнительные источники `envFrom`. Они попадают в контейнеры API, воркера и в init-контейнер миграции; в режиме `single` — в под сервиса и его миграцию.

```yaml
extraEnv:
  - name: TZ
    value: Europe/Moscow
  - name: HTTP_PROXY
    valueFrom:
      secretKeyRef: {name: proxy, key: url}
extraEnvFrom:
  - secretRef: {name: proxy}
```

### Домашняя установка

Установка `artifacts.beatlezhis.ru` управляется Argo CD из GitLab-проекта [`zhis1/homelab/argocd-apps/aifolio`](https://gitlab.com/zhis1/homelab/argocd-apps/aifolio): обёрточный чарт с объектами, которых нет в чарте сервиса (метка пространства для публичного шлюза, статический том на NFS, таймаут маршрута), и зависимость `aifolio-chart` из публичного OCI-реестра `oci://ghcr.io/beatlezhis`. Копии чарта в репозитории нет: Argo CD сам запускает `helm dependency build`, когда `charts/` пуст, и тянет опубликованный пакет. Поэтому пакет `ghcr.io/beatlezhis/aifolio-chart` должен оставаться публичным, а версия установки — это версия зависимости в `Chart.yaml` (значения тег образа не закрепляют).

Перевод на новый релиз — одна команда; она берёт тег, проверяет, что пакет опубликован, поднимает `version` зависимости и `appVersion`, проверяет рендер и, с `--push`, отправляет:

```bash
deploy/homelab/argocd-sync.sh vX.Y.Z          # подготовить коммит
deploy/homelab/argocd-sync.sh vX.Y.Z --push   # подготовить, закоммитить и отправить
```

Арго CD подхватывает push при следующей сверке. [`deploy/helm/environments/home-lab.yaml`](deploy/helm/environments/home-lab.yaml) остаётся образцом значений для проверок рендера; развёрнутая копия — `values.yaml` в GitLab-проекте, и меняют окружение там.

### Kustomize

`kubectl apply -k deploy/k8s` остаётся для быстрой проверки без чарта; набор эквивалентен чарту с включёнными кластером PostgreSQL, ExternalSecret и Ingress.

## Лимиты запросов

Сервис ограничивает запросы на клиента за окно времени отдельно для входа, MCP-эндпоинта и HTTP API. Превысивший лимит получает `429` с заголовком `Retry-After`; после окна доступ возвращается сам. Счётчики живут в базе, поэтому реплики за одним балансировщиком тратят один бюджет. Клиент — адрес запроса; для запросов с токеном — подключение (токен), так что агенты одного адреса не делят лимит. По умолчанию лимиты выключены (`0`).

| Переменная | По умолчанию | Смысл |
|---|---|---|
| `AIFOLIO_RATELIMIT_WINDOW` | 1m | окно |
| `AIFOLIO_RATELIMIT_LOGIN` | 0 | попыток входа на клиента за окно (0 — без лимита) |
| `AIFOLIO_RATELIMIT_MCP` | 0 | запросов к `/mcp` за окно; запросы без токена считаются по адресу |
| `AIFOLIO_RATELIMIT_API` | 0 | запросов к `/api/v1/…` за окно |
| `AIFOLIO_TRUSTED_PROXIES` | — | сети прокси (CIDR, через запятую), чей `X-Forwarded-For` называет клиента |

За прокси (HTTPRoute, ingress) обязательно укажите `AIFOLIO_TRUSTED_PROXIES` — иначе все запросы через прокси считаются одним клиентом, и лимит превращается в общую блокировку. Признак: `aifolio_ratelimit_clients` не поднимается выше 1. В чарте — блок `rateLimit` (`trustedProxies` — адреса подов Gateway).

## Метрики

`GET /metrics` на хосте приложения отдаёт Prometheus-формат (без токена; в Kubernetes доступ ограничивает NetworkPolicy — `networkPolicy.metricsNamespaces`, а `serviceMonitor.enabled` создаёт ServiceMonitor для Prometheus Operator):

| Метрика | Смысл |
|---|---|
| `aifolio_builds_queued`, `aifolio_builds_running` | длина очереди и число выполняющихся сборок — читаются из базы при каждом scrape, одинаковы на всех репликах |
| `aifolio_queue_oldest_queued_age_seconds` | возраст старейшей сборки в очереди (0, если очередь пуста) |
| `aifolio_renders_total{outcome}`, `aifolio_render_duration_seconds{outcome}` | число и длительность сборок по исходу: `succeeded`, `failed`, `cancelled` |
| `aifolio_published_page_bytes` | размер опубликованных страниц (гистограмма) |
| `aifolio_http_responses_total{surface,code}` | ответы по поверхности (`api`, `mcp`, `web`, `reader`, `other`) и коду: отказы доступа — `401`/`403`, внутренние ошибки — `5xx` |

В метках только фиксированные словари: идентификаторы пользователей, артефактов, сборок и токенов в них не попадают. Примеры запросов: отказы доступа — `sum by (surface) (rate(aifolio_http_responses_total{code=~"401|403"}[5m]))`, доля неудачных рендеров — `sum(rate(aifolio_renders_total{outcome="failed"}[15m])) / sum(rate(aifolio_renders_total[15m]))`.

### Дашборд Grafana

Для Prometheus Operator дашборд и сбор метрик включаются `serviceMonitor.enabled`, для VictoriaMetrics (`vmagent`) — `vmServiceScrape.enabled` (VMServiceScrape для API и, в cluster-режиме, воркера).

Чарт кладёт готовый дашборд **AIFolio** (`deploy/helm/aifolio-chart/dashboards/aifolio.json`) ConfigMap'ом с меткой `grafana_dashboard: "1"` (блок `dashboards` в values): sidecar Grafana из kube-prometheus-stack (`grafana.sidecar.dashboards.enabled`) подхватывает его сам и переимпортирует при каждом изменении чарта. На панели: очередь и возраст старейшей сборки, исходы и длительность рендера, доля неудач, отказы доступа и ошибки по поверхностям, размер страниц, клиенты под лимитом; пороги — растущая очередь, старейшая сборка > 5/15 мин, доля неудач 10 %/30 %, ошибки 5xx.

Запросы дашборда проверяются против настоящего Prometheus: `deploy/helm/test-dashboard.sh http://localhost:9091 --data` — на compose-стенде (там есть `prometheus` и `grafana` с провижинингом того же файла).

## Резервное копирование и проверка целостности

Хранилище проверяется командой `aifolio storage verify`: она только читает и сверяет метаданные с телами — у каждой опубликованной ревизии есть тело нужного размера, все объекты, на которые ссылаются сборки, на месте, лишних объектов нет. При расхождении печатается список и возвращается код 1.

```bash
# compose-стенд
docker compose -f deploy/compose.yaml run --rm api storage verify
# Kubernetes: в поде с теми же ConfigMap и Secret
kubectl -n aifolio exec deploy/aifolio -- /usr/local/bin/aifolio storage verify
```

Копия — это база и тела из одного момента: `pg_dump` (или файл SQLite) плюс каталог тел, таблица `blobs` в дампе PostgreSQL или синхронизация S3-бакета; секреты копируются отдельно. Порядок действий для всех трёх пресетов хранения, остановка записи, восстановление и проверка на compose-стенде — в [runbook](docs/runbook-backup.md).

## Основные переменные

| Переменная | По умолчанию | Смысл |
|---|---|---|
| `AIFOLIO_PUBLIC_BASE_URL` | — | публичный origin; обязателен для `serve` |
| `AIFOLIO_PUBLIC_HOSTS` | — | хосты, где доступен только reader |
| `AIFOLIO_META_SQLITE_PATH` | `data/aifolio.db` | файл SQLite |
| `AIFOLIO_BLOB_DISK_DIR` | `data/blobs` | каталог blob-ов |
| `AIFOLIO_BUILD_EXECUTOR` | `local` | `local` или `k8sjob` |
| `AIFOLIO_BUILD_MAX_RUNNING` | 2 | параллельных сборок |
| `AIFOLIO_MAX_ARTIFACTS_PER_USER` | 200 | квота |
| `AIFOLIO_MAX_BYTES_PER_USER` | 512 MiB | квота |
| `AIFOLIO_MAX_VERSIONS_PER_ARTIFACT` | 10 | сколько ревизий хранят содержимое (0 — без лимита) |
| `AIFOLIO_RETENTION_INTERVAL` | 1h | период прохода обслуживания воркера (0 — выключен) |
| `AIFOLIO_RETENTION_FAILED_BUILDS` | 168h | сколько хранить тело и текст ошибки неудачных сборок (0 — вечно) |
| `AIFOLIO_RETENTION_CLOSED_ARTIFACTS` | 720h | окно восстановления закрытой ссылки, затем удаление насовсем |
| `AIFOLIO_RETENTION_ORPHAN_GRACE` | 1h | сколько живёт объект без ссылок, прежде чем проход его удалит |
| `AIFOLIO_RATELIMIT_LOGIN` / `_MCP` / `_API` | 0 | лимиты запросов на клиента за `AIFOLIO_RATELIMIT_WINDOW` (см. «Лимиты запросов») |

Полный список — в `internal/config/config.go`; невалидная конфигурация останавливает запуск с перечнем ошибок.

## Разработка

```bash
go build ./... && go vet ./... && go test ./...
AIFOLIO_IT=1 go test ./internal/store/...        # интеграция с Postgres/MinIO (Docker)
AIFOLIO_LDAP_IT=1 go test ./internal/auth/ldap/  # интеграция с OpenLDAP (Docker)
```

## Статус и планы

Готово: публикация через MCP и HTTP, конвейер с local/k8s-job executor'ами, reader, дашборд с токенами и ревизиями, три пресета хранения, PAT + OIDC/Keycloak + LDAP, приветственный документ, миграции, образы и манифесты.

Что не проверено и что дальше — в [ROADMAP.md](ROADMAP.md). Инструкции для агентов, работающих с кодом, — в [AGENTS.md](AGENTS.md).
