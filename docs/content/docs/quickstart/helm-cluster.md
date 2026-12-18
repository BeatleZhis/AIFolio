---
title: Установить Helm в режиме cluster
weight: 14
---

API в нескольких репликах, отдельные воркеры и Job'ы рендера; метаданные в PostgreSQL, тела в S3 (или в Postgresе). Так ставят, когда простой недопустим или документов много.

## Что нужно

- Kubernetes с правом создавать Job (чарт выдаёт воркеру Role) и RBAC для подов restricted Pod Security.
- PostgreSQL: свой (DSN) или кластер CloudNativePG, который чарт создаст сам (`cluster.postgres.enabled`, по умолчанию).
- S3-совместимое хранилище (MinIO, Ceph, облачное S3) и созданный бакет.
- Шлюз с TLS для двух хостов, `helm` 3+.

## 1. Пространство и секрет

```bash
kubectl create namespace aifolio
kubectl -n aifolio create secret generic aifolio-env \
  --from-literal=AIFOLIO_TRANSFER_SECRET="$(openssl rand -hex 32)" \
  --from-literal=AIFOLIO_AUTH_SESSION_SECRET="$(openssl rand -hex 32)" \
  --from-literal=AIFOLIO_META_POSTGRES_DSN="postgres://aifolio:password@postgres.database.svc:5432/aifolio?sslmode=require" \
  --from-literal=AIFOLIO_BLOB_S3_ACCESS_KEY="…" \
  --from-literal=AIFOLIO_BLOB_S3_SECRET_KEY="…"
kubectl -n aifolio create secret generic aifolio-admin --from-literal=password="$(openssl rand -base64 18)"
```

`AIFOLIO_TRANSFER_SECRET` подписывает capability-токены, по которым Job'ы рендера сдают результаты; без него чарт отказывается рендерить. Если PostgreSQL создаёт чарт (`cluster.postgres.enabled: true`), DSN не нужен — строка берётся из секрета кластера.

## 2. values.yaml

```yaml
mode: cluster
hosts:
  app: aifolio.example.com
  reader: read.aifolio.example.com
cluster:
  postgres:
    enabled: false               # своя PostgreSQL
  storage:
    blobs: s3
    s3:
      endpoint: https://minio.example.com
      bucket: aifolio
      region: us-east-1
      pathStyle: false
auth:
  loginProviders: [password]
  admin:
    enabled: true
    email: admin@example.com
    existingSecret: aifolio-admin
secrets:
  existingSecret: aifolio-env
httpRoute:
  enabled: true
  parentRefs:
    - name: edge
      namespace: gateways
      sectionName: https
```

Когда S3 нет, `cluster.storage.blobs: postgres` держит всё в одной базе. Секреты из хранилища (Vault и т. п.) собирает `secrets.externalSecret` — [Справочник чарта]({{< relref "/docs/reference/chart.md" >}}).

## 3. Установить

```bash
helm upgrade --install aifolio oci://ghcr.io/beatlezhis/aifolio-chart \
  --version 0.1.30 --namespace aifolio -f values.yaml
```

## 4. Проверить

```bash
kubectl -n aifolio get pods                          # aifolio-api-… ×2, aifolio-worker-…, Running
kubectl -n aifolio get jobs                          # пусто до первой публикации
curl -s https://aifolio.example.com/healthz          # {"status":"ok"}
kubectl -n aifolio exec deploy/aifolio-api -- /usr/local/bin/aifolio storage verify   # result: ok
```

1. Вход и токен — как в [single]({{< relref "/docs/quickstart/helm-single.md#4-проверить" >}}).
2. Опубликуйте документ агентом: в `kubectl -n aifolio get jobs` появится Job `aifolio-build-…` с контейнерами `fetch`, `render`, `upload`; после `succeeded` ссылка откроется.
3. Метрики: `/metrics` у подов API и на порту `9090` воркера; сбор — `serviceMonitor.enabled` или `vmServiceScrape.enabled` ([Справочник чарта]({{< relref "/docs/reference/chart.md" >}})).

## Что проверить в своём кластере

Job'ы рендера работают без сети и без токенов аккаунта; пространство с enforced restricted Pod Security; NetworkPolicy пропускает к API только поды Job'ов и шлюзы. Полный список проверок установки в кластере — [ROADMAP](https://github.com/BeatleZhis/AIFolio/blob/main/ROADMAP.md).

Чарт в этом режиме проверен рендером во всех сочетаниях и проверкой по схемам Kubernetes и CRD (`deploy/helm/test-render.sh`, `validate-schemas.sh`): [доказательства]({{< relref "/docs/dev/docs.md#проверка-команд" >}}). Живая установка в кластере с настоящими Job'ами — отдельная задача; сообщите, что у вас получилось.
