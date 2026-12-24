---
title: Backup and integrity check
weight: 36
---

This is a runbook for the administrator. It describes what AIFolio stores, how to make a consistent copy and how to restore the data from the copy. The final check is the command [`aifolio storage verify`]({{< relref "/docs/reference/cli.md" >}}). What the service stores and for how long is in the section [Retention and deletion]({{< relref "/docs/learn/retention.md" >}}).

## What AIFolio stores

| What | Where it is |
|---|---|
| Metadata: users, connections, artifacts, builds, sessions | SQLite file (`AIFOLIO_META_SQLITE_PATH`) or PostgreSQL (`AIFOLIO_META_POSTGRES_DSN`) |
| Bodies: document sources and rendered pages | disk (`AIFOLIO_BLOB_DISK_DIR`), the table `blobs` in PostgreSQL (`AIFOLIO_BLOB_DRIVER=postgres`) or an S3 bucket (`AIFOLIO_BLOB_DRIVER=s3`) |
| Secrets | outside these storages: Kubernetes Secrets or Vault. These are `AIFOLIO_AUTH_SESSION_SECRET`, `AIFOLIO_TRANSFER_SECRET`, `AIFOLIO_LDAP_BIND_PASSWORD`, the administrator password and the OIDC secrets |

The database and the bodies in the copy must be from one moment. Therefore, stop the writes for the time of the copy. How to do this is in the section "Stop the writes" below. A copy of a running service is inconsistent. After a restore, `storage verify` shows discrepancies. Example: a new publication got into the database, but its body did not.

Copy the secrets separately, by the same method as the other secrets of the installation. At a restore, keep the secret values. If you change `AIFOLIO_AUTH_SESSION_SECRET` or `AIFOLIO_TRANSFER_SECRET`, the current sessions and capability tokens stop working.

## Verify integrity: `aifolio storage verify`

The command `aifolio storage verify` only reads the data. It does not change the data, does not delete it and does not apply migrations. Start the command with the same `AIFOLIO_*` variables as the service.

The command checks:

- Each **published** revision has a body: in the metadata row or in the blob store. The body is read and agrees with the recorded size.
- Each body that the metadata references exists and has the recorded size. This is the source and the result of each build, including closed links and failed builds.
- The blob store has no **extra** objects. No build references an extra object. Example: a body that was not deleted at the revision cleanup.

Output when there are no discrepancies:

```text
storage verify
  artifacts: 2 (published 2, closed 0)
  published revisions checked: 2 (inline bodies 0)
  objects referenced: 2, objects in storage: 2
result: ok
```

With a discrepancy, the command prints the lists `discrepancies` and `extra objects`. The result is `result: mismatch`, and the exit code is **1**. Types of discrepancies:

| Type | What it means |
|---|---|
| `missing` | An object that the metadata references is absent. Or a published revision has no body. Or the row of a published build is lost. |
| `size` | The recorded size does not agree with the actual size. For example, an object is truncated or replaced by a different one. |
| `unreadable` | The object is in the list, but it is not readable. |
| `metadata` | The metadata sets a non-zero body size, but there is no body in the row or in the blob store. |
| `extra` | The object is in the storage, but no build references it. |

An extra object (`extra`) is safe to delete: it belongs to nobody. A `missing` discrepancy is a data loss. Do not delete the metadata row to hide the loss. Restore the data from the copy. The command `storage verify` corrects nothing.

Where to run:

- **compose:** `docker compose -f deploy/compose.yaml run --rm api storage verify`
- **Kubernetes, `single` mode:** `kubectl -n aifolio exec deploy/aifolio -- /usr/local/bin/aifolio storage verify`
- **Kubernetes, `cluster` mode:** `kubectl -n aifolio exec deploy/aifolio-api -- /usr/local/bin/aifolio storage verify`

The binary in the runtime image is outside `PATH`, so the command has the full path. If `exec` is not available, start a one-time Job from the same image. The Job takes `envFrom` from the ConfigMap `aifolio-config` and the application Secret. The Job arguments are `args: ["storage", "verify"]`.

> [!NOTE]
> The command does not apply migrations. On a new empty database, first run `aifolio migrate`. In compose, the `migrate` service does this. In Kubernetes, the migration Job or init container does this.

## Stop the writes

- In compose, run `docker compose -f deploy/compose.yaml stop api worker`.
- In Kubernetes `single`, run `kubectl -n aifolio scale deploy/aifolio --replicas=0`.
- In Kubernetes `cluster`, run `kubectl -n aifolio scale deploy/aifolio-api deploy/aifolio-worker --replicas=0`.

After the restore, return the previous number of replicas with the `scale` command. In compose, run `docker compose start api worker`. Wait for the answer 200 from `/healthz`.

## Make a copy and restore

### SQLite + disk (`single` mode without an external database, development)

- **Copy.** Stop the service. Copy the database file `AIFOLIO_META_SQLITE_PATH` (`data/aifolio.db` by default) and the body directory `AIFOLIO_BLOB_DISK_DIR` (`data/blobs` by default) with one command: `tar czf aifolio-backup.tgz -C data aifolio.db blobs`. If you cannot stop the service, run `sqlite3 aifolio.db ".backup backup.db"`. The command takes WAL into account. Copy the body directory separately.
- **Restore.** Stop the service. Put the database file and the body directory back. Start the service. Run `aifolio storage verify`.

### PostgreSQL + bodies in PostgreSQL (`AIFOLIO_BLOB_DRIVER=postgres`)

- **Copy.** Run `pg_dump -Fc --clean --if-exists -d "$AIFOLIO_META_POSTGRES_DSN" -f aifolio.dump`. The bodies are in the table `blobs` and get into the same dump.
- **Restore.** Stop the writes. Run `pg_restore --clean --if-exists -d "$AIFOLIO_META_POSTGRES_DSN" aifolio.dump`. Start the service. Run `aifolio storage verify`.

### PostgreSQL + S3 (`cluster` mode, `AIFOLIO_BLOB_DRIVER=s3`)

- **Copy.** Make a dump of the database: `pg_dump -Fc --clean --if-exists -d "$AIFOLIO_META_POSTGRES_DSN" -f aifolio.dump`. Synchronize the bucket: `aws s3 sync s3://<bucket> backup/s3/`. `mc mirror` or `rclone sync` are good instead of `aws`.
- **Restore.** Stop the writes. Run `pg_restore --clean --if-exists …`. Return the objects to the bucket: `aws s3 sync backup/s3/ s3://<bucket>/`. Start the service. Run `aifolio storage verify`.

## Check on the compose stand

The scenario below is verified on the stand `deploy/compose.yaml`. The stand consists of PostgreSQL 18, MinIO, the API and the worker with Quarto. The API host port on the stand is `AIFOLIO_HTTP_PORT=18080` (8080 by default).

```bash
cd deploy
cp .env.example .env                    # generate AIFOLIO_AUTH_SESSION_SECRET and AIFOLIO_TRANSFER_SECRET
docker compose -f compose.yaml up -d --build
docker compose -f compose.yaml run --rm api user create --email me@example.com --name "Me"
docker compose -f compose.yaml run --rm api token create --email me@example.com --label runbook
# publication through MCP (wait_seconds: 120) — build succeeded, reader returns 200
docker compose -f compose.yaml run --rm api storage verify   # result: ok
```

Copy:

```bash
set -a; . ./.env; set +a
mkdir -p backup/pg backup/s3
docker compose -f compose.yaml exec -T postgres pg_dump -U aifolio --clean --if-exists aifolio > backup/pg/aifolio.sql
docker compose -f compose.yaml run --rm -v "$PWD/backup/s3:/backup" --entrypoint /bin/bash minio-init \
  -c "mc alias set local http://minio:9000 $S3_ACCESS_KEY $S3_SECRET_KEY >/dev/null && mc mirror --overwrite local/aifolio /backup"
```

Data loss and restore:

```bash
docker compose -f compose.yaml down -v          # database and bucket lost
docker compose -f compose.yaml up -d            # clean database, empty bucket
# health: 200, /d/<id>/ → 404, storage verify → artifacts: 0, result: ok
docker compose -f compose.yaml stop api worker
docker compose -f compose.yaml exec -T postgres psql -U aifolio -d aifolio -v ON_ERROR_STOP=1 -q < backup/pg/aifolio.sql
docker compose -f compose.yaml run --rm -v "$PWD/backup/s3:/backup" --entrypoint /bin/bash minio-init \
  -c "mc alias set local http://minio:9000 $S3_ACCESS_KEY $S3_SECRET_KEY >/dev/null && mc mirror --overwrite /backup local/aifolio"
docker compose -f compose.yaml start api worker
docker compose -f compose.yaml run --rm api storage verify
```

The expected result after `down -v`: the reader answers 404; `storage verify` shows `artifacts: 0` and `result: ok`. The expected result after the restore: the reader answers 200 and shows the document title. `storage verify` shows `artifacts: 2 (published 2, closed 0)`, `objects referenced: 2, objects in storage: 2`, `result: ok`.

Features of the stand:

- PostgreSQL 18 keeps the data in `/var/lib/postgresql`. The volume `pgdata` is mounted at this directory. Image 18 and newer does not accept the old path `/var/lib/postgresql/data`.
- MinIO from the bitnami image runs as non-root. Root creates the volume. Therefore, compose runs MinIO with `user: "0:0"`.
- The worker uses the renderer image. The `ENTRYPOINT` of this image is the seccomp wrapper `offline`. The wrapper prohibits network for the whole process. The worker needs Postgres, S3 and the API. Therefore, in compose the worker starts the binary directly: `entrypoint: /usr/local/bin/aifolio`. Quarto in the worker still starts through the `offline` wrapper (`AIFOLIO_BUILD_WRAPPER`).

## Kubernetes

- **`single` mode (home installation, PVC on NFS).** Stop the pod with the command `kubectl -n aifolio scale deploy/aifolio --replicas=0`. Make a copy of the PVC volume. Or copy the data directory and the SQLite file with the command `kubectl cp`. Return the pods. Run `storage verify`.
- **`cluster` mode.** Stop `aifolio-api` and `aifolio-worker` with the command `scale --replicas=0`. Restore the database and the bucket. Return the pods. Run `storage verify` through `exec` or in a Job.
- This runbook describes a manual procedure. The automation of copies is not in it: CronJob, Velero, the Postgres operator backup, bucket versioning.

The commands of the guide are verified on a clean stand: copy, data loss (`down -v`), restore and final check. The results are in the [evidence]({{< relref "/docs/dev/docs.md#проверка-команд" >}}).
