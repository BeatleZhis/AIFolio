---
title: Справочник
weight: 40
---

Справочник даёт по одной записи на каждый инструмент, настройку, команду и значение чарта. Страницы `mcp`, `config`, `cli` и `chart` **генерируются из кода** тестами: `AIFOLIO_DOCS_UPDATE=1 go test ./internal/app/ ./internal/config/ ./cmd/aifolio/ ./internal/docsref/ -run Reference`. Если после изменения источника генератор не запускали, CI падает.

- [Инструменты и промпты MCP]({{< relref "/docs/reference/mcp.md" >}})
- [Настройки AIFOLIO_*]({{< relref "/docs/reference/config.md" >}})
- [Команды CLI]({{< relref "/docs/reference/cli.md" >}})
- [Значения Helm-чарта]({{< relref "/docs/reference/chart.md" >}})
- [HTTP API]({{< relref "/docs/reference/http-api.md" >}})
- [Метрики]({{< relref "/docs/reference/metrics.md" >}})
