---
title: Долгие вызовы MCP за Envoy Gateway
weight: 39
---

Публикация с `wait_seconds` ждёт рендер до 120 секунд. Envoy Gateway обрывает запрос через 15 секунд ответом `504 upstream request timeout` — хотя сервер уже принял сборку. Агент видит обрыв и по правилам [идемпотентности]({{< relref "/docs/learn/idempotency.md" >}}) повторяет с тем же ключом, но правильнее поднять таймаут маршрута.

## BackendTrafficPolicy

Поля `rules.timeout` в установленных CRD Gateway API ещё нет; таймаут поднимают политикой Envoy Gateway:

```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: BackendTrafficPolicy
metadata:
  name: aifolio-long-calls
  namespace: aifolio
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: aifolio
  timeout:
    http:
      requestTimeout: 300s
```

`name` — HTTPRoute приложения (`<release>`, не читательский). Образец — `deploy/helm/environments/home-lab-gateway.yaml`.

## Проверить

Публикация с `wait_seconds: 120` за занятой очередью (запустите несколько сборок подряд) проходит без `504`, агент получает `succeeded`. Второй признак: в метриках `aifolio_http_responses_total{surface="mcp",code="504"}` не растёт.
