package web

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
)

const sample = "<!doctype html><html><head><title>t</title><style>x</style></head>" +
	"<body><p>&lt;head&gt; in text</p><script>1</script></body></html>"

func TestWithTheme(t *testing.T) {
	got := string(withTheme([]byte(sample)))
	open := strings.Index(got, "<style id=\"aifolio-theme\">")
	if open != len("<!doctype html><html><head>") {
		t.Fatalf("the style must open <head>, it starts at %d:\n%s", open, got[:min(len(got), 160)])
	}
	if !strings.HasPrefix(got[open:], "<style id=\"aifolio-theme\">"+themeStyle+"</style><script>"+themeScript+"</script><title>") {
		t.Fatal("the style and the script do not come first in <head>, before any paint")
	}
	if b := strings.Index(got, themeButton); b < 0 || b+len(themeButton) != strings.Index(got, "</body>") {
		t.Fatal("the button does not end <body>")
	}
	if i := strings.Index(got, "&lt;head&gt; in text"); i <= open {
		t.Fatal("an escaped <head> in text confused the insertion point")
	}
	for _, s := range []string{"<title>t</title><style>x</style>", "<p>&lt;head&gt; in text</p><script>1</script>"} {
		if !strings.Contains(got, s) {
			t.Fatalf("the document lost %q", s)
		}
	}
}

func TestWithThemeWithoutHeadLeavesThePageAlone(t *testing.T) {
	for _, page := range []string{"", "<p>no document</p>", "<html><body>headless</body></html>"} {
		if got := string(withTheme([]byte(page))); got != page {
			t.Fatalf("%q became %q", page, got)
		}
	}
}

// The sandbox is what makes an untrusted document safe. This pins it: a change
// here must be a deliberate one.
func TestReaderSandboxIsPinned(t *testing.T) {
	want := "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox; default-src 'none'; " +
		"script-src 'unsafe-inline' 'unsafe-eval' data: blob:; style-src 'unsafe-inline' data:; img-src data: blob:; " +
		"font-src data:; media-src data: blob:; worker-src blob:; connect-src 'none'; frame-src 'none'; " +
		"frame-ancestors 'none'; form-action 'none'; base-uri 'none'; object-src 'none'"
	if got := readerHeaders["Content-Security-Policy"]; got != want {
		t.Fatalf("the reader sandbox changed:\n got %s\nwant %s", got, want)
	}
}

// The dashboard admits exactly one script, by hash: the one on the page.
// Inline handlers never run there, so the delete confirmation is carried by
// that script and a data attribute, not by onsubmit.
func TestDashboardAdmitsExactlyItsOwnScript(t *testing.T) {
	page := withDashboardScript(layout)
	if n := strings.Count(page, dashboardJS); n != 1 {
		t.Fatalf("the script is on the page %d times", n)
	}
	sum := sha256.Sum256([]byte(dashboardJS))
	want := "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
	if dashboardScriptHash != want {
		t.Fatalf("hash %s, want %s", dashboardScriptHash, want)
	}
	h := http.Header{}
	(&Web{}).securityHeaders(h)
	csp := h.Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src '"+want+"'") || strings.Contains(csp, "unsafe-inline'; form-action") && strings.Contains(csp, "script-src 'unsafe-inline") {
		t.Fatalf("the CSP does not pin the script to its hash: %s", csp)
	}
	for _, banned := range []string{"script-src 'unsafe-inline'", "onsubmit=", "onclick="} {
		if strings.Contains(detailTmpl, banned) {
			t.Fatalf("the artifact page carries an inline handler: %s", banned)
		}
	}
}
