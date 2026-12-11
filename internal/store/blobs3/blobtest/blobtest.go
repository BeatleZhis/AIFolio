// Package blobtest exercises a store.BlobStore with the contract every
// implementation must honour. The caller supplies a live store, so the checks
// themselves need no Docker.
package blobtest

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store"
)

// InvalidKeys are rejected by every operation of every implementation. They
// are the shapes that could escape a root directory or name no object at all.
var InvalidKeys = []string{
	"",
	"/absolute",
	"trailing/",
	"a//b",
	".",
	"..",
	"../escape",
	"./relative",
	"back\\slash",
	"nul\x00byte",
}

// Exercise runs the common contract against s as subtests: Put/Get roundtrip
// with exact size accounting, idempotent re-put, tolerant Delete, missing keys,
// List (prefix filtering, sizes, ModTime, ordering, empty result), rejection of
// invalid keys and concurrent writers. Every run works under a fresh key
// namespace, so the store may be shared between runs.
func Exercise(t *testing.T, s store.BlobStore) {
	t.Helper()
	root := domain.NewID()
	a, b, c := root+"/a/index.html", root+"/a/source.qmd", root+"/b/blob.bin"
	// The third body is binary: stores must not treat text and bytes differently.
	bodyA, bodyB, bodyC := "<p>hello</p>", "# title\n", "\x00\xff\xfebinary\xe2\x82\xac"

	t.Run("put_get_delete", func(t *testing.T) {
		ctx := t.Context()
		for _, kv := range []struct{ key, body string }{{a, bodyA}, {b, bodyB}, {c, bodyC}} {
			n, err := s.Put(ctx, kv.key, strings.NewReader(kv.body))
			if err != nil {
				t.Fatalf("Put %q: %v", kv.key, err)
			}
			if n != int64(len(kv.body)) {
				t.Fatalf("Put %q returned %d bytes, want %d", kv.key, n, len(kv.body))
			}
			got, err := s.Get(ctx, kv.key)
			if err != nil {
				t.Fatalf("Get %q: %v", kv.key, err)
			}
			if !bytes.Equal(got, []byte(kv.body)) {
				t.Fatalf("Get %q = %q, want %q", kv.key, got, kv.body)
			}
		}

		// Re-putting a key with the same content is the retry path of an
		// immutable key and must succeed with the same accounting.
		if n, err := s.Put(ctx, a, strings.NewReader(bodyA)); err != nil || n != int64(len(bodyA)) {
			t.Fatalf("re-Put %q = %d, %v; want %d, nil", a, n, err, len(bodyA))
		}
		if got, err := s.Get(ctx, a); err != nil || string(got) != bodyA {
			t.Fatalf("Get after re-Put %q = %q, %v", a, got, err)
		}

		// Deleting a key that is not there is not an error, before or after.
		if err := s.Delete(ctx, root+"/missing"); err != nil {
			t.Fatalf("Delete of a missing key: %v", err)
		}
		if err := s.Delete(ctx, c); err != nil {
			t.Fatalf("Delete %q: %v", c, err)
		}
		if _, err := s.Get(ctx, c); !errors.Is(err, store.ErrBlobNotFound) {
			t.Fatalf("Get after Delete = %v, want store.ErrBlobNotFound", err)
		}
		if err := s.Delete(ctx, c); err != nil {
			t.Fatalf("second Delete %q: %v", c, err)
		}
		if _, err := s.Get(ctx, root+"/missing"); !errors.Is(err, store.ErrBlobNotFound) {
			t.Fatalf("Get of a missing key = %v, want store.ErrBlobNotFound", err)
		}
	})

	t.Run("list", func(t *testing.T) {
		ctx := t.Context()
		// S3 reports whole seconds; allow a minute of slack on either side.
		before := time.Now().Add(-time.Minute)
		got, err := s.List(ctx, root+"/a/")
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		want := map[string]int64{a: int64(len(bodyA)), b: int64(len(bodyB))}
		if len(got) != len(want) {
			t.Fatalf("List returned %d objects, want %d: %+v", len(got), len(want), got)
		}
		if !sort.SliceIsSorted(got, func(i, j int) bool { return got[i].Key < got[j].Key }) {
			t.Errorf("List is not ordered by key: %+v", got)
		}
		for _, info := range got {
			size, ok := want[info.Key]
			if !ok {
				t.Fatalf("List returned %q, want only %v", info.Key, want)
			}
			if info.Size != size {
				t.Errorf("Size of %q = %d, want %d", info.Key, info.Size, size)
			}
			if info.ModTime.IsZero() {
				t.Errorf("ModTime of %q is zero", info.Key)
			}
			if info.ModTime.Location() != time.UTC {
				t.Errorf("ModTime of %q is in %v, want UTC", info.Key, info.ModTime.Location())
			}
			if info.ModTime.Before(before) || info.ModTime.After(time.Now().Add(time.Minute)) {
				t.Errorf("ModTime of %q = %v, want inside the test window", info.Key, info.ModTime)
			}
		}

		// A prefix that matches nothing is an empty result, not an error.
		if got, err := s.List(ctx, root+"/none/"); err != nil || len(got) != 0 {
			t.Errorf("List of an empty prefix = %+v, %v; want nothing", got, err)
		}
		// The empty prefix lists everything and keeps keys whole.
		all, err := s.List(ctx, "")
		if err != nil {
			t.Fatalf("List all: %v", err)
		}
		if !containsKey(all, a) || !containsKey(all, b) {
			t.Errorf("List all is missing %q or %q (%d objects)", a, b, len(all))
		}
		if containsKey(all, c) {
			t.Errorf("List all still returns the deleted %q", c)
		}
		// The deleted key disappears from its prefix as well.
		if err := s.Delete(ctx, b); err != nil {
			t.Fatalf("Delete %q: %v", b, err)
		}
		if got, err := s.List(ctx, root+"/a/"); err != nil || len(got) != 1 || got[0].Key != a {
			t.Errorf("List after Delete = %+v, %v; want only %q", got, err, a)
		}
	})

	t.Run("invalid_keys", func(t *testing.T) {
		ctx := t.Context()
		for _, key := range InvalidKeys {
			if _, err := s.Put(ctx, key, strings.NewReader("x")); err == nil {
				t.Errorf("Put(%q) must be rejected", key)
			}
			if _, err := s.Get(ctx, key); err == nil {
				t.Errorf("Get(%q) must be rejected", key)
			}
			if err := s.Delete(ctx, key); err == nil {
				t.Errorf("Delete(%q) must be rejected", key)
			}
		}
		for _, prefix := range []string{"/", "//", "../", "./", "a//"} {
			if _, err := s.List(ctx, prefix); err == nil {
				t.Errorf("List(%q) must be rejected", prefix)
			}
		}
		// None of the rejected calls disturbed the store.
		if got, err := s.Get(ctx, a); err != nil || string(got) != bodyA {
			t.Fatalf("Get %q after rejected calls = %q, %v", a, got, err)
		}
	})

	t.Run("concurrent_puts", func(t *testing.T) {
		ctx := t.Context()
		const n = 8
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = s.Put(ctx, fmt.Sprintf("%s/c/%02d", root, i), strings.NewReader(strings.Repeat("x", 1024+i)))
			}()
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("concurrent Put %d: %v", i, err)
			}
		}
		got, err := s.List(ctx, root+"/c/")
		if err != nil || len(got) != n {
			t.Fatalf("List after concurrent puts = %d objects, %v; want %d", len(got), err, n)
		}
		for i, info := range got {
			if want := fmt.Sprintf("%s/c/%02d", root, i); info.Key != want {
				t.Errorf("List[%d] = %q, want %q", i, info.Key, want)
			}
			if info.Size != int64(1024+i) {
				t.Errorf("Size of %q = %d, want %d", info.Key, info.Size, 1024+i)
			}
		}
	})
}

// containsKey reports whether infos lists key.
func containsKey(infos []store.BlobInfo, key string) bool {
	for _, info := range infos {
		if info.Key == key {
			return true
		}
	}
	return false
}
