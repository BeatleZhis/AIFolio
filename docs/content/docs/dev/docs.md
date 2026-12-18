---
title: Редактировать документацию
weight: 52
---

Этот сайт — [Hugo](https://gohugo.io) с темой [hugo-book](https://github.com/alex-shpak/hugo-book) (подключена как модуль Go, закреплена в `docs/go.mod`). Исходники — Markdown в `docs/content/docs/`; публикуется из CI на GitHub Pages при изменении `main`, для pull request — собирается с проверкой ссылок.

## Как писать

- У каждого факта один дом: понятие — в [Основах]({{< relref "/docs/learn/_index.md" >}}), задача — в [Руководствах]({{< relref "/docs/guides/_index.md" >}}), команда или настройка — в [Справочнике]({{< relref "/docs/reference/_index.md" >}}). В другом месте ссылайтесь, с одной строкой пояснения при необходимости.
- Быстрый старт заканчивается проверенным результатом и ничего не объясняет.
- Ссылки между страницами — через `{{</* relref "/docs/…" */>}}`: Hugo проверяет цель при сборке.
- Русский — основной язык; имена инструментов, настроек, полей и команд не переводятся.

## Справочник генерируется

Страницы `reference/mcp.md`, `config.md`, `cli.md`, `chart.md` пишут тесты — из `tools/list` сервера, из `internal/config/config.go`, из `cmd/aifolio/main.go` и из `values.yaml`. После изменения источника:

```bash
AIFOLIO_DOCS_UPDATE=1 go test ./internal/app/ ./internal/config/ ./cmd/aifolio/ ./internal/docsref/ -run Reference
```

и закоммитьте страницы. Без флага те же тесты падают, если страница отличается от кода, — поэтому CI ловит забытый генератор. Смысл настроек (`config.md`) лежит в таблице описаний в `internal/config/docs_test.go`: тест требует строку на каждую настройку и отказывает лишней.

## Собрать локально

Hugo — официальная образ-сборка в Docker, чтобы версия совпадала с CI:

```bash
docker run --rm -e HOME=/tmp -e GOCACHE=/tmp/gocache -e GOPATH=/tmp/gopath \
  -v "$PWD/docs:/src" ghcr.io/gohugoio/hugo:v0.172.3 --source /src --destination /src/public
```

Проверка ссылок — `htmltest` по собранному сайту (`public/`): внутренние ссылки и якоря, отсутствующие — ошибка сборки.

## CI

`.github/workflows/docs.yml`: на каждый pull request — генераторы (сверка), `hugo`, `htmltest`; на push в `main` — то же и публикация на GitHub Pages (`actions/deploy-pages`).

## Проверка команд {#проверка-команд}

Команды быстрых стартов прогнаны на чистом окружении 18 декабря 2026 (релиз 0.1.30); здесь записано, что именно и с каким результатом.

**[Агент через MCP]({{< relref "/docs/quickstart/agent-mcp.md" >}})** — чистый локальный экземпляр 0.1.30 в Docker, токен выпущен командой из страницы. Shell-вкладка: `whoami` через `mcp()`-функцию ответил `{"email": …, "kind": "agent", "via": "pat"}`; `publish_artifact` с `wait_seconds: 60` из файла `report.md` — `status: succeeded`, `artifact.url` получен; `GET artifact.url` без токена — **200**.

**[Compose]({{< relref "/docs/quickstart/compose.md" >}})** — `git clone` во временную папку, `.env` из примера с двумя случайными секретами; на машине заняты 8080 и 3000, поэтому `AIFOLIO_HTTP_PORT=18080`, `AIFOLIO_GRAFANA_PORT=3001`, `AIFOLIO_PROMETHEUS_PORT=9091` (как советует страница), затем команды страницы дословно: `up -d --build` собрал и поднял стек; `healthz` — `{"status":"ok"}`, `/login` — **200**, `storage verify` — `artifacts: 1 … result: ok`; `user create` и `token create` отработали; `/metrics` API — 21 строка `aifolio_*`, воркера — 19, Grafana — 200.

**[Helm single]({{< relref "/docs/quickstart/helm-single.md" >}})** — `values.yaml` страницы дословно: `helm template` выходит с кодом 0, 8 ресурсов (Deployment с `serve --worker`, PVC, два HTTPRoute, ConfigMap, Secret), образ `aifolio-renderer:0.1.30`, SQLite на `/data/aifolio.db`; чарт проходит `validate-schemas.sh` (64 набора ресурсов, 0 неверных). Тот же чарт в том же режиме работает на домашней установке `artifacts.beatlezhis.ru`.

**[Helm cluster]({{< relref "/docs/quickstart/helm-cluster.md" >}})** — `values.yaml` страницы дословно: `helm template` выходит с кодом 0 — Deployment API и воркера, Role, PodDisruptionBudget, три NetworkPolicy, два Service, два HTTPRoute; `AIFOLIO_BUILD_EXECUTOR: "k8sjob"`, порт метрик `9090` у воркера; схема cluster проверена `validate-schemas.sh`. Живая установка в кластере с настоящими Job'ами — отдельная задача ([ROADMAP](https://github.com/BeatleZhis/AIFolio/blob/main/ROADMAP.md)).

{{< hint warning >}}
Если вы прогнали быстрый старт и что-то не совпало — [задача](https://github.com/BeatleZhis/AIFolio/issues/new) с выводом команды; поправим страницу.
{{< /hint >}}
