package render

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var limits = Limits{MaxUpload: 1 << 20, MaxUnpack: 4 << 20, MaxFiles: 20, MaxHTML: 1 << 20}

func reason(t *testing.T, err error) string {
	t.Helper()
	var inv *InvalidSource
	if err == nil {
		t.Fatal("expected a rejection")
	}
	if !errors.As(err, &inv) {
		t.Fatalf("expected InvalidSource, got %T: %v", err, err)
	}
	return inv.Reason
}

func TestNormalizeMarkdown(t *testing.T) {
	doc := "---\ntitle: Report\ntheme: darkly\n---\n\n# Hi\n\n```python\nprint(1)\n```\n"
	pkg, err := Normalize("notes.QMD", []byte(doc), limits)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := ReadEntry(pkg)
	if err != nil {
		t.Fatal(err)
	}
	got := string(entry)
	if !strings.HasPrefix(got, "---\ntheme: darkly\ntitle: Report\n---\n\n") || !strings.Contains(got, "\n# Hi\n") {
		t.Fatalf("entry not canonical: %q", got)
	}
	if !strings.Contains(got, "```python\nprint(1)\n```") {
		t.Fatalf("plain fenced code must survive: %q", got)
	}
	if title := PackageTitle(pkg); title != "Report" {
		t.Fatalf("title %q", title)
	}
	again, _ := Normalize("other.md", []byte(doc), limits)
	if !bytes.Equal(pkg, again) {
		t.Fatal("packaging must be deterministic")
	}
	if !IsPackage(pkg) || IsPackage([]byte("<html></html>")) {
		t.Fatal("package detection")
	}
}

func TestNormalizeRejections(t *testing.T) {
	zips := func(entries map[string]string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for name, body := range entries {
			w, _ := zw.Create(name)
			w.Write([]byte(body))
		}
		zw.Close()
		return buf.Bytes()
	}
	cases := map[string]struct {
		name string
		data []byte
		want string
	}{
		"empty":          {"a.md", nil, "empty file"},
		"bad type":       {"a.txt", []byte("x"), "upload .md"},
		"not utf8":       {"a.md", []byte{0xff, 0xfe}, "UTF-8"},
		"engine cell":    {"a.md", []byte("```{python}\n1+1\n```"), "executable code cells"},
		"unclosed attr":  {"a.md", []byte("```{python\n1+1\n```"), "executable code cells"},
		"shortcode":      {"a.md", []byte("{{< video x >}}"), "shortcodes"},
		"cell option":    {"a.md", []byte("#| eval: true\n1+1"), "shortcodes"},
		"bad meta key":   {"a.md", []byte("---\nengine: jupyter\n---\nx"), "permits only"},
		"bad meta type":  {"a.md", []byte("---\ntoc:\n  - a\n---\nx"), "plain strings"},
		"bad theme":      {"a.md", []byte("---\ntheme: evil\n---\nx"), "unsupported theme"},
		"unsafe attr":    {"a.md", []byte("x {include-before=logo.png}"), "unsafe document attributes"},
		"html cell ok":   {"a.md", []byte("```{=html}\n<b>x</b>\n```"), ""},
		"mermaid ok":     {"a.qmd", []byte("```{mermaid}\ngraph TD;\n```"), ""},
		"zip traversal":  {"a.zip", zips(map[string]string{"../x.md": "x"}), "unsafe"},
		"zip hidden":     {"a.zip", zips(map[string]string{".hidden": "x", "a.md": "x"}), "unsafe"},
		"zip underscore": {"a.zip", zips(map[string]string{"_quarto.yml": "x", "a.md": "x"}), "unsafe"},
		"zip backslash":  {"a.zip", zips(map[string]string{"a\\b.md": "x"}), "unsafe"},
		"zip two docs":   {"a.zip", zips(map[string]string{"a.md": "x", "b.md": "y"}), "one root-level"},
		"zip nested doc": {"a.zip", zips(map[string]string{"dir/a.md": "x"}), "one root-level"},
		"zip bad type":   {"a.zip", zips(map[string]string{"a.md": "x", "run.exe": "y"}), "unsupported file type"},
		"zip dup":        {"a.zip", zips(map[string]string{"a.md": "x", "./a.png": "y", "a.png": "z"}), "duplicate"},
		"zip dup entry":  {"a.zip", zips(map[string]string{"a.md": "x", "index.qmd": "y"}), "one root-level"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Normalize(c.name, c.data, limits)
			if c.want == "" {
				if err != nil {
					t.Fatalf("expected acceptance, got %v", err)
				}
				return
			}
			if got := reason(t, err); !strings.Contains(got, c.want) {
				t.Fatalf("want %q, got %q", c.want, got)
			}
		})
	}
	if _, err := Normalize("big.md", bytes.Repeat([]byte("a"), int(limits.MaxUpload)+1), limits); err == nil {
		t.Fatal("oversized upload accepted")
	}
}

func TestNormalizeKeepsBareDates(t *testing.T) {
	entry, err := documentText([]byte("---\ntitle: T\ndate: 2026-12-10\n---\nx"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(entry), "---\ndate: \"2026-12-10\"\ntitle: T\n---\n\nx") {
		t.Fatalf("date not canonical: %q", entry)
	}
}

func TestNormalizeZipResources(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{"report.md": "# T\n![i](img.png)", "img.png": "png", "data/a.csv": "a,b"} {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	pkg, err := Normalize("p.zip", buf.Bytes(), limits)
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := zip.NewReader(bytes.NewReader(pkg), int64(len(pkg)))
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if strings.Join(names, ",") != "data/a.csv,img.png,index.qmd" {
		t.Fatalf("package contents: %v", names)
	}
}

func TestStandalone(t *testing.T) {
	page := func(body string) string {
		return "<!DOCTYPE html><html><head><title>t</title>" +
			`<script src="https://cdnjs.cloudflare.com/polyfill/v3/polyfill.min.js?features=es6"></script>` +
			"</head><body>" + body + "</body></html>"
	}
	ok, err := Standalone([]byte(page(`<img src="data:image/png;base64,AA" srcset="a 1x, b 2x"><a href="https://example.com">x</a><svg><use xlink:href="#i"/></svg>`)))
	if err != nil {
		t.Fatal(err)
	}
	out := string(ok)
	if strings.Contains(out, "polyfill.min.js") || strings.Contains(out, "srcset") || !strings.Contains(out, "Object.defineProperty(window, name") {
		t.Fatalf("unexpected rewrite: %s", out)
	}
	if !strings.HasPrefix(out, "<!DOCTYPE html>") || !strings.Contains(out, `<a href="https://example.com">`) {
		t.Fatalf("document shape: %s", out)
	}
	for name, body := range map[string]string{
		"iframe":  "<iframe src=\"x\"></iframe>",
		"form":    "<form action=\"/x\"></form>",
		"base":    "<base href=\"/x\">",
		"object":  "<object data=\"x\"></object>",
		"refresh": "<meta http-equiv=\"refresh\" content=\"0;url=/x\">",
		"script":  "<script src=\"https://cdn.example/x.js\"></script>",
		"css":     "<link rel=\"stylesheet\" href=\"style.css\">",
		"img":     "<img src=\"https://example.com/a.png\">",
		"poster":  "<video poster=\"a.jpg\"></video>",
	} {
		if _, err := Standalone([]byte(page(body))); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
	for _, bad := range []string{"<p>no document</p>", "<html><body>no head marker</body></html>"} {
		if _, err := Standalone([]byte(bad)); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
}

func TestRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "quarto")
	os.MkdirAll(dir, 0o750)
	good := "#!/bin/sh\n[ -f _quarto.yml ] || exit 3\n" +
		"cat > index.html <<'EOF'\n<!DOCTYPE html><html><head><title>t</title></head><body><h1>Rendered</h1>" +
		"<script src=\"https://cdnjs.cloudflare.com/polyfill/v3/polyfill.min.js?x=1\"></script></body></html>\nEOF\n"
	if err := os.WriteFile(bin, []byte(good), 0o750); err != nil {
		t.Fatal(err)
	}
	pkg, err := Normalize("a.md", []byte("# Hi\n"), limits)
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{QuartoBin: bin, Timeout: time.Minute, MaxHTML: limits.MaxHTML}
	work := filepath.Join(dir, "work")
	os.MkdirAll(work, 0o750)
	out, err := Run(context.Background(), work, pkg, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "<h1>Rendered</h1>") || strings.Contains(string(out), "polyfill.min.js") {
		t.Fatalf("render output: %s", out)
	}
	cfg, _ := os.ReadFile(filepath.Join(work, "source", "_quarto.yml"))
	if !strings.Contains(string(cfg), "enabled: false") || strings.Contains(string(cfg), "mathjax") {
		t.Fatalf("quarto config without vendor dir: %s", cfg)
	}

	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 'boom: deno failed' >&2\nexit 1\n"), 0o750); err != nil {
		t.Fatal(err)
	}
	_, err = Run(context.Background(), filepath.Join(dir, "work2"), pkg, opts)
	if err == nil || !strings.Contains(err.Error(), "boom: deno failed") {
		t.Fatalf("render failure must surface the log: %v", err)
	}
	if _, err = Run(context.Background(), filepath.Join(dir, "work3"), []byte("<html></html>"), opts); err == nil {
		t.Fatal("a raw page is not a renderable package")
	}
}

// Where the wrapper is on PATH, Quarto runs under it; otherwise it runs as is.
func TestRunUsesTheOfflineWrapperWhenPresent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub")
	}
	dir := t.TempDir()
	pkg, err := Normalize("a.md", []byte("# Hi\n"), limits)
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{QuartoBin: filepath.Join(dir, "quarto"), Timeout: time.Minute, MaxHTML: limits.MaxHTML}
	script := "#!/bin/sh\nprintf '<!DOCTYPE html><html><head><title>t</title></head><body><p>ok</p></body></html>' > index.html\n"
	if err := os.WriteFile(opts.QuartoBin, []byte(script), 0o750); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "wrapped")
	// A wrapper that records the call and then runs the command it was given.
	wrapper := "#!/bin/sh\ntouch \"" + marker + "\"\nexec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "offline"), []byte(wrapper), 0o750); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", dir) // the renderer sets HOME=/tmp for Quarto; keep the test hermetic

	opts.Wrapper = "offline"
	if _, err := Run(context.Background(), filepath.Join(dir, "w1"), pkg, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("the wrapper was on PATH but did not run")
	}
	os.Remove(marker)
	opts.Wrapper = "not-installed"
	if _, err := Run(context.Background(), filepath.Join(dir, "w2"), pkg, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("an absent wrapper must not be invented")
	}
}
