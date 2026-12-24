---
title: Metrics
weight: 47
---

`GET /metrics` serves metrics in the Prometheus format on the application host. A token is not necessary. In `cluster` mode the worker also serves its own metrics on `AIFOLIO_WORKER_LISTEN_ADDR` (`:9090` by default). How to collect and show the metrics is described in the [guide]({{< relref "/docs/guides/metrics.md" >}}).

## Queue

The service reads the queue metrics from the database at each scrape, so the values are the same on all replicas.

| Metric | Type | Meaning |
|---|---|---|
| `aifolio_builds_queued` | gauge | builds that wait for the worker |
| `aifolio_builds_running` | gauge | builds that the worker took |
| `aifolio_queue_oldest_queued_age_seconds` | gauge | age of the oldest waiting build; `0` when the queue is empty |

## Renders

The render counters are in the memory of the process. The API records the success. In `single` mode and with the `local` executor, the worker records the success. The process that fixed the state records the failure and the cancellation. Prometheus sums the values of the replicas.

| Metric | Labels | Meaning |
|---|---|---|
| `aifolio_renders_total` | `outcome` = `succeeded`, `failed`, `cancelled` | ended builds |
| `aifolio_render_duration_seconds` | `outcome` | time from the start of the build to the end (histogram) |
| `aifolio_published_page_bytes` | — | page size at the moment of publication (histogram) |

## Requests

| Metric | Labels | Meaning |
|---|---|---|
| `aifolio_http_responses_total` | `surface` = `api`, `mcp`, `web`, `reader`, `other`; `code` — HTTP status | answers; access denials — `401` and `403`, internal errors — `5xx` |

## Limits

| Metric | Labels | Meaning |
|---|---|---|
| `aifolio_ratelimit_clients` | `scope` = `login`, `mcp`, `api` | how many clients the limiter distinguishes ([limits]({{< relref "/docs/guides/rate-limits.md" >}})) |
| `aifolio_ratelimit_errors_total` | — | requests that passed without a count because of a storage error; while the metric grows, the limit does not work |

The labels come only from fixed dictionaries: `outcome`, `surface`, `code`, `scope`. User, artifact, build and token identifiers do not get into the labels.

## Query examples

```promql
# access denials per second by surface
sum by (surface) (rate(aifolio_http_responses_total{code=~"401|403"}[5m]))
# share of failed renders over 15 minutes
sum(rate(aifolio_renders_total{outcome="failed"}[15m])) / sum(rate(aifolio_renders_total[15m]))
# p95 render duration
histogram_quantile(0.95, sum by (le) (rate(aifolio_render_duration_seconds_bucket[5m])))
```

Besides the service metrics, the endpoint serves the standard `go_*` and `process_*` metrics.
