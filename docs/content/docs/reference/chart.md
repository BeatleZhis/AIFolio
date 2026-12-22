---
title: Значения Helm-чарта
weight: 44
---

> Сгенерировано тестом TestReferenceChart — не правьте руками: `AIFOLIO_DOCS_UPDATE=1 go test ./... -run Reference`.

Каждый ключ values.yaml с значением по умолчанию и комментарием из файла.

Значения Helm-чарта `aifolio-chart` (`deploy/helm/aifolio-chart/values.yaml`): ключ, значение по умолчанию и комментарий из файла. Секретные значения в values не появляются никогда — секретные значения берутся из Secret или External Secrets (раздел `secrets`). Топологию задаёт один переключатель `mode`; быстрый старт — [single]({{< relref "/docs/quickstart/helm-single.md" >}}) или [cluster]({{< relref "/docs/quickstart/helm-cluster.md" >}}).

## mode

Default values for aifolio-chart. Two topologies, chosen by `mode`: single   The service, the worker and the renderer share one pod and one process; SQLite and the files live on one PVC. Nothing to operate, but no high availability: a restart is a brief outage. cluster  The API and the worker scale separately, renders run as isolated Jobs, state lives in PostgreSQL and S3. Moving from one mode to the other moves data between SQLite and PostgreSQL. There is no migration tool: start a new installation and republish.

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `mode` | `single` |  |

## nameOverride

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `nameOverride` | `"` |  |

## fullnameOverride

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `fullnameOverride` | `"` |  |

## image

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `image.repository` | `ghcr.io/beatlezhis/aifolio` |  |
| `image.tag` | `"` | Defaults to the chart's appVersion, which follows the release. |
| `image.digest` | `"` | A digest pins the image exactly and takes precedence over the tag. |
| `image.pullPolicy` | `IfNotPresent` |  |

## rendererImage

The single pod runs this image: the service binary plus Quarto. In cluster mode it is only the render Jobs' image.

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `rendererImage.repository` | `ghcr.io/beatlezhis/aifolio-renderer` |  |
| `rendererImage.tag` | `"` | Defaults to image.tag, then to appVersion. |
| `rendererImage.digest` | `"` |  |

## imagePullSecrets

| Ключ | По умолчанию | Комментарий |
|---|---|---|

## logLevel

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `logLevel` | `info` |  |

## hosts

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `hosts.app` | `aifolio.example.com` | The application host (API, MCP, dashboard) and the public reader host. On the reader host the service answers nothing but /d/*, /healthz and /readyz. |
| `hosts.reader` | `read.aifolio.example.com` |  |
| `hosts.tls` | `true` | Set to false only when TLS terminates somewhere that speaks plain HTTP. |

## service

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `service.port` | `8080` |  |

## config

Every non-secret AIFOLIO_* setting of the service can go here; it is written to the ConfigMap as is and overrides the chart's computed defaults. Do not override the storage and executor settings: the mode decides them.

| Ключ | По умолчанию | Комментарий |
|---|---|---|

## extraEnv

Extra environment variables for the service containers, exactly as a container spec takes them: a value or a valueFrom. The service's own settings go through the fields of this file, and every AIFOLIO_* name can also be set through config; this is for what has no setting there, such as TZ or a proxy.

| Ключ | По умолчанию | Комментарий |
|---|---|---|

## extraEnvFrom

- name: TZ value: Europe/Moscow - name: HTTP_PROXY valueFrom: secretKeyRef: {name: proxy, key: url} Extra envFrom sources for the service containers.

| Ключ | По умолчанию | Комментарий |
|---|---|---|

## auth

Dashboard login, independent of the mode.

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `auth.sessionTTL` | `720h` |  |
| `auth.password.maxFailures` | `5` | Wrong attempts in a row lock the account for lockFor. |
| `auth.password.lockFor` | `15m` |  |
| `auth.admin.enabled` | `false` |  |
| `auth.admin.email` | `admin@example.com` |  |
| `auth.admin.existingSecret` | `"` | Production: a Secret you create with the key "password". |
| `auth.admin.password` | `"` | Development only: the password as plain text, passed in the environment. |
| `auth.oidc.issuer` | `"` |  |
| `auth.oidc.clientId` | `"` |  |
| `auth.oidc.roleClaim` | `groups` |  |
| `auth.oidc.allowSignup` | `true` |  |
| `auth.ldap.url` | `"` |  |
| `auth.ldap.baseDn` | `"` |  |
| `auth.ldap.bindDn` | `"` |  |
| `auth.ldap.userFilter` | `(uid=%s)` |  |
| `auth.ldap.groupBaseDn` | `"` |  |
| `auth.ldap.groupFilter` | `(member=%s)` |  |
| `auth.ldap.startTLS` | `true` |  |
| `auth.ldap.insecureSkipVerify` | `false` | Skip the certificate check of the directory's TLS. An explicit choice for a self-signed directory certificate on an internal network, such as FreeIPA's own CA; trusting the CA is preferred where the directory allows. |

## secrets

Secret values never live in values. Either External Secrets Operator writes the application Secret, or you create it yourself and name it here. Every key of that Secret is a full environment variable name (AIFOLIO_AUTH_SESSION_SECRET, AIFOLIO_LDAP_BIND_PASSWORD, ...): envFrom hands it to the container as it is. The single mode needs a secret only for dashboard login; the cluster mode always does.

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `secrets.existingSecret` | `"` |  |
| `secrets.externalSecret.enabled` | `false` |  |
| `secrets.externalSecret.apiVersion` | `external-secrets.io/v1` | External Secrets Operator v2 serves only v1. For an operator of the v0.x line, which predates v1, set external-secrets.io/v1beta1. |
| `secrets.externalSecret.refreshInterval` | `1h` |  |
| `secrets.externalSecret.secretStore.kind` | `ClusterSecretStore` |  |
| `secrets.externalSecret.secretStore.name` | `vault` |  |
| `secrets.externalSecret.remoteKey` | `applications/aifolio` | One object in the store holds every secret. No keys listed here means the whole object is taken (dataFrom.extract): its properties become the keys of the Secret, and envFrom hands each one to the container as an environment variable — name them AIFOLIO_* in the store. The chart cannot check keys it does not see. Listing keys maps chosen properties instead: each entry is the full environment variable name, "AIFOLIO_AUTH_SESSION_SECRET", taken from the property of the same name; "AIFOLIO_NAME=PROPERTY" takes a property the store calls differently. A name without the AIFOLIO_ prefix is refused. The chart then checks that the enabled features have their keys listed. |
| `secrets.externalSecret.imagePullSecret.enabled` | `false` |  |
| `secrets.externalSecret.imagePullSecret.remoteKey` | `applications/aifolio` |  |
| `secrets.externalSecret.imagePullSecret.property` | `REGISTRY_DOCKERCONFIGJSON` |  |

## single

Mode "single": one pod, one process, one volume.

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `single.persistence.enabled` | `true` | Without a volume everything is lost on every restart: for trying the service out only. |
| `single.persistence.storageClass` | `"` |  |
| `single.persistence.size` | `10Gi` |  |
| `single.resources.requests.cpu` | `100m` |  |
| `single.resources.requests.memory` | `256Mi` |  |
| `single.resources.limits.cpu` | `2` |  |
| `single.resources.limits.memory` | `2Gi` |  |

## cluster

Mode "cluster": API and worker scale separately, renders run as Jobs.

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `cluster.api.replicas` | `2` |  |
| `cluster.api.resources.requests.cpu` | `50m` |  |
| `cluster.api.resources.requests.memory` | `64Mi` |  |
| `cluster.api.resources.limits.cpu` | `1` |  |
| `cluster.api.resources.limits.memory` | `256Mi` |  |
| `cluster.worker.replicas` | `1` |  |
| `cluster.worker.metricsPort` | `9090` | The worker serves /metrics here: its own render outcomes live in its memory. |
| `cluster.worker.resources.requests.cpu` | `20m` |  |
| `cluster.worker.resources.requests.memory` | `64Mi` |  |
| `cluster.worker.resources.limits.cpu` | `500m` |  |
| `cluster.worker.resources.limits.memory` | `256Mi` |  |
| `cluster.postgres.enabled` | `true` |  |
| `cluster.postgres.instances` | `2` |  |
| `cluster.postgres.storage` | `10Gi` |  |
| `cluster.postgres.storageClass` | `"` |  |
| `cluster.postgres.database` | `aifolio` |  |
| `cluster.storage.blobs` | `s3` |  |
| `cluster.storage.s3.endpoint` | `http://minio.minio.svc:9000` |  |
| `cluster.storage.s3.bucket` | `aifolio` |  |
| `cluster.storage.s3.region` | `us-east-1` |  |
| `cluster.storage.s3.pathStyle` | `true` |  |
| `cluster.build.maxRunning` | `2` |  |
| `cluster.build.renderTimeout` | `120s` |  |
| `cluster.build.totalDeadline` | `600s` |  |
| `cluster.build.pollInterval` | `3s` |  |
| `cluster.build.serviceAccount` | `"` |  |
| `cluster.rbac.create` | `true` |  |
| `cluster.podDisruptionBudget.create` | `true` |  |
| `cluster.podDisruptionBudget.minAvailable` | `1` |  |

## dashboards

The Grafana dashboard (dashboards/aifolio.json) as a ConfigMap, picked up by Grafana's dashboard sidecar (kube-prometheus-stack: grafana.sidecar.dashboards.enabled) through the label below and re-imported on every change of the chart. The label and the folder annotation are the sidecar's defaults; override them to match your Grafana.

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `dashboards.enabled` | `true` |  |
| `dashboards.namespace` | `"` | Where the ConfigMap lives: Grafana's sidecar often watches only its own namespace, so point this at it (e.g. monitoring) when the dashboards do not appear; the default is the release namespace. |
| `dashboards.label` | `grafana_dashboard` |  |
| `dashboards.labelValue` | `1` |  |
| `dashboards.folderAnnotation` | `grafana_folder` |  |
| `dashboards.folder` | `AIFolio` |  |

## rateLimit

Requests per client per window on each surface; 0 leaves the surface alone. A client is its address, or its token once authenticated. Behind a proxy (HTTPRoute, ingress) set trustedProxies to the proxies' address range — the Gateway's pods — or every request through them counts as one client and the limits turn into a lockout for everybody. The aifolio_ratelimit_clients metric stays at one when that is the case.

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `rateLimit.window` | `1m` |  |
| `rateLimit.login` | `0` |  |
| `rateLimit.mcp` | `0` |  |
| `rateLimit.api` | `0` |  |

## retention

The worker's maintenance pass, in both modes: how often it runs and what it may forget. Durations are Go durations. interval 0 switches the pass off; failedBuilds 0 keeps failed and cancelled builds whole. A closed link can be restored for closedArtifacts, then the artifact goes for good.

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `retention.interval` | `1h` |  |
| `retention.failedBuilds` | `168h` |  |
| `retention.closedArtifacts` | `720h` |  |
| `retention.orphanGrace` | `1h` |  |
| `retention.audit` | `8760h` |  |

## podSecurityContext

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `podSecurityContext.runAsNonRoot` | `true` |  |
| `podSecurityContext.runAsUser` | `65532` |  |
| `podSecurityContext.runAsGroup` | `65532` |  |
| `podSecurityContext.fsGroup` | `65532` |  |
| `podSecurityContext.seccompProfile.type` | `RuntimeDefault` |  |

## securityContext

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `securityContext.allowPrivilegeEscalation` | `false` |  |
| `securityContext.readOnlyRootFilesystem` | `true` |  |
| `securityContext.capabilities.drop[]` | `ALL` |  |
| `securityContext.seccompProfile.type` | `RuntimeDefault` |  |

## networkPolicy

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `networkPolicy.enabled` | `true` |  |
| `networkPolicy.ingressNamespace` | `ingress-nginx` | Namespace of the ingress controller allowed to reach the application. |
| `networkPolicy.s3Namespace` | `minio` | - gateways Cluster mode: namespace and port of an in-cluster S3 service the API writes to. |
| `networkPolicy.s3Port` | `9000` |  |

## ingress

Kubernetes Ingress: one object for the application host, one for the reader host.

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `ingress.enabled` | `false` |  |
| `ingress.className` | `nginx` |  |
| `ingress.reader.annotations.nginx.ingress.kubernetes.io/proxy-hide-headers` | `Set-Cookie` |  |
| `ingress.certificate.externalSecret.enabled` | `false` |  |
| `ingress.certificate.externalSecret.apiVersion` | `external-secrets.io/v1` |  |
| `ingress.certificate.externalSecret.refreshInterval` | `24h` |  |
| `ingress.certificate.externalSecret.secretName` | `"` | The TLS Secret the Ingress objects or the Gateway reference. Defaults to &lt;release>-tls. |
| `ingress.certificate.externalSecret.secretStore.kind` | `ClusterSecretStore` |  |
| `ingress.certificate.externalSecret.secretStore.name` | `vault` |  |
| `ingress.certificate.externalSecret.remoteKey` | `*.example.com` |  |
| `ingress.certificate.externalSecret.certificateKey` | `cert` |  |
| `ingress.certificate.externalSecret.privateKeyKey` | `key` |  |

## httpRoute

Gateway API: an HTTPRoute per host attached to Gateways you name. HTTPRoute cannot strip request headers portably; see the note on the reader Ingress.

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `httpRoute.enabled` | `false` |  |
| `httpRoute.apiVersion` | `gateway.networking.k8s.io/v1` |  |
| `httpRoute.gateway.create` | `false` |  |
| `httpRoute.gateway.name` | `"` |  |
| `httpRoute.gateway.className` | `nginx` |  |
| `httpRoute.gateway.tlsSecretName` | `"` | TLS for both listeners when the Gateway is created here. |

## serviceMonitor

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `serviceMonitor.enabled` | `false` |  |
| `serviceMonitor.interval` | `30s` |  |

## vmServiceScrape

The same for VictoriaMetrics' operator (VMServiceScrape for vmagent): the worker's scrape is only rendered in cluster mode — in single mode one pod exports everything.

| Ключ | По умолчанию | Комментарий |
|---|---|---|
| `vmServiceScrape.enabled` | `false` |  |
| `vmServiceScrape.interval` | `30s` |  |
