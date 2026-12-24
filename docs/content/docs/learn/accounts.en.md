---
title: Accounts and connections
weight: 27
---

An **account** owns artifacts; an account has an email, a name and roles. A **connection** is a way to act on behalf of an account: a token, a session or an OAuth client.

## Who logs in how

| Way | For whom | How it works | Where to configure |
|---|---|---|---|
| Password (email) | people, dashboard | PBKDF2-HMAC-SHA256 (600,000 rounds); five failures in a row block the login for 15 minutes | `aifolio user set-password`; in the chart — `auth.admin`, `auth.loginProviders: [password]` |
| Personal token `afp_…` | agents, scripts | the value is shown once; a sha256 hash is stored; the token belongs to one account | the "Connections" page or [aifolio token]({{< relref "/docs/reference/cli.md" >}}) |
| OIDC (any IdP, for example Keycloak) | dashboard login; OAuth 2.1 for `/mcp` | the service is a resource server: it verifies the signature, `iss`, `aud` and the token lifetime; the client gets the token from the IdP with PKCE | [Set up SSO login]({{< relref "/docs/guides/sso.md" >}}) |
| LDAP (AD, FreeIPA) | dashboard login | user search by `userFilter`, groups by `groupFilter`, roles by `roleGroups` | [Set up LDAP login]({{< relref "/docs/guides/ldap.md" >}}) |

`whoami` shows the account and the connection that authenticate the agent.

## Audit log

Actions that change the state of an account or an artifact are written to the log: login, deletion, restore, rollback, token issue and token revocation. An entry names the account, the connection, the object and the time. Reads are not written. Token values, passwords and document texts do not get into the log. The "Audit" page in the dashboard shows the entries of the account with a filter by action. `AIFOLIO_RETENTION_AUDIT` sets the retention period ([Retention and deletion]({{< relref "/docs/learn/retention.md" >}})).

## Roles and administrators

The role `admin` gives access to all artifacts in the dashboard. Administrators are the addresses from `AIFOLIO_AUTH_ADMIN_EMAILS` (`auth.adminEmails` in the chart). Administrators are also the members of the groups that `roleGroups` maps to the role `admin`. At startup the service creates the first administrator. This needs `auth.admin.enabled`, `auth.admin.email` and the password from the Secret.

## Rights to an artifact

The owner sees the artifact in the dashboard and changes it. An administrator does the same with all artifacts. An agent acts only on behalf of the account of its token. All that an agent publishes belongs to this account. The agent has no destructive actions ([Artifact]({{< relref "/docs/learn/artifact.md" >}})).
