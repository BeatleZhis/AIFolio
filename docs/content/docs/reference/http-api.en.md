---
title: HTTP API
weight: 46
---

The JSON API is for scripts and the CLI. It does the same actions as the [MCP tools]({{< relref "/docs/reference/mcp.md" >}}), plus management: rollback, closing and restore. Authentication goes through the header `Authorization: Bearer <token>`. A personal token or an OAuth token of the IdP is suitable. Errors come in JSON: `{"error": "<code>", "message": "…"}`. The codes are the same as the MCP error prefixes: `invalid`, `not_found`, `version_conflict`, `precondition_required`, `conflict`, `quota_exceeded`, `busy`, `forbidden`, `unauthorized`, `rate_limited`.

## Publication

### `POST /api/v1/artifacts`

The request creates a new artifact. The request body is JSON or multipart.

| JSON field | Type | Meaning |
|---|---|---|
| `content` | string | document; for a binary file — `content_base64` |
| `format` | string | `markdown`, `qmd` or `html` |
| `title` | string | title (optional) |
| `idempotency_key` | string | attempt key; you can send it in the header `Idempotency-Key` |
| `wait_seconds` | int | wait for the render 0–120 seconds (`0` by default — do not wait) |

Multipart fields: `file`, `format`, `title`, `idempotency_key`, `wait_seconds`. The field `file` is mandatory. If `format` is not set, the format is determined by the file extension. This is how large files and ZIP files with local resources are uploaded.

Response codes: `202` — the build is in the queue; `201` — the build ended (for example, `html`); `200` — a repeat with the same key (`reused: true`). The response body is `{"artifact": <ArtifactInfo>, "build": <BuildInfo>, "reused": bool}`. The fields are the same as in the MCP tool.

### `PUT /api/v1/artifacts/{id}`

The request updates the artifact. The request body is the same fields plus `base_version`. You can send the header `If-Match: "<version>"` instead of the field. If the version is not sent, the answer is `428`. If the version does not agree with the current one, the answer is `412`. The link stays.

## Reading

| Request | What |
|---|---|
| `GET /api/v1/artifacts` | artifacts of the account; parameters `limit` (up to 200) and `offset` |
| `GET /api/v1/artifacts/{id}` | metadata, version and last build |
| `GET /api/v1/artifacts/{id}/revisions` | revision history |
| `GET /api/v1/builds/{id}` | build status and failure reason |

These requests do not return closed artifacts. Only the dashboard shows closed artifacts.

## Management outside MCP

All requests of the section need the header `If-Match` with the current version.

| Request | Body | What |
|---|---|---|
| `POST /api/v1/artifacts/{id}/rollback` | `{"build_id": "…"}` | roll back the link to an earlier successful revision |
| `DELETE /api/v1/artifacts/{id}` | — | close the link |
| `POST /api/v1/artifacts/{id}/restore` | — | restore the artifact in the recovery window |

## Service endpoints

| Request | What |
|---|---|
| `GET /healthz`, `GET /readyz` | checks; `readyz` takes migrations and the worker into account |
| `GET /metrics` | [metrics]({{< relref "/docs/reference/metrics.md" >}}) |
| `GET /.well-known/oauth-protected-resource/mcp` | RFC 9728: where the MCP client gets the OAuth token |
| `POST /mcp` | [MCP]({{< relref "/docs/reference/mcp.md" >}}), Streamable HTTP |
| `GET /internal/builds/{id}/source`, `PUT /internal/builds/{id}/result`, `POST /internal/builds/{id}/error` | transfer for the render Jobs by the capability of one build; people do not need them |
