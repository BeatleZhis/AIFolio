---
title: Set up SSO login (OIDC, Keycloak)
weight: 31
---

One identity provider gives dashboard login and OAuth 2.1 for MCP clients. After this, tokens for agents do not need to be issued manually. How this works is in the section [Accounts and connections]({{< relref "/docs/learn/accounts.md" >}}).

## Configure in the IdP

1. Create a confidential client for the service (`client_id`, `client_secret`) with the redirect URI `https://<application host>/login/oidc/callback`.
2. Make sure that the IdP publishes discovery (`/.well-known/openid-configuration`) and JWKS. The service verifies the tokens by the IdP keys.
3. Pass groups or roles in the claim `groups` or in another claim set in `AIFOLIO_OIDC_ROLE_CLAIM`. For the MCP client, create one more client — public, with PKCE and the audience equal to the address of `/mcp`.

## Configure in the chart

```yaml
auth:
  loginProviders: [oidc]           # or [password, oidc]
  oidc:
    issuer: https://idp.example.com/realms/aifolio
    clientId: aifolio
    allowSignup: true
  adminEmails: [admin@example.com]
secrets:
  externalSecret:
    enabled: true
    keys: [AIFOLIO_AUTH_SESSION_SECRET, AIFOLIO_OIDC_CLIENT_SECRET]
```

Without External Secrets, put `AIFOLIO_OIDC_CLIENT_SECRET` in the application Secret (`secrets.existingSecret`). If OIDC is enabled without the client secret, the chart refuses to render.

## Verify the login

1. Open `https://<application host>/login` — the page has a button to sign in through the provider. After the sign-in, the dashboard opens.
2. Connect an MCP client with OAuth at the address `/mcp`. The discovery `/.well-known/oauth-protected-resource/mcp` names the authorization server. After the sign-in in the IdP, the agent gets a token and publishes on behalf of its account.

## Roles

The service reads the roles from the claim `groups` (the claim is set in `AIFOLIO_OIDC_ROLE_CLAIM`). With Keycloak, the service also reads `realm_access.roles` and `resource_access.<clientId>.roles`. The value `admin` gives an administrator. The addresses from `auth.adminEmails` also give an administrator. The first administrator can also be set through `auth.admin` — the description is in the [Chart reference]({{< relref "/docs/reference/chart.md" >}}).
