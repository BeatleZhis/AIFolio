---
title: Quotas and limits
weight: 29
---

Each account has quotas, and each publication has sizes and time limits. An excess gives the error `quota_exceeded` or `invalid`, not a silent truncation.

## Account quotas

| Variable | Default | What it limits |
|---|---|---|
| `AIFOLIO_MAX_ARTIFACTS_PER_USER` | 200 | the number of artifacts of one owner |
| `AIFOLIO_MAX_BYTES_PER_USER` | 512 MiB | body bytes: sources and results of all revisions |
| `AIFOLIO_MAX_VERSIONS_PER_ARTIFACT` | 10 | the number of revisions that keep content (see [Revision]({{< relref "/docs/learn/revision.md" >}})) |
| `AIFOLIO_MAX_QUEUED` | 20 | the number of builds in the account queue; above the limit — `busy` with `Retry-After` |

The quota returns when the revision limit frees an old revision. The quota also returns when [retention]({{< relref "/docs/learn/retention.md" >}}) removes a failed build or deletes a closed artifact.

## Sizes and time limits

| Variable | Default | What it limits |
|---|---|---|
| `AIFOLIO_MAX_SOURCE_BYTES` | 20 MiB | upload |
| `AIFOLIO_MAX_HTML_BYTES` | 50 MiB | ready page |
| `AIFOLIO_BUILD_RENDER_TIMEOUT` | 120 s | one render |
| `AIFOLIO_BUILD_TOTAL_DEADLINE` | 600 s | build from start to result |
| `AIFOLIO_RETRY_AFTER` | 30 s | `Retry-After` for `busy` |

The unpack of a ZIP with local resources is limited by constants: 100 MiB and 500 files. The full list of settings is in the [Reference]({{< relref "/docs/reference/config.md" >}}).
