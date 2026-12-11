package blobpg

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/iotest"
)

func TestOpenRejectsEmptyDSN(t *testing.T) {
	for _, dsn := range []string{"", "   "} {
		if _, err := Open(context.Background(), dsn); err == nil {
			t.Fatalf("Open(%q) must fail", dsn)
		}
	}
	if _, err := Open(context.Background(), "://not-a-dsn"); err == nil {
		t.Fatal("Open must reject a malformed DSN")
	}
}

var invalidKeys = []string{
	"",
	"/leading",
	"trailing/",
	"a//b",
	".",
	"..",
	"a/../b",
	"./a",
	"back\\slash",
	"nul\x00byte",
}

func TestRejectsInvalidKeysBeforeAnyQuery(t *testing.T) {
	// A store without a pool proves the checks run before the database is
	// touched: using the nil pool would panic.
	s := &Store{}
	ctx := context.Background()
	for _, key := range invalidKeys {
		if _, err := s.Put(ctx, key, strings.NewReader("x")); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Put(%q) error = %v, want ErrInvalidKey", key, err)
		}
		if _, err := s.Get(ctx, key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Get(%q) error = %v, want ErrInvalidKey", key, err)
		}
		if err := s.Delete(ctx, key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Delete(%q) error = %v, want ErrInvalidKey", key, err)
		}
	}
	for _, prefix := range []string{"/", "//", "../", "a//", "./"} {
		if _, err := s.List(ctx, prefix); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("List(%q) error = %v, want ErrInvalidKey", prefix, err)
		}
	}
}

func TestPutRejectsNilAndFailingReader(t *testing.T) {
	s := &Store{}
	ctx := context.Background()
	if _, err := s.Put(ctx, "k", nil); !errors.Is(err, errNilBody) {
		t.Fatalf("nil body error = %v, want errNilBody", err)
	}
	boom := errors.New("boom")
	if _, err := s.Put(ctx, "k", iotest.ErrReader(boom)); !errors.Is(err, boom) {
		t.Fatalf("failing reader error = %v, want boom", err)
	}
}

// TestValidatePrefix covers the one rule List adds to validateKey: the empty
// prefix and a single trailing slash are allowed.
func TestValidatePrefix(t *testing.T) {
	cases := []struct {
		prefix string
		ok     bool
	}{
		{"", true},
		{"a", true},
		{"a/", true},
		{"a/b/", true},
		{"/", false},
		{"//", false},
		{"a//", false},
		{"../", false},
		{"./", false},
	}
	for _, tc := range cases {
		err := validatePrefix(tc.prefix)
		if tc.ok && err != nil {
			t.Errorf("validatePrefix(%q) = %v, want nil", tc.prefix, err)
		}
		if !tc.ok && !errors.Is(err, ErrInvalidKey) {
			t.Errorf("validatePrefix(%q) = %v, want ErrInvalidKey", tc.prefix, err)
		}
	}
}

// integration reports whether the Docker-backed tests were requested.
func integration() bool {
	v, ok := os.LookupEnv("AIFOLIO_IT")
	return ok && v != "0"
}
