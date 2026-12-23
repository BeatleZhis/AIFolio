---
title: Запустить в Docker одной командой
weight: 10
---

Пробный запуск: один контейнер с API, воркером и Quarto, данные — в именованном томе Docker. Так быстрее всего открыть дашборд, подключить агента и увидеть первую страницу. Для постоянной установки берите [compose]({{< relref "/docs/quickstart/compose.md" >}}) или [Helm]({{< relref "/docs/quickstart/helm-single.md" >}}).

## 1. Запустить контейнер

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

Образ `aifolio-renderer` включает Quarto и весит около 850 МБ. Порт `8080` должен быть свободен. Если он занят, замените `-p 8080:8080` и `AIFOLIO_PUBLIC_BASE_URL` на свой порт.

Проверьте запуск:

```bash
curl -s http://localhost:8080/healthz     # {"status":"ok"}
```

## 2. Войти в дашборд

Откройте `http://localhost:8080/login` с email `admin@example.com` и паролем `trial-pass-123`. Первый администратор создаётся при старте из `AIFOLIO_AUTH_BOOTSTRAP_ADMIN_EMAIL` и `AIFOLIO_AUTH_BOOTSTRAP_ADMIN_PASSWORD`. Для своего запуска замените оба значения.

## 3. Подключить агента

Выпустите токен командой внутри контейнера — значение показывается один раз:

```bash
docker exec aifolio /usr/local/bin/aifolio token create --email admin@example.com --label agent
```

Дальше — [Подключить агента по MCP]({{< relref "/docs/quickstart/agent-mcp.md" >}}) с адресом `http://localhost:8080`.

## Остановить

`docker stop aifolio` останавливает контейнер и удаляет его: в команде есть `--rm`. Том `aifolio-data` остаётся. Следующий запуск той же командой открывает прежние артефакты, вход и записи аудита. Удалить данные: `docker volume rm aifolio-data`.

> [!NOTE]
> Образы до 0.1.33 не создают `/data` с владельцем процесса, и том на этом пути не записывается. Для них замените `-v aifolio-data:/data` на `--tmpfs /data:uid=65532,gid=65532,mode=0755` — тогда данные живут, пока работает контейнер.

> [!NOTE]
> Пробный запуск подходит только для локальной проверки. Для команды или семьи ставьте Helm в режиме `single`: [Установить Helm в режиме single]({{< relref "/docs/quickstart/helm-single.md" >}}).

Команды страницы проверены на чистом окружении: [доказательства]({{< relref "/docs/dev/docs.md#проверка-команд" >}}).
