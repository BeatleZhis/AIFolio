// Package docsref keeps the generated pages of the documentation site in step
// with the code: a test renders a reference page and hands it to Check,
// which fails when the committed file differs — or rewrites it when
// AIFOLIO_DOCS_UPDATE=1. The pages live in docs/content/docs/reference.
package docsref

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Dir is the site's reference directory, relative to any package two levels
// under the repository root (internal/x, cmd/x).
const Dir = "../../docs/content/docs/reference"

// Updating reports whether the pages should be rewritten instead of checked.
func Updating() bool { return os.Getenv("AIFOLIO_DOCS_UPDATE") == "1" }

// Page is a reference page: front matter, the "generated" notice, then body.
func Page(title string, weight int, generator, intro, body string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "---\ntitle: %s\nweight: %d\n---\n\n", title, weight)
	fmt.Fprintf(&b, "> Сгенерировано тестом %s — не правьте руками: %s.\n\n", generator, "\u0060AIFOLIO_DOCS_UPDATE=1 go test ./... -run Reference\u0060")
	b.WriteString(intro)
	b.WriteString("\n\n")
	b.WriteString(strings.TrimSpace(body))
	b.WriteString("\n")
	return b.String()
}

// Check compares the rendered page with the committed one.
func Check(t testing.TB, generator, file, content string) {
	t.Helper()
	path := filepath.Join(Dir, file)
	if Updating() {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("updated %s", path)
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s is missing: run AIFOLIO_DOCS_UPDATE=1 go test -run %s", path, generator)
	}
	if string(got) != content {
		t.Fatalf("%s is out of date with the code: run AIFOLIO_DOCS_UPDATE=1 go test -run %s and commit the page\n--- first difference ---\n%s", path, generator, firstDifference(string(got), content))
	}
}

// firstDifference shows the first line that differs and a little context.
func firstDifference(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(x) || i < len(y); i++ {
		var la, lb string
		if i < len(x) {
			la = x[i]
		}
		if i < len(y) {
			lb = y[i]
		}
		if la != lb {
			return fmt.Sprintf("line %d\n  committed: %s\n  generated: %s", i+1, la, lb)
		}
	}
	return "(no difference in lines)"
}
