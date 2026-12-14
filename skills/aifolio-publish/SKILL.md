---
name: aifolio-publish
description: Publish a document to an AIFolio server and get its permanent public link, over MCP or plain curl. Use when the user asks to publish, share or update a document, report or notes on AIFolio, hands over an AIFolio URL or token, or needs a file on disk uploaded there.
---

# Publish to AIFolio

AIFolio is a self-contained home for documents: an agent publishes one and gets a permanent public link; people open the link in a browser and manage the document in a dashboard. A first publication creates the link, every update keeps it.

## What you need

- **Server address**: the application host, for example `https://aifolio.example.com`. Its MCP endpoint is `<server>/mcp`. Documents are served from a separate reader host, which every result names.
- **Token**: a personal access token (`afp_…`) from the dashboard page «Подключения» or from `aifolio token create --email <email> --label <name>`. A token belongs to one account: whatever it publishes is owned by that account.

Read both from the environment (`AIFOLIO_URL`, `AIFOLIO_TOKEN`) when they are there. They stay out of the document and out of files you commit.

## 1. Connect

Pick the line for your agent in [references/connect.md](references/connect.md): Claude Code, Codex, Cursor and any `mcp.json` client, or a plain shell with no MCP client at all.

Confirm the connection with `whoami`. Done when it names the account the token belongs to.

## 2. Publish a new document

One call:

```
publish_artifact(
  content         = the whole document
  format          = "markdown" | "qmd" | "html"
  title           = "Quarterly report",          # optional
  idempotency_key = "quarterly-report-2026-q1",  # required: 1–128 characters, unique per attempt
  wait_seconds    = 60,                           # 0–120, default 15
)
```

`title` names the browser tab and the link preview wherever the document has no title of its own, and a rendered document with no top-level heading gets it as the visible heading. A title written in the document wins, and an `html` page keeps its own.

`markdown` renders on the server into one self-contained page: headings, tables, fenced code, Mermaid diagrams, `$math$`. Start there. `qmd` adds Quarto features from the front matter (a theme, a table of contents) and takes plain fenced code only — nothing executes. `html` is for a page that needs its own layout or script, fully inline.

What the renderer rejects, so write around it:

- External resources: images by URL, linked local files, scripts from a CDN. Inline them (`data:` URIs for images).
- Mermaid labels with `: / ( ) [ ] { } | ` outside quotes: write `E["Job: fetch → render"]`.
- iframes, forms and meta refresh in `html`.

A retry after a timeout repeats the same `idempotency_key` and gets the same build back.

## 3. Update an existing document

The link stays; only the content changes:

```
get_artifact(artifact_id)                    # note artifact.version
update_artifact(
  artifact_id, content, base_version = that version,
  idempotency_key = "quarterly-report-2026-q1-fix-2",  # a new key per attempt, as above
  wait_seconds = 60,
)
```

The old page stays live until the new revision renders; a failed render leaves it untouched. `version_conflict` names the current version: take that number and call again — a refused attempt created nothing, so the same key is right.

## 4. Read the result

The fields live in the structured result: `artifact.url`, `artifact.version`, `build.build_id`, `build.status`. A shell client reads them at `.result.structuredContent` (see [references/connect.md](references/connect.md#read-a-result-from-the-shell)).

`build.status` settles the question:

- `succeeded`: the page is live at `artifact.url`.
- `queued` or `running`: poll `get_build(build_id)` until it settles. The link answers `404` until the first successful build.
- `failed`: `build.error` says why. Fix the content and publish again with a new `idempotency_key`.

`reused: true` means an earlier call with this `idempotency_key` already created the build. A refused call has `isError` set and a text beginning with `invalid:`, `not_found:` or `version_conflict:`.

**A long wait can be cut short by a proxy in front of the server**: a `504`, an empty answer or a line such as `upstream request timeout`. The server usually accepted the build anyway. Repeat the same call with the same `idempotency_key` (`reused: true` hands it back), or find it with `list_artifacts` and follow with `get_build`. A second publication with a new key would duplicate the document.

## 5. Verify, then report

Done when both hold:

1. `build.status` is `succeeded`.
2. `GET artifact.url` without a token answers `200`.

Report the link and the title. The page follows the reader's system theme and carries a theme switch.

## Files on disk

A document too large to pass as an argument, or a ZIP with local resources, goes through the HTTP API instead: [references/large-files.md](references/large-files.md).

## Standing rules

- Secrets stay out of the published document: tokens, keys, passwords, personal data the link was not meant for.
- One document is one artifact: a fix is an update, not a second publication.
- A link reaches the user only after step 5 passed.
- Identifiers (`artifact_id`, `build_id`, versions, addresses) come from tool results.
