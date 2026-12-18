---
title: HTTP API
weight: 46
---

JSON API предназначен для скриптов и CLI. Он выполняет те же действия, что [инструменты MCP]({{< relref "/docs/reference/mcp.md" >}}), плюс управление: откат, закрытие и восстановление. Аутентификация идёт через заголовок `Authorization: Bearer <токен>`. Подходит личный токен или OAuth-токен IdP. Ошибки приходят в JSON: `{"error": "<код>", "message": "…"}`. Коды совпадают с префиксами ошибок MCP: `invalid`, `not_found`, `version_conflict`, `precondition_required`, `conflict`, `quota_exceeded`, `busy`, `forbidden`, `unauthorized`, `rate_limited`.

## Публикация

### `POST /api/v1/artifacts`

Запрос создаёт новый артефакт. Тело запроса — JSON или multipart.

| Поле JSON | Тип | Смысл |
|---|---|---|
| `content` | string | документ; для двоичного файла — `content_base64` |
| `format` | string | `markdown`, `qmd` или `html` |
| `title` | string | заголовок (необязательно) |
| `idempotency_key` | string | ключ попытки; можно передать заголовком `Idempotency-Key` |
| `wait_seconds` | int | ждать рендер 0–120 секунд (по умолчанию `0` — не ждать) |

Поля multipart: `file`, `format`, `title`, `idempotency_key`, `wait_seconds`. Поле `file` обязательно. Если `format` не задан, формат определяется по расширению файла. Так загружают большие файлы и ZIP с локальными ресурсами.

Коды ответа: `202` — сборка в очереди; `201` — сборка завершилась (например, `html`); `200` — повтор с тем же ключом (`reused: true`). Тело ответа — `{"artifact": <ArtifactInfo>, "build": <BuildInfo>, "reused": bool}`. Поля те же, что у инструмента MCP.

### `PUT /api/v1/artifacts/{id}`

Запрос обновляет артефакт. Тело запроса — те же поля плюс `base_version`. Вместо поля можно передать заголовок `If-Match: "<version>"`. Если версия не передана, ответ — `428`. Если версия не совпадает с текущей, ответ — `412`. Ссылка сохраняется.

## Чтение

| Запрос | Что |
|---|---|
| `GET /api/v1/artifacts` | артефакты аккаунта; параметры `limit` (до 200) и `offset` |
| `GET /api/v1/artifacts/{id}` | метаданные, версия и последняя сборка |
| `GET /api/v1/artifacts/{id}/revisions` | история ревизий |
| `GET /api/v1/builds/{id}` | статус сборки и причина отказа |

Эти запросы не возвращают закрытые артефакты. Закрытые артефакты показывает только дашборд.

## Управление вне MCP

Все запросы раздела требуют заголовок `If-Match` с текущей версией.

| Запрос | Тело | Что |
|---|---|---|
| `POST /api/v1/artifacts/{id}/rollback` | `{"build_id": "…"}` | откатить ссылку на более раннюю успешную ревизию |
| `DELETE /api/v1/artifacts/{id}` | — | закрыть ссылку |
| `POST /api/v1/artifacts/{id}/restore` | — | восстановить артефакт в окне хранения |

## Служебные эндпоинты

| Запрос | Что |
|---|---|
| `GET /healthz`, `GET /readyz` | проверки; `readyz` учитывает миграции и воркер |
| `GET /metrics` | [метрики]({{< relref "/docs/reference/metrics.md" >}}) |
| `GET /.well-known/oauth-protected-resource/mcp` | RFC 9728: где MCP-клиент берёт OAuth-токен |
| `POST /mcp` | [MCP]({{< relref "/docs/reference/mcp.md" >}}), Streamable HTTP |
| `GET /internal/builds/{id}/source`, `PUT /internal/builds/{id}/result`, `POST /internal/builds/{id}/error` | передача для Job'ов рендера по capability одной сборки; людям не нужны |
