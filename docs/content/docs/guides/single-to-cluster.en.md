---
title: Move from single mode to cluster mode
weight: 33
---

The chart modes are described in the quick starts. [single]({{< relref "/docs/quickstart/helm-single.md" >}}) is one pod and SQLite. [cluster]({{< relref "/docs/quickstart/helm-cluster.md" >}}) is replicas, Jobs, PostgreSQL and S3.

## There is no data migration

There is no migration tool from SQLite to PostgreSQL. The modes differ in the storage and in the render method. Therefore, the transition is a new installation and a repeated publication of the documents.

> [!WARNING]
> The links of the old installation (`/d/<id>/`) do not move. Plan the transition before the links spread, or warn the readers.

1. Install `cluster` in a new namespace by the [quick start]({{< relref "/docs/quickstart/helm-cluster.md" >}}) — with new hosts or with a different time of the switch.
2. Issue tokens for the agents in the new installation. Then publish the documents again — the links change, because the documents get new `artifact_id`. See what to move in the dashboard of the old installation: `list_artifacts` returns only the active artifacts of the account.
3. Switch DNS or the gateway to the new installation. Turn off the old one.

## If no growth is expected

Stay in `single`. This is not a "trial" mode, but a full installation for a team — with a PVC, IdP login and render isolation. About the differences — the [single quick start]({{< relref "/docs/quickstart/helm-single.md" >}}).
