package storagecheck

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

type fixture struct {
	t     *testing.T
	ctx   context.Context
	st    store.Store
	blobs store.BlobStore
	now   time.Time
	user  string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, store.MetaConfig{Driver: "sqlite", SQLitePath: filepath.Join(dir, "meta.db")})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	blobs, err := store.NewDiskBlobs(filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f := &fixture{t: t, ctx: ctx, st: st, blobs: blobs, now: time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC), user: domain.NewID()}
	if err := st.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		_, err := q.UpsertUser(ctx, &domain.User{ID: f.user, Email: "alice@example.com", DisplayName: "Alice",
			Roles: []domain.Role{domain.RoleAdmin}, CreatedAt: f.now})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) artifact(title string, format domain.Format, publishedBuild string, closed bool) string {
	f.t.Helper()
	id := domain.NewID()
	now := f.now
	a := &domain.Artifact{ID: id, OwnerID: f.user, ConnectionID: "test", Title: title, Format: format,
		Visibility: domain.VisibilityLink, Version: 1, CreatedAt: now, UpdatedAt: now}
	if publishedBuild != "" {
		a.PublishedBuildID = &publishedBuild
	}
	if closed {
		a.DeletedAt = &now
	}
	if err := f.st.InTx(f.ctx, func(ctx context.Context, q *store.Q) error { return q.InsertArtifact(ctx, a) }); err != nil {
		f.t.Fatal(err)
	}
	return id
}

type buildOpts struct {
	id           string
	artifactID   string
	status       domain.BuildStatus
	sourceKey    string
	sourceInline []byte
	sourceSize   int64
	htmlKey      string
	htmlInline   []byte
	htmlSize     int64
}

func (f *fixture) build(o buildOpts) string {
	f.t.Helper()
	if o.id == "" {
		o.id = domain.NewID()
	}
	if o.status == "" {
		o.status = domain.BuildSucceeded
	}
	b := &domain.Build{ID: o.id, ArtifactID: o.artifactID, Status: o.status, SourceKey: o.sourceKey, SourceInline: o.sourceInline,
		SourceSize: o.sourceSize, HTMLKey: o.htmlKey, HTMLInline: o.htmlInline, HTMLSize: o.htmlSize,
		SHA256: "sha", Idempotency: "test:" + o.id, RequestHash: "req", CreatedAt: f.now}
	if err := f.st.InTx(f.ctx, func(ctx context.Context, q *store.Q) error { return q.InsertBuild(ctx, b) }); err != nil {
		f.t.Fatal(err)
	}
	return o.id
}

func (f *fixture) blob(key, body string) {
	f.t.Helper()
	if _, err := f.blobs.Put(f.ctx, key, strings.NewReader(body)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) verify() Report {
	f.t.Helper()
	rep, err := Verify(f.ctx, f.st, f.blobs)
	if err != nil {
		f.t.Fatalf("Verify: %v", err)
	}
	return rep
}

// exerciseVerify walks the basic scenarios against any storage preset: a clean
// store, an object nobody refers to, and a lost published body. Integration
// tests for Postgres and S3 call it too.
func exerciseVerify(t *testing.T, st store.Store, blobs store.BlobStore) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	user, b, a := domain.NewID(), domain.NewID(), domain.NewID()
	sourceKey, htmlKey := "documents/"+a+"/"+b+"/source.qmd", "results/"+b+"/index.html"
	if err := st.InTx(ctx, func(ctx context.Context, q *store.Q) error {
		if _, err := q.UpsertUser(ctx, &domain.User{ID: user, Email: "alice@example.com", DisplayName: "Alice", CreatedAt: now}); err != nil {
			return err
		}
		if err := q.InsertArtifact(ctx, &domain.Artifact{ID: a, OwnerID: user, ConnectionID: "c", Title: "Отчёт",
			Format: domain.FormatMarkdown, Visibility: domain.VisibilityLink, Version: 1, PublishedBuildID: &b,
			CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		return q.InsertBuild(ctx, &domain.Build{ID: b, ArtifactID: a, Status: domain.BuildSucceeded,
			SourceKey: sourceKey, SourceSize: 10, HTMLKey: htmlKey, HTMLSize: 20,
			SHA256: "sha", Idempotency: "test:" + b, RequestHash: "req", CreatedAt: now})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := blobs.Put(ctx, sourceKey, strings.NewReader("0123456789")); err != nil {
		t.Fatal(err)
	}
	if _, err := blobs.Put(ctx, htmlKey, strings.NewReader(strings.Repeat("h", 20))); err != nil {
		t.Fatal(err)
	}
	rep, err := Verify(ctx, st, blobs)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() || rep.Checked != 1 || rep.BlobRefs != 2 || rep.BlobCount != 2 {
		t.Fatalf("clean store: %+v", rep)
	}
	if _, err := blobs.Put(ctx, "results/orphan/index.html", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	if rep, err = Verify(ctx, st, blobs); err != nil {
		t.Fatal(err)
	} else if rep.OK() || len(rep.Extra) != 1 || rep.Extra[0].Key != "results/orphan/index.html" {
		t.Fatalf("extra object: %+v", rep)
	}
	if err := blobs.Delete(ctx, htmlKey); err != nil {
		t.Fatal(err)
	}
	if rep, err = Verify(ctx, st, blobs); err != nil {
		t.Fatal(err)
	} else {
		found := false
		for _, p := range rep.Problems {
			if p.Kind == "missing" && p.Key == htmlKey && p.Published {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing published body: %+v", rep)
		}
	}
}

// A clean store — inline and blob bodies, a closed link, a failed build and a
// pruned revision — verifies OK with the expected counts.
func TestCleanStoreVerifies(t *testing.T) {
	f := newFixture(t)
	// Markdown: source and rendered page in the blob store.
	b1 := domain.NewID()
	a1 := f.artifact("Отчёт", domain.FormatMarkdown, b1, false)
	s1, h1 := "documents/"+a1+"/"+b1+"/source.qmd", "results/"+b1+"/index.html"
	f.build(buildOpts{id: b1, artifactID: a1, sourceKey: s1, sourceSize: 10, htmlKey: h1, htmlSize: 20})
	f.blob(s1, "0123456789")
	f.blob(h1, strings.Repeat("h", 20))
	// HTML: one body serves as both source and result.
	b2 := domain.NewID()
	a2 := f.artifact("Лендинг", domain.FormatHTML, b2, false)
	k2 := "results/" + b2 + "/index.html"
	f.build(buildOpts{id: b2, artifactID: a2, sourceKey: k2, sourceSize: 5, htmlKey: k2, htmlSize: 5})
	f.blob(k2, "hello")
	// Small bodies live inline in the metadata row.
	b3 := domain.NewID()
	a3 := f.artifact("Заметка", domain.FormatMarkdown, b3, false)
	src, page := "# Заметка\n", "<p>Заметка</p>"
	f.build(buildOpts{id: b3, artifactID: a3, sourceInline: []byte(src), sourceSize: int64(len(src)), htmlInline: []byte(page), htmlSize: int64(len(page))})
	// A closed link is still checked: restoring it must work.
	b4 := domain.NewID()
	a4 := f.artifact("Старое", domain.FormatMarkdown, b4, true)
	s4, h4 := "documents/"+a4+"/"+b4+"/source.qmd", "results/"+b4+"/index.html"
	f.build(buildOpts{id: b4, artifactID: a4, sourceKey: s4, sourceSize: 8, htmlKey: h4, htmlSize: 15})
	f.blob(s4, "12345678")
	f.blob(h4, strings.Repeat("x", 15))
	// A failed build keeps its source, no result.
	b5 := domain.NewID()
	s5 := "documents/" + a1 + "/" + b5 + "/source.qmd"
	f.build(buildOpts{id: b5, artifactID: a1, status: domain.BuildFailed, sourceKey: s5, sourceSize: 7})
	f.blob(s5, "1234567")
	// A pruned revision has no bodies and refers to nothing.
	b6 := domain.NewID()
	s6, h6 := "documents/"+a1+"/"+b6+"/source.qmd", "results/"+b6+"/index.html"
	f.build(buildOpts{id: b6, artifactID: a1, sourceKey: s6, sourceSize: 4, htmlKey: h6, htmlSize: 6})
	f.blob(s6, "src!")
	f.blob(h6, "<html>")
	if err := f.st.InTx(f.ctx, func(ctx context.Context, q *store.Q) error { return q.ClearBuildBodies(ctx, b6) }); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{s6, h6} {
		if err := f.blobs.Delete(f.ctx, key); err != nil {
			t.Fatal(err)
		}
	}

	rep := f.verify()
	if !rep.OK() {
		t.Fatalf("clean store does not verify:\n%s", reportText(rep))
	}
	if rep.Artifacts != 4 || rep.Published != 4 || rep.Closed != 1 || rep.Checked != 4 || rep.Inline != 1 {
		t.Errorf("counts: %+v", rep)
	}
	if rep.BlobRefs != 6 || rep.BlobCount != 6 {
		t.Errorf("objects: referenced %d, stored %d; want 6 and 6", rep.BlobRefs, rep.BlobCount)
	}
	text := reportText(rep)
	for _, want := range []string{"artifacts: 4 (published 4, closed 1)", "published revisions checked: 4 (inline bodies 1)", "objects referenced: 6, objects in storage: 6", "result: ok"} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}
	// The check only reads: nothing was added, removed or rewritten.
	objects, err := f.blobs.List(f.ctx, "")
	if err != nil || len(objects) != 6 {
		t.Errorf("objects after verify: %d, %v; want 6, nil", len(objects), err)
	}
}

func TestMissingPublishedBodyIsReported(t *testing.T) {
	f := newFixture(t)
	b := domain.NewID()
	a := f.artifact("Отчёт", domain.FormatMarkdown, b, false)
	sk, hk := "documents/"+a+"/"+b+"/source.qmd", "results/"+b+"/index.html"
	f.build(buildOpts{id: b, artifactID: a, sourceKey: sk, sourceSize: 10, htmlKey: hk, htmlSize: 20})
	f.blob(sk, "0123456789")
	f.blob(hk, strings.Repeat("h", 20))
	if err := f.blobs.Delete(f.ctx, hk); err != nil {
		t.Fatal(err)
	}
	rep := f.verify()
	if rep.OK() || len(rep.Problems) != 1 || len(rep.Extra) != 0 {
		t.Fatalf("missing body: %+v", rep)
	}
	p := rep.Problems[0]
	if p.Kind != "missing" || p.Key != hk || !p.Published || p.Build != b || p.Artifact != a {
		t.Errorf("problem: %+v", p)
	}
	text := reportText(rep)
	for _, want := range []string{"discrepancies: 1", "missing:", hk, "published)", "result: mismatch (1 discrepancies, 0 extra objects)"} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}
}

func TestMissingSourceOfUnpublishedBuildIsReported(t *testing.T) {
	f := newFixture(t)
	a := f.artifact("Черновик", domain.FormatMarkdown, "", false)
	b := domain.NewID()
	sk := "documents/" + a + "/" + b + "/source.qmd"
	f.build(buildOpts{id: b, artifactID: a, status: domain.BuildFailed, sourceKey: sk, sourceSize: 7})
	rep := f.verify()
	if rep.OK() || rep.Published != 0 || rep.Checked != 0 || len(rep.Problems) != 1 {
		t.Fatalf("missing source: %+v", rep)
	}
	p := rep.Problems[0]
	if p.Kind != "missing" || p.Key != sk || p.Published || p.Build != b {
		t.Errorf("problem: %+v", p)
	}
}

func TestExtraObjectIsReported(t *testing.T) {
	f := newFixture(t)
	f.blob("results/orphan/index.html", "orphan")
	rep := f.verify()
	if rep.OK() || len(rep.Problems) != 0 || len(rep.Extra) != 1 {
		t.Fatalf("extra object: %+v", rep)
	}
	if rep.Extra[0].Key != "results/orphan/index.html" || rep.BlobCount != 1 || rep.BlobRefs != 0 {
		t.Errorf("extra: %+v", rep)
	}
	text := reportText(rep)
	for _, want := range []string{"extra objects: 1", "results/orphan/index.html", "no build refers to it", "result: mismatch (0 discrepancies, 1 extra objects)"} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}
}

func TestSizeMismatchIsReportedOnce(t *testing.T) {
	f := newFixture(t)
	b := domain.NewID()
	a := f.artifact("Отчёт", domain.FormatMarkdown, b, false)
	sk, hk := "documents/"+a+"/"+b+"/source.qmd", "results/"+b+"/index.html"
	f.build(buildOpts{id: b, artifactID: a, sourceKey: sk, sourceSize: 10, htmlKey: hk, htmlSize: 20})
	f.blob(sk, "0123456789")
	f.blob(hk, strings.Repeat("h", 19)) // recorded 20 bytes
	rep := f.verify()
	if rep.OK() || len(rep.Problems) != 1 || len(rep.Extra) != 0 {
		t.Fatalf("size mismatch: %+v", rep)
	}
	p := rep.Problems[0]
	if p.Kind != "size" || p.Key != hk || !p.Published || !strings.Contains(p.Detail, "20") || !strings.Contains(p.Detail, "19") {
		t.Errorf("problem: %+v", p)
	}
}

func TestInlinePublishedBodySizeMismatchIsReported(t *testing.T) {
	f := newFixture(t)
	b := domain.NewID()
	a := f.artifact("Заметка", domain.FormatMarkdown, b, false)
	src, page := "# Заметка\n", "<p>x</p>"
	f.build(buildOpts{id: b, artifactID: a, sourceInline: []byte(src), sourceSize: int64(len(src)), htmlInline: []byte(page), htmlSize: int64(len(page)) + 1})
	rep := f.verify()
	if rep.OK() || len(rep.Problems) != 1 || rep.Inline != 1 {
		t.Fatalf("inline size mismatch: %+v", rep)
	}
	if p := rep.Problems[0]; p.Kind != "size" || !p.Published || p.Key != "" {
		t.Errorf("problem: %+v", p)
	}
}

func TestMetadataWithoutBodyIsReported(t *testing.T) {
	f := newFixture(t)
	b := domain.NewID()
	a := f.artifact("Отчёт", domain.FormatMarkdown, b, false)
	sk := "documents/" + a + "/" + b + "/source.qmd"
	f.build(buildOpts{id: b, artifactID: a, sourceKey: sk, sourceSize: 10, htmlSize: 5}) // a result of 5 bytes, no key and no inline
	f.blob(sk, "0123456789")
	rep := f.verify()
	if rep.OK() || len(rep.Problems) != 1 || len(rep.Extra) != 0 {
		t.Fatalf("metadata without body: %+v", rep)
	}
	p := rep.Problems[0]
	if p.Kind != "metadata" || p.Build != b || !p.Published || !strings.Contains(p.Detail, "result body of 5 bytes") {
		t.Errorf("problem: %+v", p)
	}
}

func TestPublishedRowGoneIsReported(t *testing.T) {
	f := newFixture(t)
	gone := domain.NewID()
	a := f.artifact("Отчёт", domain.FormatMarkdown, gone, false)
	rep := f.verify()
	if rep.OK() || len(rep.Problems) != 1 || rep.Published != 1 || rep.Checked != 1 {
		t.Fatalf("gone row: %+v", rep)
	}
	p := rep.Problems[0]
	if p.Kind != "missing" || p.Build != gone || !p.Published || p.Artifact != a || !strings.Contains(p.Detail, "row is gone") {
		t.Errorf("problem: %+v", p)
	}
}

// failingGet makes one object unreadable while the listing still shows it.
type failingGet struct {
	store.BlobStore
	key string
}

func (b failingGet) Get(ctx context.Context, key string) ([]byte, error) {
	if key == b.key {
		return nil, errors.New("simulated read failure")
	}
	return b.BlobStore.Get(ctx, key)
}

func TestUnreadablePublishedBodyIsReported(t *testing.T) {
	f := newFixture(t)
	b := domain.NewID()
	a := f.artifact("Отчёт", domain.FormatMarkdown, b, false)
	sk, hk := "documents/"+a+"/"+b+"/source.qmd", "results/"+b+"/index.html"
	f.build(buildOpts{id: b, artifactID: a, sourceKey: sk, sourceSize: 10, htmlKey: hk, htmlSize: 20})
	f.blob(sk, "0123456789")
	f.blob(hk, strings.Repeat("h", 20))
	rep, err := Verify(f.ctx, f.st, failingGet{BlobStore: f.blobs, key: hk})
	if err != nil {
		t.Fatal(err)
	}
	if rep.OK() || len(rep.Problems) != 1 || len(rep.Extra) != 0 {
		t.Fatalf("unreadable body: %+v", rep)
	}
	p := rep.Problems[0]
	if p.Kind != "unreadable" || p.Key != hk || !p.Published || !strings.Contains(p.Detail, "simulated read failure") {
		t.Errorf("problem: %+v", p)
	}
}

func reportText(rep Report) string {
	var buf bytes.Buffer
	rep.Write(&buf)
	return buf.String()
}
