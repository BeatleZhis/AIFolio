---
title: Собрать и проверить
weight: 51
---

## Обязательный минимум

```bash
go build ./... && go vet ./... && go test ./...
gofmt -l .                                  # должно быть пусто
```

Интеграционные тесты с настоящими Postgres, MinIO и OpenLDAP (нужен Docker; без флага пропускаются, в CI — запускаются):

```bash
AIFOLIO_IT=1 go test ./internal/store/... ./internal/storagecheck/... ./internal/maintenance/...
AIFOLIO_LDAP_IT=1 go test -run TestLoginAgainstOpenLDAP ./internal/auth/ldap/
```

Чарт: `deploy/helm/test-render.sh` (рендер во всех сочетаниях) и `deploy/helm/validate-schemas.sh` (строгая проверка по схемам Kubernetes и CRD).

## Запустить локально

Без Docker — пресет по умолчанию (SQLite + диск), рендер в процессе воркера; нужен установленный `quarto` (`AIFOLIO_BUILD_QUARTO_BIN`):

```bash
export AIFOLIO_PUBLIC_BASE_URL=http://localhost:8080 AIFOLIO_TRANSFER_SECRET="$(openssl rand -hex 32)"
export AIFOLIO_AUTH_SESSION_SECRET="$(openssl rand -hex 32)"
go run ./cmd/aifolio user create --email you@example.com
go run ./cmd/aifolio token create --email you@example.com --label dev
go run ./cmd/aifolio serve --worker
```

С Docker — [compose-стенд]({{< relref "/docs/quickstart/compose.md" >}}): PostgreSQL, MinIO, воркер с Quarto, Prometheus и Grafana; там же проверяют восстановление из копии ([руководство]({{< relref "/docs/guides/backup.md" >}})).

Образы (нужен BuildKit):

```bash
docker build --target runtime  -t aifolio:dev --build-arg VERSION="$(git rev-parse --short HEAD)" .
docker build --target renderer -t aifolio-renderer:dev --build-arg VERSION="$(git rev-parse --short HEAD)" .
```

## Как устроен репозиторий

| Каталог | Что |
|---|---|
| `cmd/aifolio` | бинарник: serve, worker, migrate, render, transfer, storage, user, token |
| `internal/app` | сборка всего: хранилища, авторизация, HTTP, воркер; сквозной тест-харнесс |
| `internal/artifacts`, `mcpserver`, `api`, `web` | сценарии, инструменты MCP, HTTP, reader и дашборд |
| `internal/store`, `store/blobs3`, `store/blobpg` | SQL для SQLite и Postgres, тела на диске, в Postgres и в S3, миграции |
| `internal/render`, `build`, `worker` | Quarto, исполнители рендера (local, k8sjob), очередь |
| `internal/metrics`, `maintenance`, `storagecheck`, `ratelimit` | метрики, проход обслуживания, проверка хранилища, лимиты |
| `deploy/helm` | чарт, примеры значений, проверки рендера и схем, дашборд Grafana |
| `deploy/compose.yaml` | стенд |
| `docs/` | этот сайт |
| `skills/aifolio-publish` | скилл для агентов |

## Вклад

Задачи и спецификации — в [GitHub Issues](https://github.com/BeatleZhis/AIFolio/issues); изменения — через pull request в ветку `main`, CI (`go`, `chart`, `docs`) должен быть зелёным. Релизы — тег `vX.Y.Z`: образы и чарт публикуются workflows, [страница релизов](https://github.com/BeatleZhis/AIFolio/releases).
