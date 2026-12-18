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

// TestReferenceCLI renders the CLI reference from the usage text and the
// switch of main().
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
	}
	for c := range cliCommands {
		if !cases[c] {
			t.Errorf("cliCommands names %q, which main.go does not dispatch", c)
		}
	}
	order := []string{"serve", "worker", "migrate", "render", "transfer", "storage", "user", "token", "version"}
	sort.SliceStable(order, func(i, j int) bool { return false })

	var b strings.Builder
	b.WriteString("Один бинарник — все команды; в Kubernetes подкоманду передают через \u0060args\u0060 (ENTRYPOINT образа — сам бинарник, в runtime-образе он лежит по пути \u0060/usr/local/bin/aifolio\u0060). Настройки — [переменные окружения]({{< relref \"/docs/reference/config.md\" >}}).\n\n")
	b.WriteString("\u0060\u0060\u0060\n" + strings.TrimRight(usage, "\n") + "\n\u0060\u0060\u0060\n\n")
	b.WriteString("| Команда | Синтаксис | Что делает |\n|---|---|---|\n")
	for _, c := range order {
		row := cliCommands[c]
		b.WriteString("| \u0060" + c + "\u0060 | \u0060" + strings.ReplaceAll(row[0], "|", "\\|") + "\u0060 | " + row[1] + " |\n")
	}
	b.WriteString("\n## Примеры\n\n\u0060\u0060\u0060bash\n# пользователь и токен для агента\naifolio user create --email you@example.com --name \"Вы\"\naifolio token create --email you@example.com --label claude-code\n# проверить хранилище\naifolio storage verify\n\u0060\u0060\u0060\n")

	docsref.Check(t, "TestReferenceCLI", "cli.md", docsref.Page("Команды CLI", 43, "TestReferenceCLI", "Подкоманды бинарника \u0060aifolio\u0060.", b.String()))
}
