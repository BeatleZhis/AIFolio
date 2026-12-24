package docsref

import (
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// chartTexts is the prose of one language of the chart page. Keys, defaults
// and comments come from values.yaml, which is written in English; only the
// page frame is translated.
type chartTexts struct {
	title, intro string
	lead         string
	header       string
}

var chartRu = chartTexts{
	title:  "Значения Helm-чарта",
	intro:  "Каждый ключ values.yaml с значением по умолчанию и комментарием из файла.",
	lead:   "Значения Helm-чарта \u0060aifolio-chart\u0060 (\u0060deploy/helm/aifolio-chart/values.yaml\u0060): ключ, значение по умолчанию и комментарий из файла. Секретные значения в values не появляются никогда — секретные значения берутся из Secret или External Secrets (раздел \u0060secrets\u0060). Топологию задаёт один переключатель \u0060mode\u0060; быстрый старт — [single]({{< relref \"/docs/quickstart/helm-single.md\" >}}) или [cluster]({{< relref \"/docs/quickstart/helm-cluster.md\" >}}).\n",
	header: "| Ключ | По умолчанию | Комментарий |\n|---|---|---|\n",
}

var chartEn = chartTexts{
	title:  "Helm chart values",
	intro:  "Each key of values.yaml with its default value and the comment from the file.",
	lead:   "The values of the Helm chart \u0060aifolio-chart\u0060 (\u0060deploy/helm/aifolio-chart/values.yaml\u0060): the key, the default value and the comment from the file. Secret values never appear in values; the chart takes secret values from a Secret or from External Secrets (the \u0060secrets\u0060 section). One switch, \u0060mode\u0060, sets the topology; the quick start is [single]({{< relref \"/docs/quickstart/helm-single.md\" >}}) or [cluster]({{< relref \"/docs/quickstart/helm-cluster.md\" >}}).\n",
	header: "| Key | Default | Comment |\n|---|---|---|\n",
}

// TestReferenceChart renders the chart reference from values.yaml: every key
// with its default and the comment that documents it, grouped by top-level
// key — the file is the source, so the page cannot drift from it. The test
// builds the page twice: Russian (chart.md) and English (chart.en.md).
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
	root := doc.Content[0]
	Check(t, "TestReferenceChart", "chart.md", Page(chartRu.title, 44, "TestReferenceChart", chartRu.intro, chartRu.body(root)))
	Check(t, "TestReferenceChart", "chart.en.md", PageEn(chartEn.title, 44, "TestReferenceChart", chartEn.intro, chartEn.body(root)))
}

// body renders one section per top-level key: the comment block above it as
// prose, then a table with one row per leaf.
func (x chartTexts) body(root *yaml.Node) string {
	var b strings.Builder
	b.WriteString(x.lead)
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, val := root.Content[i], root.Content[i+1]
		name := key.Value
		var rows []string
		collect(val, name, &rows)
		b.WriteString("\n## " + name + "\n\n")
		if head := strings.TrimSpace(key.HeadComment + "\n" + key.LineComment); head != "" {
			b.WriteString(comment(head) + "\n\n")
		}
		b.WriteString(x.header)
		for _, r := range rows {
			b.WriteString(r)
		}
	}
	return b.String()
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
