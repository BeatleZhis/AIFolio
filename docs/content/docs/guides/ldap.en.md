---
title: Set up LDAP or FreeIPA login
weight: 32
---

A directory (LDAP, Active Directory, FreeIPA) gives dashboard login with a user name and a password. Agents still connect with tokens. If several login methods are enabled, the page shows one form at a time and a link to switch to another one.

## Configure in the chart

```yaml
auth:
  loginProviders: [password, ldap]
  ldap:
    url: ldaps://ipa.example.org:636          # or ldap://ipa.example.org:389 with startTLS: true
    baseDn: cn=users,cn=accounts,dc=example,dc=com
    bindDn: uid=svc-aifolio,cn=sysaccounts,cn=etc,dc=example,dc=com
    userFilter: "(uid=%s)"
    groupBaseDn: cn=groups,cn=accounts,dc=example,dc=com
    groupFilter: "(member=%s)"
    startTLS: false
    insecureSkipVerify: true                  # the directory certificate is signed by its own CA
    roleGroups:
      admins: admin                           # group cn → AIFolio role
```

Put the password of the service account in the application Secret with the key `AIFOLIO_LDAP_BIND_PASSWORD`.

## How the login works

- The user enters in the "Username" field what `userFilter` searches (usually `uid`). Email is not necessary.
- The service searches for the user in the directory with the service account (`bindDn`). Then the service checks the password with a bind attempt as the user. The session is bound to the DN, so a change of the connection scheme — for example, from `ldap://` and StartTLS to `ldaps://` — does not break the login.
- The service reads the groups of the user by `groupFilter`. The service assigns the role by `roleGroups`, where the key is the `cn` of the group or its full DN.

## FreeIPA

The domain sets the base DN (`dc=example,dc=com`). Users are in `cn=users,cn=accounts,<base>`, groups are in `cn=groups,cn=accounts,<base>`, and the members of a group are in the attribute `member`. The service account is a system record in `cn=sysaccounts,cn=etc,<base>`.

FreeIPA does not accept a simple bind without encryption. Therefore, `ldaps://` or `startTLS: true` is necessary.

`insecureSkipVerify: true` is a deliberate choice for a self-signed certificate in an internal network. By default, the certificate check is enabled. `startTLS` is also enabled by default.

## Verify the login

Open `https://<application host>/login?form=ldap` — the LDAP form must open. Log in as a directory user: the dashboard opens, and a member of the group `admins` sees all artifacts. The other fields are described in the [Settings reference]({{< relref "/docs/reference/config.md" >}}).
