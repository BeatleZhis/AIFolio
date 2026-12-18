---
title: Установить Helm в режиме single
weight: 13
---

Один под с API, воркером и Quarto, данные на одном PVC. Так ставят для команды или семьи: перезапуск пода — единственная цена простоя. Для отказоустойчивости и роста — [режим cluster]({{< relref "/docs/quickstart/helm-cluster.md" >}}).

## Что нужно

- Kubernetes с динамическим томом (storageClass по умолчанию или явный в `single.persistence.storageClass`).
- Шлюз: Gateway API (`httpRoute`) или Ingress (`ingress`) с TLS для двух хостов — приложения и читателя.
- `helm` 3+ и доступ к публичному `ghcr.io` (образы и чарт публичные, токен не нужен).

## 1. Пространство и секреты

```bash
kubectl create namespace aifolio
kubectl -n aifolio create secret generic aifolio-env \
  --from-literal=AIFOLIO_AUTH_SESSION_SECRET="$(openssl rand -hex 32)"
kubectl -n aifolio create secret generic aifolio-admin \
  --from-literal=password="$(openssl rand -base64 18)"
```

`aifolio-env` — сессионный секрет дашборда; `aifolio-admin` — пароль первого администратора (ключ `password`). Секретные значения никогда не пишут в values.

## 2. values.yaml

```yaml
mode: single
hosts:
  app: aifolio.example.com          # дашборд, API, MCP
  reader: read.aifolio.example.com  # только публичные страницы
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

`parentRefs` — ваш Gateway с HTTPS-слушателем; без Gateway API включите `ingress.enabled` с `ingress.className` и `ingress.tls`. StorageClass замените на свой.

## 3. Установить

```bash
helm upgrade --install aifolio oci://ghcr.io/beatlezhis/aifolio-chart \
  --version 0.1.30 --namespace aifolio -f values.yaml
```

Версия чарта равна тегу релиза; образы берутся той же версии. Текущий релиз — на [странице релизов](https://github.com/BeatleZhis/AIFolio/releases).

## 4. Проверить

```bash
kubectl -n aifolio get pods                    # aifolio-… 1/1 Running
kubectl -n aifolio get pvc                     # aifolio-data Bound
curl -s https://aifolio.example.com/healthz    # {"status":"ok"}
curl -s -o /dev/null -w '%{http_code}\n' https://read.aifolio.example.com/login   # 404: reader не отдаёт дашборд
```

1. Вход: `https://aifolio.example.com/login`, email `admin@example.com`, пароль из секрета (`kubectl -n aifolio get secret aifolio-admin -o jsonpath='{.data.password}' | base64 -d`).
2. Страница «Подключения» → выпустить токен → подключить агента к `https://aifolio.example.com/mcp` по [быстрому старту агента]({{< relref "/docs/quickstart/agent-mcp.md" >}}).
3. Первая публикация соберётся в том же поде; ссылка откроется на читательском хосте.

## Дальше

- Вход через IdP или каталог — [Подключить вход по SSO]({{< relref "/docs/guides/sso.md" >}}).
- Долгие вызовы MCP за Envoy Gateway — [руководство]({{< relref "/docs/guides/envoy-timeout.md" >}}).
- Если ожидается рост, начинайте сразу с `cluster`: [переход между режимами]({{< relref "/docs/guides/single-to-cluster.md" >}}) данные не переносит.

Эти значения — режим домашней установки `artifacts.beatlezhis.ru` (тот же чарт, тот же режим); проверки рендера чарта — [доказательства]({{< relref "/docs/dev/docs.md#проверка-команд" >}}).
