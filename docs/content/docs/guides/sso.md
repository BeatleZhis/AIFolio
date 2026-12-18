---
title: Подключить вход по SSO (OIDC, Keycloak)
weight: 31
---

Один провайдер удостоверений даёт вход в дашборд и OAuth 2.1 для MCP-клиентов; токены агентов после этого можно не выпускать вручную. Как это устроено — [Аккаунты и подключения]({{< relref "/docs/learn/accounts.md" >}}).

## В IdP

1. Клиент confidencial для сервиса (`client_id`, `client_secret`) с redirect URI `https://<хост приложения>/login/oidc/callback`.
2. Публикация discovery (`/.well-known/openid-configuration`) и JWKS — сервис проверяет токены по ключам IdP.
3. Группы или роли в claim `groups` (или другом — `AIFOLIO_OIDC_ROLE_CLAIM`); для MCP-клиента — ещё один клиент, публичный, с PKCE, и audience, равной адресу `/mcp`.

## В чарте

```yaml
auth:
  loginProviders: [oidc]           # или [password, oidc]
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

Без External Secrets положите `AIFOLIO_OIDC_CLIENT_SECRET` в Secret приложения (`secrets.existingSecret`). Чарт отказывается рендерить, если OIDC включён без секрета клиента.

## Проверить

1. `https://<хост приложения>/login` — кнопка входа через провайдера; после входа — дашборд.
2. MCP-клиент с OAuth: адрес `/mcp`, discovery `/.well-known/oauth-protected-resource/mcp` называет сервер авторизации; после входа в IdP агент получает токен и публикует от имени своего аккаунта.

## Роли

Роли читаются из claim `groups` (настраивается `AIFOLIO_OIDC_ROLE_CLAIM`), а у Keycloak — ещё из `realm_access.roles` и `resource_access.<clientId>.roles`. Значение `admin` даёт администратора; адреса из `auth.adminEmails` — тоже. Первого администратора можно задать и через `auth.admin` — см. [Справочник чарта]({{< relref "/docs/reference/chart.md" >}}).
