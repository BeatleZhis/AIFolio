---
title: Connect an agent through MCP
weight: 11
---

An agent publishes a document through MCP (Streamable HTTP): one call to `publish_artifact` gives the document a permanent link that opens in a browser without login.

## Prepare the address and a token

1. **Server address**, for example `https://aifolio.example.com`; the MCP endpoint is `<server>/mcp`.
2. **Personal token** (`afp_…`) — on the "Connections" page in the dashboard, or with the command `aifolio token create --email <email> --label <name>`.

If the environment variables `AIFOLIO_URL` and `AIFOLIO_TOKEN` are set, read the address and the token from them.

> [!WARNING]
> Do not put the token in documents or commits.

## Connect the agent

{{< tabs "claude" "codex" "mcpjson" "curl" >}}
{{< tab "Claude Code" >}}

```bash
claude mcp add --transport http aifolio "$AIFOLIO_URL/mcp" --header "Authorization: Bearer $AIFOLIO_TOKEN"
```

{{< /tab >}}
{{< tab "Codex CLI" >}}

In `~/.codex/config.toml`:

```toml
[mcp_servers.aifolio]
url = "https://aifolio.example.com/mcp"
bearer_token_env_var = "AIFOLIO_TOKEN"
```

{{< /tab >}}
{{< tab "Cursor and any mcp.json" >}}

```json
{ "mcpServers": { "aifolio": {
    "type": "http",
    "url": "https://aifolio.example.com/mcp",
    "headers": { "Authorization": "Bearer <AIFOLIO_TOKEN>" } } } }
```

{{< /tab >}}
{{< tab "Without an MCP client, from the shell" >}}

```bash
export AIFOLIO_URL=https://aifolio.example.com
CURL_CFG=$(mktemp); trap 'rm -f "$CURL_CFG"' EXIT
printf 'header = "Authorization: Bearer %s"\n' "$AIFOLIO_TOKEN" > "$CURL_CFG"

mcp() { # mcp <method> [params-json]
  local body out params={}
  [ $# -ge 2 ] && params=$2
  body=$(jq -cn --arg method "$1" --argjson params "$params" '{jsonrpc:"2.0",id:1,method:$method,params:$params}')
  out=$(curl -sS --connect-timeout 10 -m 150 -X POST "$AIFOLIO_URL/mcp" -K "$CURL_CFG" \
        -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -d "$body")
  case $out in
    '{'*) printf '%s\n' "$out" ;;
    *'data: '*) printf '%s\n' "$out" | grep '^data: ' | tail -1 | sed 's/^data: //' ;;
    *) printf '%s\n' "$out" ;;
  esac
}
```

You need `curl` and `jq`. The call waits for the render for up to 120 seconds, so the curl timeout is 150.

{{< /tab >}}
{{< /tabs >}}

## Verify the connection

Call the tool `whoami`:

```
whoami
```

From the shell: `mcp tools/call '{"name":"whoami","arguments":{}}'`. The connection works if the response names the account of the token.

## Publish a document

Call `publish_artifact`:

```
publish_artifact(
  content         = "# Quarterly report\n\nReport text."
  format          = "markdown"
  title           = "Quarterly report"
  idempotency_key = "quarterly-report-2026-q1"
  wait_seconds    = 60
)
```

From the shell, the content comes from a file, and the key is made unique for each attempt:

```bash
PARAMS=$(jq -n --rawfile content report.md --arg key "report-$(date +%Y%m%d-%H%M%S)" \
  '{name:"publish_artifact",arguments:{content:$content,format:"markdown",title:"Report",idempotency_key:$key,wait_seconds:60}}')
OUT=$(mcp tools/call "$PARAMS")
printf '%s\n' "$OUT" | jq '.result.structuredContent | {status: .build.status, url: .artifact.url, error: .build.error}'
```

## Check the result

1. Check `build.status`: `succeeded` means done. If the status is `queued` or `running`, poll `get_build(build_id)`.
2. The link `artifact.url` opens without a token:

```bash
curl -s -o /dev/null -w '%{http_code}\n' "$AIFOLIO_URL$artifact_path"   # put the link path here — 200
```

## Next

- Updates, proxy interruptions and large files are described in [Basics]({{< relref "/docs/learn/_index.md" >}}).
- The parameters of all tools are in the [MCP reference]({{< relref "/docs/reference/mcp.md" >}}).
- The same recipe as one file for an agent in another project is the skill `skills/aifolio-publish` in the repository.

The commands of this page are verified on a clean instance: [evidence]({{< relref "/docs/dev/docs.md#проверка-команд" >}}).
