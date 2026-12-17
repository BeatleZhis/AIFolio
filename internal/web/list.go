package web

import (
	"net/http"
	"sort"
	"strings"

	"github.com/BeatleZhis/AIFolio/internal/artifacts"
	"github.com/BeatleZhis/AIFolio/internal/domain"
)

const (
	// listPageSize is how many artifacts the table shows.
	listPageSize = 200
	// listScanLimit bounds how far the page walks the owner's artifacts: the
	// state filter defaults to active, and closed ones must not push active
	// ones out of reach.
	listScanLimit = 2000
)

// listView is the state of the artifact list: filters, sort and counts. It is
// read from the query string so a filtered list can be bookmarked or shared.
type listView struct {
	State     string // active (default), closed, all
	Format    string // "", markdown, html, qmd
	Published string // "", yes, no
	Query     string
	Sort      string // updated (default), title
	Dir       string // desc (default), asc
	Filtered  bool   // a filter narrows the list (state included)
	Reset     bool   // filtered or non-default sort: the page offers a reset
	Shown     int
	Matched   int
	All       int
	Closed    int
	Truncated bool
}

// parseListQuery reads the list view from the query string; unknown values
// fall back to the defaults, so a hand-edited URL never surprises.
func parseListQuery(r *http.Request) listView {
	q := r.URL.Query()
	v := listView{State: "active", Sort: "updated", Dir: "desc", Query: strings.TrimSpace(q.Get("q"))}
	switch q.Get("state") {
	case "closed", "all":
		v.State = q.Get("state")
	}
	switch domain.Format(q.Get("format")) {
	case domain.FormatMarkdown, domain.FormatHTML, domain.FormatQuarto:
		v.Format = q.Get("format")
	}
	switch q.Get("published") {
	case "yes", "no":
		v.Published = q.Get("published")
	}
	if q.Get("sort") == "title" {
		v.Sort = "title"
		v.Dir = "asc" // names read А→Я unless the direction says otherwise
	}
	if d := q.Get("dir"); d == "asc" || d == "desc" {
		v.Dir = d
	}
	v.Filtered = v.State != "active" || v.Format != "" || v.Published != "" || v.Query != ""
	v.Reset = v.Filtered || v.Sort != "updated" || v.Dir != "desc"
	return v
}

// applyListFilters keeps the artifacts the view asks for. Closed means the
// link is closed (soft-deleted); a filter on publication is about Published.
func applyListFilters(items []artifacts.ArtifactInfo, v listView) []artifacts.ArtifactInfo {
	needle := strings.ToLower(v.Query)
	out := make([]artifacts.ArtifactInfo, 0, len(items))
	for _, a := range items {
		if v.State == "active" && a.Deleted || v.State == "closed" && !a.Deleted {
			continue
		}
		if v.Format != "" && string(a.Format) != v.Format {
			continue
		}
		if v.Published == "yes" && !a.Published || v.Published == "no" && a.Published {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(a.Title), needle) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// sortArtifacts orders the list by title (case-insensitive) or by update time.
// UpdatedAt has second precision, so equal stamps keep the database order (the
// list comes newest-first) instead of being shuffled by an arbitrary tie-break;
// titles fall back to the id so equal names have a stable order. It must run
// before UpdatedAt is turned into a display stamp: RFC 3339 UTC strings sort as
// text.
func sortArtifacts(items []artifacts.ArtifactInfo, by, dir string) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if by == "title" {
			x, y := strings.ToLower(a.Title), strings.ToLower(b.Title)
			if x != y {
				if dir == "asc" {
					return x < y
				}
				return x > y
			}
			if a.ArtifactID != b.ArtifactID {
				if dir == "asc" {
					return a.ArtifactID < b.ArtifactID
				}
				return a.ArtifactID > b.ArtifactID
			}
			return false
		}
		if a.UpdatedAt == b.UpdatedAt {
			return false
		}
		if dir == "asc" {
			return a.UpdatedAt < b.UpdatedAt
		}
		return a.UpdatedAt > b.UpdatedAt
	})
}
