---
title: Run in Docker with one command
weight: 10
---

A trial run: one container with the API, the worker and Quarto, and the data in a named Docker volume. This is the fastest way to open the dashboard, connect an agent and see the first page. For a permanent installation, use [compose]({{< relref "/docs/quickstart/compose.md" >}}) or [Helm]({{< relref "/docs/quickstart/helm-single.md" >}}).

## 1. Start the container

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

The image `aifolio-renderer` includes Quarto and weighs approximately 850 MB. Port `8080` must be free. If it is busy, replace `-p 8080:8080` and `AIFOLIO_PUBLIC_BASE_URL` with your port.

Check the start:

```bash
curl -s http://localhost:8080/healthz     # {"status":"ok"}
```

## 2. Log in to the dashboard

Open `http://localhost:8080/login` with the email `admin@example.com` and the password `trial-pass-123`. The first administrator is created at startup from `AIFOLIO_AUTH_BOOTSTRAP_ADMIN_EMAIL` and `AIFOLIO_AUTH_BOOTSTRAP_ADMIN_PASSWORD`. For your own run, replace both values.

## 3. Connect the agent

Issue a token with a command inside the container — the value is shown once:

```bash
docker exec aifolio /usr/local/bin/aifolio token create --email admin@example.com --label agent
```

Then follow [Connect an agent through MCP]({{< relref "/docs/quickstart/agent-mcp.md" >}}) with the address `http://localhost:8080`.

## Stop

`docker stop aifolio` stops the container and deletes it: the command includes `--rm`. The volume `aifolio-data` stays. The next start with the same command opens the previous artifacts, the login and the audit entries. Delete the data with `docker volume rm aifolio-data`.

> [!NOTE]
> Images before 0.1.33 do not create `/data` with the owner of the process, and the volume at this path is not writable. For these images, replace `-v aifolio-data:/data` with `--tmpfs /data:uid=65532,gid=65532,mode=0755` — then the data lives while the container runs.

> [!NOTE]
> The trial run is only for a local check. For a team or a family, install Helm in `single` mode: [Install the Helm chart in single mode]({{< relref "/docs/quickstart/helm-single.md" >}}).

The commands of this page are verified on a clean environment: [evidence]({{< relref "/docs/dev/docs.md#проверка-команд" >}}).
