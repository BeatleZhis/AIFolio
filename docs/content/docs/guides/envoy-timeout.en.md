---
title: Long MCP calls behind Envoy Gateway
weight: 39
---

A publication with `wait_seconds` waits for the render for up to 120 seconds. Envoy Gateway interrupts the request after 15 seconds with the answer `504 upstream request timeout` — although the server has already accepted the build. The agent sees the interruption and, by the rules of [idempotency]({{< relref "/docs/learn/idempotency.md" >}}), repeats the call with the same key. However, it is more correct to increase the route timeout.

## BackendTrafficPolicy

The field `rules.timeout` is not yet in the installed Gateway API CRDs. Therefore, an Envoy Gateway policy increases the timeout:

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

In `name`, set the HTTPRoute of the application (`<release>`), not the HTTPRoute of the reader. The sample is `deploy/helm/environments/home-lab-gateway.yaml`.

## Verify the timeout

Start several builds in a row to fill the queue. A publication with `wait_seconds: 120` behind a busy queue must pass without `504`, and the agent must get `succeeded`. The second sign: the counter `aifolio_http_responses_total{surface="mcp",code="504"}` in the metrics does not grow.
