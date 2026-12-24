<p align="center">
  <img src="internal/web/static/favicon.svg" width="96" height="96" alt="AIFolio">
</p>

<h1 align="center">AIFolio</h1>

<p align="center"><b>English</b> · <a href="README.ru.md">Русский</a></p>

<p align="center">A self-hosted service where agents publish documents through MCP and people open them by a permanent link.</p>

<p align="center">
  <a href="https://github.com/BeatleZhis/AIFolio/actions/workflows/go.yml"><img src="https://github.com/BeatleZhis/AIFolio/actions/workflows/go.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/BeatleZhis/AIFolio/actions/workflows/docs.yml"><img src="https://github.com/BeatleZhis/AIFolio/actions/workflows/docs.yml/badge.svg" alt="docs"></a>
  <img src="https://img.shields.io/github/v/release/BeatleZhis/AIFolio?sort=semver" alt="release">
  <img src="https://img.shields.io/github/stars/BeatleZhis/AIFolio" alt="stars">
  <img src="https://img.shields.io/github/forks/BeatleZhis/AIFolio" alt="forks">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="MIT"></a>
</p>

---

AIFolio is a publishing service for the artifacts of AI work. An agent (Claude Code, Codex, Cursor or any MCP client) publishes a document through **MCP** and gets a permanent public link. A person opens the link without signing in and manages the artifacts in the dashboard. One Go binary, pluggable storage (SQLite on disk, Postgres, S3) and sign-in (personal tokens, OIDC and Keycloak, LDAP).

<img src="docs/static/img/demo.en.gif" alt="An agent publishes a report through MCP; the page opens in the browser" width="900">

## Quick start

A trial run in Docker is one command. The image includes Quarto; the data lives in the volume `aifolio-data` and survives a container restart:

```bash
docker run --rm -d --name aifolio -p 8080:8080 -v aifolio-data:/data \
  -e AIFOLIO_PUBLIC_BASE_URL=http://localhost:8080 \
  -e AIFOLIO_AUTH_SESSION_SECRET="$(openssl rand -hex 16)" \
  -e AIFOLIO_AUTH_LOGIN_PROVIDERS=password \
  -e AIFOLIO_AUTH_BOOTSTRAP_ADMIN_EMAIL=admin@example.com \
  -e AIFOLIO_AUTH_BOOTSTRAP_ADMIN_PASSWORD=trial-pass-123 \
  -e AIFOLIO_META_SQLITE_PATH=/data/aifolio.db \
  -e AIFOLIO_BLOB_DISK_DIR=/data/blobs \
  --entrypoint /usr/local/bin/aifolio ghcr.io/beatlezhis/aifolio-renderer:latest serve --worker
```

Open <http://localhost:8080/login> (`admin@example.com` / `trial-pass-123`), then issue a token for the agent:

```bash
docker exec aifolio /usr/local/bin/aifolio token create --email admin@example.com --label agent
```

Then connect the agent with the [MCP quick start](https://beatlezhis.github.io/AIFolio/en/docs/quickstart/agent-mcp/). To stop: `docker stop aifolio` (the container is removed, the volume stays; to delete the data: `docker volume rm aifolio-data`). For a permanent installation use compose or Helm: [quick starts](https://beatlezhis.github.io/AIFolio/en/docs/quickstart/).

## Documentation

The full documentation — quick starts, basics, guides and reference — is at **[beatlezhis.github.io/AIFolio/en/docs/quickstart/](https://beatlezhis.github.io/AIFolio/en/docs/quickstart/)**. Each fact has one home:

| To | Go to |
|---|---|
| Start | [quick starts](https://beatlezhis.github.io/AIFolio/en/docs/quickstart/): [Docker in one command](https://beatlezhis.github.io/AIFolio/en/docs/quickstart/docker/), [an agent through MCP](https://beatlezhis.github.io/AIFolio/en/docs/quickstart/agent-mcp/), [compose](https://beatlezhis.github.io/AIFolio/en/docs/quickstart/compose/), [Helm single](https://beatlezhis.github.io/AIFolio/en/docs/quickstart/helm-single/), [Helm cluster](https://beatlezhis.github.io/AIFolio/en/docs/quickstart/helm-cluster/) |
| Understand | [basics](https://beatlezhis.github.io/AIFolio/en/docs/learn/): artifact, build, revision, publication, accounts, idempotency, quotas, [guarantees](https://beatlezhis.github.io/AIFolio/en/docs/learn/guarantees/) |
| Do | [guides](https://beatlezhis.github.io/AIFolio/en/docs/guides/): sign-in with SSO and LDAP, rate limits, metrics and dashboards, backup |
| Look up | [reference](https://beatlezhis.github.io/AIFolio/en/docs/reference/): [MCP tools](https://beatlezhis.github.io/AIFolio/en/docs/reference/mcp/), [settings](https://beatlezhis.github.io/AIFolio/en/docs/reference/config/), [commands](https://beatlezhis.github.io/AIFolio/en/docs/reference/cli/), [chart values](https://beatlezhis.github.io/AIFolio/en/docs/reference/chart/), [HTTP API](https://beatlezhis.github.io/AIFolio/en/docs/reference/http-api/), [metrics](https://beatlezhis.github.io/AIFolio/en/docs/reference/metrics/) |
| Develop | [development](https://beatlezhis.github.io/AIFolio/en/docs/dev/): build, tests, test stand; instructions for agents — [AGENTS.md](AGENTS.md) |

The site sources are in `docs/` of this repository; the reference is generated from the code. [Releases](https://github.com/BeatleZhis/AIFolio/releases) · [issues](https://github.com/BeatleZhis/AIFolio/issues) · [plans](ROADMAP.md) · the skill for agents: [skills/aifolio-publish](skills/aifolio-publish/SKILL.md).

## License

[MIT](LICENSE)
