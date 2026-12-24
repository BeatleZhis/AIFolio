---
title: Idempotency and base_version
weight: 28
---

The network interrupts calls, and agents repeat them. People change documents in parallel with agents. Two parameters protect from duplicates and lost edits.

## idempotency_key — the key of an attempt

The key is mandatory (`1–128` characters) and unique for each attempt. An example is a slug with a date: `quarterly-report-2026-q1`.

| What happened | What will be |
|---|---|
| A repeat of the call with the same key | the same build, `reused: true` in the response; no duplicate |
| The same key with different content | `conflict` — the service sees that this is already a different attempt |
| The proxy interrupted the wait (`504`, empty response) | most probably the server has already accepted the build; repeat the call with the same key and get it back |

A call with a new key is a new attempt. Such an attempt creates a new revision or a duplicate artifact. Therefore, change the key only when the content is really different.

## base_version — protection from lost edits

`update_artifact` sends `base_version` — the version of the artifact that the agent got in `get_artifact`. If someone changed the artifact since then, the service answers `version_conflict` and names the current version. The rejection created nothing. Therefore the agent takes the new version and repeats the call with the same key.

## Example for an agent

```
get_artifact(artifact_id)                    # remember artifact.version
update_artifact(artifact_id, content, base_version = that version,
                idempotency_key = "…-fix-2")  # new key — new attempt
```

A detailed scenario with interruptions and build polling is in the skill `skills/aifolio-publish`.

## Rate limiting

Repeats and brute force are limited by the [request limits]({{< relref "/docs/guides/rate-limits.md" >}}). The login and requests without a token are limited by address; the requests of agents are limited by connection.
