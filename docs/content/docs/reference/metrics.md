---
title: Метрики
weight: 47
---

`GET /metrics` отдаёт метрики в формате Prometheus на хосте приложения. Токен не нужен. В режиме `cluster` воркер дополнительно отдаёт свои метрики на `AIFOLIO_WORKER_LISTEN_ADDR` (по умолчанию `:9090`). Как собрать и показать метрики, описано в [руководстве]({{< relref "/docs/guides/metrics.md" >}}).

## Очередь

Метрики очереди сервис читает из базы при каждом scrape, поэтому на всех репликах значения одинаковы.

| Метрика | Тип | Смысл |
|---|---|---|
| `aifolio_builds_queued` | gauge | сборки, которые ждут воркера |
| `aifolio_builds_running` | gauge | сборки, которые взял воркер |
| `aifolio_queue_oldest_queued_age_seconds` | gauge | возраст старейшей ожидающей сборки; `0` при пустой очереди |

## Рендеры

Счётчики рендеров хранятся в памяти процесса. Успех отмечает API. В режиме `single` и при исполнителе `local` успех отмечает воркер. Отказ и отмену отмечает процесс, который зафиксировал это состояние. Prometheus суммирует значения реплик.

| Метрика | Метки | Смысл |
|---|---|---|
| `aifolio_renders_total` | `outcome` = `succeeded`, `failed`, `cancelled` | завершённые сборки |
| `aifolio_render_duration_seconds` | `outcome` | время от старта сборки до конца (гистограмма) |
| `aifolio_published_page_bytes` | — | размер страницы в момент публикации (гистограмма) |

## Запросы

| Метрика | Метки | Смысл |
|---|---|---|
| `aifolio_http_responses_total` | `surface` = `api`, `mcp`, `web`, `reader`, `other`; `code` — HTTP-статус | ответы; отказы доступа — `401` и `403`, внутренние ошибки — `5xx` |

## Лимиты

| Метрика | Метки | Смысл |
|---|---|---|
| `aifolio_ratelimit_clients` | `scope` = `login`, `mcp`, `api` | сколько клиентов различает лимитер ([лимиты]({{< relref "/docs/guides/rate-limits.md" >}})) |
| `aifolio_ratelimit_errors_total` | — | запросы, которые прошли без счёта из-за ошибки хранилища; пока метрика растёт, лимит не действует |

Метки берутся только из фиксированных словарей: `outcome`, `surface`, `code`, `scope`. Идентификаторы пользователей, артефактов, сборок и токенов в метки не попадают.

## Примеры запросов

```promql
# отказы доступа в секунду по поверхностям
sum by (surface) (rate(aifolio_http_responses_total{code=~"401|403"}[5m]))
# доля неудачных рендеров за 15 минут
sum(rate(aifolio_renders_total{outcome="failed"}[15m])) / sum(rate(aifolio_renders_total[15m]))
# p95 длительности рендера
histogram_quantile(0.95, sum by (le) (rate(aifolio_render_duration_seconds_bucket[5m])))
```

Кроме метрик сервиса, эндпоинт отдаёт стандартные метрики `go_*` и `process_*`.
