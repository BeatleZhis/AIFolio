---
title: Инструменты MCP
weight: 41
---

<!-- Сгенерировано тестом TestReferenceMCP; не править руками: AIFOLIO_DOCS_UPDATE=1 go test ./... -run Reference -->

Что умеет агент через MCP: инструменты, их аргументы и результаты, промпты.

MCP-эндпоинт — `POST /mcp` (Streamable HTTP, stateless), аутентификация — `Authorization: Bearer <токен>`. Описания приведены дословно такими, какими их видит модель: они написаны на английском кодом сервера. Как это устроено — [Аккаунты и подключения]({{< relref "/docs/learn/accounts.md" >}}), как работать с ошибками — [Идемпотентность]({{< relref "/docs/learn/idempotency.md" >}}).

Инструменты — те же действия, что и [HTTP API]({{< relref "/docs/reference/http-api.md" >}}); деструктивных среди них нет.

## get_artifact

Read an artifact's metadata, current version and latest build; optionally the published page.

| Аргумент | Тип | Обязателен | Описание |
|---|---|---|---|
| `artifact_id` | string | да | The artifact to read. |
| `include_content` | boolean |  | Include the published HTML page in the result. |

Результат (`structuredContent`):

| Поле | Смысл |
|---|---|
| `artifact` | `artifact_id`; `byte_size` — Size of the published page in bytes.; `created_at`; `deleted` — The public link is closed; the artifact is kept for the recovery period.; `format`; `latest_build` — Newest accepted build, which may still be rendering.; `published`; `title` — Pass this as base_version when updating.; `updated_at`; `url` — Public link; it serves the published build.; `version` — Current version; required as base_version for updates, rollback, delete and restore.; `visibility` |
| `content` | The published HTML page; empty unless include_content was set. |

## get_build

Check a render: queued, running, succeeded, failed or cancelled, with the reason when it failed.

| Аргумент | Тип | Обязателен | Описание |
|---|---|---|---|
| `build_id` | string | да | The build to check, from publish_artifact or update_artifact. |

Результат (`structuredContent`):

| Поле | Смысл |
|---|---|
| `artifact_id` |  |
| `build_id` | Build identifier; poll it with get_build. |
| `created_at` |  |
| `error` | Failure reason; shown only for failed builds. |
| `finished_at` |  |
| `published` | True when this build is what the public link serves. |
| `status` | queued \| running \| succeeded \| failed \| cancelled \| pruned (an old revision whose content the revision limit removed) |

## list_artifacts

List the artifacts of this account, most recently updated first.

| Аргумент | Тип | Обязателен | Описание |
|---|---|---|---|
| `limit` | integer |  | Maximum rows, default 50, at most 200. |
| `offset` | integer |  | Rows to skip, for paging. |

Результат (`structuredContent`):

| Поле | Смысл |
|---|---|
| `artifacts` | Массив объектов с полями: `artifact_id`; `byte_size` — Size of the published page in bytes.; `created_at`; `deleted` — The public link is closed; the artifact is kept for the recovery period.; `format`; `latest_build` — Newest accepted build, which may still be rendering.; `published`; `title` — Pass this as base_version when updating.; `updated_at`; `url` — Public link; it serves the published build.; `version` — Current version; required as base_version for updates, rollback, delete and restore.; `visibility` |

## publish_artifact

Publish a new artifact and get its permanent public link. This is aifolio: a self-hosted store for AI work artifacts. Agents publish documents here and get a permanent public link; humans browse and comment on them in the dashboard. Markdown and qmd are rendered by Quarto into a single self-contained HTML page: fenced code, Mermaid diagrams and $math$ work; Python and R never run. An html artifact must be self-contained: inline CSS and JavaScript, images as data: URIs. External resources, iframes, forms and meta refresh are rejected. The result carries build.status. When it is queued or running, call get_build until it is succeeded or failed; the URL serves the newest successful build. If the content is too large to generate in one tool call, use the upload_large_artifact prompt.

| Аргумент | Тип | Обязателен | Описание |
|---|---|---|---|
| `content` | string | да | The document to publish. markdown: Markdown text. qmd: Quarto source (plain fenced code blocks only; executable cells are disabled). html: one complete self-contained HTML page. |
| `format` | string | да | One of markdown, qmd, html. |
| `idempotency_key` | string | да | Required, 1-128 characters, unique per attempt, e.g. a slug plus date. A retry with the same key returns the same build instead of a duplicate. |
| `title` | string |  | Display title. Defaults to the front-matter title, else Untitled. |
| `wait_seconds` | null | integer |  | Seconds to wait for the render before returning, 0-120 (default 15). |

Результат (`structuredContent`):

| Поле | Смысл |
|---|---|
| `artifact` | `artifact_id`; `byte_size` — Size of the published page in bytes.; `created_at`; `deleted` — The public link is closed; the artifact is kept for the recovery period.; `format`; `latest_build` — Newest accepted build, which may still be rendering.; `published`; `title` — Pass this as base_version when updating.; `updated_at`; `url` — Public link; it serves the published build.; `version` — Current version; required as base_version for updates, rollback, delete and restore.; `visibility` |
| `build` | `artifact_id`; `build_id` — Build identifier; poll it with get_build.; `created_at`; `error` — Failure reason; shown only for failed builds.; `finished_at`; `published` — True when this build is what the public link serves.; `status` — queued \| running \| succeeded \| failed \| cancelled \| pruned (an old revision whose content the revision limit removed) |
| `reused` | True when an earlier request with the same idempotency key already created this build. |

## update_artifact

Update an artifact you own, keeping its link. The previous page stays live until the new revision renders successfully; a failed render changes nothing. This is aifolio: a self-hosted store for AI work artifacts. Agents publish documents here and get a permanent public link; humans browse and comment on them in the dashboard.

| Аргумент | Тип | Обязателен | Описание |
|---|---|---|---|
| `artifact_id` | string | да | The artifact to update, from publish_artifact or list_artifacts. |
| `base_version` | integer | да | The artifact's current version (get_artifact). A mismatch is rejected with version_conflict naming the current version; retry with it. |
| `content` | string | да | The complete new document. |
| `format` | string |  | Changes the format; omit to keep it. |
| `idempotency_key` | string | да | Required, 1-128 characters, unique per attempt, as for publish_artifact: a retry with the same key returns the same build instead of a duplicate revision. |
| `title` | string |  | Changes the title; omit to keep it. |
| `wait_seconds` | null | integer |  | Seconds to wait for the render, 0-120 (default 15). |

Результат (`structuredContent`):

| Поле | Смысл |
|---|---|
| `artifact` | `artifact_id`; `byte_size` — Size of the published page in bytes.; `created_at`; `deleted` — The public link is closed; the artifact is kept for the recovery period.; `format`; `latest_build` — Newest accepted build, which may still be rendering.; `published`; `title` — Pass this as base_version when updating.; `updated_at`; `url` — Public link; it serves the published build.; `version` — Current version; required as base_version for updates, rollback, delete and restore.; `visibility` |
| `build` | `artifact_id`; `build_id` — Build identifier; poll it with get_build.; `created_at`; `error` — Failure reason; shown only for failed builds.; `finished_at`; `published` — True when this build is what the public link serves.; `status` — queued \| running \| succeeded \| failed \| cancelled \| pruned (an old revision whose content the revision limit removed) |
| `reused` | True when an earlier request with the same idempotency key already created this build. |

## whoami

Report which account and connection this token authenticates. Use it to verify the connection works.

Результат (`structuredContent`):

| Поле | Смысл |
|---|---|
| `connection_id` |  |
| `email` |  |
| `kind` | human or agent |
| `name` | The connection label for agents. |
| `user_id` |  |
| `via` | How the caller authenticated: pat, oauth. |

## Промпты

| Промпт | Аргументы | Описание |
|---|---|---|
| `publish_artifact` | `content` (обязателен), `title` | Guidance for publishing content with the right artifact format. |
| `upload_large_artifact` | `content_path` (обязателен), `format` (обязателен), `title` | Publish a file too large to generate as tool output by calling the HTTP API with curl. |

## Ошибки

Отказ приходит результатом инструмента с `isError: true` и текстом `<код>: <пояснение>`, где код — один из: `not_found`, `version_conflict`, `precondition_required`, `conflict`, `quota_exceeded`, `busy`, `invalid`, `forbidden`, `rate_limited`. Что делает агент в каждом случае — [Идемпотентность и base_version]({{< relref "/docs/learn/idempotency.md" >}}).
