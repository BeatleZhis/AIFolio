---
title: Change the transfer secret
weight: 35
---

`AIFOLIO_TRANSFER_SECRET` signs capability tokens. The render Jobs use these tokens to submit results in `cluster` mode ([Build]({{< relref "/docs/learn/build.md" >}})). In `single` mode the secret is not necessary — the transfer goes in one process.

## Change the secret

> [!WARNING]
> Change the secret when there are no active Jobs (`kubectl -n aifolio get jobs`). Jobs started with the old secret cannot submit the result.

1. Put the new value (32 characters or more) in the source of the application secret. This is the Secret `<release>-env` or an object in the store for External Secrets.
2. Restart the pods, so that they read the new value: `kubectl -n aifolio rollout restart deploy/aifolio-api deploy/aifolio-worker`.
3. Wait for the end of `kubectl -n aifolio rollout status deploy/aifolio-api` and `kubectl -n aifolio rollout status deploy/aifolio-worker`: both pods must read the secret again.

## What happens

Render Jobs started with the old secret do not submit the result: their builds end `failed` with a reason about the capability token. The documents of these builds must be published again. The secret does not affect artifacts, links and account tokens.

## Verify the new secret

Publish a document with an agent. The Job `aifolio-build-…` ends `succeeded`, and the link answers 200. If the build fails with a capability error, the pods read different values of the secret. Make sure that the Secret is updated and all pods are restarted.
