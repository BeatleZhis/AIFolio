---
title: Подключить вход по SSO (OIDC, Keycloak)
weight: 31
---

Один провайдер удостоверений даёт вход в дашборд и OAuth 2.1 для MCP-клиентов. После этого токены агентам не нужно выпускать вручную. Как это устроено — в разделе [Аккаунты и подключения]({{< relref "/docs/learn/accounts.md" >}}).

## Настроить в IdP

1. Создайте для сервиса конфиденциальный клиент (`client_id`, `client_secret`) с redirect URI `https://<хост приложения>/login/oidc/callback`.
2. Убедитесь, что IdP публикует discovery (`/.well-known/openid-configuration`) и JWKS. Сервис проверяет токены по ключам IdP.
3. Передавайте группы или роли в claim `groups` или в другой claim, который задан в `AIFOLIO_OIDC_ROLE_CLAIM`. Для MCP-клиента создайте ещё один клиент — публичный, с PKCE и audience, равной адресу `/mcp`.

## Настроить в чарте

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

Без External Secrets положите `AIFOLIO_OIDC_CLIENT_SECRET` в Secret приложения (`secrets.existingSecret`). Если OIDC включён без секрета клиента, чарт отказывается рендерить.

## Проверить вход

1. Откройте `https://<хост приложения>/login` — на странице есть кнопка входа через провайдера. После входа откроется дашборд.
2. Подключите MCP-клиент с OAuth по адресу `/mcp`. Discovery `/.well-known/oauth-protected-resource/mcp` называет сервер авторизации. После входа в IdP агент получает токен и публикует от имени своего аккаунта.

## Роли

Сервис читает роли из claim `groups` (claim задаётся в `AIFOLIO_OIDC_ROLE_CLAIM`). У Keycloak сервис читает также `realm_access.roles` и `resource_access.<clientId>.roles`. Значение `admin` даёт администратора. Адреса из `auth.adminEmails` дают администратора тоже. Первого администратора можно задать и через `auth.admin` — описание в [Справочнике чарта]({{< relref "/docs/reference/chart.md" >}}).
