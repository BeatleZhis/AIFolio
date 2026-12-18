# AIFolio

Сервис публикации артефактов работы ИИ. Агент публикует документ через **MCP** и получает постоянную публичную ссылку; человек открывает её без входа и управляет артефактами в дашборде. Один бинарник на Go, подключаемые хранилища (SQLite/диск, Postgres, S3) и вход (личные токены, OIDC/Keycloak, LDAP).

**Документация — [beatlezhis.github.io/AIFolio](https://beatlezhis.github.io/AIFolio/docs/).** Всё, что нужно знать, живёт там, каждый факт в одном месте:

| Что | Где |
|---|---|
| Начать | [быстрые старты](https://beatlezhis.github.io/AIFolio/docs/quickstart/): [агент через MCP](https://beatlezhis.github.io/AIFolio/docs/quickstart/agent-mcp/), [compose](https://beatlezhis.github.io/AIFolio/docs/quickstart/compose/), [Helm single](https://beatlezhis.github.io/AIFolio/docs/quickstart/helm-single/), [Helm cluster](https://beatlezhis.github.io/AIFolio/docs/quickstart/helm-cluster/) |
| Понять | [основы](https://beatlezhis.github.io/AIFolio/docs/learn/): артефакт, сборка, ревизия, публикация, аккаунты, идемпотентность, квоты, [гарантии](https://beatlezhis.github.io/AIFolio/docs/learn/guarantees/) |
| Сделать | [руководства](https://beatlezhis.github.io/AIFolio/docs/guides/): вход по SSO и LDAP, лимиты, метрики и дашборд, резервная копия |
| Посмотреть | [справочник](https://beatlezhis.github.io/AIFolio/docs/reference/): [инструменты MCP](https://beatlezhis.github.io/AIFolio/docs/reference/mcp/), [настройки](https://beatlezhis.github.io/AIFolio/docs/reference/config/), [команды](https://beatlezhis.github.io/AIFolio/docs/reference/cli/), [значения чарта](https://beatlezhis.github.io/AIFolio/docs/reference/chart/), [HTTP API](https://beatlezhis.github.io/AIFolio/docs/reference/http-api/), [метрики](https://beatlezhis.github.io/AIFolio/docs/reference/metrics/) |
| Развивать | [разработка](https://beatlezhis.github.io/AIFolio/docs/dev/): сборка, тесты, стенд; инструкции для агентов — [AGENTS.md](AGENTS.md) |

Исходники сайта — `docs/` в этом репозитории; справочник генерируется из кода. [Релизы](https://github.com/BeatleZhis/AIFolio/releases) · [задачи](https://github.com/BeatleZhis/AIFolio/issues) · [планы](ROADMAP.md) · скилл для агентов: [skills/aifolio-publish](skills/aifolio-publish/SKILL.md).
