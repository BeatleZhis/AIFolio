---
title: Настройки AIFOLIO_*
weight: 42
---

> Сгенерировано тестом TestReferenceConfig — не правьте руками: `AIFOLIO_DOCS_UPDATE=1 go test ./... -run Reference`.

Все переменные окружения, которые читает сервис: значение по умолчанию, смысл и проверка при старте.

Каждая настройка сервиса — переменная окружения с префиксом `AIFOLIO_`. В Helm-чарте почти у каждой есть поле (см. [Справочник чарта]({{< relref "/docs/reference/chart.md" >}})); любая не-секретная может идти через `config`, а секретные — ключами `AIFOLIO_*` в Secret приложения. Невалидная конфигурация останавливает запуск с перечнем ошибок.

Имена и значения по умолчанию прочитаны из `internal/config/config.go`; «Проверка» — сообщение, с которым сервис откажется стартовать.

| Переменная | По умолчанию | Смысл | Проверка |
|---|---|---|---|
| `AIFOLIO_PUBLIC_BASE_URL` | — | Публичный origin сервиса; обязателен для serve. | AIFOLIO_DEV_LOGIN_EMAIL is only allowed when AIFOLIO_PUBLIC_BASE_URL is on loopback; AIFOLIO_PUBLIC_BASE_URL is required; AIFOLIO_PUBLIC_BASE_URL must be an absolute http(s) URL |
| `AIFOLIO_PUBLIC_HOSTS` | — | Хосты, где доступен только reader (через запятую); первый — адрес документов в ссылках. |  |
| `AIFOLIO_LISTEN_ADDR` | `:8080` | Адрес, на котором сервис слушает HTTP. |  |
| `AIFOLIO_WORKER_LISTEN_ADDR` | `:9090` | Адрес, на котором воркер отдаёт /metrics; пусто — выключено. |  |
| `AIFOLIO_LOG_LEVEL` | `info` | Уровень журнала: debug, info, warn, error. |  |
| `AIFOLIO_TRANSFER_SECRET` | — | Секрет подписи capability-токенов Job'ов рендера (от 32 символов); нужен в режиме cluster. | AIFOLIO_TRANSFER_SECRET must be at least 32 characters |
| `AIFOLIO_META_DRIVER` | `sqlite` | Хранилище метаданных: sqlite или postgres. | AIFOLIO_BLOB_DRIVER=postgres requires AIFOLIO_META_DRIVER=postgres |
| `AIFOLIO_META_SQLITE_PATH` | `data/aifolio.db` | Файл базы SQLite (пресет по умолчанию). |  |
| `AIFOLIO_META_POSTGRES_DSN` | — | Строка подключения PostgreSQL (пресет postgres). | AIFOLIO_META_POSTGRES_DSN is required |
| `AIFOLIO_BLOB_DRIVER` | `disk` | Хранилище тел: disk, postgres или s3. | AIFOLIO_BLOB_DRIVER=postgres requires AIFOLIO_META_DRIVER=postgres |
| `AIFOLIO_BLOB_DISK_DIR` | `data/blobs` | Каталог тел на диске (пресет disk). |  |
| `AIFOLIO_BLOB_INLINE_MAX` | 256 KiB | Тела меньше этого размера хранятся в строке метаданных, а не в хранилище тел. | AIFOLIO_BLOB_INLINE_MAX must not be negative |
| `AIFOLIO_BLOB_S3_ENDPOINT` | — | Адрес S3-совместимого хранилища. | AIFOLIO_BLOB_S3_ENDPOINT and AIFOLIO_BLOB_S3_BUCKET are required |
| `AIFOLIO_BLOB_S3_BUCKET` | — | Бакет S3. | AIFOLIO_BLOB_S3_ENDPOINT and AIFOLIO_BLOB_S3_BUCKET are required |
| `AIFOLIO_BLOB_S3_REGION` | `us-east-1` | Регион S3. |  |
| `AIFOLIO_BLOB_S3_ACCESS_KEY` | — | Ключ доступа к S3 (пресет s3). | AIFOLIO_BLOB_S3_ACCESS_KEY and AIFOLIO_BLOB_S3_SECRET_KEY are required |
| `AIFOLIO_BLOB_S3_SECRET_KEY` | — | Секретный ключ S3. | AIFOLIO_BLOB_S3_ACCESS_KEY and AIFOLIO_BLOB_S3_SECRET_KEY are required |
| `AIFOLIO_BLOB_S3_PATH_STYLE` | true | Использовать path-style адресацию (http://host/bucket/key) — нужно для MinIO и Ceph. |  |
| `AIFOLIO_MAX_SOURCE_BYTES` | 20 MiB | Максимальный размер загрузки. |  |
| `AIFOLIO_MAX_HTML_BYTES` | 50 MiB | Максимальный размер готовой страницы. |  |
| `AIFOLIO_MAX_QUEUED` | 20 | Сколько сборок аккаунта могут ждать в очереди; сверх — busy с Retry-After. |  |
| `AIFOLIO_MAX_ARTIFACTS_PER_USER` | 200 | Квота: артефактов у одного владельца. |  |
| `AIFOLIO_MAX_BYTES_PER_USER` | 536870912 | Квота: байты тел (исходники и результаты) у одного владельца. |  |
| `AIFOLIO_MAX_VERSIONS_PER_ARTIFACT` | 10 | Сколько ревизий артефакта хранят содержимое (0 — без лимита). |  |
| `AIFOLIO_RETRY_AFTER` | 30000000000 | Значение Retry-After у ответа busy. |  |
| `AIFOLIO_BUILD_EXECUTOR` | `local` | Кто рендерит: local (в процессе воркера) или k8sjob (Job в кластере). |  |
| `AIFOLIO_BUILD_QUARTO_BIN` | `quarto` | Исполняемый файл Quarto для исполнителя local. |  |
| `AIFOLIO_BUILD_VENDOR_DIR` | — | Каталог с закреплёнными JS-ассетами (Plotly, Vega, MathJax) для страниц; в образе — /opt/vendor. |  |
| `AIFOLIO_BUILD_WRAPPER` | `offline` | Обёртка seccomp, запрещающая рендеру сеть (offline), если она есть в PATH. |  |
| `AIFOLIO_BUILD_MAX_RUNNING` | 2 | Сколько сборок воркер выполняет одновременно. | AIFOLIO_BUILD_MAX_RUNNING must be positive |
| `AIFOLIO_BUILD_RENDER_TIMEOUT` | 120000000000 | Сколько может длиться один рендер. |  |
| `AIFOLIO_BUILD_TOTAL_DEADLINE` | 600000000000 | Предел всей сборки от старта до результата. |  |
| `AIFOLIO_BUILD_POLL_INTERVAL` | 3000000000 | Как часто воркер опрашивает очередь. |  |
| `AIFOLIO_BUILD_STAGING_TTL` | 600000000000 | Сколько ждать завершения загрузки исходника, прежде чем пометить сборку failed. |  |
| `AIFOLIO_BUILD_K8S_NAMESPACE` | `aifolio` | Пространство, в котором воркер создаёт Job'ы рендера. | AIFOLIO_BUILD_K8S_NAMESPACE, AIFOLIO_BUILD_K8S_RENDERER_IMAGE, AIFOLIO_BUILD_K8S_TRANSFER_IMAGE and AIFOLIO_BUILD_TRANSFER_URL are required |
| `AIFOLIO_BUILD_K8S_RENDERER_IMAGE` | — | Образ с Quarto для контейнера render (по умолчанию из чарта). | AIFOLIO_BUILD_K8S_NAMESPACE, AIFOLIO_BUILD_K8S_RENDERER_IMAGE, AIFOLIO_BUILD_K8S_TRANSFER_IMAGE and AIFOLIO_BUILD_TRANSFER_URL are required |
| `AIFOLIO_BUILD_K8S_TRANSFER_IMAGE` | — | Образ для контейнеров fetch и upload. | AIFOLIO_BUILD_K8S_NAMESPACE, AIFOLIO_BUILD_K8S_RENDERER_IMAGE, AIFOLIO_BUILD_K8S_TRANSFER_IMAGE and AIFOLIO_BUILD_TRANSFER_URL are required |
| `AIFOLIO_BUILD_K8S_SERVICE_ACCOUNT` | `aifolio-build` | ServiceAccount Job'ов рендера; Role для создания Job'ы выдаёт воркеру чарт. |  |
| `AIFOLIO_BUILD_K8S_IMAGE_PULL_SECRETS` | — | Имена Secret'ов для pulls образов Job'ов рендера (приватный форк пакетов). |  |
| `AIFOLIO_BUILD_TRANSFER_URL` | — | Адрес внутреннего API, куда Job'ы сдают результаты (для исполнителя k8sjob). | AIFOLIO_BUILD_K8S_NAMESPACE, AIFOLIO_BUILD_K8S_RENDERER_IMAGE, AIFOLIO_BUILD_K8S_TRANSFER_IMAGE and AIFOLIO_BUILD_TRANSFER_URL are required |
| `AIFOLIO_RETENTION_INTERVAL` | 3600000000000 | Период прохода обслуживания воркера (0 — выключен). | AIFOLIO_RETENTION_INTERVAL must not be negative |
| `AIFOLIO_RETENTION_FAILED_BUILDS` | 604800000000000 | Сколько хранить тело и текст ошибки неудачных сборок (0 — вечно). | AIFOLIO_RETENTION_FAILED_BUILDS must not be negative |
| `AIFOLIO_RETENTION_CLOSED_ARTIFACTS` | 2592000000000000 | Окно восстановления закрытой ссылки; затем артефакт удаляется насовсем. | AIFOLIO_RETENTION_CLOSED_ARTIFACTS must be positive |
| `AIFOLIO_RETENTION_ORPHAN_GRACE` | 3600000000000 | Сколько живёт объект хранилища без ссылок, прежде чем проход его удалит. | AIFOLIO_RETENTION_ORPHAN_GRACE must be positive |
| `AIFOLIO_RETENTION_AUDIT` | 31536000000000000 | Сколько хранить записи аудита действий (0 — вечно). | AIFOLIO_RETENTION_AUDIT must not be negative |
| `AIFOLIO_RATELIMIT_WINDOW` | 60000000000 | Окно лимитов запросов. | AIFOLIO_RATELIMIT_WINDOW must be positive when a limit is set |
| `AIFOLIO_RATELIMIT_LOGIN` | 0 | Попыток входа на клиента за окно (0 — без лимита). | AIFOLIO_RATELIMIT_LOGIN, _MCP and _API must not be negative |
| `AIFOLIO_RATELIMIT_MCP` | 0 | Запросов к /mcp на клиента за окно (0 — без лимита); запросы без токена считаются по адресу. |  |
| `AIFOLIO_RATELIMIT_API` | 0 | Запросов к /api/v1 на клиента за окно (0 — без лимита). |  |
| `AIFOLIO_TRUSTED_PROXIES` | — | Сети прокси (CIDR, через запятую), чей X-Forwarded-For называет клиента. | AIFOLIO_TRUSTED_PROXIES must list networks (CIDR or address) |
| `AIFOLIO_AUTH_SESSION_SECRET` | — | Секрет подписи cookie сессии дашборда (от 32 символов); обязателен, когда включён вход в дашборд. | AIFOLIO_AUTH_SESSION_SECRET must be at least 32 characters when a login provider is enabled |
| `AIFOLIO_DEV_LOGIN_EMAIL` | — | Вход без пароля для этого аккаунта — только на loopback, для разработки. | AIFOLIO_DEV_LOGIN_EMAIL is only allowed when AIFOLIO_PUBLIC_BASE_URL is on loopback |
| `AIFOLIO_AUTH_SESSION_TTL` | 2592000000000000 | Срок жизни сессии дашборда. |  |
| `AIFOLIO_AUTH_LOGIN_PROVIDERS` | — | Способы входа в дашборд через запятую: password, oidc, ldap. |  |
| `AIFOLIO_AUTH_BOOTSTRAP_ADMIN_EMAIL` | — | Email первого администратора, создаваемого при старте; задаётся вместе с паролем. | AIFOLIO_AUTH_BOOTSTRAP_ADMIN_EMAIL must be an email |
| `AIFOLIO_AUTH_BOOTSTRAP_ADMIN_PASSWORD` | — | Пароль первого администратора (в чарте — из Secret); в values его не пишут. | AIFOLIO_AUTH_BOOTSTRAP_ADMIN_PASSWORD must be 8 to 1024 characters |
| `AIFOLIO_AUTH_PASSWORD_MAX_FAILURES` | 5 | Сколько неудачных входов подряд блокируют аккаунт. | AIFOLIO_AUTH_PASSWORD_MAX_FAILURES must not be negative |
| `AIFOLIO_AUTH_PASSWORD_LOCK_FOR` | 900000000000 | На сколько блокируется аккаунт после серии неудачных входов. | AIFOLIO_AUTH_PASSWORD_LOCK_FOR must not be negative |
| `AIFOLIO_AUTH_ADMIN_EMAILS` | — | Адреса администраторов (через запятую); дополняют роли из групп IdP. |  |
| `AIFOLIO_OIDC_ISSUER` | — | Issuer провайдера OIDC (например, realm Keycloak). | AIFOLIO_OIDC_ISSUER, AIFOLIO_OIDC_CLIENT_ID and AIFOLIO_OIDC_CLIENT_SECRET are required |
| `AIFOLIO_OIDC_CLIENT_ID` | — | Client ID у провайдера OIDC. | AIFOLIO_OIDC_ISSUER, AIFOLIO_OIDC_CLIENT_ID and AIFOLIO_OIDC_CLIENT_SECRET are required |
| `AIFOLIO_OIDC_CLIENT_SECRET` | — | Секрет клиента OIDC (секретное). | AIFOLIO_OIDC_ISSUER, AIFOLIO_OIDC_CLIENT_ID and AIFOLIO_OIDC_CLIENT_SECRET are required |
| `AIFOLIO_OIDC_SCOPES` | — | Области запроса у провайдера OIDC. |  |
| `AIFOLIO_OIDC_ROLE_CLAIM` | `groups` | Claim с ролями/группами (строка или массив строк). |  |
| `AIFOLIO_OIDC_ALLOW_SIGNUP` | true | Создавать аккаунт при первом входе через IdP. |  |
| `AIFOLIO_LDAP_URL` | — | Адрес каталога: ldap://host:389 или ldaps://host:636. | AIFOLIO_LDAP_URL and AIFOLIO_LDAP_BASE_DN are required |
| `AIFOLIO_LDAP_BIND_DN` | — | DN сервисного аккаунта для поиска в каталоге. |  |
| `AIFOLIO_LDAP_BIND_PASSWORD` | — | Пароль сервисного аккаунта каталога (секретное). |  |
| `AIFOLIO_LDAP_BASE_DN` | — | База поиска пользователей каталога. | AIFOLIO_LDAP_URL and AIFOLIO_LDAP_BASE_DN are required |
| `AIFOLIO_LDAP_USER_FILTER` | `(uid=%s)` | Фильтр поиска пользователя (%s — то, что введено в поле «Имя пользователя»). |  |
| `AIFOLIO_LDAP_GROUP_BASE_DN` | — | База поиска групп. |  |
| `AIFOLIO_LDAP_GROUP_FILTER` | `(member=%s)` | Фильтр групп, в которых состоит пользователь (%s — его DN). |  |
| `AIFOLIO_LDAP_STARTTLS` | true | Начинать TLS на ldap:// (по умолчанию включено). |  |
| `AIFOLIO_LDAP_INSECURE_SKIP_VERIFY` | false | Не проверять сертификат каталога (самоподписанный) — осознанный выбор. |  |
| `AIFOLIO_LDAP_ROLE_GROUPS` | — | Соответствие групп ролям через запятую: ГРУППА=РОЛЬ. |  |

## Пресеты хранения

| Пресет | Переменные | Когда |
|---|---|---|
| SQLite + диск (по умолчанию) | `AIFOLIO_META_DRIVER=sqlite`, `AIFOLIO_BLOB_DRIVER=disk` | разработка, один узел |
| Postgres (метаданные) + S3 | `AIFOLIO_META_DRIVER=postgres`, `AIFOLIO_BLOB_DRIVER=s3` | прод; исходники и HTML в бакете |
| Всё в Postgres | `AIFOLIO_META_DRIVER=postgres`, `AIFOLIO_BLOB_DRIVER=postgres` | нет S3, скромные объёмы |

## Что считает квота

Исходник списывается при публикации и при каждом обновлении, результат рендера — при успехе сборки; у `html` одно тело на ревизию — списывается один раз ([Квоты и лимиты]({{< relref "/docs/learn/quotas.md" >}})).
