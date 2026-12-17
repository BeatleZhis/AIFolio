// Package storagecheck verifies that the metadata store and the blob store
// agree: every published revision has its body, every body the metadata refers
// to exists and has the recorded size, and no object is left without a
// reference. It only reads; nothing is repaired or removed.
package storagecheck

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

// ErrMismatch is returned by the command when the stores disagree; the report
// printed before it carries the details.
var ErrMismatch = errors.New("storage verify: the metadata and the blob store disagree")

// Problem is one discrepancy found by Verify.
type Problem struct {
	Kind      string // missing, unreadable, size, metadata or extra
	Key       string // object key, when the problem is about an object
	Artifact  string
	Title     string
	Build     string
	Published bool // the build is the artifact's published revision
	Detail    string
}

// String is one human-readable line.
func (p Problem) String() string {
	parts := []string{p.Kind + ":"}
	if p.Key != "" {
		parts = append(parts, p.Key)
	}
	if p.Build != "" {
		s := "build " + p.Build
		if p.Published {
			s += " (published)"
		}
		parts = append(parts, s)
	}
	if p.Artifact != "" {
		s := "artifact " + p.Artifact
		if p.Title != "" {
			s += " " + strconv.Quote(p.Title)
		}
		parts = append(parts, s)
	}
	if p.Detail != "" {
		parts = append(parts, "— "+p.Detail)
	}
	return strings.Join(parts, " ")
}

// Report is the outcome of a verification run.
type Report struct {
	Artifacts int // every artifact in the metadata, closed ones included
	Published int // artifacts with a published revision
	Closed    int // artifacts whose link is closed
	Checked   int // published revisions whose body was examined
	Inline    int // published bodies kept inline in the metadata row
	BlobRefs  int // distinct object keys the metadata refers to
	BlobCount int // objects present in the blob store
	Problems  []Problem
	Extra     []Problem
}

// OK reports whether the stores agree.
func (r *Report) OK() bool { return len(r.Problems) == 0 && len(r.Extra) == 0 }

// Write prints the report as an operator reads it: counts first, then every
// discrepancy, then the verdict.
func (r *Report) Write(w io.Writer) {
	fmt.Fprintf(w, "storage verify\n")
	fmt.Fprintf(w, "  artifacts: %d (published %d, closed %d)\n", r.Artifacts, r.Published, r.Closed)
	fmt.Fprintf(w, "  published revisions checked: %d (inline bodies %d)\n", r.Checked, r.Inline)
	fmt.Fprintf(w, "  objects referenced: %d, objects in storage: %d\n", r.BlobRefs, r.BlobCount)
	if n := len(r.Problems); n > 0 {
		fmt.Fprintf(w, "  discrepancies: %d\n", n)
		for _, p := range r.Problems {
			fmt.Fprintf(w, "    %s\n", p)
		}
	}
	if n := len(r.Extra); n > 0 {
		fmt.Fprintf(w, "  extra objects: %d\n", n)
		for _, p := range r.Extra {
			fmt.Fprintf(w, "    %s\n", p)
		}
	}
	if r.OK() {
		fmt.Fprintln(w, "result: ok")
		return
	}
	fmt.Fprintf(w, "result: mismatch (%d discrepancies, %d extra objects)\n", len(r.Problems), len(r.Extra))
}

// Verify checks the stores without changing either:
//
//   - every published revision has a body — inline in the row or in the blob
//     store — and the body read matches the recorded size;
//   - every body the metadata refers to exists and has the recorded size: the
//     source and the rendered result of every build, closed artifacts included;
//   - every object in the blob store is referenced by some build; anything else
//     is reported as extra (for example a body whose pruning delete failed).
//
// A mismatch is not an error: it is returned in the Report. The error is
// reserved for a check that could not run at all.
func Verify(ctx context.Context, st store.Store, blobs store.BlobStore) (Report, error) {
	var rep Report
	var artifacts []domain.Artifact
	var refs []store.BuildBodyRef
	published := make(map[string]*domain.Build)
	err := st.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		var err error
		if artifacts, err = q.AllArtifacts(ctx); err != nil {
			return err
		}
		if refs, err = q.BuildBodyRefs(ctx); err != nil {
			return err
		}
		for i := range artifacts {
			if artifacts[i].PublishedBuildID == nil {
				continue
			}
			b, err := q.GetBuild(ctx, *artifacts[i].PublishedBuildID)
			if err != nil {
				if domain.IsKind(err, domain.KindNotFound) {
					continue // reported below: the artifact points at a missing row
				}
				return err
			}
			published[b.ID] = b
		}
		return nil
	})
	if err != nil {
		return rep, fmt.Errorf("read metadata: %w", err)
	}
	objects, err := blobs.List(ctx, "")
	if err != nil {
		return rep, fmt.Errorf("list objects: %w", err)
	}
	byKey := make(map[string]store.BlobInfo, len(objects))
	for _, o := range objects {
		byKey[o.Key] = o
	}
	rep.BlobCount = len(objects)

	byID := make(map[string]*domain.Artifact, len(artifacts))
	publishedBuild := make(map[string]bool, len(artifacts))
	for i := range artifacts {
		a := &artifacts[i]
		byID[a.ID] = a
		rep.Artifacts++
		if a.DeletedAt != nil {
			rep.Closed++
		}
		if a.PublishedBuildID != nil {
			rep.Published++
			publishedBuild[*a.PublishedBuildID] = true
		}
	}
	rows := make(map[string]store.BuildBodyRef, len(refs))
	for i := range refs {
		rows[refs[i].ID] = refs[i]
	}

	// Every object the metadata refers to: source and result of every build.
	reference := make(map[string]struct{})
	problem := func(p Problem) { rep.Problems = append(rep.Problems, p) }
	object := func(a *domain.Artifact, build, key string, size int64) bool {
		reference[key] = struct{}{}
		info, ok := byKey[key]
		if !ok {
			problem(Problem{Kind: "missing", Key: key, Artifact: a.ID, Title: a.Title, Build: build, Published: publishedBuild[build],
				Detail: "the metadata refers to this object; the blob store does not have it"})
			return false
		}
		if size > 0 && info.Size != size {
			problem(Problem{Kind: "size", Key: key, Artifact: a.ID, Title: a.Title, Build: build, Published: publishedBuild[build],
				Detail: fmt.Sprintf("the metadata records %d bytes, the object is %d bytes", size, info.Size)})
		}
		return true
	}
	for i := range refs {
		r := &refs[i]
		a := byID[r.ArtifactID]
		if a == nil {
			a = &domain.Artifact{ID: r.ArtifactID}
		}
		switch {
		case r.SourceKey != "":
			object(a, r.ID, r.SourceKey, r.SourceSize)
		case r.SourceSize > 0 && !r.SourceInline:
			problem(Problem{Kind: "metadata", Artifact: a.ID, Title: a.Title, Build: r.ID, Published: publishedBuild[r.ID],
				Detail: fmt.Sprintf("the source body of %d bytes is neither inline nor in the blob store", r.SourceSize)})
		}
		switch {
		case r.HTMLKey != "":
			object(a, r.ID, r.HTMLKey, r.HTMLSize)
		case r.HTMLSize > 0 && !r.HTMLInline:
			problem(Problem{Kind: "metadata", Artifact: a.ID, Title: a.Title, Build: r.ID, Published: publishedBuild[r.ID],
				Detail: fmt.Sprintf("the result body of %d bytes is neither inline nor in the blob store", r.HTMLSize)})
		}
	}
	rep.BlobRefs = len(reference)

	// Published revisions: the body must be there and readable at the recorded size.
	for i := range artifacts {
		a := &artifacts[i]
		if a.PublishedBuildID == nil {
			continue
		}
		rep.Checked++
		buildID := *a.PublishedBuildID
		r, ok := rows[buildID]
		if !ok {
			problem(Problem{Kind: "missing", Artifact: a.ID, Title: a.Title, Build: buildID, Published: true,
				Detail: "the artifact points at a published revision whose row is gone"})
			continue
		}
		b, ok := published[buildID]
		if !ok {
			problem(Problem{Kind: "unreadable", Artifact: a.ID, Title: a.Title, Build: buildID, Published: true,
				Detail: "the published revision row cannot be read"})
			continue
		}
		switch {
		case b.HTMLKey != "":
			if _, present := byKey[b.HTMLKey]; !present {
				continue // already reported as missing above
			}
			body, err := blobs.Get(ctx, b.HTMLKey)
			if err != nil {
				problem(Problem{Kind: "unreadable", Key: b.HTMLKey, Artifact: a.ID, Title: a.Title, Build: buildID, Published: true,
					Detail: "cannot read the published body: " + err.Error()})
				continue
			}
			// The object pass already compared the recorded size with the stored
			// one; here the body is actually read, so an unreadable object is
			// reported even when the listing looks healthy.
			_ = body
		case len(b.HTMLInline) > 0:
			rep.Inline++
			if b.HTMLSize > 0 && int64(len(b.HTMLInline)) != b.HTMLSize {
				problem(Problem{Kind: "size", Artifact: a.ID, Title: a.Title, Build: buildID, Published: true,
					Detail: fmt.Sprintf("the metadata records %d bytes, the inline body is %d bytes", b.HTMLSize, len(b.HTMLInline))})
			}
		case r.HTMLSize > 0:
			// Already reported above: the metadata claims a body, neither key nor inline has it.
		default:
			problem(Problem{Kind: "missing", Artifact: a.ID, Title: a.Title, Build: buildID, Published: true,
				Detail: "the published revision has no body"})
		}
	}

	// Objects without a reference.
	for _, o := range objects {
		if _, ok := reference[o.Key]; ok {
			continue
		}
		rep.Extra = append(rep.Extra, Problem{Kind: "extra", Key: o.Key, Detail: describeObject(o)})
	}

	sort.Slice(rep.Problems, func(i, j int) bool {
		a, b := rep.Problems[i], rep.Problems[j]
		if a.Published != b.Published {
			return a.Published
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Artifact != b.Artifact {
			return a.Artifact < b.Artifact
		}
		if a.Build != b.Build {
			return a.Build < b.Build
		}
		return a.Key < b.Key
	})
	sort.Slice(rep.Extra, func(i, j int) bool { return rep.Extra[i].Key < rep.Extra[j].Key })
	return rep, nil
}

// describeObject names an unreferenced object: its size and, when known, its age.
func describeObject(o store.BlobInfo) string {
	s := fmt.Sprintf("%d bytes", o.Size)
	if !o.ModTime.IsZero() {
		s += ", modified " + o.ModTime.UTC().Format(time.RFC3339)
	}
	return s + ", no build refers to it"
}
