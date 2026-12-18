---
title: Установить через compose
weight: 12
---

Стенд на одном компьютере: сервис, воркер с Quarto, PostgreSQL, MinIO (S3), а для проверки метрик — Prometheus и Grafana. Исходники — в репозитории, порт приложения — `8080`.

## Что нужно

Docker с плагином Compose и свободные порты `8080`, `9001`, `9090`, `9091`, `3000` (если порт занят, его меняют в `.env`: `AIFOLIO_HTTP_PORT`, `AIFOLIO_PROMETHEUS_PORT`, `AIFOLIO_GRAFANA_PORT`).

## Поднять

```bash
git clone https://github.com/BeatleZhis/AIFolio.git && cd AIFolio/deploy
cp .env.example .env
# в .env задайте два секрета (любые случайные строки от 32 символов):
#   AIFOLIO_AUTH_SESSION_SECRET, AIFOLIO_TRANSFER_SECRET
docker compose -f compose.yaml up -d --build
docker compose -f compose.yaml run --rm api user create --email you@example.com --name "Вы"
docker compose -f compose.yaml run --rm api token create --email you@example.com --label claude-code
```

## Проверить

```bash
curl -s http://localhost:8080/healthz                      # {"status":"ok"}
curl -s -o /dev/null -w '%{http_code}\n' http://localhost:8080/login   # 200
docker compose -f compose.yaml run --rm api storage verify  # result: ok
```

1. Дашборд: `http://localhost:8080/login` — вход по паролю; пароль администратора задаётся там же или командой `aifolio user set-password --email you@example.com --password-stdin`.
2. Агент подключается к `http://localhost:8080/mcp` с токеном из последней команды — [быстрый старт агента]({{< relref "/docs/quickstart/agent-mcp.md" >}}).
3. Метрики: `http://localhost:8080/metrics` (API) и `http://localhost:9090/metrics` (воркер), Grafana — `http://localhost:3000` (анонимный администратор) с дашбордом AIFolio.

## Что получилось

Контейнеры `postgres`, `minio`, `minio-init`, `migrate`, `api`, `worker`, `prometheus`, `grafana`; данные — в томах `pgdata` и `minio`. Это режим `cluster` в миниатюре: API и воркер разделены, метаданные в Postgres, тела в S3, рендер выполняется в воркере (исполнители описаны в [Сборке]({{< relref "/docs/learn/build.md" >}})).

```bash
docker compose -f compose.yaml down        # остановить, данные остаются
docker compose -f compose.yaml down -v     # остановить и удалить данные
```

Все настройки стенда и проверка восстановления из копии — в [руководстве о резервной копии]({{< relref "/docs/guides/backup.md" >}}). Команды этой страницы проверены на чистом стенде: [доказательства]({{< relref "/docs/dev/docs.md#проверка-команд" >}}).
