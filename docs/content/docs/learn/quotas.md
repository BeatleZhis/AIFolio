---
title: Квоты и лимиты
weight: 29
---

Каждый аккаунт имеет квоты, а каждая публикация — размеры и сроки. Превышение — ошибка `quota_exceeded` или `invalid`, а не молчаливое обрезание.

## Квоты аккаунта

| Переменная | По умолчанию | Что ограничивает |
|---|---|---|
| `AIFOLIO_MAX_ARTIFACTS_PER_USER` | 200 | артефактов у одного владельца |
| `AIFOLIO_MAX_BYTES_PER_USER` | 512 MiB | байт тел: исходники и результаты всех ревизий |
| `AIFOLIO_MAX_VERSIONS_PER_ARTIFACT` | 10 | ревизий, хранящих содержимое (см. [Ревизия]({{< relref "/docs/learn/revision.md" >}})) |
| `AIFOLIO_MAX_QUEUED` | 20 | сборок в очереди аккаунта; сверх — `busy` с `Retry-After` |

Квота возвращается, когда ревизия освобождается лимитом, когда [хранение]({{< relref "/docs/learn/retention.md" >}}) убирает неудачную сборку или удаляет закрытый артефакт.

## Размеры и сроки

| Переменная | По умолчанию | Что |
|---|---|---|
| `AIFOLIO_MAX_SOURCE_BYTES` | 20 MiB | загрузка |
| `AIFOLIO_MAX_HTML_BYTES` | 50 MiB | готовая страница |
| `AIFOLIO_BUILD_RENDER_TIMEOUT` | 120 s | один рендер |
| `AIFOLIO_BUILD_TOTAL_DEADLINE` | 600 s | сборка от старта до результата |
| `AIFOLIO_RETRY_AFTER` | 30 s | `Retry-After` у `busy` |

Распаковка ZIP с локальными ресурсами ограничена константами: 100 MiB и 500 файлов. Полный список настроек — в [Справочнике]({{< relref "/docs/reference/config.md" >}}).
