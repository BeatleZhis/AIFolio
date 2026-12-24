---
title: Build and test
weight: 51
---

## Mandatory minimum

```bash
go build ./... && go vet ./... && go test ./...
gofmt -l .                                  # must be empty
```

The integration tests work with real Postgres, MinIO and OpenLDAP. They need Docker. Without the flag, the tests are skipped. In CI they run:

```bash
AIFOLIO_IT=1 go test ./internal/store/... ./internal/storagecheck/... ./internal/maintenance/...
AIFOLIO_LDAP_IT=1 go test -run TestLoginAgainstOpenLDAP ./internal/auth/ldap/
```

Two scripts check the chart. `deploy/helm/test-render.sh` renders the chart in all combinations. `deploy/helm/validate-schemas.sh` strictly validates the render against the Kubernetes and CRD schemas.

## Run locally

Without Docker, the default preset is used (SQLite and disk), and the render goes in the worker process. You need an installed `quarto` (`AIFOLIO_BUILD_QUARTO_BIN`):

```bash
export AIFOLIO_PUBLIC_BASE_URL=http://localhost:8080 AIFOLIO_TRANSFER_SECRET="$(openssl rand -hex 32)"
export AIFOLIO_AUTH_SESSION_SECRET="$(openssl rand -hex 32)"
go run ./cmd/aifolio user create --email you@example.com
go run ./cmd/aifolio token create --email you@example.com --label dev
go run ./cmd/aifolio serve --worker
```

With Docker, start the [compose stand]({{< relref "/docs/quickstart/compose.md" >}}): PostgreSQL, MinIO, the worker with Quarto, Prometheus and Grafana. The same stand is used to check the restore from a copy — the [guide]({{< relref "/docs/guides/backup.md" >}}).

To build the images, you need BuildKit:

```bash
docker build --target runtime  -t aifolio:dev --build-arg VERSION="$(git rev-parse --short HEAD)" .
docker build --target renderer -t aifolio-renderer:dev --build-arg VERSION="$(git rev-parse --short HEAD)" .
```

## How the repository is organized

| Directory | What |
|---|---|
| `cmd/aifolio` | the binary with the subcommands `serve`, `worker`, `migrate`, `render`, `transfer`, `storage`, `user`, `token` |
| `internal/app` | assembly of everything: storages, authorization, HTTP, worker; end-to-end test harness |
| `internal/artifacts`, `mcpserver`, `api`, `web` | scenarios, MCP tools, HTTP, reader and dashboard |
| `internal/store`, `store/blobs3`, `store/blobpg` | SQL for SQLite and Postgres, bodies on disk, in Postgres and in S3, migrations |
| `internal/render`, `build`, `worker` | Quarto, render executors (`local`, `k8sjob`), queue |
| `internal/metrics`, `maintenance`, `storagecheck`, `ratelimit` | metrics, maintenance pass, storage check, limits |
| `deploy/helm` | chart, value examples, render and schema checks, Grafana dashboard |
| `deploy/compose.yaml` | the stand |
| `docs/` | this site |
| `skills/aifolio-publish` | skill for agents |

## Contributing

Tasks and specifications are in [GitHub Issues](https://github.com/BeatleZhis/AIFolio/issues). Changes come through a pull request to the `main` branch. CI (`go`, `chart`, `docs`) must be green. A release is marked with the tag `vX.Y.Z`: workflows publish the images and the chart. Ready releases are on the [releases page](https://github.com/BeatleZhis/AIFolio/releases).
