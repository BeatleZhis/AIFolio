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
| Удаление | ссылка закрывается сразу, восстановление 30 дней |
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
| Личный токен (`afp_…`) | агенты | страница «Подключения» или `aifolio token create`; хранится только sha256 |
| OIDC (любой IdP, вкл. Keycloak) | вход в дашборд и OAuth 2.1 для `/mcp` | `AIFOLIO_AUTH_LOGIN_PROVIDERS=oidc`, `OIDC_ISSUER/CLIENT_ID/CLIENT_SECRET` |
| LDAP / AD | вход в дашборд | `AIFOLIO_AUTH_LOGIN_PROVIDERS=ldap`, `LDAP_URL`, `LDAP_BASE_DN`, … |

Сервис выступает resource server: MCP-клиент получает токен у IdP (PKCE), сервис проверяет подпись, `iss`, `aud` и срок. Роли берутся из claim `groups` (настраивается; вложенные `realm_access.roles` Keycloak understood). Админы перечисляются в `AIFOLIO_AUTH_ADMIN_EMAILS`.

## Хранилище

| Пресет | Переменные | Когда |
|---|---|---|
| SQLite + диск (по умолчанию) | `META_DRIVER=sqlite`, `BLOB_DRIVER=disk` | разработка, один узел |
| Postgres (метаданные) + S3 | `META_DRIVER=postgres`, `BLOB_DRIVER=s3` | прод; исходники и HTML в бакете |
| Всё в Postgres | `BLOB_DRIVER=postgres` | нет S3, modest объёмы |

Тела меньше `BLOB_INLINE_MAX` (256 KiB) лежат в строке метаданных, остальные — в blob-сторе; ключи неизменяемые (`documents/<артефакт>/<сборка>/source.qmd`, `results/<сборка>/index.html`).

## Конвейер сборки

- `BUILD_EXECUTOR=local` — воркер рендерит сам (разработка, compose). Изоляции от рендера нет.
- `BUILD_EXECUTOR=k8sjob` — воркер создаёт Job: init `fetch` → `render` (образ с Quarto под seccomp-фильтром без сети) → sidecar `upload`. Контейнеры общаются с внутренним API по HMAC-capability одной сборки (`/internal/builds/{id}/…`, 410 после дедлайна); рендер не получает ни токенов, ни ServiceAccount token.

## Образы и релизы

Оба образа собирает GitHub Actions (§.github/workflows/images.yml§) и публикует в GitHub Packages:

| Событие | Образы | Теги |
|---|---|---|
| push в ветку §dev…§ | §ghcr.io/beatlezhis/aifolio§, §ghcr.io/beatlezhis/aifolio-renderer§ | хэш коммита |
| push тега §vX.Y.Z§ | те же | §X.Y.Z§ и §latest§ (у пре-релизов §latest§ не бывает) |

Сборка идёт под §linux/amd64§ и §linux/arm64§; Go кросс-компилируется на машине сборки, под эмуляцией выполняются только шаги Debian. Ничего не публикуется, пока оба образа не пройдут дымовую проверку: версия в бинарнике, наличие Quarto, обёртки и ассетов, рендер пробного документа и отказ в сети у рендера.

Репозиторий приватный, поэтому пакеты тоже приватные: для §docker pull§ нужен вход в ghcr.io с токеном, у которого есть §read:packages§, а в кластере — §imagePullSecret§.

Локальная сборка (нужен BuildKit):

§§§bash
docker build --target runtime  -t aifolio:dev --build-arg VERSION="$(git rev-parse --short HEAD)" .
docker build --target renderer -t aifolio-renderer:dev --build-arg VERSION="$(git rev-parse --short HEAD)" .
§§§

## Kubernetes

```bash
docker build --target runtime -t <registry>/aifolio:VERSION .
docker build --target renderer -t <registry>/aifolio-renderer:VERSION .
kubectl apply -k deploy/k8s      # правьте host'ы и образы в deploy/k8s
```

В комплекте: Namespace, CNPG Cluster, ConfigMap, пример External Secret, RBAC (воркер создаёт Jobs; Jobs работают без токена), Deployment api (2 реплики) и worker, Ingress для приложения и отдельный для reader'а (срезает Cookie/Authorization), NetworkPolicy, PDB. Миграции — idempotent initContainer под advisory lock.

Секреты (не в Git): `AIFOLIO_META_POSTGRES_DSN`, `AIFOLIO_BLOB_S3_ACCESS_KEY/SECRET_KEY`, `AIFOLIO_TRANSFER_SECRET`, `AIFOLIO_AUTH_SESSION_SECRET`, `AIFOLIO_OIDC_CLIENT_SECRET`.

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
