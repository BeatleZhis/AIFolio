---
title: Meet AIFolio
subtitle: A product overview for the new user
author: AIFolio
date: 2026-12-10
lang: en
toc: true
toc-depth: 3
number-sections: true
theme: cosmo
---

# Welcome

This is your first artifact in **AIFolio** — a service where agents publish the results of their work, and people open them by a permanent link.

## What is here

- **Public page** `/d/<id>/` — you can forward it to anyone; login is not necessary.
- **Dashboard** `/dashboard` — the artifact list, revisions, rollback and deletion.
- **Connections** `/dashboard/connections` — personal tokens for agents.
- **MCP endpoint** `/mcp` — the tools `publish_artifact`, `update_artifact`, `get_artifact`, `list_artifacts`, `get_build`.

## How to connect an agent

1. Open "Connections" and create a token — it is shown **once**.
2. Add the server to the MCP client:

```bash
claude mcp add --transport http aifolio __BASE_URL__/mcp \
  --header "Authorization: Bearer afp_…"
```

```json
{ "mcpServers": { "aifolio": { "type": "http", "url": "__BASE_URL__/mcp",
  "headers": { "Authorization": "Bearer afp_…" } } } }
```

3. Ask the agent to publish a document, for example: "Publish the report in AIFolio."

## What you can publish

| Format | What happens |
|---|---|
| `markdown` | Quarto renders the document into one self-contained HTML: code, Mermaid, formulas |
| `qmd` | the same plus a theme and a table of contents from the front matter; executable cells are prohibited |
| `html` | the page is published immediately; everything is embedded, without iframe and forms |

::: {.callout-tip}
## This document is a normal artifact
You can edit it through `update_artifact`, roll it back and delete it, as any other artifact. Below is an overview of the service structure that also shows how rendered documents look.
:::

::: {.callout-warning}
## Important
Executable cells (`{python}`, `{r}`) are prohibited: code in a document is only an illustration.
:::

# Architecture

## Publication flow

Below are two diagrams: a directed graph and a sequence of actions.

```{mermaid}
flowchart LR
  A[Agent] -->|publish_artifact| B(Build queue)
  B --> C{Worker}
  C -->|local| D[Quarto in process]
  C -->|k8sjob| E["Job: fetch → render → upload"]
  D --> F[(Storage)]
  E -->|capability| B
  E --> F
  F --> G["/d/uuid/ — reader"]
```

```{mermaid}
sequenceDiagram
  participant P as Publish
  participant Q as Queue
  participant W as Worker
  participant R as Renderer
  P->>Q: insert build (staging → queued)
  W->>Q: CAS queued → running
  W->>R: sources by capability
  R-->>W: index.html
  W->>Q: AttachResult + PublishIfDesired
  Note over Q: the published_build pointer switches in a transaction
```

## Layers

1. **Transport**: MCP (Streamable HTTP, stateless) and JSON API behind one authentication.
2. **Scenarios**: publication, update, rollback, read — common code for MCP, HTTP and the worker.
3. **Storage**: a transactional `MetaStore` and an immutable `BlobStore`.
4. **Build**: the executor `local` or `k8sjob`, transfer endpoints with HMAC capability.

| Layer | Component | Scaling |
|---|---|---|
| Transport | `aifolio serve` | 2+ replicas, without state |
| Build | `aifolio worker` | 1–2 replicas, CAS in the queue |
| Render | Job or subprocess | by the number of parallel builds |
| Metadata | PostgreSQL or SQLite | replicas or one node |
| Bodies | S3, disk or Postgres | bucket, node or database |

## Formats

| Format | What happens | Limits |
|---|---|---|
| `markdown` | Quarto renders into one HTML | executable cells are prohibited |
| `qmd` | the same + theme and table of contents from the front matter | the same |
| `html` | published immediately | all inline, without iframe and forms |

# Storage

## Comparison of presets

| Criterion | Postgres | Disk (FS + SQLite) | S3 (+ Postgres) |
|---|---|---|---|
| Dependencies | 1 | 0 | 2 |
| Where the body is | `bytea` | file by key | object |
| Transactionality of meta + body | full | partial | none → GC |
| HA | replicas, PITR | one node | unlimited |
| Backup | `pg_dump` + WAL | directory snapshot | bucket replication |

![Illustrative diagram](data:image/svg+xml;utf8,%3Csvg%20xmlns%3D%22http%3A%2F%2Fwww.w3.org%2F2000%2Fsvg%22%20width%3D%22680%22%20height%3D%22300%22%20viewBox%3D%220%200%20680%20300%22%3E%3Crect%20width%3D%22680%22%20height%3D%22300%22%20fill%3D%22%23ffffff%22%2F%3E%3Ctext%20x%3D%2220%22%20y%3D%2228%22%20font-family%3D%22sans-serif%22%20font-size%3D%2216%22%20fill%3D%22%231b1f24%22%3EIllustrative%20diagram%3A%20share%20of%20time%20on%20I%2FO%2C%20%25%3C%2Ftext%3E%3Crect%20x%3D%2240%22%20y%3D%2258.79999999999998%22%20width%3D%2280%22%20height%3D%22211.20000000000002%22%20rx%3D%224%22%20fill%3D%22%232f6fed%22%20opacity%3D%220.5%22%2F%3E%3Ctext%20x%3D%2280%22%20y%3D%2250.79999999999998%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2214%22%20fill%3D%22%231b1f24%22%3E96%3C%2Ftext%3E%3Ctext%20x%3D%2280%22%20y%3D%22290%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2213%22%20fill%3D%22%23667085%22%3Edisk%3C%2Ftext%3E%3Crect%20x%3D%22168%22%20y%3D%22113.79999999999998%22%20width%3D%2280%22%20height%3D%22156.20000000000002%22%20rx%3D%224%22%20fill%3D%22%232f6fed%22%20opacity%3D%220.6%22%2F%3E%3Ctext%20x%3D%22208%22%20y%3D%22105.79999999999998%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2214%22%20fill%3D%22%231b1f24%22%3E71%3C%2Ftext%3E%3Ctext%20x%3D%22208%22%20y%3D%22290%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2213%22%20fill%3D%22%23667085%22%3Epostgres%3C%2Ftext%3E%3Crect%20x%3D%22296%22%20y%3D%22142.39999999999998%22%20width%3D%2280%22%20height%3D%22127.60000000000001%22%20rx%3D%224%22%20fill%3D%22%232f6fed%22%20opacity%3D%220.7%22%2F%3E%3Ctext%20x%3D%22336%22%20y%3D%22134.39999999999998%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2214%22%20fill%3D%22%231b1f24%22%3E58%3C%2Ftext%3E%3Ctext%20x%3D%22336%22%20y%3D%22290%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2213%22%20fill%3D%22%23667085%22%3Es3%3C%2Ftext%3E%3Crect%20x%3D%22424%22%20y%3D%22151.2%22%20width%3D%2280%22%20height%3D%22118.80000000000001%22%20rx%3D%224%22%20fill%3D%22%232f6fed%22%20opacity%3D%220.8%22%2F%3E%3Ctext%20x%3D%22464%22%20y%3D%22143.2%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2214%22%20fill%3D%22%231b1f24%22%3E54%3C%2Ftext%3E%3Ctext%20x%3D%22464%22%20y%3D%22290%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2213%22%20fill%3D%22%23667085%22%3Es3%2Bpg%3C%2Ftext%3E%3Crect%20x%3D%22552%22%20y%3D%22219.4%22%20width%3D%2280%22%20height%3D%2250.6%22%20rx%3D%224%22%20fill%3D%22%232f6fed%22%20opacity%3D%220.9%22%2F%3E%3Ctext%20x%3D%22592%22%20y%3D%22211.4%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2214%22%20fill%3D%22%231b1f24%22%3E23%3C%2Ftext%3E%3Ctext%20x%3D%22592%22%20y%3D%22290%22%20text-anchor%3D%22middle%22%20font-family%3D%22sans-serif%22%20font-size%3D%2213%22%20fill%3D%22%23667085%22%3Eremote%3C%2Ftext%3E%3C%2Fsvg%3E)

## Write invariants

- The key is immutable: `documents/<artifact>/<build>/source.qmd`, `results/<build>/index.html`.
- A body ≤ `BLOB_INLINE_MAX` is in the metadata row, otherwise in the blob store.
- First the body, then the metadata transaction; only the transaction changes the visibility.

Formally, the transition of the build state is a compare-and-set:

$$\text{Update}(s \to s') = \{\text{rows affected} \mid \texttt{UPDATE builds SET status}=s' \texttt{ WHERE id}=? \texttt{ AND status}=s\}$$

$$\text{Publish}(b) = \texttt{desired\_build} = b \;\wedge\; \texttt{deleted\_at} \texttt{ IS NULL} \;\Rightarrow\; \texttt{published\_build} \gets b$$

# Authorization

| Way | For whom | Tokens for agents | SSO |
|---|---|---|---|
| Personal token | agents, CLI | yes | no |
| OIDC | people and agents | OAuth 2.1 | yes |
| Keycloak | OIDC profile | + service accounts | yes |
| LDAP or AD | people | no (PAT) | no |

# Variable reference

The main parameters (the full list is in `internal/config/config.go`).

| Variable | Default | Purpose |
|---|---|---|
| `AIFOLIO_PUBLIC_BASE_URL` | — | Public origin |
| `AIFOLIO_LISTEN_ADDR` | :8080 | Listener address |
| `AIFOLIO_PUBLIC_HOSTS` | — | Hosts only for the reader |
| `AIFOLIO_LOG_LEVEL` | info | Log level |
| `AIFOLIO_META_DRIVER` | sqlite | sqlite or postgres |
| `AIFOLIO_META_SQLITE_PATH` | data/aifolio.db | SQLite file |
| `AIFOLIO_META_POSTGRES_DSN` | — | PostgreSQL DSN |
| `AIFOLIO_BLOB_DRIVER` | disk | disk, postgres or s3 |
| `AIFOLIO_BLOB_DISK_DIR` | data/blobs | Body directory |
| `AIFOLIO_BLOB_INLINE_MAX` | 262144 | Inline storage threshold |
| `AIFOLIO_BLOB_S3_ENDPOINT` | — | S3 endpoint |
| `AIFOLIO_BLOB_S3_BUCKET` | — | Bucket |
| `AIFOLIO_BLOB_S3_REGION` | us-east-1 | Region |
| `AIFOLIO_BLOB_S3_PATH_STYLE` | true | Path-style for MinIO |
| `AIFOLIO_MAX_SOURCE_BYTES` | 20971520 | Upload limit |
| `AIFOLIO_MAX_HTML_BYTES` | 52428800 | HTML limit |
| `AIFOLIO_MAX_QUEUED` | 20 | Queue length |
| `AIFOLIO_MAX_ARTIFACTS_PER_USER` | 200 | Artifact quota |
| `AIFOLIO_MAX_BYTES_PER_USER` | 536870912 | Byte quota |
| `AIFOLIO_MAX_VERSIONS_PER_ARTIFACT` | 10 | Stored revisions |
| `AIFOLIO_BUILD_EXECUTOR` | local | local or k8sjob |
| `AIFOLIO_BUILD_QUARTO_BIN` | quarto | Path to Quarto |
| `AIFOLIO_BUILD_VENDOR_DIR` | — | Offline assets |
| `AIFOLIO_BUILD_MAX_RUNNING` | 2 | Parallel builds |
| `AIFOLIO_BUILD_RENDER_TIMEOUT` | 120s | Render timeout |
| `AIFOLIO_BUILD_TOTAL_DEADLINE` | 600s | Build deadline |
| `AIFOLIO_BUILD_POLL_INTERVAL` | 3s | Queue poll |
| `AIFOLIO_BUILD_K8S_NAMESPACE` | aifolio | Namespace of Jobs |
| `AIFOLIO_BUILD_K8S_RENDERER_IMAGE` | — | Render image |
| `AIFOLIO_BUILD_K8S_TRANSFER_IMAGE` | — | Transfer image |
| `AIFOLIO_BUILD_TRANSFER_URL` | — | Internal API address |
| `AIFOLIO_TRANSFER_SECRET` | — | Capability secret |
| `AIFOLIO_AUTH_SESSION_SECRET` | — | Session signature |
| `AIFOLIO_AUTH_SESSION_TTL` | 720h | Session lifetime |
| `AIFOLIO_AUTH_LOGIN_PROVIDERS` | — | oidc, ldap |
| `AIFOLIO_AUTH_ADMIN_EMAILS` | — | Administrators |
| `AIFOLIO_DEV_LOGIN_EMAIL` | — | Local login (loopback) |
| `AIFOLIO_OIDC_ISSUER` | — | IdP issuer |
| `AIFOLIO_OIDC_CLIENT_ID` | — | Client ID |
| `AIFOLIO_OIDC_CLIENT_SECRET` | — | Client secret |
| `AIFOLIO_OIDC_ROLE_CLAIM` | groups | Role claim |
| `AIFOLIO_OIDC_ALLOW_SIGNUP` | true | Automatic account creation |
| `AIFOLIO_LDAP_URL` | — | Directory address |
| `AIFOLIO_LDAP_BASE_DN` | — | Search base |
| `AIFOLIO_LDAP_USER_FILTER` | (uid=%s) | User filter |
| `AIFOLIO_LDAP_GROUP_FILTER` | (member=%s) | Group filter |
| `AIFOLIO_LDAP_ROLE_GROUPS` | — | Group → role |
| `AIFOLIO_LDAP_STARTTLS` | true | StartTLS |

# Examples

## Publication through HTTP

```bash
curl -s -X POST __BASE_URL__/api/v1/artifacts \
  -H "Authorization: Bearer $AIFOLIO_TOKEN" \
  -F file=@report.md -F format=markdown -F idempotency_key=report-42 -F wait_seconds=60
```

## Update with a version

```bash
curl -s -X PUT __BASE_URL__/api/v1/artifacts/$ID \
  -H "Authorization: Bearer $AIFOLIO_TOKEN" -H 'If-Match: "7"' \
  -F file=@report.md -F idempotency_key=report-43
```

## Tool handler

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

## Compare-and-set in SQL

```sql
-- The publication pointer switches only while the artifact still needs the build.
UPDATE artifacts SET published_build = ?, published_byte_size = ?, updated_at = ?,
                      first_published_at = COALESCE(first_published_at, ?)
WHERE id = (SELECT artifact_id FROM builds WHERE id = ?)
  AND deleted_at IS NULL AND desired_build = ?;
```

## Job manifest (fragment)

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

## Client configuration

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

# Illustrative data set

A short example of a table with numbers (they are **synthetic** and are necessary only for the layout):

| # | Parallel | Artifacts | p50, ms | p95, ms | Errors | Throughput, items/s | Status |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | 1 | 50 | 71 | 156 | 0 | 320.5 | ok |
| 2 | 2 | 100 | 95 | 244 | 0 | 409.8 | ok |
| 3 | 3 | 150 | 100 | 282 | 0 | 531.9 | ok |
| 4 | 4 | 200 | 114 | 240 | 0 | 833.3 | ok |
| 5 | 5 | 250 | 123 | 241 | 0 | 1037.3 | ok |
| 6 | 6 | 300 | 93 | 183 | 0 | 1639.3 | ok |
| 7 | 7 | 350 | 138 | 374 | 0 | 935.8 | ok |
| 8 | 8 | 400 | 113 | 285 | 0 | 1403.5 | ok |
| 9 | 9 | 450 | 127 | 355 | 0 | 1267.6 | ok |
| 10 | 10 | 500 | 160 | 327 | 2 | 1529.1 | degradation |
| 11 | 11 | 550 | 167 | 461 | 0 | 1193.1 | saturation |
| 12 | 12 | 600 | 179 | 473 | 1 | 1268.5 | degradation |

# Mathematics

Series and integrals: $\sum_{n=1}^{\infty} \frac{1}{n^2} = \frac{\pi^2}{6}$, and $\int_{-\infty}^{\infty} e^{-x^2}\,dx = \sqrt{\pi}$.

$$\begin{pmatrix} a & b \\ c & d \end{pmatrix} \begin{pmatrix} x \\ y \end{pmatrix} = \begin{pmatrix} ax + by \\ cx + dy \end{pmatrix}, \qquad \det A = ad - bc$$

$$f(n) = \begin{cases} \mathcal{O}(1) & n \le 1 \\ n \log n & n > 1 \text{ when sorting} \end{cases}$$

$$\nabla \cdot \vec{E} = \frac{\rho}{\varepsilon_0}, \qquad e^{i\pi} + 1 = 0$$

# Glossary

| Term | Meaning |
|---|---|
| **Artifact** | A published document with a permanent link. |
| **Build** | One attempt to transform the source into HTML. |
| **Revision** | A successful build available for rollback. |
| **Capability** | An HMAC token that gives access to the transfer endpoints of one build. |
| **Idempotency key** | A key that turns a repeat of the request into the same result. |
| **Base version** | The version of the artifact that the update works with. |
| **Desired build** | The build that the artifact wants to publish. |
| **Published build** | The build that the reader serves. |
| **Staging** | A build whose body is still written. |
| **Reader** | The public page `/d/<uuid>/`. |
| **Dashboard** | The workspace of the owner of the artifacts. |
| **Connection** | A personal token or an OAuth client of an agent. |
| **Principal** | The authenticated subject of the request. |
| **PAT** | Personal Access Token, a personal token. |
| **Resource server** | A service that accepts the tokens of an external IdP. |
| **PKCE** | An OAuth extension for public clients. |
| **JWKS** | The set of signing keys of the IdP. |
| **Claim** | A statement inside the token. |
| **Issuer** | The identifier of the issuer of the token. |
| **Audience** | The recipient of the token. |
| **Simple bind** | The password check in LDAP. |
| **memberOf** | The attribute of the user groups in the directory. |
| **Inline** | A body stored in the metadata row. |
| **Blob** | A body moved to the object storage. |
| **CAS** | Compare-and-set, a conditional update of a row. |
| **Advisory lock** | A database-level lock that serializes transactions. |
| **CSP** | Content-Security-Policy, a browser policy. |
| **Sandbox** | An opaque origin without access to cookies. |
| **Seccomp** | A filter of system calls. |
| **Stateless** | An MCP mode without session identifiers. |
| **Streamable HTTP** | The MCP transport over HTTP POST. |
| **Structured output** | A typed result of a tool. |
| **Quarto** | A publishing engine for scientific documents. |
| **Embed resources** | The embedding of dependencies into one HTML. |
| **Front matter** | The YAML header of a document. |
| **Callout** | A highlighted block with a hint or a warning. |
| **ETag** | The version of a resource for conditional requests. |
| **Retry-After** | A header that suggests a pause before a repeat. |
| **IdP** | Identity provider. |
| **DCR** | Dynamic Client Registration, the self-registration of an OAuth client. |

# Questions and answers

## The link stopped opening

The artifact is deleted; a restore is possible for 30 days from the dashboard.

## The build fails with "executable code cells"

Remove `{python}` from the code block: executable cells are prohibited.

## The link did not update after an edit

The new revision did not build; the old page stays until success.

## Error version_conflict

Send the current `base_version` from `get_artifact`.

## Error busy

The queue is full; repeat after `Retry-After` seconds.

## HTML is rejected

Remove external resources, iframe and forms.

## The token does not work

Check the prefix `afp_`, the lifetime and the revocation in "Connections".

## The dashboard does not let me in

A login through an IdP or LDAP is necessary; on a laptop — the dev login.

## The page weighs 9–12 MB

The libraries Plotly, Vega and MathJax are embedded.

## How to roll back

"Revisions" in the artifact card → "Roll back".

# Changelog

| Version | Change |
|---|---|
| 0.1.0 | First release: MCP, pipeline, reader, dashboard |
| 0.1.1 | Dev login for the local run |
| 0.1.2 | Dates in the front matter are accepted |
| — | Retention and garbage collection (plan) |
| — | Comments and sharing (plan) |
| — | Audit log (plan) |
| — | React format (plan) |
| — | Custom metrics (plan) |

# Launch checklist

- [x] Images built
- [x] Secrets set
- [x] Migrations applied
- [x] User and token created
- [x] First artifact published
- [ ] Corporate IdP connected
- [ ] Retention configured
- [ ] Audit log enabled
