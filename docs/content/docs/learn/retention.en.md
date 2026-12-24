---
title: Retention and deletion
weight: 30
---

The service does not keep data forever. The maintenance pass of the worker puts things in order. The pass runs once in `AIFOLIO_RETENTION_INTERVAL` (one hour by default); each rule is configurable.

| What | How long it lives | What happens at the end |
|---|---|---|
| Failed or cancelled build | `AIFOLIO_RETENTION_FAILED_BUILDS` (7 days) | loses its body and error text; the row stays in the history; the quota returns |
| Closed link | `AIFOLIO_RETENTION_CLOSED_ARTIFACTS` (30 days) — the recovery window | the artifact is deleted permanently: metadata, revisions, bodies |
| Storage object without references — an orphan after an interrupted upload | `AIFOLIO_RETENTION_ORPHAN_GRACE` (1 hour) | is collected and deleted by the maintenance pass |
| Audit entries | `AIFOLIO_RETENTION_AUDIT` (365 days) | old entries are deleted by the maintenance pass; `0` keeps them forever |
| Old revisions above the limit | — | bodies are deleted immediately when a new revision is attached (see [Revision]({{< relref "/docs/learn/revision.md" >}})) |

Before the end of the window, a closed link can be restored in the dashboard — with all revisions. After the end of the window, a restore is impossible. `0` in the first rule keeps failed builds forever. `0` in the interval disables the pass.

`aifolio storage verify` checks the consistency of the storage and the metadata. A backup and a restore are described in the [guide]({{< relref "/docs/guides/backup.md" >}}).
