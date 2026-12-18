package app

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/BeatleZhis/AIFolio/internal/docsref"
)

// prop is one property of a JSON schema as the reference shows it.
type prop struct {
	Type        json.RawMessage `json:"type"`
	Description string          `json:"description"`
	Properties  map[string]prop `json:"properties"`
	Items       any             `json:"items"`
}

// schema is the part of a JSON schema the reference shows.
type schema struct {
	Properties map[string]prop `json:"properties"`
	Required   []string        `json:"required"`
}

// TestReferenceMCP renders the MCP reference from the server's own tools/list
// and prompts/list: descriptions, arguments and result fields are exactly what
// an agent sees.
func TestReferenceMCP(t *testing.T) {
	h := newHarness(t)
	type tool struct {
		Name         string          `json:"name"`
		Description  string          `json:"description"`
		InputSchema  json.RawMessage `json:"inputSchema"`
		OutputSchema json.RawMessage `json:"outputSchema"`
	}
	type prompt struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Arguments   []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Required    bool   `json:"required"`
		} `json:"arguments"`
	}
	call := func(method string, out any) {
		status, _, body := h.do("POST", "/mcp", h.token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}, nil)
		if status != 200 {
			t.Fatalf("%s: %d %s", method, status, body)
		}
		var env struct {
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal([]byte(body), &env); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(env.Result, out); err != nil {
			t.Fatal(err)
		}
	}
	var tools struct{ Tools []tool }
	call("tools/list", &tools)
	var prompts struct{ Prompts []prompt }
	call("prompts/list", &prompts)
	if len(tools.Tools) < 6 || len(prompts.Prompts) < 2 {
		t.Fatalf("tools/list: %d tools, prompts/list: %d prompts", len(tools.Tools), len(prompts.Prompts))
	}

	var b strings.Builder
	b.WriteString("MCP-эндпоинт — `POST /mcp` (Streamable HTTP, stateless), аутентификация — `Authorization: Bearer <токен>`. Описания приведены дословно такими, какими их видит модель: они написаны на английском кодом сервера. Как это устроено — [Аккаунты и подключения]({{< relref \"/docs/learn/accounts.md\" >}}), как работать с ошибками — [Идемпотентность]({{< relref \"/docs/learn/idempotency.md\" >}}).\n")
	b.WriteString("\nИнструменты — те же действия, что и [HTTP API]({{< relref \"/docs/reference/http-api.md\" >}}); деструктивных среди них нет.\n\n")
	for _, tl := range tools.Tools {
		var in schema
		if err := json.Unmarshal(tl.InputSchema, &in); err != nil {
			t.Fatalf("%s input schema: %v", tl.Name, err)
		}
		fmtTitle(&b, "##", tl.Name)
		b.WriteString("\n" + strings.TrimSpace(tl.Description) + "\n\n")
		if len(in.Properties) > 0 {
			b.WriteString("| Аргумент | Тип | Обязателен | Описание |\n|---|---|---|---|\n")
			for _, name := range sortedKeys(in.Properties) {
				p := in.Properties[name]
				req := ""
				if contains(in.Required, name) {
					req = "да"
				}
				b.WriteString("| \u0060" + name + "\u0060 | " + typ(p) + " | " + req + " | " + oneLine(p.Description) + " |\n")
			}
			b.WriteString("\n")
		}
		if len(tl.OutputSchema) > 0 {
			var out schema
			if err := json.Unmarshal(tl.OutputSchema, &out); err == nil && len(out.Properties) > 0 {
				b.WriteString("Результат (\u0060structuredContent\u0060):\n\n| Поле | Смысл |\n|---|---|\n")
				for _, name := range sortedKeys(out.Properties) {
					b.WriteString("| \u0060" + name + "\u0060 | " + describe(out.Properties[name]) + " |\n")
				}
				b.WriteString("\n")
			}
		}
	}
	fmtTitle(&b, "##", "Промпты")
	b.WriteString("\n| Промпт | Аргументы | Описание |\n|---|---|---|\n")
	for _, p := range prompts.Prompts {
		var args []string
		for _, a := range p.Arguments {
			s := "\u0060" + a.Name + "\u0060"
			if a.Required {
				s += " (обязателен)"
			}
			args = append(args, s)
		}
		b.WriteString("| \u0060" + p.Name + "\u0060 | " + strings.Join(args, ", ") + " | " + oneLine(p.Description) + " |\n")
	}
	b.WriteString("\n## Ошибки\n\nОтказ приходит результатом инструмента с \u0060isError: true\u0060 и текстом \u0060<код>: <пояснение>\u0060, где код — один из: \u0060not_found\u0060, \u0060version_conflict\u0060, \u0060precondition_required\u0060, \u0060conflict\u0060, \u0060quota_exceeded\u0060, \u0060busy\u0060, \u0060invalid\u0060, \u0060forbidden\u0060, \u0060rate_limited\u0060. Что делает агент в каждом случае — [Идемпотентность и base_version]({{< relref \"/docs/learn/idempotency.md\" >}}).\n")

	docsref.Check(t, "TestReferenceMCP", "mcp.md", docsref.Page("Инструменты MCP", 41, "TestReferenceMCP", "Что умеет агент через MCP: инструменты, их аргументы и результаты, промпты.", b.String()))
}

// describe renders a result field: its text, and for an object its own fields.
func describe(p prop) string {
	desc := oneLine(p.Description)
	var sub []string
	for _, n := range sortedKeys(p.Properties) {
		sub = append(sub, field(p.Properties[n], n))
	}
	if items, ok := p.Items.(map[string]any); ok && len(sub) == 0 {
		if props, ok := items["properties"].(map[string]any); ok {
			names := make([]string, 0, len(props))
			for n := range props {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				m, _ := props[n].(map[string]any)
				sub = append(sub, field(prop{Description: descr(m)}, n))
			}
			if len(sub) > 0 {
				desc = strings.TrimSpace(desc + " Массив объектов с полями:")
			}
		}
	}
	if len(sub) > 0 {
		return strings.TrimSpace(desc + " " + strings.Join(sub, "; "))
	}
	return desc
}

func field(p prop, name string) string {
	if d := oneLine(p.Description); d != "" {
		return "\u0060" + name + "\u0060 — " + d
	}
	return "\u0060" + name + "\u0060"
}

func descr(m map[string]any) string {
	s, _ := m["description"].(string)
	return s
}

func fmtTitle(b *strings.Builder, level, text string) {
	b.WriteString(level + " " + text + "\n")
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func typ(p prop) string {
	if len(p.Type) == 0 {
		return "—"
	}
	var one string
	if err := json.Unmarshal(p.Type, &one); err == nil {
		return one
	}
	var many []string
	if err := json.Unmarshal(p.Type, &many); err == nil {
		return strings.Join(many, " | ")
	}
	return string(p.Type)
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.ReplaceAll(s, "|", "\\|")
}
