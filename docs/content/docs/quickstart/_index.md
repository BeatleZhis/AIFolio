---
title: Быстрые старты
weight: 10
---

Быстрый старт — короткий путь до работающего результата для одного способа использования. Страницы раздела ничего не объясняют. Каждое понятие описано в [Основах]({{< relref "/docs/learn/_index.md" >}}). Каждую команду описывает [Справочник]({{< relref "/docs/reference/_index.md" >}}).

| Кто | Что получится | Страница |
|---|---|---|
| Оператор, попробовать | пробный запуск в одном контейнере Docker: дашборд, MCP и рендер; данные — до остановки | [Запустить в Docker одной командой]({{< relref "/docs/quickstart/docker.md" >}}) |
| Агент: Claude Code, Codex, Cursor, любой MCP-клиент или curl | опубликованный документ и постоянная ссылка | [Подключить агента по MCP]({{< relref "/docs/quickstart/agent-mcp.md" >}}) |
| Оператор на одном компьютере | сервис в Docker Compose с PostgreSQL, MinIO и Grafana | [Установить через compose]({{< relref "/docs/quickstart/compose.md" >}}) |
| Оператор в Kubernetes, один под | Helm-чарт в режиме `single`: SQLite на PVC, рендер в том же поде | [Установить Helm в режиме single]({{< relref "/docs/quickstart/helm-single.md" >}}) |
| Оператор в Kubernetes, отказоустойчивость | Helm-чарт в режиме `cluster`: API, воркеры, Job'ы рендера, PostgreSQL и S3 | [Установить Helm в режиме cluster]({{< relref "/docs/quickstart/helm-cluster.md" >}}) |
