package web

import (
	"html"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/BeatleZhis/AIFolio/internal/domain"
)

// readerHeaders confine an artifact to an opaque, network-less origin: the
// document may run its own scripts but can reach no cookie, no API and no host.
var readerHeaders = map[string]string{
	"Content-Security-Policy": "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox; default-src 'none'; " +
		"script-src 'unsafe-inline' 'unsafe-eval' data: blob:; style-src 'unsafe-inline' data:; img-src data: blob:; " +
		"font-src data:; media-src data: blob:; worker-src blob:; connect-src 'none'; frame-src 'none'; " +
		"frame-ancestors 'none'; form-action 'none'; base-uri 'none'; object-src 'none'",
	"Referrer-Policy":              "no-referrer",
	"X-Robots-Tag":                 "noindex, nofollow, noarchive",
	"X-Content-Type-Options":       "nosniff",
	"Permissions-Policy":           "camera=(), microphone=(), geolocation=(), payment=(), usb=()",
	"Cache-Control":                "no-cache, max-age=0, must-revalidate",
	"Cross-Origin-Resource-Policy": "cross-origin",
	"Cross-Origin-Opener-Policy":   "sandbox",
}

// A Quarto document carries both palettes, light under [data-bs-theme=light]
// and dark under [data-bs-theme=dark], but nothing in it switches between
// them. The reader adds that at serve time, so every published page gets it,
// whatever rendered it: the document follows the system's scheme, and a
// button in the corner switches it. Quarto paints code for the light palette
// only; darkPalette is Quarto's own dark palette, verbatim.
const (
	themeStyle = `#aifolio-theme-toggle{position:fixed;top:.75rem;right:1rem;z-index:1080;width:2.25rem;height:2.25rem;display:inline-flex;align-items:center;justify-content:center;padding:0;border:1px solid var(--bs-border-color);border-radius:999px;background:var(--bs-body-bg);color:var(--bs-body-color);cursor:pointer;opacity:.8;box-shadow:0 1px 3px rgba(0,0,0,.2)}
#aifolio-theme-toggle:hover,#aifolio-theme-toggle:focus-visible{opacity:1}
#aifolio-theme-toggle svg{width:1.05rem;height:1.05rem;fill:currentColor}
#aifolio-theme-toggle .sun{display:none}
[data-bs-theme=dark] #aifolio-theme-toggle .sun{display:block}
[data-bs-theme=dark] #aifolio-theme-toggle .moon{display:none}
@media print{#aifolio-theme-toggle{display:none}}
#aifolio-title{margin-top:0}
:root[data-bs-theme=dark]{--quarto-hl-al-color:#f07178;--quarto-hl-an-color:#d4d0ab;--quarto-hl-at-color:#00e0e0;--quarto-hl-bn-color:#d4d0ab;--quarto-hl-bu-color:#abe338;--quarto-hl-ch-color:#abe338;--quarto-hl-co-color:#f8f8f2;--quarto-hl-cv-color:#ffd700;--quarto-hl-cn-color:#ffd700;--quarto-hl-cf-color:#ffa07a;--quarto-hl-dt-color:#ffa07a;--quarto-hl-dv-color:#d4d0ab;--quarto-hl-do-color:#f8f8f2;--quarto-hl-er-color:#f07178;--quarto-hl-ex-color:#00e0e0;--quarto-hl-fl-color:#d4d0ab;--quarto-hl-fu-color:#ffa07a;--quarto-hl-im-color:#abe338;--quarto-hl-in-color:#d4d0ab;--quarto-hl-kw-color:#ffa07a;--quarto-hl-op-color:#ffa07a;--quarto-hl-ot-color:#00e0e0;--quarto-hl-pp-color:#dcc6e0;--quarto-hl-re-color:#00e0e0;--quarto-hl-sc-color:#abe338;--quarto-hl-ss-color:#abe338;--quarto-hl-st-color:#abe338;--quarto-hl-va-color:#00e0e0;--quarto-hl-vs-color:#abe338;--quarto-hl-wa-color:#dcc6e0}`

	// The script runs before the first paint, so a dark system never shows a
	// white flash. The choice lives in the page's own storage: the document is
	// sandboxed, so it lasts as long as the page.
	themeScript = `(function(){var r=document.documentElement,m=window.matchMedia&&window.matchMedia("(prefers-color-scheme: dark)"),s=null;try{s=localStorage.getItem("aifolio-theme")}catch(e){}
function f(t){var b=document.getElementById("aifolio-theme-toggle");if(b){var d=t==="dark";b.setAttribute("aria-pressed",d?"true":"false");b.title=b.getAttribute(d?"data-dark":"data-light")}var c=document.body;if(c){c.classList.toggle("quarto-dark",t==="dark");c.classList.toggle("quarto-light",t!=="dark")}}
function a(t){r.setAttribute("data-bs-theme",t);f(t)}
a(s==="dark"||s!=="light"&&m&&m.matches?"dark":"light");
document.addEventListener("DOMContentLoaded",function(){f(r.getAttribute("data-bs-theme"))});
document.addEventListener("click",function(e){var b=e.target&&e.target.closest?e.target.closest("#aifolio-theme-toggle"):null;if(!b)return;e.preventDefault();var t=r.getAttribute("data-bs-theme")==="dark"?"light":"dark";a(t);try{localStorage.setItem("aifolio-theme",t)}catch(x){}});
if(m&&m.addEventListener){m.addEventListener("change",function(e){if(!s)a(e.matches?"dark":"light")})}})();`

	themeButtonTmpl = `<button id="aifolio-theme-toggle" type="button" aria-pressed="false" title="{{light}}" aria-label="{{toggle}}" data-dark="{{dark}}" data-light="{{light}}"><svg class="moon" viewBox="0 0 16 16" aria-hidden="true"><path d="M6 .3a.75.75 0 0 1 .1.86 6.5 6.5 0 0 0 8.74 8.74.75.75 0 0 1 .98.98A8 8 0 0 1 4.12 3.18.75.75 0 0 1 6 .3z"/><path d="M10.5 1.1a.5.5 0 0 1 .66.3l.3.8.8.3a.5.5 0 0 1 0 .94l-.8.3-.3.8a.5.5 0 0 1-.94 0l-.3-.8-.8-.3a.5.5 0 0 1 0-.94l.8-.3.3-.8a.5.5 0 0 1 .28-.3z"/></svg><svg class="sun" viewBox="0 0 16 16" aria-hidden="true"><path d="M8 11.5a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7zm0-10a.6.6 0 0 0 .6-.6v-1a.6.6 0 0 0-1.2 0v1a.6.6 0 0 0 .6.6zm0 15a.6.6 0 0 0 .6-.6v-1a.6.6 0 0 0-1.2 0v1a.6.6 0 0 0 .6.6zm7.5-7.5a.6.6 0 0 0-.6-.6h-1a.6.6 0 0 0 0 1.2h1a.6.6 0 0 0 .6-.6zm-15 0a.6.6 0 0 0 .6.6h1a.6.6 0 0 0 0-1.2h-1a.6.6 0 0 0-.6.6zM13 3a.6.6 0 0 0-.85 0l-.7.7a.6.6 0 0 0 .85.85l.7-.7A.6.6 0 0 0 13 3zM3.85 12.15a.6.6 0 0 0-.85 0l-.7.7a.6.6 0 0 0 .85.85l.7-.7a.6.6 0 0 0 0-.85zM12.15 3.85a.6.6 0 0 0 0 .85l.7.7a.6.6 0 0 0 .85-.85l-.7-.7a.6.6 0 0 0-.85 0zM.85 12.15a.6.6 0 0 0 0 .85.6.6 0 0 0 .85 0l.7-.7a.6.6 0 0 0-.85-.85z"/></svg></button>`
)

// decorate gives a published page what the service adds when serving it: the
// theme switch, the favicon (unless the document brought its own icon link),
// and the artifact's title where the document left none. The renderer emits a
// parsed document, so the first literal <head> and the last </body> are the
// real ones; text nodes keep them escaped. Nothing in between can be found
// that way — bundles inlined in <head> carry the strings "<body>" and
// "</head>" — so the title and the heading are placed by the narrower rules of
// withPageTitle.
// themeButton is the theme toggle with its hints in the reader's language.
func themeButton(lang Lang) string {
	return strings.NewReplacer("{{light}}", lang.T("reader.theme.light"), "{{dark}}", lang.T("reader.theme.dark"), "{{toggle}}", lang.T("reader.theme.aria")).Replace(themeButtonTmpl)
}

// decorate decorates a page for the default reader, who reads Russian.
func decorate(page []byte, title string, format domain.Format) []byte {
	return decorateLang(page, title, format, LangRU)
}

// decorateLang decorates a page in the reader's language; the theme button's
// hints are the only words of the service on a published page.
func decorateLang(page []byte, title string, format domain.Format, lang Lang) []byte {
	lower := lowerASCII(page)
	head := strings.Index(lower, "<head")
	if head < 0 {
		return page
	}
	at := head + strings.Index(lower[head:], ">") + 1
	tail := strings.LastIndex(lower, "</body>")
	if tail < at {
		tail = len(page)
	}
	middle := withPageTitle(page[at:tail], lower[at:tail], title, format)
	// The reader is sandboxed with img-src data:, so the icon travels inside the
	// page; an icon the document already links is the author's and stays.
	icon := ""
	if !iconRegexp.MatchString(lower) {
		icon = faviconLink
	}
	var out strings.Builder
	out.Grow(len(page) + len(middle) + len(themeStyle) + len(themeScript) + len(themeButton(lang)) + len(icon) + 48)
	out.Write(page[:at])
	out.WriteString(`<style id="aifolio-theme">`)
	out.WriteString(themeStyle)
	out.WriteString("</style><script>")
	out.WriteString(themeScript)
	out.WriteString("</script>")
	out.WriteString(icon)
	out.Write(middle)
	out.WriteString(themeButton(lang))
	out.Write(page[tail:])
	return []byte(out.String())
}

// lowerASCII lowercases ASCII letters only. Tags are ASCII, and the copy keeps
// the length of the page, so an offset found in it is valid in the page:
// strings.ToLower may change the length (İ becomes two bytes) and move them.
func lowerASCII(b []byte) string {
	out := make([]byte, len(b))
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return string(out)
}

// titleWindow is where a page's <title> lives: the renderer writes it among
// the first elements of <head>. Further down sit inlined bundles that carry
// the string "<title>" for SVG elements of their own.
const titleWindow = 16 << 10

var (
	titleElement = regexp.MustCompile(`(?is)<title(?:\s[^>]*)?>.*?</title\s*>`)
	ogTitleMeta  = regexp.MustCompile(`(?i)<meta[^>]*\sproperty\s*=\s*["']?og:title["']?[^>]*>`)
	anyTag       = regexp.MustCompile(`(?s)<[^>]*>`)
)

// placeholderTitle says whether a title says nothing: the service's default,
// or the name Quarto gives a document without one.
func placeholderTitle(text string) bool {
	text = strings.TrimSpace(strings.ToLower(text))
	return text == "" || text == "untitled" || text == "index"
}

// withPageTitle names the page after the artifact. The tab title and the
// preview title (og:title) are set wherever the document left a placeholder;
// a title the author wrote stays as it is. A rendered document that carries no
// top-level heading at all also gets the title as its visible heading, first
// in <main>; an html artifact is the author's page and is never restructured.
func withPageTitle(seg []byte, low string, title string, format domain.Format) []byte {
	title = strings.TrimSpace(title)
	if placeholderTitle(title) && format == domain.FormatHTML {
		return seg
	}
	window := low
	if len(window) > titleWindow {
		window = window[:titleWindow]
	}
	// An edit replaces seg[at:at+n] with text.
	type edit struct {
		at, n int
		text  string
	}
	var edits []edit
	escaped := html.EscapeString(title)
	titled := !placeholderTitle(title)
	// The preview title follows the page title. An og:title that came with a
	// placeholder page title described the same document, so it moves too.
	pageTitle := "<title>" + escaped + "</title>"
	meta := `<meta property="og:title" content="` + escaped + `">`
	if m := titleElement.FindStringIndex(window); m != nil {
		if !placeholderTitle(anyTag.ReplaceAllString(string(seg[m[0]:m[1]]), "")) {
			return seg // the author's title: nothing to add
		}
		if og := ogTitleMeta.FindStringIndex(window); og != nil {
			edits = append(edits, edit{m[0], m[1] - m[0], pageTitle}, edit{og[0], og[1] - og[0], meta})
		} else {
			edits = append(edits, edit{m[0], m[1] - m[0], pageTitle + meta})
		}
	} else {
		edits = append(edits, edit{0, 0, pageTitle + meta})
	}
	if titled && format != domain.FormatHTML {
		if main := strings.Index(low, "<main"); main >= 0 {
			if gt := strings.Index(low[main:], ">"); gt >= 0 && !strings.Contains(low[main+gt:], "<h1") {
				edits = append(edits, edit{main + gt + 1, 0, `<h1 id="aifolio-title">` + escaped + "</h1>"})
			}
		}
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].at < edits[j].at })
	var out strings.Builder
	out.Grow(len(seg) + 2*len(escaped) + 96)
	last := 0
	for _, e := range edits {
		out.Write(seg[last:e.at])
		out.WriteString(e.text)
		last = e.at + e.n
	}
	out.Write(seg[last:])
	return []byte(out.String())
}

// canonical keeps every artifact URL on the trailing-slash form.
func (w *Web) canonical(res http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/") {
		w.reader(res, r)
		return
	}
	http.Redirect(res, r, "/d/"+r.PathValue("id")+"/", http.StatusPermanentRedirect)
}

// reader serves a published page. The unguessable id is the capability.
func (w *Web) reader(res http.ResponseWriter, r *http.Request) {
	h := res.Header()
	for k, v := range readerHeaders {
		h.Set(k, v)
	}
	page, etag, title, format, err := w.d.Svc.Read(r.Context(), r.PathValue("id"))
	if err != nil {
		if !domain.IsKind(err, domain.KindNotFound) {
			h.Set("Cache-Control", "no-store")
			res.WriteHeader(http.StatusInternalServerError)
			return
		}
		h.Set("Cache-Control", "no-store")
		res.WriteHeader(http.StatusNotFound)
		return
	}
	h.Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		res.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	page = decorateLang(page, title, format, DetectLang(r))
	h.Set("Content-Length", strconv.Itoa(len(page)))
	res.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = res.Write(page)
}
