---
title: Резервная копия и проверка целостности
weight: 36
---

Это runbook администратора. Здесь описано, что хранит AIFolio, как сделать согласованную копию и как восстановить данные из копии. Финальная проверка — команда [`aifolio storage verify`]({{< relref "/docs/reference/cli.md" >}}). Что и сколько хранит сервис — в разделе [Хранение и удаление]({{< relref "/docs/learn/retention.md" >}}).

## Хранилища AIFolio

| Что | Где лежит |
|---|---|
| Метаданные: пользователи, подключения, артефакты, сборки, сессии | SQLite-файл (`AIFOLIO_META_SQLITE_PATH`) или PostgreSQL (`AIFOLIO_META_POSTGRES_DSN`) |
| Тела: исходники документов и отрендеренные страницы | диск (`AIFOLIO_BLOB_DISK_DIR`), таблица `blobs` в PostgreSQL (`AIFOLIO_BLOB_DRIVER=postgres`) или S3-бакет (`AIFOLIO_BLOB_DRIVER=s3`) |
| Секреты | вне этих хранилищ: Kubernetes Secrets или Vault. Это `AIFOLIO_AUTH_SESSION_SECRET`, `AIFOLIO_TRANSFER_SECRET`, `AIFOLIO_LDAP_BIND_PASSWORD`, пароль администратора и секреты OIDC |

База и тела в копии должны быть из одного момента. Поэтому на время копии остановите запись. Как это сделать — в разделе «Остановить запись» ниже. Копия работающего сервиса получается несогласованной. После восстановления `storage verify` покажет расхождения. Пример: новая публикация попала в базу, а её тело — нет.

Секреты копируйте отдельно, тем же способом, что и остальные секреты инсталляции. При восстановлении сохраните значения секретов. Если вы измените `AIFOLIO_AUTH_SESSION_SECRET` или `AIFOLIO_TRANSFER_SECRET`, текущие сессии и capability-токены перестанут работать.

## Проверить целостность: `aifolio storage verify`

Команда `aifolio storage verify` только читает данные. Она не меняет данные, не удаляет их и не применяет миграции. Запускайте команду с теми же переменными `AIFOLIO_*`, что и сервис.

Команда проверяет:

- У каждой **опубликованной** ревизии есть тело: в строке метаданных или в blob-хранилище. Тело читается и совпадает с записанным размером.
- Каждое тело, на которое ссылаются метаданные, существует и имеет записанный размер. Это исходник и результат каждой сборки, включая закрытые ссылки и неудачные сборки.
- В blob-хранилище нет **лишних** объектов. На лишний объект не ссылается ни одна сборка. Пример: тело, которое не удалилось при чистке ревизий.

Вывод при отсутствии расхождений:

```text
storage verify
  artifacts: 2 (published 2, closed 0)
  published revisions checked: 2 (inline bodies 0)
  objects referenced: 2, objects in storage: 2
result: ok
```

При расхождении команда печатает списки `discrepancies` и `extra objects`. Итог — `result: mismatch`, код выхода **1**. Виды расхождений:

| Вид | Что значит |
|---|---|
| `missing` | Объект, на который ссылаются метаданные, отсутствует. Или у опубликованной ревизии нет тела. Или строка опубликованной сборки потеряна. |
| `size` | Записанный размер не совпадает с фактическим. Например, объект обрезан или заменён чужим. |
| `unreadable` | Объект есть в списке, но не читается. |
| `metadata` | Метаданные задают ненулевой размер тела, а тела нет ни в строке, ни в blob-хранилище. |
| `extra` | Объект лежит в хранилище, но на него не ссылается ни одна сборка. |

Лишний объект (`extra`) безопасно удалить: он никому не принадлежит. Расхождение `missing` — это потеря данных. Не удаляйте строку метаданных, чтобы скрыть потерю. Восстановите данные из копии. Команда `storage verify` ничего не исправляет.

Где запускать:

- **compose:** `docker compose -f deploy/compose.yaml run --rm api storage verify`
- **Kubernetes, режим `single`:** `kubectl -n aifolio exec deploy/aifolio -- /usr/local/bin/aifolio storage verify`
- **Kubernetes, режим `cluster`:** `kubectl -n aifolio exec deploy/aifolio-api -- /usr/local/bin/aifolio storage verify`

Бинарник в runtime-образе лежит вне `PATH`, поэтому в команде указан полный путь. Если `exec` недоступен, запустите одноразовый Job из того же образа. Job берёт `envFrom` из ConfigMap `aifolio-config` и Secret приложения. Аргументы Job: `args: ["storage", "verify"]`.

> [!NOTE]
> Команда не применяет миграции. На новой пустой базе сначала выполните `aifolio migrate`. В compose это делает сервис `migrate`. В Kubernetes это делает Job или init-контейнер миграции.

## Остановить запись

- В compose выполните `docker compose -f deploy/compose.yaml stop api worker`.
- В Kubernetes `single` выполните `kubectl -n aifolio scale deploy/aifolio --replicas=0`.
- В Kubernetes `cluster` выполните `kubectl -n aifolio scale deploy/aifolio-api deploy/aifolio-worker --replicas=0`.

После восстановления верните прежнее число реплик командой `scale`. В compose выполните `docker compose start api worker`. Дождитесь ответа 200 от `/healthz`.

## Сделать копию и восстановить

### SQLite + диск (режим `single` без внешней базы, разработка)

- **Копия.** Остановите сервис. Скопируйте файл базы `AIFOLIO_META_SQLITE_PATH` (по умолчанию `data/aifolio.db`) и каталог тел `AIFOLIO_BLOB_DISK_DIR` (по умолчанию `data/blobs`) одной командой: `tar czf aifolio-backup.tgz -C data aifolio.db blobs`. Если остановить сервис нельзя, выполните `sqlite3 aifolio.db ".backup backup.db"`. Команда учитывает WAL. Каталог тел скопируйте отдельно.
- **Восстановление.** Остановите сервис. Положите файл базы и каталог тел на место. Запустите сервис. Выполните `aifolio storage verify`.

### PostgreSQL + тела в PostgreSQL (`AIFOLIO_BLOB_DRIVER=postgres`)

- **Копия.** Выполните `pg_dump -Fc --clean --if-exists -d "$AIFOLIO_META_POSTGRES_DSN" -f aifolio.dump`. Тела лежат в таблице `blobs` и попадают в тот же дамп.
- **Восстановление.** Остановите запись. Выполните `pg_restore --clean --if-exists -d "$AIFOLIO_META_POSTGRES_DSN" aifolio.dump`. Запустите сервис. Выполните `aifolio storage verify`.

### PostgreSQL + S3 (режим `cluster`, `AIFOLIO_BLOB_DRIVER=s3`)

- **Копия.** Сделайте дамп базы: `pg_dump -Fc --clean --if-exists -d "$AIFOLIO_META_POSTGRES_DSN" -f aifolio.dump`. Синхронизируйте бакет: `aws s3 sync s3://<bucket> backup/s3/`. Вместо `aws` подойдут `mc mirror` или `rclone sync`.
- **Восстановление.** Остановите запись. Выполните `pg_restore --clean --if-exists …`. Верните объекты в бакет: `aws s3 sync backup/s3/ s3://<bucket>/`. Запустите сервис. Выполните `aifolio storage verify`.

## Проверка на compose-стенде

Сценарий ниже проверен на стенде `deploy/compose.yaml`. Стенд состоит из PostgreSQL 18, MinIO, API и worker с Quarto. Хост-порт API на стенде — `AIFOLIO_HTTP_PORT=18080` (по умолчанию 8080).

```bash
cd deploy
cp .env.example .env                    # сгенерировать AIFOLIO_AUTH_SESSION_SECRET и AIFOLIO_TRANSFER_SECRET
docker compose -f compose.yaml up -d --build
docker compose -f compose.yaml run --rm api user create --email me@example.com --name "Я"
docker compose -f compose.yaml run --rm api token create --email me@example.com --label runbook
# публикация через MCP (wait_seconds: 120) — сборка succeeded, reader отдаёт 200
docker compose -f compose.yaml run --rm api storage verify   # result: ok
```

Копия:

```bash
set -a; . ./.env; set +a
mkdir -p backup/pg backup/s3
docker compose -f compose.yaml exec -T postgres pg_dump -U aifolio --clean --if-exists aifolio > backup/pg/aifolio.sql
docker compose -f compose.yaml run --rm -v "$PWD/backup/s3:/backup" --entrypoint /bin/bash minio-init \
  -c "mc alias set local http://minio:9000 $S3_ACCESS_KEY $S3_SECRET_KEY >/dev/null && mc mirror --overwrite local/aifolio /backup"
```

Потеря данных и восстановление:

```bash
docker compose -f compose.yaml down -v          # база и бакет потеряны
docker compose -f compose.yaml up -d            # чистая база, пустой бакет
# health: 200, /d/<id>/ → 404, storage verify → artifacts: 0, result: ok
docker compose -f compose.yaml stop api worker
docker compose -f compose.yaml exec -T postgres psql -U aifolio -d aifolio -v ON_ERROR_STOP=1 -q < backup/pg/aifolio.sql
docker compose -f compose.yaml run --rm -v "$PWD/backup/s3:/backup" --entrypoint /bin/bash minio-init \
  -c "mc alias set local http://minio:9000 $S3_ACCESS_KEY $S3_SECRET_KEY >/dev/null && mc mirror --overwrite /backup local/aifolio"
docker compose -f compose.yaml start api worker
docker compose -f compose.yaml run --rm api storage verify
```

Ожидаемый результат после `down -v`: reader отвечает 404; `storage verify` показывает `artifacts: 0` и `result: ok`. Ожидаемый результат после восстановления: reader отвечает 200 и показывает заголовок документа. `storage verify` показывает `artifacts: 2 (published 2, closed 0)`, `objects referenced: 2, objects in storage: 2`, `result: ok`.

Особенности стенда:

- PostgreSQL 18 хранит данные в `/var/lib/postgresql`. Том `pgdata` смонтирован в этот каталог. Образ 18 и новее не принимает старый путь `/var/lib/postgresql/data`.
- MinIO из bitnami-образа работает под non-root. Том создаёт root. Поэтому в compose MinIO запущен с `user: "0:0"`.
- Worker использует renderer-образ. `ENTRYPOINT` этого образа — seccomp-обёртка `offline`. Обёртка запрещает сеть всему процессу. Воркеру нужны Postgres, S3 и API. Поэтому в compose воркер запускает бинарник напрямую: `entrypoint: /usr/local/bin/aifolio`. Quarto в воркере всё равно запускается через обёртку `offline` (`AIFOLIO_BUILD_WRAPPER`).

## Kubernetes

- **Режим `single` (домашняя установка, PVC на NFS).** Остановите под командой `kubectl -n aifolio scale deploy/aifolio --replicas=0`. Сделайте копию тома PVC. Или скопируйте каталог данных и SQLite-файл командой `kubectl cp`. Верните поды. Выполните `storage verify`.
- **Режим `cluster`.** Остановите `aifolio-api` и `aifolio-worker` командой `scale --replicas=0`. Восстановите базу и бакет. Верните поды. Выполните `storage verify` через `exec` или в Job.
- Этот runbook описывает ручную процедуру. Автоматизация копий в него не входит: CronJob, Velero, бэкап оператора Postgres, версионирование бакета.

Команды руководства проверены на чистом стенде: копия, потеря данных (`down -v`), восстановление и финальная проверка. Результаты — в [доказательствах]({{< relref "/docs/dev/docs.md#проверка-команд" >}}).
