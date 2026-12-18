---
title: Быстрые старты
weight: 10
---

Короткий путь до работающего результата — для каждого способа использования. Здесь ничего не объясняется: каждое понятие ведёт на свой раздел в [Основах]({{< relref "/docs/learn/_index.md" >}}), каждая команда — в [Справочник]({{< relref "/docs/reference/_index.md" >}}).

| Кто | Что получится | Страница |
|---|---|---|
| Агент (Claude Code, Codex, Cursor, любой MCP-клиент, curl) | опубликованный документ и постоянная ссылка | [Агент публикует через MCP]({{< relref "/docs/quickstart/agent-mcp.md" >}}) |
| Оператор, один компьютер | сервис в Docker Compose с Postgres, MinIO и Grafana | [Установить через compose]({{< relref "/docs/quickstart/compose.md" >}}) |
| Оператор, Kubernetes, один под | Helm-чарт в режиме `single`: SQLite на PVC, рендер в том же поде | [Установить Helm в режиме single]({{< relref "/docs/quickstart/helm-single.md" >}}) |
| Оператор, Kubernetes, отказоустойчивость | Helm-чарт в режиме `cluster`: API, worker'ы, Job'ы рендера, Postgres и S3 | [Установить Helm в режиме cluster]({{< relref "/docs/quickstart/helm-cluster.md" >}}) |
