package main

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/BeatleZhis/AIFolio/internal/docsref"
)

// cliCommands describes every subcommand of the binary; the test fails when a
// case in main's switch has no row, and when a row names no case.
var cliCommands = map[string][2]string{ // command → synopsis, description
	"serve":    {"serve [--worker]", "API, MCP-эндпоинт и дашборд. \u0060--worker\u0060 — ещё и воркер сборок в том же процессе (разработка, режим single чарта)."},
	"worker":   {"worker", "Воркер сборок: забирает очередь, рендерит, сдаёт результаты; в режиме cluster отдельный под. Отдаёт \u0060/metrics\u0060 на \u0060AIFOLIO_WORKER_LISTEN_ADDR\u0060."},
	"migrate":  {"migrate", "Применяет миграции базы и выходит; идемпотентна. В Kubernetes её запускает init-контейнер, в compose — сервис \u0060migrate\u0060."},
	"render":   {"render", "Точка входа Job'а рендера: читает \u0060$AIFOLIO_WORK/source.zip\u0060, пишет \u0060index.html\u0060. Людям не нужна."},
	"transfer": {"transfer fetch | transfer upload", "Точка входа контейнеров Job'а: скачать исходник, поднять результат. Людям не нужна."},
	"storage":  {"storage verify", "Только читает: сверяет метаданные с телами; код выхода 1 при расхождении. Не применяет миграции — на пустой базе сначала \u0060migrate\u0060. См. [руководство]({{< relref \"/docs/guides/backup.md\" >}})."},
	"user":     {"user create --email <email> [--name <name>] | user set-password --email <email> --password-stdin", "Аккаунты: создать пользователя; задать пароль встроенного входа (пароль — со стандартного ввода, не аргументом)."},
	"token":    {"token create --email <email> --label <name> [--ttl 2160h] | token list --email <email> | token revoke --email <email> --id <connection id>", "Личные токены агентов: значение показывается один раз, хранится хэш; \u0060--ttl\u0060 — срок действия."},
	"version":  {"version", "Версия бинарника."},
}

// cliCommandsEn is the English description of every command for cli.en.md. The
// usage text, the synopses and the command names are English already, so they
// are the same in both pages; the test keeps this table in step with the
// switch of main().
var cliCommandsEn = map[string]string{
	"serve":    "The API, the MCP endpoint and the dashboard. \u0060--worker\u0060 also runs the build worker in the same process (development, the single mode of the chart).",
	"worker":   "The build worker: it takes builds from the queue, renders them and delivers the results; in the cluster mode it is a separate pod. It serves \u0060/metrics\u0060 on \u0060AIFOLIO_WORKER_LISTEN_ADDR\u0060.",
	"migrate":  "Applies the database migrations and exits; it is idempotent. In Kubernetes the init container runs it; in compose the \u0060migrate\u0060 service runs it.",
	"render":   "The entrypoint of the render Job: it reads \u0060$AIFOLIO_WORK/source.zip\u0060 and writes \u0060index.html\u0060. People do not need it.",
	"transfer": "The entrypoint of the Job containers: download the source, upload the result. People do not need it.",
	"storage":  "Read-only: it compares the metadata with the bodies; the exit code is 1 when they differ. It does not apply migrations; run \u0060migrate\u0060 first on an empty database. See the [guide]({{< relref \"/docs/guides/backup.md\" >}}).",
	"user":     "Accounts: create a user; set the password of the built-in login (the password comes from standard input, not from an argument).",
	"token":    "Personal tokens of agents: the value is shown once and stored as a hash; \u0060--ttl\u0060 is the lifetime.",
	"version":  "The version of the binary.",
}

// cliTexts is the prose of one language of the CLI page.
type cliTexts struct {
	title, intro string
	lead         string // the paragraph before the usage text
	header       string
	examples     string // the "Examples" section, with the bash block
}

var cliRu = cliTexts{
	title:    "Команды CLI",
	intro:    "Подкоманды бинарника \u0060aifolio\u0060.",
	lead:     "Один бинарник — все команды; в Kubernetes подкоманду передают через \u0060args\u0060 (ENTRYPOINT образа — сам бинарник, в runtime-образе он лежит по пути \u0060/usr/local/bin/aifolio\u0060). Настройки — [переменные окружения]({{< relref \"/docs/reference/config.md\" >}}).\n\n",
	header:   "| Команда | Синтаксис | Что делает |\n|---|---|---|\n",
	examples: "\n## Примеры\n\n\u0060\u0060\u0060bash\n# пользователь и токен для агента\naifolio user create --email you@example.com --name \"Вы\"\naifolio token create --email you@example.com --label claude-code\n# проверить хранилище\naifolio storage verify\n\u0060\u0060\u0060\n",
}

var cliEn = cliTexts{
	title:    "CLI commands",
	intro:    "The subcommands of the \u0060aifolio\u0060 binary.",
	lead:     "One binary has all the commands. In Kubernetes pass the subcommand through \u0060args\u0060 (the ENTRYPOINT of the image is the binary itself; in the runtime image it is at \u0060/usr/local/bin/aifolio\u0060). The settings are [environment variables]({{< relref \"/docs/reference/config.md\" >}}).\n\n",
	header:   "| Command | Syntax | What it does |\n|---|---|---|\n",
	examples: "\n## Examples\n\n\u0060\u0060\u0060bash\n# a user and a token for an agent\naifolio user create --email you@example.com --name \"Your Name\"\naifolio token create --email you@example.com --label claude-code\n# verify the storage\naifolio storage verify\n\u0060\u0060\u0060\n",
}

// body renders the page from the texts of one language: the lead, the usage
// text of main(), the command table and the examples.
func (x cliTexts) body(order []string, desc map[string]string) string {
	var b strings.Builder
	b.WriteString(x.lead)
	b.WriteString("\u0060\u0060\u0060\n" + strings.TrimRight(usage, "\n") + "\n\u0060\u0060\u0060\n\n")
	b.WriteString(x.header)
	for _, c := range order {
		b.WriteString("| \u0060" + c + "\u0060 | \u0060" + strings.ReplaceAll(cliCommands[c][0], "|", "\\|") + "\u0060 | " + desc[c] + " |\n")
	}
	b.WriteString(x.examples)
	return b.String()
}

// TestReferenceCLI renders the CLI reference from the usage text and the
// switch of main(), twice: in Russian (cli.md) and in English (cli.en.md).
func TestReferenceCLI(t *testing.T) {
	fset := token.NewFileSet()
	f, err := goparser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		if len(sw.Body.List) < 5 {
			return true
		}
		for _, st := range sw.Body.List {
			cc := st.(*ast.CaseClause)
			for _, e := range cc.List {
				if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					v, _ := strconv.Unquote(lit.Value)
					if !strings.HasPrefix(v, "-") && strings.ContainsAny(v, " ") == false && strings.EqualFold(v, v) && v != "fetch" && v != "upload" && v != "create" && v != "list" && v != "revoke" {
						cases[v] = true
					}
				}
			}
		}
		return false
	})
	for c := range cases {
		if _, ok := cliCommands[c]; !ok {
			t.Errorf("command %q has no row in cliCommands", c)
		}
		if _, ok := cliCommandsEn[c]; !ok {
			t.Errorf("command %q has no row in cliCommandsEn", c)
		}
	}
	for c := range cliCommands {
		if !cases[c] {
			t.Errorf("cliCommands names %q, which main.go does not dispatch", c)
		}
	}
	for c := range cliCommandsEn {
		if !cases[c] {
			t.Errorf("cliCommandsEn names %q, which main.go does not dispatch", c)
		}
	}
	order := []string{"serve", "worker", "migrate", "render", "transfer", "storage", "user", "token", "version"}
	sort.SliceStable(order, func(i, j int) bool { return false })

	ru := map[string]string{}
	for c, row := range cliCommands {
		ru[c] = row[1]
	}
	docsref.Check(t, "TestReferenceCLI", "cli.md", docsref.Page(cliRu.title, 43, "TestReferenceCLI", cliRu.intro, cliRu.body(order, ru)))
	docsref.Check(t, "TestReferenceCLI", "cli.en.md", docsref.PageEn(cliEn.title, 43, "TestReferenceCLI", cliEn.intro, cliEn.body(order, cliCommandsEn)))
}
