---
title: Подключить агента по MCP
weight: 11
---

Агент публикует документ через MCP (Streamable HTTP): один вызов `publish_artifact` — и у документа есть постоянная ссылка, которая открывается в браузере без входа.

## Подготовить адрес и токен

1. **Адрес сервера**, например `https://aifolio.example.com`; MCP-эндпоинт — `<сервер>/mcp`.
2. **Личный токен** (`afp_…`) — на странице «Подключения» в дашборде или командой `aifolio token create --email <email> --label <имя>`.

Если заданы переменные окружения `AIFOLIO_URL` и `AIFOLIO_TOKEN`, читайте адрес и токен из них.

> [!WARNING]
> Не пишите токен в документы и коммиты.

## Подключить агента

{{< tabs "claude" "codex" "mcpjson" "curl" >}}
{{< tab "Claude Code" >}}

```bash
claude mcp add --transport http aifolio "$AIFOLIO_URL/mcp" --header "Authorization: Bearer $AIFOLIO_TOKEN"
```

{{< /tab >}}
{{< tab "Codex CLI" >}}

В `~/.codex/config.toml`:

```toml
[mcp_servers.aifolio]
url = "https://aifolio.example.com/mcp"
bearer_token_env_var = "AIFOLIO_TOKEN"
```

{{< /tab >}}
{{< tab "Cursor и любой mcp.json" >}}

```json
{ "mcpServers": { "aifolio": {
    "type": "http",
    "url": "https://aifolio.example.com/mcp",
    "headers": { "Authorization": "Bearer <AIFOLIO_TOKEN>" } } } }
```

{{< /tab >}}
{{< tab "Без MCP-клиента, из shell" >}}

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

Нужны `curl` и `jq`. Вызов ждёт рендер до 120 секунд, поэтому таймаут curl — 150.

{{< /tab >}}
{{< /tabs >}}

## Проверить подключение

Вызовите инструмент `whoami`:

```
whoami
```

Из shell: `mcp tools/call '{"name":"whoami","arguments":{}}'`. Подключение работает, если в ответе назван аккаунт токена.

## Опубликовать документ

Вызовите `publish_artifact`:

```
publish_artifact(
  content         = "# Квартальный отчёт\n\nТекст отчёта."
  format          = "markdown"
  title           = "Квартальный отчёт"
  idempotency_key = "quarterly-report-2026-q1"
  wait_seconds    = 60
)
```

Из shell содержимое берут из файла, а ключ делают уникальным за попытку:

```bash
PARAMS=$(jq -n --rawfile content report.md --arg key "report-$(date +%Y%m%d-%H%M%S)" \
  '{name:"publish_artifact",arguments:{content:$content,format:"markdown",title:"Report",idempotency_key:$key,wait_seconds:60}}')
OUT=$(mcp tools/call "$PARAMS")
printf '%s\n' "$OUT" | jq '.result.structuredContent | {status: .build.status, url: .artifact.url, error: .build.error}'
```

## Проверить результат

1. Проверьте `build.status`: `succeeded` — готово. Если статус `queued` или `running`, опросите `get_build(build_id)`.
2. Ссылка `artifact.url` открывается без токена:

```bash
curl -s -o /dev/null -w '%{http_code}\n' "$AIFOLIO_URL$artifact_path"   # подставьте путь ссылки — 200
```

## Дальше

- Обновление, обрыв прокси и большие файлы — в [Основах]({{< relref "/docs/learn/_index.md" >}}).
- Параметры всех инструментов — в [Справочнике MCP]({{< relref "/docs/reference/mcp.md" >}}).
- Тот же рецепт одним файлом для агента в другом проекте — скилл `skills/aifolio-publish` в репозитории.

Команды страницы проверены на чистом экземпляре: [доказательства]({{< relref "/docs/dev/docs.md#проверка-команд" >}}).
