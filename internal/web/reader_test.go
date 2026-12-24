package web

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/BeatleZhis/AIFolio/internal/domain"
)

const sample = "<!doctype html><html><head><title>t</title><style>x</style></head>" +
	"<body><p>&lt;head&gt; in text</p><script>1</script></body></html>"

func TestDecoratePutsThemeFirstAndLast(t *testing.T) {
	got := string(decorate([]byte(sample), "T", domain.FormatMarkdown))
	open := strings.Index(got, "<style id=\"aifolio-theme\">")
	if open != len("<!doctype html><html><head>") {
		t.Fatalf("the style must open <head>, it starts at %d:\n%s", open, got[:min(len(got), 160)])
	}
	if !strings.HasPrefix(got[open:], "<style id=\"aifolio-theme\">"+themeStyle+"</style><script>"+themeScript+"</script>"+faviconLink+"<title>") {
		t.Fatal("the style and the script do not come first in <head>, before any paint")
	}
	if b := strings.Index(got, themeButton(LangRU)); b < 0 || b+len(themeButton(LangRU)) != strings.Index(got, "</body>") {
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

func TestDecorateWithoutHeadLeavesThePageAlone(t *testing.T) {
	for _, page := range []string{"", "<p>no document</p>", "<html><body>headless</body></html>"} {
		if got := string(decorate([]byte(page), "T", domain.FormatMarkdown)); got != page {
			t.Fatalf("%q became %q", page, got)
		}
	}
}

// A published page without an icon of its own gets the service favicon inline:
// the reader is sandboxed with img-src data:, so the icon cannot be fetched
// from the host the document is served on. An author's icon stays.
func TestReaderPageCarriesTheFavicon(t *testing.T) {
	got := string(decorate([]byte(sample), "T", domain.FormatMarkdown))
	if n := strings.Count(got, faviconLink); n != 1 {
		t.Fatalf("the favicon is on the page %d times, want 1", n)
	}
	if !strings.Contains(faviconLink, `href="data:image/png;base64,`) {
		t.Fatal("the favicon is not an inline PNG")
	}
	if i, j := strings.Index(got, faviconLink), strings.Index(got, "<title>t</title>"); i < 0 || j < 0 || i > j {
		t.Fatalf("the favicon is not in <head> before the title:\n%s", got[:min(len(got), 400)])
	}
	page := "<html><head><link rel=\"icon\" href=\"data:image/gif;base64,R0lGODlhAQABAAAAACw=\"><title>t</title></head><body><p>x</p></body></html>"
	if got := string(decorate([]byte(page), "T", domain.FormatMarkdown)); strings.Contains(got, faviconLink) || !strings.Contains(got, "data:image/gif") {
		t.Fatalf("the author's icon was replaced:\n%s", got)
	}
	for _, link := range []string{"<link rel='shortcut icon' href='/i.ico'>", "<link rel=apple-touch-icon href='/a.png'>", "<LINK REL=\"ICON\" HREF=\"/i.ico\">"} {
		page := "<html><head>" + link + "</head><body><p>x</p></body></html>"
		if got := string(decorate([]byte(page), "T", domain.FormatMarkdown)); strings.Contains(got, faviconLink) {
			t.Fatalf("an icon link (%s) was not recognized", link)
		}
	}
}

// The shared layout links the embedded icons and puts the brand mark in the
// header, so every page of the service (login, dashboard, errors) has them.
func TestLayoutCarriesTheBrandIcons(t *testing.T) {
	for _, want := range []string{
		`<link rel="icon" type="image/svg+xml" href="/favicon.svg">`,
		`<link rel="icon" href="/favicon.ico" sizes="any">`,
		`<link rel="apple-touch-icon" href="/apple-touch-icon.png">`,
		`<img class="brand-mark" src="/favicon.svg" alt="" width="22" height="22">`,
	} {
		if !strings.Contains(layout, want) {
			t.Fatalf("the layout lacks %s", want)
		}
	}
}

// The header names the build's version unless it is a development build.
func TestLayoutShowsTheVersion(t *testing.T) {
	if !strings.Contains(layout, `{{if .Version}}<span class="version" title="{{t .Lang "nav.version"}}">{{.Version}}</span>{{end}}`) {
		t.Fatal("the layout lacks the version element")
	}
	for in, want := range map[string]string{"": "", "dev": "", "0.1.33": "v0.1.33", "v0.1.33": "v0.1.33", "a1b2c3d": "va1b2c3d"} {
		if got := versionLabel(in); got != want {
			t.Fatalf("versionLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

// A document without a title of its own used to be named "index" in the
// browser tab: Quarto names the page after the file. A blind agent noticed it
// on a live page (#34).
func TestPageTitleReplacesThePlaceholder(t *testing.T) {
	page := "<html><head><title>index</title><meta name=\"x\" content=\"y\"><script>var s=\"<title>svg</title>\"</script></head>" +
		"<body><main class=\"content\"><h2>Only a subheading</h2><p>Text</p></main></body></html>"
	got := string(decorate([]byte(page), "Отчёт за квартал", domain.FormatMarkdown))
	for _, want := range []string{
		"<title>Отчёт за квартал</title><meta property=\"og:title\" content=\"Отчёт за квартал\"><meta name=\"x\" content=\"y\">",
		"<main class=\"content\"><h1 id=\"aifolio-title\">Отчёт за квартал</h1><h2>Only a subheading</h2>",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Count(got, "<title>") != 2 || strings.Count(got, "<title>Отчёт") != 1 || strings.Contains(got, "<title>index</title>") {
		t.Fatalf("the page title must be set exactly once; got:\n%s", got)
	}
	if strings.Count(got, "og:title") != 1 {
		t.Fatalf("the preview title must be set exactly once; got:\n%s", got)
	}
}

func TestPageTitleIsWrittenWhenTheDocumentHasNone(t *testing.T) {
	page := "<html><head><style>x</style></head><body><p>No title at all</p></body></html>"
	got := string(decorate([]byte(page), "Заметка", domain.FormatMarkdown))
	want := "</script>" + faviconLink + "<title>Заметка</title><meta property=\"og:title\" content=\"Заметка\"><style>x</style>"
	if !strings.Contains(got, want) {
		t.Fatalf("the title must open the document's <head>:\n%s", got[:min(len(got), 400)])
	}
	// No <main> to put a heading into: the page is not restructured.
	if strings.Contains(got, "<h1 id=\"aifolio-title\">") {
		t.Fatalf("a heading appeared outside <main>:\n%s", got)
	}
}

func TestPageTitleKeepsWhatTheAuthorWrote(t *testing.T) {
	for _, format := range []domain.Format{domain.FormatMarkdown, domain.FormatHTML} {
		page := "<html><head><title>Мой отчёт</title><meta property=\"og:title\" content=\"Моё\"></head><body><main><h2>x</h2></main></body></html>"
		if got := string(decorate([]byte(page), "Другой заголовок", format)); got != string(decorate([]byte(page), "", format)) {
			t.Fatalf("%s: the author's title was replaced:\n%s", format, got)
		}
	}
	// An html artifact is the author's page: it is named, never restructured.
	page := "<html><head><title>index</title></head><body><div class=\"layout\"><p>x</p></div></body></html>"
	got := string(decorate([]byte(page), "Дашборд", domain.FormatHTML))
	if !strings.Contains(got, "<title>Дашборд</title>") || strings.Contains(got, "<h1 id=\"aifolio-title\">") {
		t.Fatalf("html: named, but not restructured:\n%s", got)
	}
}

func TestPageTitleIsEscapedAndTheDefaultStaysQuiet(t *testing.T) {
	page := "<html><head><title>index</title></head><body><main><p>x</p></main></body></html>"
	got := string(decorate([]byte(page), "a <b> & \"q\"", domain.FormatMarkdown))
	for _, want := range []string{"<title>a &lt;b&gt; &amp; &#34;q&#34;</title>", "content=\"a &lt;b&gt; &amp; &#34;q&#34;\""} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	// The service's default names the tab, but is not worth a visible heading.
	got = string(decorate([]byte(page), "Untitled", domain.FormatMarkdown))
	if !strings.Contains(got, "<title>Untitled</title>") || strings.Contains(got, "<h1 id=\"aifolio-title\">") {
		t.Fatalf("the default title must name the tab and stop there:\n%s", got)
	}
}

// A page that already has a top-level heading gets no second one.
func TestPageTitleAddsNoSecondHeading(t *testing.T) {
	page := "<html><head><title>index</title></head><body><main><h1>Своё</h1></main></body></html>"
	if got := string(decorate([]byte(page), "Чужое", domain.FormatMarkdown)); strings.Count(got, "<h1") != 1 || strings.Contains(got, "<h1 id=\"aifolio-title\">") {
		t.Fatalf("a second heading appeared:\n%s", got)
	}
}

// Inlined bundles carry "<title>" and "<body>" as strings. They sit past the
// first elements of <head> and must not be taken for the page's own.
func TestPageTitleIgnoresTitlesInsideBundles(t *testing.T) {
	// A long style opens the head; the bundle with its own "<title>" sits past
	// the window, as it does on a Quarto page.
	filler := strings.Repeat("x", titleWindow+100)
	page := "<html><head><style>" + filler + "</style><script>var s=\"<title>svg</title>\"</script></head><body><main><p>x</p></main></body></html>"
	got := string(decorate([]byte(page), "Настоящий", domain.FormatMarkdown))
	if !strings.Contains(got, "</script>"+faviconLink+"<title>Настоящий</title><meta property=\"og:title\" content=\"Настоящий\"><style>") {
		t.Fatalf("the title was not written ahead of the document's <head>:\n%s", got[:min(len(got), 300)])
	}
	// The bundle's own string is left alone, and the page has one page title.
	if !strings.Contains(got, "<script>var s=\"<title>svg</title>\"</script>") || strings.Count(got, "og:title") != 1 {
		t.Fatalf("the bundle's string was taken for the page title:\n%s", got[len(got)-200:])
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
	if !strings.Contains(csp, "img-src 'self' data:") {
		t.Fatalf("the dashboard CSP does not allow the brand icon: %s", csp)
	}
	if !strings.Contains(csp, "script-src '"+want+"'") || strings.Contains(csp, "unsafe-inline'; form-action") && strings.Contains(csp, "script-src 'unsafe-inline") {
		t.Fatalf("the CSP does not pin the script to its hash: %s", csp)
	}
	for _, banned := range []string{"script-src 'unsafe-inline'", "onsubmit=", "onclick="} {
		if strings.Contains(detailTmpl, banned) {
			t.Fatalf("the artifact page carries an inline handler: %s", banned)
		}
	}
}
