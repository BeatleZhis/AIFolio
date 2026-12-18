---
title: Подключить вход по LDAP или FreeIPA
weight: 32
---

Каталог (LDAP, Active Directory, FreeIPA) даёт вход в дашборд по имени пользователя и паролю; агенты по-прежнему ходят по токенам. Форма входа при нескольких способах показывает одну форму за раз со ссылкой переключения.

## В чарте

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

Пароль сервисного аккаунта — в Secret приложения ключом `AIFOLIO_LDAP_BIND_PASSWORD`.

## Как это читается

- Пользователь вводит в поле «Имя пользователя» то, что ищет `userFilter` (обычно `uid`); email не нужен.
- Каталог ищет сервисным аккаунтом (`bindDn`), затем проверяет пароль попыткой bind от имени пользователя; сессия привязана к DN, поэтому смена схемы подключения (`ldap://` + StartTLS на `ldaps://`) вход не ломает.
- Группы — по `groupFilter`; роль — по `roleGroups`, где ключ — `cn` или полный DN.

## FreeIPA

Домен даёт base DN (`dc=example,dc=com`), пользователи — `cn=users,cn=accounts,<base>`, группы — `cn=groups,cn=accounts,<base>`, участники — `member`. Сервисный аккаунт — системная запись в `cn=sysaccounts,cn=etc,<base>`. FreeIPA не принимает простой bind без шифрования: нужен `ldaps://` или `startTLS: true`. `insecureSkipVerify: true` — осознанный выбор для самоподписанного сертификата во внутренней сети; по умолчанию проверка включена, а `startTLS` включён.

## Проверить

`https://<хост приложения>/login?form=ldap` открывает форму LDAP; вход пользователем каталога ведёт в дашборд, член группы `admins` видит все артефакты. Остальные поля — [Справочник настроек]({{< relref "/docs/reference/config.md" >}}).
