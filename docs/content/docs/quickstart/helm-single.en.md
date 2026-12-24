---
title: Install the Helm chart in single mode
weight: 13
---

In `single` mode one pod runs the API, the worker and Quarto, and the data is on one PVC. This mode is suitable for a team or a family: downtime occurs only when the pod restarts. For fault tolerance and growth, select the [cluster mode]({{< relref "/docs/quickstart/helm-cluster.md" >}}).

## Prepare the environment

- Kubernetes with a dynamic volume: a default StorageClass or an explicit `single.persistence.storageClass`.
- A gateway with TLS for two hosts — the application and the reader: Gateway API (`httpRoute`) or Ingress (`ingress`).
- `helm` 3+ and access to the public `ghcr.io`: the images and the chart are public, and a token is not necessary.

## 1. Create the namespace and the secrets

```bash
kubectl create namespace aifolio
kubectl -n aifolio create secret generic aifolio-env \
  --from-literal=AIFOLIO_AUTH_SESSION_SECRET="$(openssl rand -hex 32)"
kubectl -n aifolio create secret generic aifolio-admin \
  --from-literal=password="$(openssl rand -base64 18)"
```

`aifolio-env` is the session secret of the dashboard; `aifolio-admin` is the password of the first administrator (key `password`).

> [!WARNING]
> Do not put secret values in `values.yaml`.

## 2. Prepare values.yaml

```yaml
mode: single
hosts:
  app: aifolio.example.com          # dashboard, API, MCP
  reader: read.aifolio.example.com  # public pages only
single:
  persistence:
    storageClass: longhorn
    size: 20Gi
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

`parentRefs` is your Gateway with an HTTPS listener; without Gateway API, enable `ingress.enabled` with `ingress.className` and `ingress.tls`. Replace the StorageClass with your own.

## 3. Install the chart

```bash
helm upgrade --install aifolio oci://ghcr.io/beatlezhis/aifolio-chart \
  --version 0.1.32 --namespace aifolio -f values.yaml
```

The chart version is equal to the release tag; the images are taken from the same version. The current release is on the [releases page](https://github.com/BeatleZhis/AIFolio/releases).

## 4. Verify the installation

```bash
kubectl -n aifolio get pods                    # aifolio-… 1/1 Running
kubectl -n aifolio get pvc                     # aifolio-data Bound
curl -s https://aifolio.example.com/healthz    # {"status":"ok"}
curl -s -o /dev/null -w '%{http_code}\n' https://read.aifolio.example.com/login   # 404: the reader does not serve the dashboard
```

1. Log in at `https://aifolio.example.com/login` as `admin@example.com`; get the password from the secret: `kubectl -n aifolio get secret aifolio-admin -o jsonpath='{.data.password}' | base64 -d`.
2. On the "Connections" page, issue a token and connect the agent to `https://aifolio.example.com/mcp` by the [agent quick start]({{< relref "/docs/quickstart/agent-mcp.md" >}}).
3. The first publication builds in the same pod; the link opens on the reader host.

## Next

- Login through an IdP or a directory — [Set up SSO login]({{< relref "/docs/guides/sso.md" >}}).
- Long MCP calls behind Envoy Gateway — the [guide]({{< relref "/docs/guides/envoy-timeout.md" >}}).
- If growth is expected, start with `cluster` immediately: the [transition between modes]({{< relref "/docs/guides/single-to-cluster.md" >}}) does not move the data.

The same chart in the same mode operates on the home installation `artifacts.beatlezhis.ru`; the chart render checks are in the [evidence]({{< relref "/docs/dev/docs.md#проверка-команд" >}}).
