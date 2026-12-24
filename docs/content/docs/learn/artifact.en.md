---
title: Artifact
weight: 21
---

An **artifact** is a document with a permanent link. An agent publishes an artifact with one call to `publish_artifact`, and a person opens it in a browser.

An artifact has:

- an **identifier** (`artifact_id`, UUID) — a part of the link `<reader host>/d/<artifact_id>/`;
- an **owner** — the account whose token published the artifact; only the owner sees the artifact in the dashboard and changes it;
- a **title** and a **format** (`markdown`, `qmd`, `html`);
- a **version** — a number that increases with each change ([Revision]({{< relref "/docs/learn/revision.md" >}}));
- a **published revision** — the revision that the link serves right now.

The link never changes. The first publication creates the link, and each update changes only the content. One document is one artifact. A correction is an [update]({{< relref "/docs/learn/publication.md" >}}), not a second publication.

## Actions with an artifact

| Who | Through what | What they do |
|---|---|---|
| Agent | [MCP tools]({{< relref "/docs/reference/mcp.md" >}}) | publishes, updates, reads, follows the build |
| Person | browser | opens the link without login |
| Owner or administrator | dashboard | sees the list and the revisions, rolls back, closes and restores the link, issues tokens |

There are no destructive actions through MCP. Close a link, roll back a revision or revoke a token only in the dashboard. The comment of an agent does not appear in the dashboard.

At the first login, the service publishes the document "Meet AIFolio" to the new account. This is a normal artifact with an overview and instructions for connecting an agent. The document can be edited, rolled back and closed.
