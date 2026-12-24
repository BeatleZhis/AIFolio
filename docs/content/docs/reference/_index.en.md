---
title: Reference
weight: 40
---

The reference gives one entry for each tool, setting, command and chart value. Tests **generate** the pages `mcp`, `config`, `cli` and `chart` from the code: `AIFOLIO_DOCS_UPDATE=1 go test ./internal/app/ ./internal/config/ ./cmd/aifolio/ ./internal/docsref/ -run Reference`. If the generator was not started after a change in the source, CI fails.

- [MCP tools and prompts]({{< relref "/docs/reference/mcp.md" >}})
- [AIFOLIO_* settings]({{< relref "/docs/reference/config.md" >}})
- [CLI commands]({{< relref "/docs/reference/cli.md" >}})
- [Helm chart values]({{< relref "/docs/reference/chart.md" >}})
- [HTTP API]({{< relref "/docs/reference/http-api.md" >}})
- [Metrics]({{< relref "/docs/reference/metrics.md" >}})
