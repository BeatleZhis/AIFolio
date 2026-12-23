---
title: Установить Helm в режиме single
weight: 13
---

В режиме `single` один под запускает API, воркер и Quarto, а данные лежат на одном PVC. Такой режим подходит для команды или семьи: простой бывает только при перезапуске пода. Для отказоустойчивости и роста выбирайте [режим cluster]({{< relref "/docs/quickstart/helm-cluster.md" >}}).

## Подготовить окружение

- Kubernetes с динамическим томом: StorageClass по умолчанию или явный `single.persistence.storageClass`.
- Шлюз с TLS для двух хостов — приложения и читателя: Gateway API (`httpRoute`) или Ingress (`ingress`).
- `helm` 3+ и доступ к публичному `ghcr.io`: образы и чарт публичные, токен не нужен.

## 1. Создать пространство и секреты

```bash
kubectl create namespace aifolio
kubectl -n aifolio create secret generic aifolio-env \
  --from-literal=AIFOLIO_AUTH_SESSION_SECRET="$(openssl rand -hex 32)"
kubectl -n aifolio create secret generic aifolio-admin \
  --from-literal=password="$(openssl rand -base64 18)"
```

`aifolio-env` — сессионный секрет дашборда; `aifolio-admin` — пароль первого администратора (ключ `password`).

> [!WARNING]
> Не пишите секретные значения в `values.yaml`.

## 2. Подготовить values.yaml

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

## 3. Установить чарт

```bash
helm upgrade --install aifolio oci://ghcr.io/beatlezhis/aifolio-chart \
  --version 0.1.32 --namespace aifolio -f values.yaml
```

Версия чарта равна тегу релиза; образы берутся той же версии. Текущий релиз — на [странице релизов](https://github.com/BeatleZhis/AIFolio/releases).

## 4. Проверить установку

```bash
kubectl -n aifolio get pods                    # aifolio-… 1/1 Running
kubectl -n aifolio get pvc                     # aifolio-data Bound
curl -s https://aifolio.example.com/healthz    # {"status":"ok"}
curl -s -o /dev/null -w '%{http_code}\n' https://read.aifolio.example.com/login   # 404: reader не отдаёт дашборд
```

1. Войдите на `https://aifolio.example.com/login` как `admin@example.com`; пароль достаётся из секрета: `kubectl -n aifolio get secret aifolio-admin -o jsonpath='{.data.password}' | base64 -d`.
2. На странице «Подключения» выпустите токен и подключите агента к `https://aifolio.example.com/mcp` по [быстрому старту агента]({{< relref "/docs/quickstart/agent-mcp.md" >}}).
3. Первая публикация соберётся в том же поде; ссылка откроется на читательском хосте.

## Дальше

- Вход через IdP или каталог — [Подключить вход по SSO]({{< relref "/docs/guides/sso.md" >}}).
- Долгие вызовы MCP за Envoy Gateway — [руководство]({{< relref "/docs/guides/envoy-timeout.md" >}}).
- Если ожидается рост, начинайте сразу с `cluster`: [переход между режимами]({{< relref "/docs/guides/single-to-cluster.md" >}}) данные не переносит.

Такой же чарт в том же режиме работает на домашней установке `artifacts.beatlezhis.ru`; проверки рендера чарта — в [доказательствах]({{< relref "/docs/dev/docs.md#проверка-команд" >}}).
