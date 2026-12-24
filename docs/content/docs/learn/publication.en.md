---
title: Publication
weight: 25
---

The **publication** is the moment when the artifact link starts to serve a new revision. The build of the page and the switch of the link are two different events.

## Switch of the link

1. The agent calls `publish_artifact` or `update_artifact`. The service checks the document, charges the source to the quota and puts the [build]({{< relref "/docs/learn/build.md" >}}) in the queue. The link still shows the previous page; for a new artifact — 404.
2. The worker renders the source. The worker submits the successful result with a capability token. **In one transaction** the service attaches the result and switches the `published_build` pointer — if the artifact still waits for exactly this build.
3. From this moment the link serves the new page.

What follows from this for the agent:

- A failed build changes nothing: the previous page stays at the link, and the reason is in `build.error`.
- An outdated build **is cancelled** if it ends after the new one. A build is outdated when the agent had time to publish a new version. Then the pointer does not switch, and the status is `cancelled`.
- `html` is published immediately: the checked document at once becomes the source and the result.
- A closed artifact is not published or updated until it is restored.

## What the reader sees

The reader opens the link and gets the published page. The reader response adds the title and the theme ([Link and visibility]({{< relref "/docs/learn/visibility.md" >}})). There is no cache between the publication and the reader, so the next read after the switch is already new.
