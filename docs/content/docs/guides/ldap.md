---
title: Подключить вход по LDAP или FreeIPA
weight: 32
---

Каталог (LDAP, Active Directory, FreeIPA) даёт вход в дашборд по имени пользователя и паролю. Агенты по-прежнему подключаются по токенам. Если включено несколько способов входа, страница показывает одну форму за раз и ссылку переключения на другую.

## Настроить в чарте

```yaml
auth:
  loginProviders: [password, ldap]
  ldap:
    url: ldaps://ipa.example.org:636          # или ldap://ipa.example.org:389 с startTLS: true
    baseDn: cn=users,cn=accounts,dc=example,dc=com
    bindDn: uid=svc-aifolio,cn=sysaccounts,cn=etc,dc=example,dc=com
    userFilter: "(uid=%s)"
    groupBaseDn: cn=groups,cn=accounts,dc=example,dc=com
    groupFilter: "(member=%s)"
    startTLS: false
    insecureSkipVerify: true                  # сертификат каталога подписан собственным CA
    roleGroups:
      admins: admin                           # cn группы → роль AIFolio
```

Положите пароль сервисного аккаунта в Secret приложения с ключом `AIFOLIO_LDAP_BIND_PASSWORD`.

## Как работает вход

- Пользователь вводит в поле «Имя пользователя» то, что ищет `userFilter` (обычно `uid`). Email не нужен.
- Сервис ищет пользователя в каталоге сервисным аккаунтом (`bindDn`). Затем сервис проверяет пароль попыткой bind от имени пользователя. Сессия привязана к DN, поэтому смена схемы подключения — например, с `ldap://` и StartTLS на `ldaps://` — вход не ломает.
- Сервис читает группы пользователя по `groupFilter`. Роль сервис назначает по `roleGroups`, где ключ — `cn` группы или её полный DN.

## FreeIPA

Домен задаёт base DN (`dc=example,dc=com`). Пользователи находятся в `cn=users,cn=accounts,<base>`, группы — в `cn=groups,cn=accounts,<base>`, участники группы — в атрибуте `member`. Сервисный аккаунт — системная запись в `cn=sysaccounts,cn=etc,<base>`.

FreeIPA не принимает простой bind без шифрования. Поэтому нужен `ldaps://` или `startTLS: true`.

`insecureSkipVerify: true` — осознанный выбор для самоподписанного сертификата во внутренней сети. По умолчанию проверка сертификата включена. `startTLS` по умолчанию тоже включён.

## Проверить вход

Откройте `https://<хост приложения>/login?form=ldap` — должна открыться форма LDAP. Войдите пользователем каталога: откроется дашборд, а член группы `admins` увидит все артефакты. Остальные поля описаны в [Справочнике настроек]({{< relref "/docs/reference/config.md" >}}).
