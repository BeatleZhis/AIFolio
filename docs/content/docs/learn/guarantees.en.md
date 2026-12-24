---
title: Guarantees
weight: 31
---

The table has the promises of the service for each situation. Each row follows from the mechanisms that the sections above describe.

| Situation | Result |
|---|---|
| A repeat of the request with the same `idempotency_key` | the same build, no duplicate |
| The same key with different content | `conflict` (HTTP 409) |
| A change with an outdated `base_version` | `version_conflict` (412) with the number of the current version |
| A failed build of a new revision | the previous page stays at the link |
| An outdated build that ends after the new one | is cancelled; the pointer does not switch |
| A document with an `iframe`, a form, an external resource or a `{python}` cell | is rejected before the render |
| Deletion | the link closes immediately; the recovery window is `AIFOLIO_RETENTION_CLOSED_ARTIFACTS` (30 days by default); then the artifact is deleted permanently with its revisions and bodies |
| A failed or cancelled build older than `AIFOLIO_RETENTION_FAILED_BUILDS` (7 days) | loses its body and error text; the row stays in the history; the quota returns |
| An object in the storage without references older than `AIFOLIO_RETENTION_ORPHAN_GRACE` (1 hour) | is collected by the maintenance pass of the worker |
| The number of revisions above `AIFOLIO_MAX_VERSIONS_PER_ARTIFACT` | old revisions free the space: the bodies are deleted, the quota returns; the published revision stays |

There are no destructive tools through MCP — deletion, rollback and access revocation. These actions are only in the dashboard; the comment of an agent does not appear in the dashboard.
