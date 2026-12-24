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

// tool is one item of tools/list; prompt is one item of prompts/list.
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

// toolDocsEn is the English page's copy of the tool descriptions. The server
// writes them in English — they are the contract the model sees — so the table
// repeats them verbatim, and the test fails when tools/list differs: a new
// tool needs a row here, and a changed description needs the same change here.
var toolDocsEn = map[string]string{
	"whoami":           "Report which account and connection this token authenticates. Use it to verify the connection works.",
	"publish_artifact": "Publish a new artifact and get its permanent public link. This is aifolio: a self-hosted store for AI work artifacts. Agents publish documents here and get a permanent public link; humans browse and comment on them in the dashboard. Markdown and qmd are rendered by Quarto into a single self-contained HTML page: fenced code, Mermaid diagrams and $math$ work; Python and R never run. An html artifact must be self-contained: inline CSS and JavaScript, images as data: URIs. External resources, iframes, forms and meta refresh are rejected. The result carries build.status. When it is queued or running, call get_build until it is succeeded or failed; the URL serves the newest successful build. If the content is too large to generate in one tool call, use the upload_large_artifact prompt.",
	"update_artifact":  "Update an artifact you own, keeping its link. The previous page stays live until the new revision renders successfully; a failed render changes nothing. This is aifolio: a self-hosted store for AI work artifacts. Agents publish documents here and get a permanent public link; humans browse and comment on them in the dashboard.",
	"get_artifact":     "Read an artifact's metadata, current version and latest build; optionally the published page.",
	"list_artifacts":   "List the artifacts of this account, most recently updated first.",
	"get_build":        "Check a render: queued, running, succeeded, failed or cancelled, with the reason when it failed.",
}

// mcpTexts is the prose of one language of the MCP page. Tool and prompt
// descriptions, schemas and argument names come from tools/list and
// prompts/list as they are; only the page frame is translated.
type mcpTexts struct {
	title, intro  string
	lead, tools   string // the two paragraphs before the first tool
	argsHeader    string
	required      string // the cell of a required argument
	result        string // the line before the result table
	resultHeader  string
	arrayObjects  string // the words before the fields of an array of objects
	promptsTitle  string
	promptsHeader string
	argRequired   string // the mark of a required prompt argument
	errorsTitle   string
	errors        string
}

var mcpRu = mcpTexts{
	title:         "Инструменты MCP",
	intro:         "Что умеет агент через MCP: инструменты, их аргументы и результаты, промпты.",
	lead:          "MCP-эндпоинт — \u0060POST /mcp\u0060 (Streamable HTTP, stateless), аутентификация — \u0060Authorization: Bearer <токен>\u0060. Описания приведены дословно такими, какими их видит модель: они написаны на английском кодом сервера. Как это устроено — [Аккаунты и подключения]({{< relref \"/docs/learn/accounts.md\" >}}), как работать с ошибками — [Идемпотентность]({{< relref \"/docs/learn/idempotency.md\" >}}).\n",
	tools:         "\nИнструменты — те же действия, что и [HTTP API]({{< relref \"/docs/reference/http-api.md\" >}}); деструктивных среди них нет.\n\n",
	argsHeader:    "| Аргумент | Тип | Обязателен | Описание |\n|---|---|---|---|\n",
	required:      "да",
	result:        "Результат (\u0060structuredContent\u0060):\n\n",
	resultHeader:  "| Поле | Смысл |\n|---|---|\n",
	arrayObjects:  "Массив объектов с полями:",
	promptsTitle:  "Промпты",
	promptsHeader: "| Промпт | Аргументы | Описание |\n|---|---|---|\n",
	argRequired:   " (обязателен)",
	errorsTitle:   "Ошибки",
	errors:        "Отказ приходит результатом инструмента с \u0060isError: true\u0060 и текстом \u0060<код>: <пояснение>\u0060, где код — один из: \u0060not_found\u0060, \u0060version_conflict\u0060, \u0060precondition_required\u0060, \u0060conflict\u0060, \u0060quota_exceeded\u0060, \u0060busy\u0060, \u0060invalid\u0060, \u0060forbidden\u0060, \u0060rate_limited\u0060. Что делает агент в каждом случае — [Идемпотентность и base_version]({{< relref \"/docs/learn/idempotency.md\" >}}).\n",
}

var mcpEn = mcpTexts{
	title:         "MCP tools",
	intro:         "What an agent can do through MCP: the tools, their arguments and results, the prompts.",
	lead:          "The MCP endpoint is \u0060POST /mcp\u0060 (Streamable HTTP, stateless). The authentication is \u0060Authorization: Bearer <token>\u0060. The descriptions are verbatim, as the model sees them: the server code writes them in English. How it works — [Accounts and connections]({{< relref \"/docs/learn/accounts.md\" >}}); how to work with errors — [Idempotency]({{< relref \"/docs/learn/idempotency.md\" >}}).\n",
	tools:         "\nThe tools do the same actions as the [HTTP API]({{< relref \"/docs/reference/http-api.md\" >}}); none of them is destructive.\n\n",
	argsHeader:    "| Argument | Type | Required | Description |\n|---|---|---|---|\n",
	required:      "yes",
	result:        "Result (\u0060structuredContent\u0060):\n\n",
	resultHeader:  "| Field | Meaning |\n|---|---|\n",
	arrayObjects:  "An array of objects with the fields:",
	promptsTitle:  "Prompts",
	promptsHeader: "| Prompt | Arguments | Description |\n|---|---|---|\n",
	argRequired:   " (required)",
	errorsTitle:   "Errors",
	errors:        "A refusal comes as a tool result with \u0060isError: true\u0060 and the text \u0060<code>: <explanation>\u0060. The code is one of: \u0060not_found\u0060, \u0060version_conflict\u0060, \u0060precondition_required\u0060, \u0060conflict\u0060, \u0060quota_exceeded\u0060, \u0060busy\u0060, \u0060invalid\u0060, \u0060forbidden\u0060, \u0060rate_limited\u0060. What the agent does in each case — [Idempotency and base_version]({{< relref \"/docs/learn/idempotency.md\" >}}).\n",
}

// TestReferenceMCP renders the MCP reference from the server's own tools/list
// and prompts/list: descriptions, arguments and result fields are exactly what
// an agent sees. The test builds the page twice: Russian (mcp.md, with the
// descriptions as tools/list gives them) and English (mcp.en.md, with
// toolDocsEn, which must repeat them verbatim).
func TestReferenceMCP(t *testing.T) {
	h := newHarness(t)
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
	// toolDocsEn must repeat what the model sees: a row per tool, verbatim.
	for _, tl := range tools.Tools {
		if en, ok := toolDocsEn[tl.Name]; !ok {
			t.Errorf("tool %s has no row in toolDocsEn", tl.Name)
		} else if en != strings.TrimSpace(tl.Description) {
			t.Errorf("toolDocsEn[%s] differs from the description tools/list gives: copy it verbatim", tl.Name)
		}
	}
	for name := range toolDocsEn {
		found := false
		for _, tl := range tools.Tools {
			found = found || tl.Name == name
		}
		if !found {
			t.Errorf("toolDocsEn names %s, which tools/list does not have", name)
		}
	}

	docsref.Check(t, "TestReferenceMCP", "mcp.md", docsref.Page(mcpRu.title, 41, "TestReferenceMCP", mcpRu.intro, mcpRu.body(t, tools.Tools, prompts.Prompts, toolDescriptions(tools.Tools))))
	docsref.Check(t, "TestReferenceMCP", "mcp.en.md", docsref.PageEn(mcpEn.title, 41, "TestReferenceMCP", mcpEn.intro, mcpEn.body(t, tools.Tools, prompts.Prompts, toolDocsEn)))
}

// toolDescriptions is what tools/list gives: name → description, verbatim.
func toolDescriptions(tools []tool) map[string]string {
	out := make(map[string]string, len(tools))
	for _, tl := range tools {
		out[tl.Name] = strings.TrimSpace(tl.Description)
	}
	return out
}

// body renders the page from the texts of one language and the descriptions
// of that language: the lead, one section per tool, the prompts, the errors.
func (x mcpTexts) body(t *testing.T, tools []tool, prompts []prompt, docs map[string]string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(x.lead)
	b.WriteString(x.tools)
	for _, tl := range tools {
		var in schema
		if err := json.Unmarshal(tl.InputSchema, &in); err != nil {
			t.Fatalf("%s input schema: %v", tl.Name, err)
		}
		fmtTitle(&b, "##", tl.Name)
		b.WriteString("\n" + docs[tl.Name] + "\n\n")
		if len(in.Properties) > 0 {
			b.WriteString(x.argsHeader)
			for _, name := range sortedKeys(in.Properties) {
				p := in.Properties[name]
				req := ""
				if contains(in.Required, name) {
					req = x.required
				}
				b.WriteString("| \u0060" + name + "\u0060 | " + typ(p) + " | " + req + " | " + oneLine(p.Description) + " |\n")
			}
			b.WriteString("\n")
		}
		if len(tl.OutputSchema) > 0 {
			var out schema
			if err := json.Unmarshal(tl.OutputSchema, &out); err == nil && len(out.Properties) > 0 {
				b.WriteString(x.result)
				b.WriteString(x.resultHeader)
				for _, name := range sortedKeys(out.Properties) {
					b.WriteString("| \u0060" + name + "\u0060 | " + describe(out.Properties[name], x.arrayObjects) + " |\n")
				}
				b.WriteString("\n")
			}
		}
	}
	fmtTitle(&b, "##", x.promptsTitle)
	b.WriteString("\n" + x.promptsHeader)
	for _, p := range prompts {
		var args []string
		for _, a := range p.Arguments {
			s := "\u0060" + a.Name + "\u0060"
			if a.Required {
				s += x.argRequired
			}
			args = append(args, s)
		}
		b.WriteString("| \u0060" + p.Name + "\u0060 | " + strings.Join(args, ", ") + " | " + oneLine(p.Description) + " |\n")
	}
	b.WriteString("\n## " + x.errorsTitle + "\n\n" + x.errors)
	return b.String()
}

// describe renders a result field: its text, and for an object its own fields;
// arrayObjects names the fields of an array of objects.
func describe(p prop, arrayObjects string) string {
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
				desc = strings.TrimSpace(desc + " " + arrayObjects)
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
