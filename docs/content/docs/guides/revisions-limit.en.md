---
title: Limit the number of revisions
weight: 34
---

`AIFOLIO_MAX_VERSIONS_PER_ARTIFACT` (10 by default) sets the number of revisions of an artifact that keep content. Revisions above the limit become `pruned` tombstones, and their quota returns. How this works is in the section [Revision]({{< relref "/docs/learn/revision.md" >}}).

## Configure in the chart

```yaml
config:
  AIFOLIO_MAX_VERSIONS_PER_ARTIFACT: "20"
```

Any non-secret `AIFOLIO_*` setting goes through `config` and gets into the ConfigMap. A pod restart applies it.

## Configure without the chart

Set the environment variable when you start `aifolio serve` or `aifolio worker`. The value `0` disables the limit.

## Verify the limit

After the next successful publication, the dashboard shows not more than N revisions with content. Older revisions have the status `pruned`, and a rollback to them is impossible (`revision was removed by retention`).
