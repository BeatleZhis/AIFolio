package web

import (
	"net/http"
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
	page, etag, err := w.d.Svc.Read(r.Context(), r.PathValue("id"))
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
	h.Set("Content-Length", strconv.Itoa(len(page)))
	res.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = res.Write(page)
}
