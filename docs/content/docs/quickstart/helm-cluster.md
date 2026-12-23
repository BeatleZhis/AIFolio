---
title: Установить Helm в режиме cluster
weight: 14
---

В режиме `cluster` API работает в нескольких репликах, а воркеры и Job'ы рендера запускаются отдельно. Метаданные лежат в PostgreSQL, тела — в S3 или в PostgreSQL. Выбирайте этот режим, когда простой недопустим или документов много.

## Подготовить окружение

- Kubernetes с правом создавать Job: чарт выдаёт воркеру Role.
- Поды чарта должны соответствовать профилю restricted Pod Security.
- PostgreSQL: своя база с DSN или кластер CloudNativePG. Кластер чарт создаёт сам через `cluster.postgres.enabled` — этот параметр включён по умолчанию.
- S3-совместимое хранилище — MinIO, Ceph или облачное S3 — с созданным бакетом.
- Шлюз с TLS для двух хостов и `helm` 3+.

## 1. Создать пространство и секреты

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

`AIFOLIO_TRANSFER_SECRET` подписывает capability-токены, по которым Job'ы рендера сдают результаты. Без этого секрета чарт не устанавливается — `helm` завершается ошибкой. Если PostgreSQL создаёт чарт (`cluster.postgres.enabled: true`), DSN не нужен: строку подключения чарт берёт из секрета кластера.

## 2. Подготовить values.yaml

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

Если S3 нет, задайте `cluster.storage.blobs: postgres` — тогда все данные лежат в одной базе. Секреты из хранилища вроде Vault собирает `secrets.externalSecret` — [Справочник чарта]({{< relref "/docs/reference/chart.md" >}}).

## 3. Установить чарт

```bash
helm upgrade --install aifolio oci://ghcr.io/beatlezhis/aifolio-chart \
  --version 0.1.32 --namespace aifolio -f values.yaml
```

## 4. Проверить установку

```bash
kubectl -n aifolio get pods                          # aifolio-api-… ×2, aifolio-worker-…, Running
kubectl -n aifolio get jobs                          # пусто до первой публикации
curl -s https://aifolio.example.com/healthz          # {"status":"ok"}
kubectl -n aifolio exec deploy/aifolio-api -- /usr/local/bin/aifolio storage verify   # result: ok
```

1. Войдите в дашборд и выпустите токен — как в режиме [single]({{< relref "/docs/quickstart/helm-single.md#4-проверить-установку" >}}).
2. Опубликуйте документ агентом. В выводе `kubectl -n aifolio get jobs` появится Job `aifolio-build-…` с контейнерами `fetch`, `render` и `upload`. После статуса `succeeded` ссылка откроется.
3. Проверьте метрики: поды API отдают `/metrics`, воркер — тот же путь на порту `9090`. Сбор метрик включается значением `serviceMonitor.enabled` или `vmServiceScrape.enabled` — [Справочник чарта]({{< relref "/docs/reference/chart.md" >}}).

## Проверить свой кластер

В своём кластере проверьте:

- Job'ы рендера работают без сети и без токенов аккаунта.
- Пространство настроено с enforced restricted Pod Security.
- NetworkPolicy пропускает к API только поды Job'ов и шлюзы.

Полный список проверок установки в кластере — в [ROADMAP](https://github.com/BeatleZhis/AIFolio/blob/main/ROADMAP.md).

Чарт в этом режиме проверен рендером во всех сочетаниях (`deploy/helm/test-render.sh`) и проверкой по схемам Kubernetes и CRD (`validate-schemas.sh`). Результаты — в [доказательствах]({{< relref "/docs/dev/docs.md#проверка-команд" >}}). Живая установка в кластере с настоящими Job'ами — отдельная задача. Сообщите, что у вас получилось.
