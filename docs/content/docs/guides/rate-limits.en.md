---
title: Enable request limits behind a proxy
weight: 37
---

Limits protect the login, the MCP endpoint and the API from brute force and overload. When the service refuses a request, the client gets `429` with `Retry-After`. Replicas share one budget, and the window returns the access itself — more in [Idempotency]({{< relref "/docs/learn/idempotency.md" >}}).

By default, the limits are off. The reason: behind a proxy without configuration, all clients count as one.

## Configure in the chart

```yaml
rateLimit:
  window: 1m
  login: 10
  mcp: 120
  api: 300
  trustedProxies: [10.244.0.0/16]   # gateway pod addresses (the cluster pod range)
```

`trustedProxies` is the list of networks that the service trusts in the `X-Forwarded-For` header: the gateway pods (Gateway API or Ingress controller). The client is the rightmost address in the header that is not in the trusted networks. Therefore, a forged header does not give a new budget. Requests with a token count by connection (by token), and requests without a token count by address.

## Configure without the chart

```bash
export AIFOLIO_RATELIMIT_LOGIN=10 AIFOLIO_RATELIMIT_MCP=120 AIFOLIO_RATELIMIT_API=300
export AIFOLIO_TRUSTED_PROXIES=10.244.0.0/16
aifolio serve --worker
```

## Verify the limits

1. When different people log in, the metric `aifolio_ratelimit_clients{scope}` shows more than one client. If the value does not go above 1, the proxy is not in `trustedProxies`, and all share one budget. In this case, turn off the limits until you correct this.
2. From one address, make 10 wrong logins in a row. The eleventh returns `429` with `Retry-After`. In a minute, the login works again.
3. If `aifolio_ratelimit_errors_total` grows, the counter is not written to the database — the reason is in the log. While the error counter grows, the limit does not work.

All variables are described in the [Settings reference]({{< relref "/docs/reference/config.md" >}}).
