// Package render turns a submitted document into a normalized source package
// and renders it to a single self-contained HTML file with Quarto. It is a
// port of the reference publisher's source.py, html.py and render.py.
package render

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Limits bound what a source package may contain.
type Limits struct {
	MaxUpload int64 // largest accepted upload, in bytes
	MaxUnpack int64 // largest total unpacked size, in bytes
	MaxFiles  int   // most ZIP entries
	MaxHTML   int64 // largest rendered page, in bytes
}

var allowedSuffixes = map[string]bool{
	".md": true, ".qmd": true, ".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
	".svg": true, ".css": true, ".js": true, ".json": true, ".csv": true, ".woff": true, ".woff2": true,
	".ttf": true, ".ico": true,
}

var metadataKeys = map[string]bool{
	"title": true, "subtitle": true, "author": true, "date": true, "lang": true, "toc": true,
	"toc-depth": true, "number-sections": true, "theme": true,
}

var themes = map[string]bool{
	"default": true, "cosmo": true, "flatly": true, "darkly": true, "litera": true, "lumen": true,
	"simplex": true, "journal": true,
}

var (
	frontMatterRe = regexp.MustCompile(`(?s)^---\r?\n(.*?)\r?\n(?:---|\.\.\.)[^\S\r\n]*\r?\n`)
	shortcodeRe   = regexp.MustCompile(`\{\{<`)
	cellOptionRe  = regexp.MustCompile(`(?m)^[^\S\n]*#\|`)
	// fenceRe matches the opening of a fenced code block that carries a brace
	// attribute; the rest of the line is inspected in code because RE2 has
	// no lookahead.
	fenceRe      = regexp.MustCompile("(?m)^[^\\S\n]*`{3,}[^\\S\n]*\\{([^\n]*)")
	unsafeAttrRe = regexp.MustCompile(`\{[^}\n]*(?:include-before|include-after|filter=|engine=|include-in-header)`)
	langRe       = regexp.MustCompile(`^[a-z]{2,3}(?:-[A-Za-z]{2,8})?$`)
)

// EntryName is the single document inside a normalized package.
const EntryName = "index.qmd"

// InvalidSource marks a rejected submission; its message is safe to show.
type InvalidSource struct{ Reason string }

func (e *InvalidSource) Error() string { return e.Reason }

func invalid(format string, args ...any) error {
	return &InvalidSource{Reason: fmt.Sprintf(format, args...)}
}

// documentText validates a markdown/qmd document and rewrites its front
// matter into a canonical form. No project hooks may survive this step.
func documentText(data []byte) ([]byte, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if !utf8.Valid(data) {
		return nil, invalid("document must use UTF-8")
	}
	text := string(data)
	meta := map[string]any{}
	if strings.HasPrefix(text, "---\n") || strings.HasPrefix(text, "---\r\n") {
		m := frontMatterRe.FindStringSubmatch(text)
		if m == nil || len(m[1]) > 16384 {
			return nil, invalid("invalid or oversized YAML front matter")
		}
		var parsed any
		if err := yaml.Unmarshal([]byte(m[1]), &parsed); err != nil {
			return nil, invalid("invalid YAML front matter")
		}
		node, ok := parsed.(map[string]any)
		if !ok {
			if parsed != nil {
				return nil, invalid("front matter must be a mapping")
			}
			node = map[string]any{}
		}
		keys := make([]string, 0, len(node))
		for k := range node {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !metadataKeys[k] {
				return nil, invalid("front matter permits only: %s", joinSorted(metadataKeys))
			}
			// YAML reads a bare date as a timestamp; keep it as its ISO text.
			if stamp, ok := node[k].(time.Time); ok {
				node[k] = stamp.Format("2006-01-02")
			}
			switch node[k].(type) {
			case string, int, bool:
			default:
				return nil, invalid("metadata values must be plain strings, integers, booleans or dates")
			}
		}
		if theme, ok := node["theme"].(string); ok && !themes[theme] {
			return nil, invalid("unsupported theme")
		}
		if lang, ok := node["lang"].(string); ok && !langRe.MatchString(lang) {
			return nil, invalid("invalid language")
		}
		if len(node) > 0 {
			meta = node
		}
		text = text[len(m[0]):]
	}
	// Shortcodes can execute or include; cell options can select other engines.
	if shortcodeRe.MatchString(text) || cellOptionRe.MatchString(text) {
		return nil, invalid("Quarto shortcodes and code-cell options are disabled")
	}
	for _, m := range fenceRe.FindAllStringSubmatch(text, -1) {
		end := strings.IndexByte(m[1], '}')
		if end < 0 {
			return nil, invalid("executable code cells are disabled; use ordinary fenced code blocks")
		}
		switch info := strings.TrimSpace(m[1][:end]); info {
		case "=html", "mermaid":
		default:
			return nil, invalid("executable code cells are disabled; use ordinary fenced code blocks")
		}
	}
	if unsafeAttrRe.MatchString(text) {
		return nil, invalid("unsafe document attributes")
	}
	dump, err := dumpYAML(meta)
	if err != nil {
		return nil, err
	}
	return []byte("---\n" + string(dump) + "---\n\n" + text), nil
}

func joinSorted(m map[string]bool) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

// dumpYAML writes a mapping with deterministic key order.
func dumpYAML(meta map[string]any) ([]byte, error) {
	keys := make([]string, 0, len(meta))
	for k := range meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	mapping := &yaml.Node{Kind: yaml.MappingNode}
	for _, k := range keys {
		mapping.Content = append(mapping.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: yamlTag(meta[k]), Value: fmt.Sprint(meta[k])},
		)
	}
	doc := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{mapping}}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), enc.Close()
}

func yamlTag(v any) string {
	switch v.(type) {
	case int:
		return "!!int"
	case bool:
		return "!!bool"
	default:
		return "!!str"
	}
}

func checkZipPath(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\x00\\:") {
		return "", invalid("unsafe or hidden package path")
	}
	clean := path.Clean(name)
	if strings.HasPrefix(name, "/") || clean == "." || clean == "/" {
		return "", invalid("unsafe or hidden package path")
	}
	for i, part := range strings.Split(clean, "/") {
		if part == ".." || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") || (i == 0 && part == "publisher-vendor") {
			return "", invalid("unsafe or hidden package path")
		}
	}
	return clean, nil
}

// Normalize validates an upload and packs it: a .md or .qmd file becomes a
// one-entry package, a .zip is checked entry by entry. The result always
// holds the document as index.qmd plus its local resources.
func Normalize(filename string, data []byte, l Limits) ([]byte, error) {
	if len(data) == 0 {
		return nil, invalid("empty file")
	}
	if int64(len(data)) > l.MaxUpload {
		return nil, invalid("upload exceeds %d MiB", l.MaxUpload>>20)
	}
	files := map[string][]byte{}
	switch suffix := strings.ToLower(path.Ext(filename)); suffix {
	case ".md", ".qmd":
		doc, err := documentText(data)
		if err != nil {
			return nil, err
		}
		files[EntryName] = doc
	case ".zip":
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, invalid("invalid ZIP")
		}
		if len(zr.File) > l.MaxFiles {
			return nil, invalid("package exceeds %d entries", l.MaxFiles)
		}
		var total int64
		for _, f := range zr.File {
			clean, err := checkZipPath(f.Name)
			if err != nil {
				return nil, err
			}
			if f.FileInfo().IsDir() {
				continue
			}
			if !f.Mode().IsRegular() {
				return nil, invalid("only regular files are permitted")
			}
			if !allowedSuffixes[strings.ToLower(path.Ext(clean))] {
				return nil, invalid("unsupported file type")
			}
			if _, dup := files[clean]; dup {
				return nil, invalid("duplicate path")
			}
			total += int64(f.UncompressedSize64)
			if total > l.MaxUnpack {
				return nil, invalid("oversized or encrypted package")
			}
			if f.Flags&0x1 != 0 {
				return nil, invalid("oversized or encrypted package")
			}
			rc, err := f.Open()
			if err != nil {
				return nil, invalid("invalid ZIP")
			}
			content, err := io.ReadAll(rc)
			rc.Close()
			// A checksum mismatch surfaces here: the reader verifies CRC-32 at EOF.
			if err != nil || int64(len(content)) != int64(f.UncompressedSize64) {
				return nil, invalid("invalid ZIP entry size")
			}
			files[clean] = content
		}
		var entries []string
		for name := range files {
			switch strings.ToLower(path.Ext(name)) {
			case ".md", ".qmd":
				entries = append(entries, name)
			}
		}
		if len(entries) != 1 || strings.Contains(entries[0], "/") {
			return nil, invalid("ZIP must contain one root-level .md or .qmd document")
		}
		doc, err := documentText(files[entries[0]])
		if err != nil {
			return nil, err
		}
		delete(files, entries[0])
		if _, dup := files[EntryName]; dup {
			return nil, invalid("duplicate entry document")
		}
		files[EntryName] = doc
	default:
		return nil, invalid("upload .md, .qmd or .zip")
	}
	return writeZip(files)
}

// NormalizeHTML validates a raw HTML page: it is published as is, so it must
// already satisfy the same rules as a rendered document.
func NormalizeHTML(data []byte, l Limits) ([]byte, error) {
	if len(data) == 0 {
		return nil, invalid("empty file")
	}
	if int64(len(data)) > l.MaxHTML {
		return nil, invalid("HTML exceeds %d MiB", l.MaxHTML>>20)
	}
	return Standalone(data)
}

// writeZip produces a byte-identical package for identical input.
func writeZip(files map[string][]byte) ([]byte, error) {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, n := range names {
		h := &zip.FileHeader{Name: n, Method: zip.Deflate, Modified: stamp}
		h.SetMode(0o644)
		w, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(files[n]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// PackageTitle reads the display title without rendering anything.
func PackageTitle(pkg []byte) string {
	text, err := ReadEntry(pkg)
	if err != nil || !strings.HasPrefix(string(text), "---\n") {
		return ""
	}
	m := frontMatterRe.FindStringSubmatch(string(text))
	if m == nil {
		return ""
	}
	var meta struct {
		Title string `yaml:"title"`
	}
	if err := yaml.Unmarshal([]byte(m[1]), &meta); err != nil {
		return ""
	}
	return truncate(meta.Title, 200)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// IsPackage reports whether a stored source is a ZIP package rather than a
// raw HTML page. Markdown is always packaged, so the magic bytes decide.
func IsPackage(source []byte) bool {
	return len(source) >= 4 && source[0] == 'P' && source[1] == 'K' && source[2] == 3 && source[3] == 4
}

var errNoEntry = errors.New("package has no entry document")

// ReadEntry returns the entry document of a package.
func ReadEntry(pkg []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(pkg), int64(len(pkg)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if f.Name != EntryName {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(rc)
	}
	return nil, errNoEntry
}
