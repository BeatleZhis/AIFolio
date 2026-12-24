---
title: Edit the documentation
weight: 52
---

This site is built with [Hugo](https://gohugo.io) and the theme [hugo-book](https://github.com/alex-shpak/hugo-book). The theme is connected as a Go module and pinned in `docs/go.mod`. The sources are Markdown in `docs/content/docs/`. When `main` changes, CI publishes the site on GitHub Pages. For a pull request, CI builds the site and checks the links.

## How to write

- Each fact has one home. A concept is described in [Basics]({{< relref "/docs/learn/_index.md" >}}), a task in the [Guides]({{< relref "/docs/guides/_index.md" >}}), and a command or a setting in the [Reference]({{< relref "/docs/reference/_index.md" >}}). In another place, do not repeat, but link — if necessary, with one line of explanation.
- A quick start ends with a verified result. It explains nothing.
- Make links between pages through `{{</* relref "/docs/…" */>}}`: Hugo checks the target at the build.
- Russian is the main language. Each page has an English translation `<name>.en.md` next to it. The names of tools, settings, fields and commands are not translated.

### Style by ASD-STE100

The English pages are written to Simplified Technical English (ASD-STE100). The Russian pages follow its soft adaptation: the hard rules are about structure and terms, and the soft rules are about length and connectives. The checklist is the same for both languages. The checklist before a commit:

1. One sentence is one thought. The guideline for length is up to 25 words; a longer sentence only without parentheses and without nested clauses.
2. One step is one action. The condition comes before the action: "If X, do Y".
3. Procedures are in the imperative ("Install", "Check"). Descriptions are in the present tense. The passive voice is permitted when the actor is not important.
4. One term has one meaning, without synonyms. The terms and the words to avoid are in `GLOSSARY.md` of the repository.
5. Prefer a verb to a chain of verbal nouns: "install", not "perform the installation process".
6. Use a pronoun only when it is unambiguous. Otherwise, repeat the term.
7. "And/or", "etc." and a slash between alternatives are prohibited. Parentheses are for short explanations (a code name, a value), not for conditions and warnings.
8. A numbered list is only a sequence of steps; bullets are a list without order. The items of one list start in the same way.
9. A procedure heading is a verb and an object ("Verify the connection"); a concept heading is a term ("Build").
10. A warning stands before the step it relates to, and contains a condition and an action — one block `> [!WARNING]`.
11. Dashes, semicolons and connectives ("therefore", "for example", "however") are permitted — one connective per sentence, and one introductory word per sentence.
12. Write numbers as digits; put names, versions, commands and keys in code.

## The reference is generated

The tests write the pages `reference/mcp.md`, `config.md`, `cli.md`, `chart.md`. The sources are the `tools/list` of the server, `internal/config/config.go`, `cmd/aifolio/main.go` and `values.yaml`. After a change in the source, run:

```bash
AIFOLIO_DOCS_UPDATE=1 go test ./internal/app/ ./internal/config/ ./cmd/aifolio/ ./internal/docsref/ -run Reference
```

Then commit the pages. Without the flag, the same tests fail if the page is different from the code — this is how CI catches a forgotten generator. The meaning of each setting (`config.md`) is in the descriptions table in `internal/config/docs_test.go`. The test requires a row for each setting and rejects an extra one.

## Build the site locally

Build the site with the official Hugo image in Docker — this keeps the version the same as in CI:

```bash
docker run --rm -e HOME=/tmp -e GOCACHE=/tmp/gocache -e GOPATH=/tmp/gopath \
  -v "$PWD/docs:/src" ghcr.io/gohugoio/hugo:v0.172.3 --source /src --destination /src/public
```

`htmltest` checks the links on the built site (`public/`). A missing internal link or anchor is a build error.

## CI

The workflow `.github/workflows/docs.yml` runs the generators (a comparison), `hugo` and `htmltest` for each pull request. On a push to `main`, it does the same and publishes the site on GitHub Pages (`actions/deploy-pages`).

## Verify the commands {#проверка-команд}

The quick start commands are verified on a clean environment on 18 December 2026 (releases 0.1.30 and 0.1.31). Below is what exactly was started and with what result.

**[Run in Docker with one command]({{< relref "/docs/quickstart/docker.md" >}})** — image `aifolio-renderer:0.1.31` (849 MB), Docker 29.8. The container started in 4 s; `healthz` — `{"status":"ok"}`. The login `admin@example.com` returned 303 to the dashboard. The token was issued by the `docker exec` command from the page. The call `publish_artifact` with `wait_seconds: 90` through the shell recipe returned `status: succeeded` in 3 s. The request `GET artifact.url` without a token — **200**, H1 "Quarterly results"; the row is visible in the dashboard.

**[Compose, password login]** — 23 December 2026, image 0.1.32 (`AIFOLIO_VERSION=latest`): `up -d --build` built the stand in 77 s; with `AIFOLIO_AUTH_LOGIN_PROVIDERS=password` in `.env`, the login page shows the password form; `user set-password --password-stdin` through `run --rm -T api`; the login returned 303 to the dashboard, `/dashboard` and `/dashboard/audit` — **200**.

**[Run in Docker with one command, named volume]** — 23 December 2026, image built from `main` after #70 (the same Dockerfile as in 0.1.33). The page command with `-v aifolio-data:/data`: the first start in 2 s, the login 303, `publish_artifact` — `succeeded`, the reader 200. After `docker stop` and a repeated start with the same command, the artifact is read without a token (200, the title is in place), the login works, and "Audit" has 3 entries.

**[Agent through MCP]({{< relref "/docs/quickstart/agent-mcp.md" >}})** — a clean local instance 0.1.30 in Docker; the token was issued by the command from the page. In the shell tab, the function `mcp()` called `whoami` and got `{"email": …, "kind": "agent", "via": "pat"}`. The call `publish_artifact` with `wait_seconds: 60` from the file `report.md` returned `status: succeeded` and `artifact.url`. The request `GET artifact.url` without a token — **200**.

**[Compose]({{< relref "/docs/quickstart/compose.md" >}})** — the repository was cloned by the `git clone` command to a temporary folder, and `.env` was copied from the example with two random secrets. On the machine, ports 8080 and 3000 are busy, so `AIFOLIO_HTTP_PORT=18080`, `AIFOLIO_GRAFANA_PORT=3001` and `AIFOLIO_PROMETHEUS_PORT=9091` are set — as the page advises. Then the page commands were executed verbatim. The command `up -d --build` built and started the stack. The `healthz` answer — `{"status":"ok"}`, the `/login` answer — **200**. The result of `storage verify` — `artifacts: 1 … result: ok`. The commands `user create` and `token create` worked. In the API `/metrics` — 21 lines of `aifolio_*`, in the worker — 19, and Grafana answered 200.

**[Helm single]({{< relref "/docs/quickstart/helm-single.md" >}})** — the `values.yaml` file of the page was taken verbatim. The command `helm template` exits with code 0 and gives 8 resources: a Deployment with `serve --worker`, a PVC, two HTTPRoutes, two ConfigMaps (the configuration and the dashboard), a NetworkPolicy and a Service. The image — `aifolio-renderer:0.1.30`, and SQLite is on `/data/aifolio.db`. The chart passes `validate-schemas.sh` — 64 resource sets, 0 invalid. The same chart in the same mode operates on the home installation `artifacts.beatlezhis.ru`.

**[Helm cluster]({{< relref "/docs/quickstart/helm-cluster.md" >}})** — the `values.yaml` file of the page was taken verbatim. The command `helm template` exits with code 0 and gives the API and worker Deployments, a Role, a PodDisruptionBudget, three NetworkPolicies, two Services and two HTTPRoutes. In the render — `AIFOLIO_BUILD_EXECUTOR: "k8sjob"` and the metrics port `9090` on the worker. The `cluster` mode render is verified by `validate-schemas.sh`. A live installation in a cluster with real Jobs is a separate task ([ROADMAP](https://github.com/BeatleZhis/AIFolio/blob/main/ROADMAP.md)).

> [!WARNING]
> If you went through a quick start and something did not match, create an [issue](https://github.com/BeatleZhis/AIFolio/issues/new) with the output of the command — we will correct the page.
