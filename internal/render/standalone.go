package render

import (
	"bytes"
	"strings"

	"golang.org/x/net/html"
)

// storageShim replaces localStorage/sessionStorage with page-local memory.
// The reader serves documents in a sandbox without same-origin access, where
// touching the real storage throws; Quarto's theme and Mermaid initialization
// read it unconditionally.
const storageShim = `(() => {
  for (const name of ['localStorage', 'sessionStorage']) {
    const values = new Map();
    const storage = {
      getItem: key => values.has(String(key)) ? values.get(String(key)) : null,
      setItem: (key, value) => values.set(String(key), String(value)),
      removeItem: key => values.delete(String(key)), clear: () => values.clear(),
      key: index => Array.from(values.keys())[index] ?? null,
      get length() { return values.size; }
    };
    Object.defineProperty(window, name, {value: storage});
  }
})();`

const polyfillPrefix = "https://cdnjs.cloudflare.com/polyfill/v3/polyfill.min.js?"

var disabledTags = map[string]bool{
	"iframe": true, "frame": true, "object": true, "embed": true, "form": true, "base": true,
}

// Standalone checks that a rendered page is fully self-contained and inert
// (no frames, forms or external resources), which is what makes it safe to
// serve under a sandboxing CSP, and returns the rewritten document.
func Standalone(content []byte) ([]byte, error) {
	if !hasTag(content, "<html") || !hasTag(content, "<head") {
		return nil, invalid("renderer did not produce a full HTML document")
	}
	doc, err := html.Parse(bytes.NewReader(content))
	if err != nil {
		return nil, invalid("renderer produced unparsable HTML")
	}
	head := findHead(doc)
	if head == nil {
		return nil, invalid("renderer did not produce a full HTML document")
	}
	drop, err := collect(doc, nil)
	if err != nil {
		return nil, err
	}
	for _, child := range drop {
		if p := child.Parent; p != nil {
			p.RemoveChild(child)
		}
	}
	shim := &html.Node{Type: html.ElementNode, Data: "script"}
	shim.AppendChild(&html.Node{Type: html.TextNode, Data: storageShim})
	head.InsertBefore(shim, head.FirstChild)

	var buf bytes.Buffer
	if err := html.Render(&buf, doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func hasTag(content []byte, tag string) bool {
	return bytes.Contains(bytes.ToLower(content), []byte(tag))
}

func findHead(n *html.Node) *html.Node {
	if n.Type == html.ElementNode && n.Data == "head" {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if h := findHead(c); h != nil {
			return h
		}
	}
	return nil
}

// collect validates every element under n and returns the nodes to drop.
func collect(n *html.Node, drop []*html.Node) ([]*html.Node, error) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		var err error
		if drop, err = collect(c, drop); err != nil {
			return nil, err
		}
	}
	if n.Type != html.ElementNode {
		return drop, nil
	}
	if disabledTags[n.Data] {
		return nil, invalid("%s is disabled in autonomous documents", n.Data)
	}
	if n.Data == "meta" && strings.EqualFold(attr(n, "http-equiv"), "refresh") {
		return nil, invalid("automatic page navigation is disabled")
	}
	// Pandoc adds an obsolete polyfill even with a local MathJax; removing it
	// avoids an otherwise blocked CDN request.
	if n.Data == "script" && strings.HasPrefix(attr(n, "src"), polyfillPrefix) {
		return append(drop, n), nil
	}
	// The src attribute already carries the embedded image.
	if hasAttr(n, "srcset") {
		removeAttr(n, "srcset")
	}
	for _, name := range []string{"src", "poster", "href", "xlink:href"} {
		value, ok := lookup(n, name)
		// Ordinary links may point anywhere; everything else must be embedded.
		if !ok || (n.Data == "a" && name == "href") {
			continue
		}
		if !strings.HasPrefix(value, "data:") && !strings.HasPrefix(value, "#") {
			return nil, invalid("resource is not embedded: %s[%s]", n.Data, name)
		}
	}
	return drop, nil
}

func attr(n *html.Node, name string) string {
	v, _ := lookup(n, name)
	return v
}

func hasAttr(n *html.Node, name string) bool {
	_, ok := lookup(n, name)
	return ok
}

func lookup(n *html.Node, name string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val, true
		}
	}
	return "", false
}

func removeAttr(n *html.Node, name string) {
	for i, a := range n.Attr {
		if a.Key == name {
			n.Attr = append(n.Attr[:i], n.Attr[i+1:]...)
			return
		}
	}
}
