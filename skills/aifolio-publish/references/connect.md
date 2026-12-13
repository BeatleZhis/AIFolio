# Connect to AIFolio

`$AIFOLIO_URL` is the application host without a trailing slash. The token goes to the client through its own private configuration or, in the shell, through a temporary curl config file.

## Claude Code

```bash
claude mcp add --transport http aifolio "$AIFOLIO_URL/mcp" --header "Authorization: Bearer $AIFOLIO_TOKEN"
```

## Codex CLI

In `~/.codex/config.toml`:

```toml
[mcp_servers.aifolio]
url = "https://aifolio.example.com/mcp"
bearer_token_env_var = "AIFOLIO_TOKEN"
```

## Cursor and any client that reads an mcp.json

```json
{ "mcpServers": { "aifolio": {
    "type": "http",
    "url": "https://aifolio.example.com/mcp",
    "headers": { "Authorization": "Bearer <AIFOLIO_TOKEN>" } } } }
```

## No MCP client, only a shell

The endpoint speaks JSON-RPC over HTTP POST; no handshake is needed. Needs `curl` and `jq`. A call may wait up to 120 seconds for a render, so the function allows 150 and gives up on connecting after 10.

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
    '{'*) printf '%s\n' "$out" ;;                                                 # plain JSON
    *'data: '*) printf '%s\n' "$out" | grep '^data: ' | tail -1 | sed 's/^data: //' ;; # server-sent events
    *) printf '%s\n' "$out" ;;                                                    # an error as text
  esac
}
```

`CURL_CFG` is written once per shell session; each later `mcp` call reuses it.

## Call a tool from the shell

The params are `{"name": <tool>, "arguments": {…}}`:

```bash
mcp tools/list | jq -r '.result.tools[].name'
mcp tools/call '{"name":"whoami","arguments":{}}'
```

## Read a result from the shell

Tool results sit under `.result.structuredContent`; `.result.content[0].text` is a short line such as `ok`. A refused call has `.result.isError` true, or `.error.message` when the request itself was wrong.

```bash
mcp tools/call '{"name":"get_artifact","arguments":{"artifact_id":"<id>"}}' \
  | jq '.result.structuredContent.artifact | {url, version}'
```

## Publish from the shell

Take the content from a file rather than pasting it into an argument. `idempotency_key` is required (1–128 characters), and the key in the example is a slug plus a timestamp, unique per attempt:

```bash
PARAMS=$(jq -n --rawfile content report.md --arg key "report-$(date +%Y%m%d-%H%M%S)" \
  '{name:"publish_artifact",arguments:{content:$content,format:"markdown",title:"Report",idempotency_key:$key,wait_seconds:60}}')
OUT=$(mcp tools/call "$PARAMS")
printf '%s\n' "$OUT" | jq '.result.structuredContent | {status: .build.status, url: .artifact.url, error: .build.error}'
```

Capture the answer first: a wait that a proxy cut short comes back as text (a `504` or `upstream request timeout`), and piping straight into `jq` would hide it behind a parse error. The server may have accepted the build all the same: see step 4 of the skill.
```
