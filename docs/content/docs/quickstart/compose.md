---
title: Установить через compose
weight: 12
---

Стенд целиком размещается на одном компьютере: сервис, воркер с Quarto, PostgreSQL и MinIO (S3). Для проверки метрик стенд включает Prometheus и Grafana. Исходники лежат в репозитории. Порт приложения — `8080`.

## Подготовить окружение

- Docker с плагином Compose.
- Свободные порты `8080`, `9001`, `9090`, `9091` и `3000`. Если порт занят, задайте другой порт в `.env`: `AIFOLIO_HTTP_PORT`, `AIFOLIO_PROMETHEUS_PORT` или `AIFOLIO_GRAFANA_PORT`.

## 1. Поднять стенд

Перед запуском задайте в `.env` два секрета — `AIFOLIO_AUTH_SESSION_SECRET` и `AIFOLIO_TRANSFER_SECRET` (любые случайные строки от 32 символов). Для входа в дашборд по паролю включите провайдер: `AIFOLIO_AUTH_LOGIN_PROVIDERS=password`. Без него дашборд не предлагает входа, а токены выпускают командой.

```bash
git clone https://github.com/BeatleZhis/AIFolio.git && cd AIFolio/deploy
cp .env.example .env
# в .env задайте два секрета (любые случайные строки от 32 символов) и AIFOLIO_AUTH_LOGIN_PROVIDERS=password
#   AIFOLIO_AUTH_SESSION_SECRET, AIFOLIO_TRANSFER_SECRET
docker compose -f compose.yaml up -d --build
docker compose -f compose.yaml run --rm api user create --email you@example.com --name "Вы"
docker compose -f compose.yaml run --rm api token create --email you@example.com --label claude-code
```

## 2. Проверить стенд

```bash
curl -s http://localhost:8080/healthz                      # {"status":"ok"}
curl -s -o /dev/null -w '%{http_code}\n' http://localhost:8080/login   # 200
docker compose -f compose.yaml run --rm api storage verify  # result: ok
```

1. Откройте дашборд на `http://localhost:8080/login`. Вход идёт по паролю. Пароль задаётся командой внутри стенда:

   ```bash
   echo "ваш-пароль" | docker compose -f compose.yaml run --rm -T api user set-password --email you@example.com --password-stdin
   ```
2. Подключите агента к `http://localhost:8080/mcp` с токеном из последней команды — [быстрый старт агента]({{< relref "/docs/quickstart/agent-mcp.md" >}}).
3. Проверьте метрики: API отдаёт `http://localhost:8080/metrics`, воркер — `http://localhost:9090/metrics`. Grafana с дашбордом AIFolio открыта на `http://localhost:3000`. Вход в Grafana анонимный, с правами администратора.

## Состав стенда

Стенд состоит из контейнеров `postgres`, `minio`, `minio-init`, `migrate`, `api`, `worker`, `prometheus` и `grafana`. Данные лежат в томах `pgdata` и `minio`. Стенд — это режим `cluster` в миниатюре. API и воркер работают раздельно. Метаданные лежат в PostgreSQL, а тела — в S3. Рендер выполняет воркер. Исполнители рендера описаны в [Сборке]({{< relref "/docs/learn/build.md" >}}).

```bash
docker compose -f compose.yaml down        # остановить, данные остаются
docker compose -f compose.yaml down -v     # остановить и удалить данные
```

Особенности стенда и проверка восстановления из копии — в [руководстве о резервной копии]({{< relref "/docs/guides/backup.md" >}}). Команды страницы проверены на чистом стенде: [доказательства]({{< relref "/docs/dev/docs.md#проверка-команд" >}}).
