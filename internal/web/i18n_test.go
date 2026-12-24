package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BeatleZhis/AIFolio/internal/domain"
)

// Every message exists in both languages: a key that lacks one would show
// as its own name on a page.
func TestMessagesAreComplete(t *testing.T) {
	for key, m := range messages {
		if m.ru == "" || m.en == "" {
			t.Fatalf("%q lacks a language: ru=%q en=%q", key, m.ru, m.en)
		}
		if strings.Count(m.ru, "%") != strings.Count(m.en, "%") {
			t.Fatalf("%q: the languages format a different number of arguments", key)
		}
	}
	// The templates name keys that must exist.
	for name, tmpl := range map[string]string{"layout": layout, "login": loginTmpl, "list": listTmpl, "detail": detailTmpl, "connections": connectionsTmpl, "created": createdTmpl, "audit": auditTmpl, "error": errorTmpl} {
		for _, key := range keysUsed(tmpl) {
			if !strings.Contains(key, ".") {
				t.Fatalf("%s: a template call without a key: %q (keys: %v)", name, key, keysUsed(tmpl))
			}
			if _, ok := messages[key]; !ok {
				t.Fatalf("a template names the unknown key %q", key)
			}
		}
	}
}

func keysUsed(tmpl string) []string {
	var out []string
	for _, part := range strings.Split(strings.ReplaceAll(tmpl, "{{t ", "(t "), "(t ")[1:] {
		if i := strings.IndexByte(part, '"'); i >= 0 {
			if j := strings.IndexByte(part[i+1:], '"'); j > 0 {
				out = append(out, part[i+1:i+1+j])
			}
		}
	}
	return out
}

// The language comes from the cookie first, then from the browser, then
// defaults to Russian.
func TestDetectLang(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9,ru;q=0.8")
	if got := DetectLang(req); got != LangEN {
		t.Fatalf("from Accept-Language: %q", got)
	}
	req.AddCookie(&http.Cookie{Name: LangCookie, Value: "ru"})
	if got := DetectLang(req); got != LangRU {
		t.Fatalf("the cookie wins: %q", got)
	}
	req = httptest.NewRequest("GET", "/", nil)
	if got := DetectLang(req); got != LangRU {
		t.Fatalf("without anything: %q", got)
	}
	req = httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Accept-Language", "de-DE,de;q=0.9")
	if got := DetectLang(req); got != LangRU {
		t.Fatalf("an unknown browser language falls back to Russian: %q", got)
	}
	if ParseLang("en-GB") != LangEN || ParseLang("") != "" || ParseLang("klingon") != "" {
		t.Fatal("ParseLang")
	}
}

// The reader decorations speak the reader's language too.
func TestReaderThemeButtonLang(t *testing.T) {
	ru := string(decorateLang([]byte(sample), "T", domain.FormatMarkdown, LangRU))
	en := string(decorateLang([]byte(sample), "T", domain.FormatMarkdown, LangEN))
	for _, want := range []string{"Включить тёмную тему", "Переключить тему"} {
		if !strings.Contains(ru, want) {
			t.Fatalf("the Russian page lacks %q", want)
		}
	}
	for _, want := range []string{"Switch to the dark theme", "Toggle theme"} {
		if !strings.Contains(en, want) {
			t.Fatalf("the English page lacks %q", want)
		}
	}
	if strings.Contains(en, "тёмную") {
		t.Fatal("the English page still carries Russian hints")
	}
}
