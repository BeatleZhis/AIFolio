---
title: Link and visibility
weight: 22
---

An artifact is **visible by link**: everyone who has the link opens the page without login. There is no other access: the link does not lead to the dashboard, the artifact list or the API.

## Reader host

A separate host serves documents: `hosts.reader` in the chart or `AIFOLIO_PUBLIC_HOSTS` in the configuration. An example is `read.aifolio.example.com`. If the host is not set, the main address becomes the reader. The link in the MCP result and the "Open" button in the dashboard lead exactly there. On the reader host the service answers only `/d/…`, `/healthz` and `/readyz` and serves the icons. The rest is 404. The session cookie is host-only.

## What the page gets

The page is self-contained: all styles, scripts and images are inside the file, and there are no external requests. The reader response sets the CSP `sandbox`: the document can run its own scripts, but it cannot reach the cookies, the API or other hosts. The service adds at delivery:

- the artifact title in `<title>` and `og:title`, if the document did not set it;
- a visible title first in `<main>`, if the rendered document has no H1; the service does not rebuild an `html` artifact;
- a switch of the light and dark theme — the page follows the system theme.

## Closed link

"Delete" in the dashboard is **close the link**. The link starts to answer 404 immediately. The artifact stays in the dashboard with the status "closed". It can be restored during the recovery window (`AIFOLIO_RETENTION_CLOSED_ARTIFACTS`, 30 days by default). When the window ends, the artifact is deleted permanently with its revisions and bodies. More details are in [Retention and deletion]({{< relref "/docs/learn/retention.md" >}}).

> [!NOTE]
> A link is not a password. Everyone who learns the link sees all that is in the document. Do not put tokens, keys and personal data in documents.
