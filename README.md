<p align="center">
  <img src="internal/web/static/favicon.svg" width="96" height="96" alt="AIFolio">
</p>

<h1 align="center">AIFolio</h1>

<p align="center"><b>Русский</b> · <a href="README.en.md">English</a></p>

<p align="center">Самохостящийся сервис, где агенты публикуют документы через MCP, а люди открывают их по постоянной ссылке.</p>

<p align="center">
  <a href="https://github.com/BeatleZhis/AIFolio/actions/workflows/go.yml"><img src="https://github.com/BeatleZhis/AIFolio/actions/workflows/go.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/BeatleZhis/AIFolio/actions/workflows/docs.yml"><img src="https://github.com/BeatleZhis/AIFolio/actions/workflows/docs.yml/badge.svg" alt="docs"></a>
  <img src="https://img.shields.io/github/v/release/BeatleZhis/AIFolio?sort=semver" alt="релиз">
  <img src="https://img.shields.io/github/stars/BeatleZhis/AIFolio" alt="звёзды">
  <img src="https://img.shields.io/github/forks/BeatleZhis/AIFolio" alt="форки">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="MIT"></a>
</p>

---

AIFolio — сервис публикации артефактов работы ИИ. Агент (Claude Code, Codex, Cursor, любой MCP-клиент) публикует документ через **MCP** и получает постоянную публичную ссылку. Человек открывает ссылку без входа и управляет артефактами в дашборде. Один бинарник на Go, подключаемые хранилища (SQLite и диск, Postgres, S3) и вход (личные токены, OIDC и Keycloak, LDAP).

<img src="docs/static/img/demo.gif" alt="Агент публикует отчёт через MCP, страница открывается в браузере" width="900">

## Быстрый старт

Пробный запуск в Docker — одна команда. Образ включает Quarto; данные лежат в томе `aifolio-data` и переживают перезапуск контейнера:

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

Откройте <http://localhost:8080/login> (`admin@example.com` / `trial-pass-123`), затем выпустите токен агенту:

```bash
docker exec aifolio /usr/local/bin/aifolio token create --email admin@example.com --label agent
```

и подключите агента по [быстрому старту MCP](https://beatlezhis.github.io/AIFolio/docs/quickstart/agent-mcp/). Остановить: `docker stop aifolio` (контейнер удаляется, том остаётся — удалить данные: `docker volume rm aifolio-data`). Для постоянной установки — compose или Helm: [быстрые старты](https://beatlezhis.github.io/AIFolio/docs/quickstart/).

## Документация

Полная документация — быстрые старты, основы, руководства и справочник — на **[beatlezhis.github.io/AIFolio/docs/quickstart/](https://beatlezhis.github.io/AIFolio/docs/quickstart/)**. Каждый факт живёт в одном месте:

| Что | Где |
|---|---|
| Начать | [быстрые старты](https://beatlezhis.github.io/AIFolio/docs/quickstart/): [Docker одной командой](https://beatlezhis.github.io/AIFolio/docs/quickstart/docker/), [агент через MCP](https://beatlezhis.github.io/AIFolio/docs/quickstart/agent-mcp/), [compose](https://beatlezhis.github.io/AIFolio/docs/quickstart/compose/), [Helm single](https://beatlezhis.github.io/AIFolio/docs/quickstart/helm-single/), [Helm cluster](https://beatlezhis.github.io/AIFolio/docs/quickstart/helm-cluster/) |
| Понять | [основы](https://beatlezhis.github.io/AIFolio/docs/learn/): артефакт, сборка, ревизия, публикация, аккаунты, идемпотентность, квоты, [гарантии](https://beatlezhis.github.io/AIFolio/docs/learn/guarantees/) |
| Сделать | [руководства](https://beatlezhis.github.io/AIFolio/docs/guides/): вход по SSO и LDAP, лимиты, метрики и дашборд, резервная копия |
| Посмотреть | [справочник](https://beatlezhis.github.io/AIFolio/docs/reference/): [инструменты MCP](https://beatlezhis.github.io/AIFolio/docs/reference/mcp/), [настройки](https://beatlezhis.github.io/AIFolio/docs/reference/config/), [команды](https://beatlezhis.github.io/AIFolio/docs/reference/cli/), [значения чарта](https://beatlezhis.github.io/AIFolio/docs/reference/chart/), [HTTP API](https://beatlezhis.github.io/AIFolio/docs/reference/http-api/), [метрики](https://beatlezhis.github.io/AIFolio/docs/reference/metrics/) |
| Развивать | [разработка](https://beatlezhis.github.io/AIFolio/docs/dev/): сборка, тесты, стенд; инструкции для агентов — [AGENTS.md](AGENTS.md) |

Исходники сайта — `docs/` в этом репозитории; справочник генерируется из кода. [Релизы](https://github.com/BeatleZhis/AIFolio/releases) · [задачи](https://github.com/BeatleZhis/AIFolio/issues) · [планы](ROADMAP.md) · скилл для агентов: [skills/aifolio-publish](skills/aifolio-publish/SKILL.md).

## Лицензия

[MIT](LICENSE)
