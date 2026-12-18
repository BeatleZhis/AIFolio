---
title: HTTP API
weight: 46
---

JSON API для скриптов и CLI: те же действия, что у [инструментов MCP]({{< relref "/docs/reference/mcp.md" >}}), плюс управление (откат, закрытие, восстановление). Аутентификация — `Authorization: Bearer <токен>` (личный токен или OAuth-токен IdP). Ошибки — JSON `{"error": "<код>", "message": "…"}`; коды совпадают с префиксами ошибок MCP: `invalid`, `not_found`, `version_conflict`, `precondition_required`, `conflict`, `quota_exceeded`, `busy`, `forbidden`, `unauthorized`, `rate_limited`.

## Публикация

### `POST /api/v1/artifacts`

Новый артефакт. Тело — JSON или multipart.

| Поле JSON | Тип | Смысл |
|---|---|---|
| `content` | string | документ; для двоичного — `content_base64` |
| `format` | string | `markdown`, `qmd` или `html` |
| `title` | string | заголовок (необязательно) |
| `idempotency_key` | string | ключ попытки; можно заголовком `Idempotency-Key` |
| `wait_seconds` | int | ждать рендер 0–120 (по умолчанию 0 — не ждать) |

Multipart: `file` (обязателен; формат определяется по расширению, если `format` не задан), `format`, `title`, `idempotency_key`, `wait_seconds`. Так загружают большие файлы и ZIP с локальными ресурсами.

Статусы: `202` — сборка в очереди; `201` — сборка завершилась (например, `html`); `200` — повтор с тем же ключом (`reused: true`). Тело ответа — `{"artifact": <ArtifactInfo>, "build": <BuildInfo>, "reused": bool}`, те же поля, что у инструмента MCP.

### `PUT /api/v1/artifacts/{id}`

Обновление: те же поля плюс `base_version` (или заголовок `If-Match: "<version>"`; без него `428`, при несовпадении `412`). Ссылка сохраняется.

## Чтение

| Запрос | Что |
|---|---|
| `GET /api/v1/artifacts` | артефакты аккаунта, `limit` (до 200), `offset` |
| `GET /api/v1/artifacts/{id}` | метаданные, версия, последняя сборка |
| `GET /api/v1/artifacts/{id}/revisions` | история ревизий |
| `GET /api/v1/builds/{id}` | статус сборки и причина отказа |

Закрытые артефакты чтение не возвращает — только дашборд.

## Управление (не через MCP)

Все требуют `If-Match` с текущей версией.

| Запрос | Тело | Что |
|---|---|---|
| `POST /api/v1/artifacts/{id}/rollback` | `{"build_id": "…"}` | откатить ссылку на более раннюю успешную ревизию |
| `DELETE /api/v1/artifacts/{id}` | — | закрыть ссылку |
| `POST /api/v1/artifacts/{id}/restore` | — | восстановить в окне хранения |

## Служебное

| Запрос | Что |
|---|---|
| `GET /healthz`, `GET /readyz` | проверки (`readyz` учитывает миграции и воркер) |
| `GET /metrics` | [метрики]({{< relref "/docs/reference/metrics.md" >}}) |
| `GET /.well-known/oauth-protected-resource/mcp` | RFC 9728: где MCP-клиенту брать OAuth-токен |
| `POST /mcp` | [MCP]({{< relref "/docs/reference/mcp.md" >}}), Streamable HTTP |
| `GET /internal/builds/{id}/source`, `PUT /internal/builds/{id}/result`, `POST /internal/builds/{id}/error` | передача для Job'ов рендера по capability одной сборки; людям не нужны |
