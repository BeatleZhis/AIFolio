---
title: Build
weight: 23
---

A **build** (`build`) is one transformation of the source into a ready page. Each publication and update has its own build with a `build_id` and a status.

## Life cycle

```
queued ──▶ running ──▶ succeeded
   │           │
   │           └──▶ failed      (render error, deadline, lost render)
   └──▶ cancelled                (artifact closed, or revision superseded before the start)
```

- `queued` — the build waits for the worker. The queue holds `AIFOLIO_MAX_QUEUED` builds (20 by default); if it is full, the publication gets `busy` with `Retry-After`.
- `running` — the worker took the build and started the render.
- `succeeded` — the page is ready and, if the artifact waits for exactly this build, [published]({{< relref "/docs/learn/publication.md" >}}).
- `failed` — the reason is in `error`; the previous page stays at the link.
- `pruned` — a successful build of an old revision whose content was removed by the [revision limit]({{< relref "/docs/learn/revision.md" >}}); the row stays in the history.

## Render executors

Quarto does the render, and the **worker** starts it — the process `aifolio worker` (in `single` mode the same as `serve --worker`). `AIFOLIO_BUILD_EXECUTOR` sets the executor:

| `AIFOLIO_BUILD_EXECUTOR` | Where the render runs | Isolation |
|---|---|---|
| `local` (by default, compose, `single` mode) | in the worker process | the `offline` wrapper: a seccomp filter prohibits network for the render |
| `k8sjob` (`cluster` mode) | a Job in the cluster: init container `fetch`, container `render`, sidecar `upload` | the Job is under a seccomp filter without network; it talks to the API with the HMAC capability of one build (`/internal/builds/{id}/…`) and gets no account tokens |

The `html` format does not need a build — the page is published immediately.

## How long to wait

A publication with `wait_seconds` (15 by default in the MCP tools, 0 in the HTTP API; 120 maximum) waits for the result in the same call; `0` means do not wait, then the status is known through `get_build`. The render is limited by `AIFOLIO_BUILD_RENDER_TIMEOUT` (120 s), and the whole build by `AIFOLIO_BUILD_TOTAL_DEADLINE` (600 s): a build past the deadline is marked `failed`. Before the first successful build the link answers 404.
