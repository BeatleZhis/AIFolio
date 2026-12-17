package web

import (
	_ "embed"
	"encoding/base64"
	"net/http"
	"regexp"
)

// The brand icons are embedded, so the binary stays one file. The dashboard
// and the login page link the SVG and the ICO by path; published pages get the
// icon inline, because the reader is sandboxed with img-src data: (see
// faviconLink and decorate).
//
//go:embed static/favicon.svg
var faviconSVG []byte

//go:embed static/favicon.ico
var faviconICO []byte

//go:embed static/favicon-32.png
var favicon32PNG []byte

//go:embed static/apple-touch-icon.png
var appleTouchIcon []byte

// faviconLink is the icon a published page carries in its <head>: a 32px PNG as
// a data URL, so no request leaves the sandboxed document and the icon works
// on every host that serves documents.
var faviconLink = `<link rel="icon" type="image/png" href="data:image/png;base64,` +
	base64.StdEncoding.EncodeToString(favicon32PNG) + `">`

// iconRegexp recognizes an icon link the document already has: an author's own
// favicon must not be replaced by ours.
var iconRegexp = regexp.MustCompile(`(?i)rel\s*=\s*["']?(?:(?:shortcut\s+)?icon|apple-touch-icon)`)

// staticAsset serves one embedded file with a day of cache: the icons change
// with releases, and a day of staleness costs nothing.
func staticAsset(body []byte, contentType string) http.HandlerFunc {
	return func(res http.ResponseWriter, r *http.Request) {
		res.Header().Set("Content-Type", contentType)
		res.Header().Set("Cache-Control", "public, max-age=86400")
		res.Header().Set("X-Content-Type-Options", "nosniff")
		res.WriteHeader(http.StatusOK)
		_, _ = res.Write(body)
	}
}
