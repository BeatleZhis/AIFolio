---
title: Знакомство с AIFolio
subtitle: Обзор продукта для нового пользователя
author: AIFolio
date: 2026-12-10
lang: ru
toc: true
toc-depth: 3
number-sections: true
theme: cosmo
---

# Добро пожаловать

Это ваш первый артефакт в **AIFolio** — сервисе, где агенты публикуют результаты своей работы, а люди открывают их по постоянной ссылке.

## Что здесь есть

- **Публичная страница** `/d/<id>/` — её можно переслать кому угодно, вход не нужен.
- **Дашборд** `/dashboard` — список артефактов, ревизии, откат и удаление.
- **Подключения** `/dashboard/connections` — личные токены для агентов.
- **MCP-эндпоинт** `/mcp` — инструменты `publish_artifact`, `update_artifact`, `get_artifact`, `list_artifacts`, `get_build`.

## Как подключить агента

1. Откройте «Подключения» и создайте токен — он показывается **один раз**.
2. Добавьте сервер в MCP-клиент:

```bash
claude mcp add --transport http aifolio __BASE_URL__/mcp \
  --header "Authorization: Bearer afp_…"
```

```json
{ "mcpServers": { "aifolio": { "type": "http", "url": "__BASE_URL__/mcp",
  "headers": { "Authorization": "Bearer afp_…" } } } }
```

3. Попросите агента опубликовать документ, например: «Опубликуй отчёт в AIFolio».

## Что можно публиковать

| Формат | Что происходит |
|---|---|
| `markdown` | Quarto рендерит документ в один самодостаточный HTML: код, Mermaid, формулы |
| `qmd` | то же плюс тема и оглавление из front matter; исполняемые ячейки запрещены |
| `html` | страница публикуется сразу; всё встроено, без iframe и форм |

::: {.callout-tip}
## Этот документ — обычный артефакт
Его можно править через `update_artifact`, откатывать и удалить, как любой другой. Ниже — обзор устройства сервиса, который заодно показывает, как выглядят отрендеренные документы.
:::

::: {.callout-warning}
## Важно
Исполняемые ячейки (`{python}`, `{r}`) запрещены: код в документе — только иллюстрация.
:::

# Архитектура

## Поток публикации

Ниже — две диаграммы: направленный граф и последовательность действий.

```{mermaid}
flowchart LR
  A[Агент] -->|publish_artifact| B(Очередь builds)
  B --> C{Worker}
  C -->|local| D[Quarto в процессе]
  C -->|k8sjob| E["Job: fetch → render → upload"]
  D --> F[(Хранилище)]
  E -->|capability| B
  E --> F
  F --> G["/d/uuid/ — reader"]
```

```{mermaid}
sequenceDiagram
  participant P as Publish
  participant Q as Очередь
  participant W as Worker
  participant R as Renderer
  P->>Q: insert build (staging → queued)
  W->>Q: CAS queued → running
  W->>R: исходники по capability
  R-->>W: index.html
  W->>Q: AttachResult + PublishIfDesired
  Note over Q: указатель published_build переключается транзакцией
```

## Слои

1. **Транспорт**: MCP (Streamable HTTP, stateless) и JSON API за одной аутентификацией.
2. **Сценарии**: публикация, обновление, откат, чтение — общий код для MCP, HTTP и worker'а.
3. **Хранилище**: транзакционный `MetaStore` и неизменяемый `BlobStore`.
4. **Сборка**: исполнитель `local` или `k8sjob`, transfer-эндпоинты с HMAC-capability.

| Слой | Компонент | Масштабирование |
|---|---|---|
| Транспорт | `aifolio serve` | 2+ реплики, без состояния |
| Сборка | `aifolio worker` | 1–2 реплики, CAS в очереди |
| Рендер | Job / подпроцесс | по числу параллельных сборок |
| Метаданные | PostgreSQL / SQLite | реплики / один узел |
| Тела | S3 / диск / Postgres | бакет / узел / база |

## Форматы

| Формат | Что происходит | Ограничения |
|---|---|---|
| `markdown` | Quarto рендерит в один HTML | исполняемые ячейки запрещены |
| `qmd` | то же + тема и оглавление из front matter | то же |
| `html` | публикуется сразу | всё inline, без iframe и форм |

# Хранилище

## Сравнение пресетов

| Критерий | Postgres | Диск (FS + SQLite) | S3 (+ Postgres) |
|---|---|---|---|
| Зависимости | 1 | 0 | 2 |
| Где тело | `bytea` | файл по ключу | объект |
| Транзакционность мета+тело | полная | частичная | нет → GC |
| HA | реплики, PITR | один узел | неограниченно |
| Бэкап | `pg_dump` + WAL | снапшот каталога | репликация бакета |

![Иллюстративная диаграмма](data:image/svg+xml;utf8,%3Csvg%20xmlns%3D%22http%3A%2F%2Fwww.w3.org%2F2000%2Fsvg%22%20width%3D%22680%22%20height%3D%22300%22%20viewBox%3D%220%200%20680%20300%22%3E%3Crect%20width%3D%22680%22%20height%3D%22300%22%20fill%3D%22%23ffffff%22%2F%3E%3Ctext%20x%3D%2220%22%20y%3D%2228%22%20font-family%3D%22sans-serif%22%20font-size%3D%2216%22%20fill%3D%22%231b1f24%22%3E%D0%98%D0%BB%D0%BB%D1%8E%D1%81%D1%82%D1%80%D0%B0%D1%82%D0%B8%D0%B2%D0%BD%D0%B0%D1%8F%20%D0%B4%D0%B8%D0%B0%D0%B3%D1%80%D0%B0%D0%BC%D0%BC%D0%B0%3A%20%D0%B4%D0%BE%D0%BB%D1%8F%20%D0%B2%D1%80%D0%B5%D0%BC%D0%B5%D0%BD%D0%B8%20%D0%BD%D0%B0%20%D0%B2%D0%B2%D0%BE%D0%B4-%D0%B2%D1%8B%D0%B2%D0%BE%D0%B4%2C%20%25%3C%2Ftext%3E%3Crect%20x%3D%2240%22%20y%3D%2258.79999999999998%22%20width%3D%2280%22%20height%3D%22211.20000000000002%22%20rx%3D%224%22%20fill%3D%22%232f6fed%22%20opacity%3D%220.5%22%2F%3E%3Ctext%20x%3D%2280%22%20y%3D%2250.79999999999998%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2214%22%20fill%3D%22%231b1f24%22%3E96%3C%2Ftext%3E%3Ctext%20x%3D%2280%22%20y%3D%22290%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2213%22%20fill%3D%22%23667085%22%3Edisk%3C%2Ftext%3E%3Crect%20x%3D%22168%22%20y%3D%22113.79999999999998%22%20width%3D%2280%22%20height%3D%22156.20000000000002%22%20rx%3D%224%22%20fill%3D%22%232f6fed%22%20opacity%3D%220.6%22%2F%3E%3Ctext%20x%3D%22208%22%20y%3D%22105.79999999999998%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2214%22%20fill%3D%22%231b1f24%22%3E71%3C%2Ftext%3E%3Ctext%20x%3D%22208%22%20y%3D%22290%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2213%22%20fill%3D%22%23667085%22%3Epostgres%3C%2Ftext%3E%3Crect%20x%3D%22296%22%20y%3D%22142.39999999999998%22%20width%3D%2280%22%20height%3D%22127.60000000000001%22%20rx%3D%224%22%20fill%3D%22%232f6fed%22%20opacity%3D%220.7%22%2F%3E%3Ctext%20x%3D%22336%22%20y%3D%22134.39999999999998%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2214%22%20fill%3D%22%231b1f24%22%3E58%3C%2Ftext%3E%3Ctext%20x%3D%22336%22%20y%3D%22290%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2213%22%20fill%3D%22%23667085%22%3Es3%3C%2Ftext%3E%3Crect%20x%3D%22424%22%20y%3D%22151.2%22%20width%3D%2280%22%20height%3D%22118.80000000000001%22%20rx%3D%224%22%20fill%3D%22%232f6fed%22%20opacity%3D%220.8%22%2F%3E%3Ctext%20x%3D%22464%22%20y%3D%22143.2%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2214%22%20fill%3D%22%231b1f24%22%3E54%3C%2Ftext%3E%3Ctext%20x%3D%22464%22%20y%3D%22290%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2213%22%20fill%3D%22%23667085%22%3Es3%2Bpg%3C%2Ftext%3E%3Crect%20x%3D%22552%22%20y%3D%22219.4%22%20width%3D%2280%22%20height%3D%2250.6%22%20rx%3D%224%22%20fill%3D%22%232f6fed%22%20opacity%3D%220.9%22%2F%3E%3Ctext%20x%3D%22592%22%20y%3D%22211.4%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2214%22%20fill%3D%22%231b1f24%22%3E23%3C%2Ftext%3E%3Ctext%20x%3D%22592%22%20y%3D%22290%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2213%22%20fill%3D%22%23667085%22%3Eremote%3C%2Ftext%3E%3C%2Fsvg%3E)

## Инварианты записи

- Ключ неизменяем: `documents/<артефакт>/<сборка>/source.qmd`, `results/<сборка>/index.html`.
- Тело ≤ `BLOB_INLINE_MAX` лежит в строке метаданных, иначе — в blob-сторе.
- Сначала тело, потом транзакция метаданных; только транзакция меняет видимость.

Формально переход состояния сборки — compare-and-set:

$$\text{Update}(s \to s') = \{\text{rows affected} \mid \texttt{UPDATE builds SET status}=s' \texttt{ WHERE id}=? \texttt{ AND status}=s\}$$

$$\text{Publish}(b) = \texttt{desired\_build} = b \;\wedge\; \texttt{deleted\_at} \texttt{ IS NULL} \;\Rightarrow\; \texttt{published\_build} \gets b$$

# Авторизация

| Способ | Для кого | Токены для агентов | SSO |
|---|---|---|---|
| Личный токен | агенты, CLI | да | нет |
| OIDC | люди и агенты | OAuth 2.1 | да |
| Keycloak | профиль OIDC | + service accounts | да |
| LDAP / AD | люди | нет (PAT) | нет |

# Справочник переменных

Основные параметры (полный список — в `internal/config/config.go`).

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `AIFOLIO_PUBLIC_BASE_URL` | — | Публичный origin |
| `AIFOLIO_LISTEN_ADDR` | :8080 | Адрес слушателя |
| `AIFOLIO_PUBLIC_HOSTS` | — | Хосты только для reader |
| `AIFOLIO_LOG_LEVEL` | info | Уровень журнала |
| `AIFOLIO_META_DRIVER` | sqlite | sqlite или postgres |
| `AIFOLIO_META_SQLITE_PATH` | data/aifolio.db | Файл SQLite |
| `AIFOLIO_META_POSTGRES_DSN` | — | DSN PostgreSQL |
| `AIFOLIO_BLOB_DRIVER` | disk | disk, postgres или s3 |
| `AIFOLIO_BLOB_DISK_DIR` | data/blobs | Каталог тел |
| `AIFOLIO_BLOB_INLINE_MAX` | 262144 | Порог inline-хранения |
| `AIFOLIO_BLOB_S3_ENDPOINT` | — | Endpoint S3 |
| `AIFOLIO_BLOB_S3_BUCKET` | — | Бакет |
| `AIFOLIO_BLOB_S3_REGION` | us-east-1 | Регион |
| `AIFOLIO_BLOB_S3_PATH_STYLE` | true | Path-style для MinIO |
| `AIFOLIO_MAX_SOURCE_BYTES` | 20971520 | Лимит загрузки |
| `AIFOLIO_MAX_HTML_BYTES` | 52428800 | Лимит HTML |
| `AIFOLIO_MAX_QUEUED` | 20 | Длина очереди |
| `AIFOLIO_MAX_ARTIFACTS_PER_USER` | 200 | Квота на артефакты |
| `AIFOLIO_MAX_BYTES_PER_USER` | 536870912 | Квота на байты |
| `AIFOLIO_MAX_VERSIONS_PER_ARTIFACT` | 10 | Хранимые ревизии |
| `AIFOLIO_BUILD_EXECUTOR` | local | local или k8sjob |
| `AIFOLIO_BUILD_QUARTO_BIN` | quarto | Путь к Quarto |
| `AIFOLIO_BUILD_VENDOR_DIR` | — | Офлайн-ассеты |
| `AIFOLIO_BUILD_MAX_RUNNING` | 2 | Параллельные сборки |
| `AIFOLIO_BUILD_RENDER_TIMEOUT` | 120s | Таймаут рендера |
| `AIFOLIO_BUILD_TOTAL_DEADLINE` | 600s | Дедлайн сборки |
| `AIFOLIO_BUILD_POLL_INTERVAL` | 3s | Опрос очереди |
| `AIFOLIO_BUILD_K8S_NAMESPACE` | aifolio | Пространство Jobs |
| `AIFOLIO_BUILD_K8S_RENDERER_IMAGE` | — | Образ рендера |
| `AIFOLIO_BUILD_K8S_TRANSFER_IMAGE` | — | Образ transfer |
| `AIFOLIO_BUILD_TRANSFER_URL` | — | Внутренний адрес API |
| `AIFOLIO_TRANSFER_SECRET` | — | Секрет capability |
| `AIFOLIO_AUTH_SESSION_SECRET` | — | Подпись сессий |
| `AIFOLIO_AUTH_SESSION_TTL` | 720h | Срок сессии |
| `AIFOLIO_AUTH_LOGIN_PROVIDERS` | — | oidc, ldap |
| `AIFOLIO_AUTH_ADMIN_EMAILS` | — | Администраторы |
| `AIFOLIO_DEV_LOGIN_EMAIL` | — | Локальный вход (loopback) |
| `AIFOLIO_OIDC_ISSUER` | — | Issuer IdP |
| `AIFOLIO_OIDC_CLIENT_ID` | — | Client ID |
| `AIFOLIO_OIDC_CLIENT_SECRET` | — | Client secret |
| `AIFOLIO_OIDC_ROLE_CLAIM` | groups | Claim ролей |
| `AIFOLIO_OIDC_ALLOW_SIGNUP` | true | Автосоздание аккаунта |
| `AIFOLIO_LDAP_URL` | — | Адрес каталога |
| `AIFOLIO_LDAP_BASE_DN` | — | База поиска |
| `AIFOLIO_LDAP_USER_FILTER` | (uid=%s) | Фильтр пользователя |
| `AIFOLIO_LDAP_GROUP_FILTER` | (member=%s) | Фильтр групп |
| `AIFOLIO_LDAP_ROLE_GROUPS` | — | Группа → роль |
| `AIFOLIO_LDAP_STARTTLS` | true | StartTLS |

# Примеры

## Публикация через HTTP

```bash
curl -s -X POST __BASE_URL__/api/v1/artifacts \
  -H "Authorization: Bearer $AIFOLIO_TOKEN" \
  -F file=@report.md -F format=markdown -F idempotency_key=report-42 -F wait_seconds=60
```

## Обновление с версией

```bash
curl -s -X PUT __BASE_URL__/api/v1/artifacts/$ID \
  -H "Authorization: Bearer $AIFOLIO_TOKEN" -H 'If-Match: "7"' \
  -F file=@report.md -F idempotency_key=report-43
```

## Обработчик инструмента

```go
mcp.AddTool(server, &mcp.Tool{Name: "publish_artifact", Description: publishDoc},
	func(ctx context.Context, _ *mcp.CallToolRequest, a publishArgs) (*mcp.CallToolResult, publishOut, error) {
		p, err := principal(ctx)
		if err != nil {
			return fail[publishOut](err)
		}
		res, err := svc.Publish(ctx, artifacts.PublishInput{Principal: p, IdempotencyKey: a.IdempotencyKey,
			Source: artifacts.Source{Data: []byte(a.Content), Format: domain.Format(a.Format)}})
		if err != nil {
			return fail[publishOut](err)
		}
		out, err := settle(ctx, svc, p, res, d.wait(a.WaitSeconds))
		return ok(out)
	})
```

## Сравнение-и-обмен в SQL

```sql
-- Указатель публикации переключается, только пока сборка ещё нужна артефакту.
UPDATE artifacts SET published_build = ?, published_byte_size = ?, updated_at = ?,
                      first_published_at = COALESCE(first_published_at, ?)
WHERE id = (SELECT artifact_id FROM builds WHERE id = ?)
  AND deleted_at IS NULL AND desired_build = ?;
```

## Манифест Job (фрагмент)

```yaml
spec:
  backoffLimit: 0
  activeDeadlineSeconds: 150
  ttlSecondsAfterFinished: 3600
  template:
    spec:
      automountServiceAccountToken: false
      containers:
        - name: render
          command: ["offline", "aifolio", "render"]
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities: { drop: ["ALL"] }
```

## Конфигурация клиента

```bash
claude mcp add --transport http aifolio __BASE_URL__/mcp \
  --header "Authorization: Bearer $AIFOLIO_TOKEN"
```

```json
{
  "mcpServers": {
    "aifolio": {
      "type": "http",
      "url": "__BASE_URL__/mcp",
      "headers": { "Authorization": "Bearer afp_…" }
    }
  }
}
```

# Иллюстративный набор данных

Короткий пример таблицы с числами (они **синтетические** и нужны только для вёрстки):

| # | Параллельно | Артефактов | p50, мс | p95, мс | Ошибок | Пропускная способность, шт/с | Статус |
|---:|---:|---:|---:|---:|---:|---:|---|
| 1 | 1 | 50 | 71 | 156 | 0 | 320.5 | ок |
| 2 | 2 | 100 | 95 | 244 | 0 | 409.8 | ок |
| 3 | 3 | 150 | 100 | 282 | 0 | 531.9 | ок |
| 4 | 4 | 200 | 114 | 240 | 0 | 833.3 | ок |
| 5 | 5 | 250 | 123 | 241 | 0 | 1037.3 | ок |
| 6 | 6 | 300 | 93 | 183 | 0 | 1639.3 | ок |
| 7 | 7 | 350 | 138 | 374 | 0 | 935.8 | ок |
| 8 | 8 | 400 | 113 | 285 | 0 | 1403.5 | ок |
| 9 | 9 | 450 | 127 | 355 | 0 | 1267.6 | ок |
| 10 | 10 | 500 | 160 | 327 | 2 | 1529.1 | деградация |
| 11 | 11 | 550 | 167 | 461 | 0 | 1193.1 | насыщение |
| 12 | 12 | 600 | 179 | 473 | 1 | 1268.5 | деградация |

# Математика

Ряды и интегралы: $\sum_{n=1}^{\infty} \frac{1}{n^2} = \frac{\pi^2}{6}$, а $\int_{-\infty}^{\infty} e^{-x^2}\,dx = \sqrt{\pi}$.

$$\begin{pmatrix} a & b \\ c & d \end{pmatrix} \begin{pmatrix} x \\ y \end{pmatrix} = \begin{pmatrix} ax + by \\ cx + dy \end{pmatrix}, \qquad \det A = ad - bc$$

$$f(n) = \begin{cases} \mathcal{O}(1) & n \le 1 \\ n \log n & n > 1 \text{ при сортировке} \end{cases}$$

$$\nabla \cdot \vec{E} = \frac{\rho}{\varepsilon_0}, \qquad e^{i\pi} + 1 = 0$$

# Глоссарий

| Термин | Значение |
|---|---|
| **Артефакт** | Опубликованный документ с постоянной ссылкой. |
| **Сборка** | Одна попытка превратить исходник в HTML. |
| **Ревизия** | Успешная сборка, доступная для отката. |
| **Capability** | HMAC-токен, дающий доступ к transfer-эндпоинтам одной сборки. |
| **Idempotency key** | Ключ, превращающий повтор запроса в тот же результат. |
| **Base version** | Версия артефакта, с которой работает обновление. |
| **Desired build** | Сборка, которую артефакт хочет опубликовать. |
| **Published build** | Сборка, которую отдаёт reader. |
| **Staging** | Сборка, чьё тело ещё записывается. |
| **Reader** | Публичная страница `/d/<uuid>/`. |
| **Dashboard** | Кабинет владельца артефактов. |
| **Connection** | Личный токен или OAuth-клиент агента. |
| **Principal** | Аутентифицированный субъект запроса. |
| **PAT** | Personal Access Token, личный токен. |
| **Resource server** | Сервис, принимающий токены внешнего IdP. |
| **PKCE** | Расширение OAuth для публичных клиентов. |
| **JWKS** | Набор ключей подписи IdP. |
| **Claim** | Утверждение внутри токена. |
| **Issuer** | Идентификатор выдавшего токен. |
| **Audience** | Адресат токена. |
| **Simple bind** | Проверка пароля в LDAP. |
| **memberOf** | Атрибут групп пользователя в каталоге. |
| **Inline** | Тело, хранящееся в строке метаданных. |
| **Blob** | Тело, вынесенное в объектное хранилище. |
| **CAS** | Compare-and-set, условное обновление строки. |
| **Advisory lock** | Блокировка уровня БД, сериализующая транзакции. |
| **CSP** | Content-Security-Policy, политика браузера. |
| **Sandbox** | Непрозрачный источник без доступа к cookie. |
| **Seccomp** | Фильтр системных вызовов. |
| **Stateless** | Режим MCP без идентификаторов сессий. |
| **Streamable HTTP** | Транспорт MCP поверх HTTP POST. |
| **Structured output** | Типизированный результат инструмента. |
| **Quarto** | Движок публикации научных документов. |
| **Embed resources** | Встраивание зависимостей в один HTML. |
| **Front matter** | YAML-заголовок документа. |
| **Callout** | Выделенный блок с подсказкой или предупреждением. |
| **ETag** | Версия ресурса для условных запросов. |
| **Retry-After** | Заголовок, подсказывающий паузу перед повтором. |
| **IdP** | Поставщик удостоверений (Identity Provider). |
| **DCR** | Dynamic Client Registration, самостоятельная регистрация OAuth-клиента. |

# Вопросы и ответы

## Ссылка перестала открываться

Артефакт удалён; восстановление возможно 30 дней из дашборда.

## Сборка падает с «executable code cells»

Уберите `{python}` у блока кода: исполняемые ячейки запрещены.

## Ссылка не обновилась после правки

Новая ревизия не собралась; старая страница остаётся до успеха.

## Ошибка version_conflict

Передайте актуальный `base_version` из `get_artifact`.

## Ошибка busy

Очередь заполнена, повторите через `Retry-After` секунд.

## HTML отклонён

Уберите внешние ресурсы, iframe и формы.

## Токен не подходит

Проверьте префикс `afp_`, срок действия и отзыв в «Подключениях».

## Дашборд не пускает

Нужен вход через IdP или LDAP; на ноутбуке — dev-вход.

## Страница весит 9–12 МБ

Встраиваются библиотеки Plotly, Vega и MathJax.

## Как откатиться

«Ревизии» в карточке артефакта → «Откатить».

# Журнал изменений

| Версия | Изменение |
|---|---|
| 0.1.0 | Первый выпуск: MCP, конвейер, reader, дашборд |
| 0.1.1 | Dev-вход для локального запуска |
| 0.1.2 | Даты в front matter принимаются |
| — | Retention и сборка мусора (план) |
| — | Комментарии и шеринг (план) |
| — | Аудит-лог (план) |
| — | React-формат (план) |
| — | Кастомные метрики (план) |

# Чек-лист запуска

- [x] Образы собраны
- [x] Секреты заданы
- [x] Миграции выполнены
- [x] Пользователь и токен созданы
- [x] Первый артефакт опубликован
- [ ] Подключён корпоративный IdP
- [ ] Настроен retention
- [ ] Включён аудит-лог
