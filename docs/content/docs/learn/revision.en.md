---
title: Revision
weight: 24
---

A **revision** is the content of an artifact at one moment in time. Each successful publication and each update add a revision. The link shows exactly one revision — the [published]({{< relref "/docs/learn/publication.md" >}}) one.

## Version

An artifact has an integer `version`. It increases with each change: a new revision, a rollback, a closing or a restore. This is not the revision number, but a counter of changes. The agent sends `version` in `base_version`, so that the update does not override someone else's change ([Idempotency]({{< relref "/docs/learn/idempotency.md" >}})). `get_artifact` returns the current value.

## History and rollback

The dashboard shows the history of revisions with their statuses. A **rollback** switches the link to an earlier successful revision — also with a version check. There is no rollback through MCP. Failed builds stay in the history with the reason, until [retention]({{< relref "/docs/learn/retention.md" >}}) removes them.

## Revision limit

`AIFOLIO_MAX_VERSIONS_PER_ARTIFACT` (10 by default) sets how many revisions of one artifact keep content. A revision is attached after a successful build or an immediate `html` publication. Then old revisions above the limit free the space: the bodies are deleted, the quota of the owner returns, and the row stays with the status `pruned`. The published revision is never deleted. `0` disables the limit. How to change the limit — [Limit the number of revisions]({{< relref "/docs/guides/revisions-limit.md" >}}).

An `html` artifact has one revision — one body. The source and the result are the same, so the quota is charged once.
