---
title: Метрики
weight: 47
---

`GET /metrics` — Prometheus-формат на хосте приложения без токена; в режиме `cluster` воркер дополнительно отдаёт свои метрики на `AIFOLIO_WORKER_LISTEN_ADDR` (по умолчанию `:9090`). Как собрать и показать — [руководство]({{< relref "/docs/guides/metrics.md" >}}).

## Очередь

Читаются из базы при каждом scrape, поэтому одинаковы на всех репликах.

| Метрика | Тип | Смысл |
|---|---|---|
| `aifolio_builds_queued` | gauge | сборки, ждущие воркера |
| `aifolio_builds_running` | gauge | сборки, взятые воркером |
| `aifolio_queue_oldest_queued_age_seconds` | gauge | возраст старейшей ожидающей сборки; 0 при пустой очереди |

## Рендеры

В памяти процесса: успех отмечает API (или воркер в `single`/`local`), отказ и отмену — тот, кто их зафиксировал; Prometheus суммирует реплики.

| Метрика | Метки | Смысл |
|---|---|---|
| `aifolio_renders_total` | `outcome` = `succeeded`, `failed`, `cancelled` | завершённые сборки |
| `aifolio_render_duration_seconds` | `outcome` | от старта сборки до конца (гистограмма) |
| `aifolio_published_page_bytes` | — | размер страницы в момент публикации (гистограмма) |

## Запросы

| Метрика | Метки | Смысл |
|---|---|---|
| `aifolio_http_responses_total` | `surface` = `api`, `mcp`, `web`, `reader`, `other`; `code` — HTTP-статус | ответы; отказы доступа — `401`/`403`, внутренние ошибки — `5xx` |

## Лимиты

| Метрика | Метки | Смысл |
|---|---|---|
| `aifolio_ratelimit_clients` | `scope` = `login`, `mcp`, `api` | сколько клиентов различает лимитер ([лимиты]({{< relref "/docs/guides/rate-limits.md" >}})) |
| `aifolio_ratelimit_errors_total` | — | запросы, прошедшие без счёта из-за ошибки хранилища; пока растёт, лимит не действует |

В метках только фиксированные словари (`outcome`, `surface`, `code`, `scope`): идентификаторы пользователей, артефактов, сборок и токенов в них не попадают.

## Примеры запросов

```promql
# отказы доступа в секунду по поверхностям
sum by (surface) (rate(aifolio_http_responses_total{code=~"401|403"}[5m]))
# доля неудачных рендеров за 15 минут
sum(rate(aifolio_renders_total{outcome="failed"}[15m])) / sum(rate(aifolio_renders_total[15m]))
# p95 длительности рендера
histogram_quantile(0.95, sum by (le) (rate(aifolio_render_duration_seconds_bucket[5m])))
```

Кроме метрик сервиса отдаются стандартные `go_*` и `process_*`.
