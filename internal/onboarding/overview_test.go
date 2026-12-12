package onboarding

import (
	"regexp"
	"strings"
	"testing"
)

// Mermaid gives meaning to characters like : / ( ) [ ] { } | inside a node
// label; a label that contains one is written in quotes, or the diagram
// fails to parse and the page shows "Syntax error in text". The welcome
// document once shipped two such labels and broke on a real page.
var (
	mermaidBlocks = regexp.MustCompile("(?s)" + "```" + "{mermaid}\n(.*?)```")
	// A node anywhere on a line: the diagrams put nodes on both ends of an
	// edge, so the shapes are not anchored to the start of the line.
	shapeForms = []*regexp.Regexp{
		regexp.MustCompile("\\b([A-Za-z0-9_]+)\\[(\\(?)([^\\]]*?)(\\)?)\\]"),
		regexp.MustCompile("\\b([A-Za-z0-9_]+)\\{([^}]*)\\}"),
		regexp.MustCompile("\\b([A-Za-z0-9_]+)\\(([^)]*)\\)"),
	}
)

// label returns the text of a matched node whatever its shape.
func label(m []string) string {
	if len(m) == 5 { // [whole, id, "(", text, ")"]
		return m[3]
	}
	return m[2]
}

// unreadable says whether Mermaid would take a character of the label as
// syntax: such a label has to be in quotes.
func unreadable(body string) bool {
	body = strings.Trim(body, "/()")
	return !strings.HasPrefix(body, "\"") && strings.ContainsAny(body, ":/()[]{}|\"")
}

func unreadableLabels(line string) []string {
	var found []string
	for _, shape := range shapeForms {
		for _, m := range shape.FindAllStringSubmatch(line, -1) {
			if unreadable(label(m)) {
				found = append(found, m[1]+"["+label(m)+"]")
			}
		}
	}
	return found
}

func TestWelcomeDiagramsQuoteSpecialLabels(t *testing.T) {
	blocks := mermaidBlocks.FindAllStringSubmatch(overview, -1)
	if len(blocks) < 2 {
		t.Fatalf("the welcome document is expected to carry diagrams, found %d", len(blocks))
	}
	for _, b := range blocks {
		src := b[1]
		if !strings.HasPrefix(strings.TrimSpace(src), "flowchart") {
			continue
		}
		for n, line := range strings.Split(src, "\n") {
			for _, node := range unreadableLabels(line) {
				t.Fatalf("diagram line %d: node %s carries a label Mermaid cannot read unquoted:\n%s", n+1, node, line)
			}
		}
	}
}

// The guard itself must catch the two labels that broke the page.
func TestTheGuardCatchesTheOldLabels(t *testing.T) {
	for _, line := range []string{
		"  C -->|k8sjob| E[Job: fetch → render → upload]",
		"  F --> G[/d/uuid/ reader]",
	} {
		if len(unreadableLabels(line)) == 0 {
			t.Fatalf("the guard lets through the label that broke the page: %s", line)
		}
	}
	for _, line := range []string{
		"  C -->|k8sjob| E[\"Job: fetch → render → upload\"]",
		"  F --> G[\"/d/uuid/ — reader\"]",
		"  B --> C{Worker}",
		"  D --> F[(Хранилище)]",
		"  A[Агент] -->|publish_artifact| B(Очередь builds)",
	} {
		if bad := unreadableLabels(line); len(bad) != 0 {
			t.Fatalf("the guard flags a readable label %v: %s", bad, line)
		}
	}
}
