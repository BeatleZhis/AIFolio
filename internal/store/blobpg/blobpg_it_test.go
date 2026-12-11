package blobpg

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store/blobs3/blobtest"

	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// defaultPostgresImage is the engine the integration test runs against;
// AIFOLIO_IT_POSTGRES_IMAGE overrides it.
const defaultPostgresImage = "postgres:18.3-alpine"

// TestIntegration runs the blob contract against a real Postgres server. It
// needs Docker and is skipped unless AIFOLIO_IT is set.
func TestIntegration(t *testing.T) {
	s, dsn := newPostgresStore(t)
	blobtest.Exercise(t, s)

	t.Run("immutable", func(t *testing.T) {
		// A second Put of an existing key reports the bytes it read but leaves
		// the stored body alone: keys are immutable.
		ctx := t.Context()
		key := domain.NewID() + "/immutable"
		if n, err := s.Put(ctx, key, strings.NewReader("first")); err != nil || n != 5 {
			t.Fatalf("Put = %d, %v; want 5, nil", n, err)
		}
		if n, err := s.Put(ctx, key, strings.NewReader("second, longer")); err != nil || n != 14 {
			t.Fatalf("conflicting re-Put = %d, %v; want 14, nil", n, err)
		}
		if got, err := s.Get(ctx, key); err != nil || string(got) != "first" {
			t.Fatalf("Get after conflicting re-Put = %q, %v; want \"first\"", got, err)
		}
		if got, err := s.List(ctx, key); err != nil || len(got) != 1 || got[0].Size != 5 {
			t.Fatalf("List after conflicting re-Put = %+v, %v; want one 5-byte blob", got, err)
		}
	})

	t.Run("exact_key_as_prefix", func(t *testing.T) {
		// Prefixes are plain string prefixes, so a full key also selects the
		// keys that extend it; keys come back unmodified and in order.
		ctx := t.Context()
		root := domain.NewID()
		for _, key := range []string{root + "/k/child2", root + "/k/child"} {
			if _, err := s.Put(ctx, key, strings.NewReader("x")); err != nil {
				t.Fatalf("Put %q: %v", key, err)
			}
		}
		if got, err := s.List(ctx, root+"/k/child"); err != nil || len(got) != 2 || got[0].Key != root+"/k/child" || got[1].Key != root+"/k/child2" {
			t.Fatalf("List by exact key = %+v, %v; want child then child2", got, err)
		}
		if got, err := s.List(ctx, root+"/k/child2"); err != nil || len(got) != 1 || got[0].Key != root+"/k/child2" {
			t.Fatalf("List by unique exact key = %+v, %v; want only child2", got, err)
		}
	})

	t.Run("open_is_idempotent", func(t *testing.T) {
		// Several workers starting at once race on CREATE TABLE IF NOT EXISTS;
		// the advisory lock keeps that safe, and each gets its own pool.
		ctx := t.Context()
		const n = 4
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				other, err := Open(ctx, dsn)
				if err != nil {
					errs[i] = err
					return
				}
				errs[i] = other.Close()
			}()
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("concurrent Open %d: %v", i, err)
			}
		}
	})

	t.Run("pool_and_ping", func(t *testing.T) {
		if got := s.db.Stats().MaxOpenConnections; got != 8 {
			t.Errorf("MaxOpenConnections = %d, want 8", got)
		}
		if err := s.Ping(t.Context()); err != nil {
			t.Fatalf("Ping: %v", err)
		}
	})
}

// newPostgresStore starts Postgres in a container and opens a store on it.
// The container is removed when the test ends; it also returns the DSN so a
// test can open further stores.
func newPostgresStore(t *testing.T) (_ *Store, dsn string) {
	t.Helper()
	if !integration() {
		t.Skip("set AIFOLIO_IT=1 to run integration tests (needs Docker)")
	}
	// t.Context is cancelled before cleanup functions run, so the container's
	// setup and teardown use a background context instead.
	ctx := context.Background()
	image := os.Getenv("AIFOLIO_IT_POSTGRES_IMAGE")
	if image == "" {
		image = defaultPostgresImage
	}
	// The module installs no readiness wait of its own: without this, Open
	// can race the server's first start.
	ctr, err := postgres.Run(ctx, image,
		postgres.BasicWaitStrategies(),
		postgres.WithDatabase("aifolio"),
		postgres.WithUsername("aifolio"),
		postgres.WithPassword("aifolio"),
	)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	t.Cleanup(func() { _ = ctr.Terminate(ctx) })
	dsn, err = ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("postgres DSN: %v", err)
	}
	s, err := Open(ctx, dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dsn
}
