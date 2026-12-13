# Upload a file to AIFolio over HTTP

For a document on disk that is too large to pass as a tool argument, or a ZIP with local resources. Same token, same account, same limits as the tools. Needs the `CURL_CFG` from [connect.md](connect.md#no-mcp-client-only-a-shell).

## JSON, streaming the content off disk

```bash
jq -n --rawfile content report.md --arg format markdown --arg title "Report" \
   --arg key "report-$(date +%Y%m%d-%H%M%S)" \
   '{format:$format, title:$title, idempotency_key:$key, content:$content}' \
| curl -sS --connect-timeout 10 -m 200 -X POST "$AIFOLIO_URL/api/v1/artifacts" -K "$CURL_CFG" -H 'Content-Type: application/json' -d @-
```

## A ZIP with local resources

```bash
curl -sS --connect-timeout 10 -m 200 -X POST "$AIFOLIO_URL/api/v1/artifacts" -K "$CURL_CFG" \
  -F "file=@report.zip" -F format=qmd -F "title=Report" -F "idempotency_key=report-$(date +%Y%m%d-%H%M%S)"
```

## Read the answer

JSON with `.artifact` and `.build`, the same fields as the tool result: `.artifact.url` is the public link, `.build.status` starts the build. Until it settles:

```bash
BUILD_ID=<build_id>   # .build.build_id from the answer
curl -sS "$AIFOLIO_URL/api/v1/builds/$BUILD_ID" -K "$CURL_CFG" | jq '{status, error}'
```

`succeeded` or `failed` ends the wait; then `GET .artifact.url` without a token must answer `200`.
