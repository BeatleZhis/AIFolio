---
title: Quick starts
weight: 10
---

A quick start is a short path to a working result for one way to use the service. The pages of this section explain nothing. Each concept is described in [Basics]({{< relref "/docs/learn/_index.md" >}}). The [Reference]({{< relref "/docs/reference/_index.md" >}}) describes each command.

| Who | Result | Page |
|---|---|---|
| Operator, try it | a trial run in one Docker container: dashboard, MCP and render; the data lives until the stop | [Run in Docker with one command]({{< relref "/docs/quickstart/docker.md" >}}) |
| Agent: Claude Code, Codex, Cursor, any MCP client or curl | a published document and a permanent link | [Connect an agent through MCP]({{< relref "/docs/quickstart/agent-mcp.md" >}}) |
| Operator on one computer | the service in Docker Compose with PostgreSQL, MinIO and Grafana | [Install with compose]({{< relref "/docs/quickstart/compose.md" >}}) |
| Operator in Kubernetes, one pod | the Helm chart in `single` mode: SQLite on a PVC, render in the same pod | [Install the Helm chart in single mode]({{< relref "/docs/quickstart/helm-single.md" >}}) |
| Operator in Kubernetes, fault tolerance | the Helm chart in `cluster` mode: API, workers, render Jobs, PostgreSQL and S3 | [Install the Helm chart in cluster mode]({{< relref "/docs/quickstart/helm-cluster.md" >}}) |
