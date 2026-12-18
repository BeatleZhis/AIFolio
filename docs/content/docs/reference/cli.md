---
title: Команды CLI
weight: 43
---

<!-- Сгенерировано тестом TestReferenceCLI; не править руками: AIFOLIO_DOCS_UPDATE=1 go test ./... -run Reference -->

Подкоманды бинарника `aifolio`.

Один бинарник — все команды; в Kubernetes подкоманду передают через `args` (ENTRYPOINT образа — сам бинарник, в runtime-образе он лежит по пути `/usr/local/bin/aifolio`). Настройки — [переменные окружения]({{< relref "/docs/reference/config.md" >}}).

```
usage: aifolio <command> [flags]

  serve      run the API, MCP endpoint and dashboard
               --worker   also run the build worker in-process (development)
  worker     run the build worker
  migrate    apply database migrations and exit
  render     render Job entrypoint (reads $AIFOLIO_WORK/source.zip)
  transfer   transfer Job entrypoint: fetch | upload
  storage    verify — check the metadata against the blob store (read-only)
  user       create --email <email> [--name <name>]
  token      create --email <email> --label <name> [--ttl 2160h]
             list --email <email>
             revoke --email <email> --id <connection id>
  version    print the version
```

| Команда | Синтаксис | Что делает |
|---|---|---|
| `serve` | `serve [--worker]` | API, MCP-эндпоинт и дашборд. `--worker` — ещё и воркер сборок в том же процессе (разработка, режим single чарта). |
| `worker` | `worker` | Воркер сборок: забирает очередь, рендерит, сдаёт результаты; в режиме cluster отдельный под. Отдаёт `/metrics` на `AIFOLIO_WORKER_LISTEN_ADDR`. |
| `migrate` | `migrate` | Применяет миграции базы и выходит; идемпотентна. В Kubernetes её запускает init-контейнер, в compose — сервис `migrate`. |
| `render` | `render` | Точка входа Job'а рендера: читает `$AIFOLIO_WORK/source.zip`, пишет `index.html`. Людям не нужна. |
| `transfer` | `transfer fetch \| transfer upload` | Точка входа контейнеров Job'а: скачать исходник, поднять результат. Людям не нужна. |
| `storage` | `storage verify` | Только читает: сверяет метаданные с телами; код выхода 1 при расхождении. Не применяет миграции — на пустой базе сначала `migrate`. См. [руководство]({{< relref "/docs/guides/backup.md" >}}). |
| `user` | `user create --email <email> [--name <name>] \| user set-password --email <email> --password-stdin` | Аккаунты: создать пользователя; задать пароль встроенного входа (пароль — со стандартного ввода, не аргументом). |
| `token` | `token create --email <email> --label <name> [--ttl 2160h] \| token list --email <email> \| token revoke --email <email> --id <connection id>` | Личные токены агентов: значение показывается один раз, хранится хэш; `--ttl` — срок действия. |
| `version` | `version` | Версия бинарника. |

## Примеры

```bash
# пользователь и токен для агента
aifolio user create --email you@example.com --name "Вы"
aifolio token create --email you@example.com --label claude-code
# проверить хранилище
aifolio storage verify
```
