---
title: Install the Helm chart in cluster mode
weight: 14
---

In `cluster` mode the API runs in several replicas, and the workers and the render Jobs start separately. The metadata is in PostgreSQL, and the bodies are in S3 or in PostgreSQL. Select this mode when downtime is not acceptable or when there are many documents.

## Prepare the environment

- Kubernetes with the right to create Jobs: the chart gives the worker a Role.
- The pods of the chart must agree with the restricted Pod Security profile.
- PostgreSQL: your own database with a DSN, or a CloudNativePG cluster. The chart creates the cluster itself through `cluster.postgres.enabled` — this parameter is enabled by default.
- An S3-compatible storage — MinIO, Ceph or cloud S3 — with a created bucket.
- A gateway with TLS for two hosts, and `helm` 3+.

## 1. Create the namespace and the secrets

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

`AIFOLIO_TRANSFER_SECRET` signs the capability tokens that the render Jobs use to submit results. Without this secret the chart does not install — `helm` stops with an error. If the chart creates PostgreSQL (`cluster.postgres.enabled: true`), the DSN is not necessary: the chart takes the connection string from the secret of the cluster.

## 2. Prepare values.yaml

```yaml
mode: cluster
hosts:
  app: aifolio.example.com
  reader: read.aifolio.example.com
cluster:
  postgres:
    enabled: false               # your own PostgreSQL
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

If there is no S3, set `cluster.storage.blobs: postgres` — then all data is in one database. `secrets.externalSecret` collects the secrets from a store such as Vault — [Chart reference]({{< relref "/docs/reference/chart.md" >}}).

## 3. Install the chart

```bash
helm upgrade --install aifolio oci://ghcr.io/beatlezhis/aifolio-chart \
  --version 0.1.32 --namespace aifolio -f values.yaml
```

## 4. Verify the installation

```bash
kubectl -n aifolio get pods                          # aifolio-api-… ×2, aifolio-worker-…, Running
kubectl -n aifolio get jobs                          # empty before the first publication
curl -s https://aifolio.example.com/healthz          # {"status":"ok"}
kubectl -n aifolio exec deploy/aifolio-api -- /usr/local/bin/aifolio storage verify   # result: ok
```

1. Log in to the dashboard and issue a token — as in [single]({{< relref "/docs/quickstart/helm-single.md#4-verify-the-installation" >}}) mode.
2. Publish a document with an agent. The output of `kubectl -n aifolio get jobs` shows a Job `aifolio-build-…` with the containers `fetch`, `render` and `upload`. After the status `succeeded`, the link opens.
3. Check the metrics: the API pods serve `/metrics`, and the worker serves the same path on port `9090`. The collection of the metrics is enabled by the value `serviceMonitor.enabled` or `vmServiceScrape.enabled` — [Chart reference]({{< relref "/docs/reference/chart.md" >}}).

## Verify your cluster

In your cluster, verify:

- The render Jobs work without network and without account tokens.
- The namespace is configured with enforced restricted Pod Security.
- The NetworkPolicy permits only the Job pods and the gateways to reach the API.

The full list of installation checks in a cluster is in [ROADMAP](https://github.com/BeatleZhis/AIFolio/blob/main/ROADMAP.md).

The chart in this mode is verified by a render in all combinations (`deploy/helm/test-render.sh`) and by a validation against the Kubernetes and CRD schemas (`validate-schemas.sh`). The results are in the [evidence]({{< relref "/docs/dev/docs.md#проверка-команд" >}}). A live installation in a cluster with real Jobs is a separate task. Tell us what you got.
