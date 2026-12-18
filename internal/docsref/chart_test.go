package docsref

import (
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestReferenceChart renders the chart reference from values.yaml: every key
// with its default and the comment that documents it, grouped by top-level
// key — the file is the source, so the page cannot drift from it.
func TestReferenceChart(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/helm/aifolio-chart/values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		t.Fatal("values.yaml is not a mapping")
	}
	var b strings.Builder
	b.WriteString("Значения Helm-чарта \u0060aifolio-chart\u0060 (\u0060deploy/helm/aifolio-chart/values.yaml\u0060): ключ, значение по умолчанию и комментарий из файла. Секретные значения в values не появляются никогда — секретные значения берутся из Secret или External Secrets (раздел \u0060secrets\u0060). Топологию задаёт один переключатель \u0060mode\u0060; быстрый старт — [single]({{< relref \"/docs/quickstart/helm-single.md\" >}}) или [cluster]({{< relref \"/docs/quickstart/helm-cluster.md\" >}}).\n")
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, val := root.Content[i], root.Content[i+1]
		name := key.Value
		var rows []string
		collect(val, name, &rows)
		b.WriteString("\n## " + name + "\n\n")
		if head := strings.TrimSpace(key.HeadComment + "\n" + key.LineComment); head != "" {
			b.WriteString(comment(head) + "\n\n")
		}
		b.WriteString("| Ключ | По умолчанию | Комментарий |\n|---|---|---|\n")
		for _, r := range rows {
			b.WriteString(r)
		}
	}
	Check(t, "TestReferenceChart", "chart.md", Page("Значения Helm-чарта", 44, "TestReferenceChart", "Каждый ключ values.yaml с значением по умолчанию и комментарием из файла.", b.String()))
}

// collect emits one table row per leaf, with the path of the key.
func collect(n *yaml.Node, prefix string, rows *[]string) {
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			path := k.Value
			if prefix != "" {
				path = prefix + "." + path
			}
			_ = path
			if v.Kind == yaml.MappingNode || v.Kind == yaml.SequenceNode {
				collect(v, path, rows)
				continue
			}
			*rows = append(*rows, row(path, v, k))
		}
	case yaml.SequenceNode:
		for _, v := range n.Content {
			if v.Kind == yaml.MappingNode || v.Kind == yaml.SequenceNode {
				collect(v, prefix+"[]", rows)
				continue
			}
			*rows = append(*rows, row(prefix+"[]", v, v))
		}
	case yaml.ScalarNode:
		*rows = append(*rows, row(prefix, n, n))
	}
}

func row(path string, v, k *yaml.Node) string {
	def := v.Value
	if v.Kind == yaml.MappingNode {
		def = "{…}"
	}
	if def == "" {
		def = `"`
	}
	c := strings.TrimSpace(k.HeadComment + "\n" + k.LineComment)
	if v.Tag == "!!null" {
		def = "null"
	}
	return "| \u0060" + path + "\u0060 | \u0060" + strings.ReplaceAll(strings.ReplaceAll(def, "|", "\\|"), "<", "&lt;") + "\u0060 | " + strings.ReplaceAll(strings.ReplaceAll(comment(c), "|", "\\|"), "<", "&lt;") + " |\n"
}

// comment flattens a YAML comment block into one line of prose.
func comment(c string) string {
	var parts []string
	for _, l := range strings.Split(c, "\n") {
		l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "#"))
		l = strings.TrimSpace(strings.TrimPrefix(l, "—"))
		if l != "" {
			parts = append(parts, l)
		}
	}
	return strings.Join(parts, " ")
}
