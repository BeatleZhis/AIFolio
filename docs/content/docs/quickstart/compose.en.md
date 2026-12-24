---
title: Install with compose
weight: 12
---

The stand runs entirely on one computer: the service, the worker with Quarto, PostgreSQL and MinIO (S3). To check the metrics, the stand includes Prometheus and Grafana. The sources are in the repository. The application port is `8080`.

## Prepare the environment

- Docker with the Compose plugin.
- Free ports `8080`, `9001`, `9090`, `9091` and `3000`. If a port is busy, set a different port in `.env`: `AIFOLIO_HTTP_PORT`, `AIFOLIO_PROMETHEUS_PORT` or `AIFOLIO_GRAFANA_PORT`.

## 1. Start the stand

Before the start, set two secrets in `.env` — `AIFOLIO_AUTH_SESSION_SECRET` and `AIFOLIO_TRANSFER_SECRET` (any random strings of 32 characters or more). To enable password login to the dashboard, enable the provider: `AIFOLIO_AUTH_LOGIN_PROVIDERS=password`. Without it, the dashboard offers no login, and tokens are issued by a command.

```bash
git clone https://github.com/BeatleZhis/AIFolio.git && cd AIFolio/deploy
cp .env.example .env
# in .env set two secrets (any random strings of 32 characters or more) and AIFOLIO_AUTH_LOGIN_PROVIDERS=password
#   AIFOLIO_AUTH_SESSION_SECRET, AIFOLIO_TRANSFER_SECRET
docker compose -f compose.yaml up -d --build
docker compose -f compose.yaml run --rm api user create --email you@example.com --name "Me"
docker compose -f compose.yaml run --rm api token create --email you@example.com --label claude-code
```

## 2. Check the stand

```bash
curl -s http://localhost:8080/healthz                      # {"status":"ok"}
curl -s -o /dev/null -w '%{http_code}\n' http://localhost:8080/login   # 200
docker compose -f compose.yaml run --rm api storage verify  # result: ok
```

1. Open the dashboard at `http://localhost:8080/login`. The login uses a password. A command inside the stand sets the password:

   ```bash
   echo "your-password" | docker compose -f compose.yaml run --rm -T api user set-password --email you@example.com --password-stdin
   ```
2. Connect an agent to `http://localhost:8080/mcp` with the token from the last command — the [agent quick start]({{< relref "/docs/quickstart/agent-mcp.md" >}}).
3. Check the metrics: the API serves `http://localhost:8080/metrics`, the worker serves `http://localhost:9090/metrics`. Grafana with the AIFolio dashboard is open at `http://localhost:3000`. The Grafana login is anonymous, with administrator rights.

## Composition of the stand

The stand consists of the containers `postgres`, `minio`, `minio-init`, `migrate`, `api`, `worker`, `prometheus` and `grafana`. The data is in the volumes `pgdata` and `minio`. The stand is the `cluster` mode in miniature. The API and the worker run separately. The metadata is in PostgreSQL, and the bodies are in S3. The worker does the render. The render executors are described in [Build]({{< relref "/docs/learn/build.md" >}}).

```bash
docker compose -f compose.yaml down        # stop; the data stays
docker compose -f compose.yaml down -v     # stop and delete the data
```

The features of the stand and the verification of a restore from a copy are in the [backup guide]({{< relref "/docs/guides/backup.md" >}}). The commands of this page are verified on a clean stand: [evidence]({{< relref "/docs/dev/docs.md#проверка-команд" >}}).
