---
title: Резервная копия и проверка целостности
weight: 36
---

Runbook администратора: что хранит AIFolio, как снять согласованную копию, как
восстановиться из копии базы и блобов и как убедиться, что всё на месте.
Финальная проверка — команда [`aifolio storage verify`]({{< relref "/docs/reference/cli.md" >}}). Что и сколько хранит сервис — [Хранение и удаление]({{< relref "/docs/learn/retention.md" >}}).

## Что хранит AIFolio

| Что | Где лежит |
|---|---|
| Метаданные: пользователи, подключения, артефакты, сборки, сессии | SQLite-файл (`AIFOLIO_META_SQLITE_PATH`) или PostgreSQL (`AIFOLIO_META_POSTGRES_DSN`) |
| Тела: исходники документов и отрендеренные страницы | диск (`AIFOLIO_BLOB_DISK_DIR`), таблица `blobs` в PostgreSQL (`AIFOLIO_BLOB_DRIVER=postgres`) или S3-бакет (`AIFOLIO_BLOB_DRIVER=s3`) |
| Секреты | вне этих хранилищ: Kubernetes Secrets / Vault — `AIFOLIO_AUTH_SESSION_SECRET`, `AIFOLIO_TRANSFER_SECRET`, `AIFOLIO_LDAP_BIND_PASSWORD`, пароль администратора, секреты OIDC |

Копия должна быть согласованной: база и тела — из одного момента. Поэтому на
время копии запись останавливают (см. «Остановить запись» ниже). Если копировать
на ходу, `storage verify` после восстановления может показать расхождения:
новые публикации успели попасть в базу, а тела — нет (или наоборот).

Секреты копируются отдельно и тем же способом, что и остальные секреты
инсталляции. При восстановлении сохраняйте их значения: смена
`AIFOLIO_AUTH_SESSION_SECRET` и `AIFOLIO_TRANSFER_SECRET` ломает текущие сессии
и capability-токены.

## Проверка целостности: `aifolio storage verify`

Команда только читает: ничего не меняет, не удаляет и не применяет миграции.
Запускается с тем же окружением `AIFOLIO_*`, что и сервис (в compose — внутри
контейнера `api`, в Kubernetes — там, где доступны ConfigMap и Secret
приложения).

Что проверяется:

- у каждой **опубликованной** ревизии есть тело — в строке метаданных или в
  blob-хранилище — оно читается и совпадает с записанным размером;
- каждое тело, на которое ссылаются метаданные (исходник и результат каждой
  сборки, включая закрытые ссылки и неудачные сборки), существует и имеет
  записанный размер;
- в blob-хранилище нет **лишних** объектов, на которые не ссылается ни одна
  сборка (например, тело, чьё удаление при чистке ревизий не прошло).

Вывод:

```text
storage verify
  artifacts: 2 (published 2, closed 0)
  published revisions checked: 2 (inline bodies 0)
  objects referenced: 2, objects in storage: 2
result: ok
```

При расхождении печатаются списки `discrepancies` и `extra objects`, итог —
`result: mismatch`, код выхода **1**. Виды расхождений:

| Вид | Что значит |
|---|---|
| `missing` | объект, на который ссылаются метаданные, отсутствует; или у опубликованной ревизии нет тела; или строка опубликованной сборки потеряна |
| `size` | размер записанный и фактический не совпадают (обрезанный или чужой объект) |
| `unreadable` | объект есть в списке, но не читается |
| `metadata` | метаданные заявляют тело ненулевого размера, а его нет ни в строке, ни в blob-хранилище |
| `extra` | объект в хранилище, на который не ссылается ни одна сборка |

Лишний объект безопасно удалить (он никому не принадлежит). `missing` нельзя
«починить» удалением строки: это потеря данных, поднимайте копию. `storage
verify` сам ничего не чинит.

Где запускать:

- **compose:** `docker compose -f deploy/compose.yaml run --rm api storage verify`
- **Kubernetes, один под / API:** `kubectl -n aifolio exec deploy/aifolio -- /usr/local/bin/aifolio storage verify`
  (в cluster-режиме — `deploy/aifolio-api`; бинарник в runtime-образе лежит вне `PATH`).
  Если `exec` недоступен, поднимите одноразовый Job из того же образа с
  `envFrom` из ConfigMap `aifolio-config` и нужного Secret и `args: ["storage", "verify"]`.

Команда не применяет миграции: на только что созданной пустой базе сначала
выполните `aifolio migrate` (это делает `migrate`-сервис compose и Job/init в
Kubernetes).

## Остановить запись

- **compose:** `docker compose -f deploy/compose.yaml stop api worker`
- **Kubernetes, single:** `kubectl -n aifolio scale deploy/aifolio --replicas=0`
- **Kubernetes, cluster:** `kubectl -n aifolio scale deploy/aifolio-api deploy/aifolio-worker --replicas=0`

После восстановления — вернуть `--replicas` (или `docker compose start api worker`)
и дождаться `/healthz`.

## Копия и восстановление по пресетам хранения

### SQLite + диск (`single` без внешней базы, разработка)

- **копия:** остановить под/процесс, затем скопировать файл базы
  (`AIFOLIO_META_SQLITE_PATH`, по умолчанию `data/aifolio.db`) и каталог тел
  (`AIFOLIO_BLOB_DISK_DIR`, по умолчанию `data/blobs`):
  `tar czf aifolio-backup.tgz -C data aifolio.db blobs`.
  Если остановить нельзя — `sqlite3 aifolio.db ".backup backup.db"` (WAL
  учитывается) и копия каталога тел.
- **восстановление:** остановить сервис, разложить базу и каталог тел на место,
  запустить, `aifolio storage verify`.

### PostgreSQL + тела в PostgreSQL (`BLOB_DRIVER=postgres`)

- **копия:** `pg_dump -Fc --clean --if-exists -d "$AIFOLIO_META_POSTGRES_DSN" -f aifolio.dump`
  (тела лежат в таблице `blobs` и попадают в тот же дамп).
- **восстановление:** остановить запись, `pg_restore --clean --if-exists -d "$AIFOLIO_META_POSTGRES_DSN" aifolio.dump`,
  запустить, `aifolio storage verify`.

### PostgreSQL + S3 (`cluster`, `BLOB_DRIVER=s3`)

- **копия:** дамп базы `pg_dump -Fc --clean --if-exists -d "$AIFOLIO_META_POSTGRES_DSN" -f aifolio.dump`
  и синхронизация бакета: `aws s3 sync s3://<bucket> backup/s3/` (или
  `mc mirror`, `rclone sync`).
- **восстановление:** остановить запись, `pg_restore --clean --if-exists …`,
  вернуть объекты в бакет (`aws s3 sync backup/s3/ s3://<bucket>/`), запустить,
  `aifolio storage verify`.

## Доказательство: сценарий на compose-стенде

Стенд: `deploy/compose.yaml` — PostgreSQL 18, MinIO, API, worker с Quarto;
хост-порт API `AIFOLIO_HTTP_PORT=18080` (по умолчанию 8080).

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

Потеря и восстановление:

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

Наблюдаемый результат: после `down -v` — `reader 404`, `storage verify` —
`artifacts: 0 … result: ok`; после восстановления — `reader 200` с заголовком
документа, `storage verify` — `artifacts: 2 (published 2, closed 0)`, `objects
referenced: 2, objects in storage: 2`, `result: ok`.

Примечания к стенду:

- PostgreSQL 18 хранит данные в `/var/lib/postgresql` — том `pgdata` монтируется
  туда (старый путь `/var/lib/postgresql/data` образ 18+ не принимает);
- MinIO из bitnami-образа работает под non-root, а том создаётся root-owned,
  поэтому в compose он запущен с `user: "0:0"`;
- worker использует renderer-образ, чей `ENTRYPOINT` — seccomp-обёртка
  `offline`: она режет сеть всему процессу, а воркеру нужны Postgres, S3 и API.
  В compose воркер стартует бинарник напрямую (`entrypoint: /usr/local/bin/aifolio`),
  Quarto при этом всё равно идёт через `BUILD_WRAPPER=offline`.

## Kubernetes: заметки

- **single (домашняя установка):** PVC на NFS; остановите под
  (`scale deploy/aifolio --replicas=0`), снимите копию тома (или
  `kubectl cp` каталога данных) и SQLite-файла; верните поды, выполните verify.
- **cluster:** `aifolio-api` и `aifolio-worker`; на время восстановления
  масштабируйте оба в 0, восстановите базу и бакет, верните поды, выполните
  verify в Job/exec.
- Автоматизация копий (CronJob, Velero, бэкап оператора Postgres, версионирование
  бакета) в этот runbook не входит — он описывает ручную процедуру и проверку.

Команды этого руководства пройдены на чистом стенде: копия, потеря (`down -v`), восстановление, финальная проверка — [доказательства]({{< relref "/docs/dev/docs.md#проверка-команд" >}}).
