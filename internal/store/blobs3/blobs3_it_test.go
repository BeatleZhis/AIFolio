package blobs3

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/BeatleZhis/AIFolio/internal/config"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/store/blobs3/blobtest"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/minio"
)

// defaultMinioImage is a MinIO server image with the container contract the
// testcontainers module expects: command "server /data", port 9000 and a
// liveness endpoint at /minio/health/live. The module's own default,
// minio/minio, is no longer published to public registries, so Bitnami's build
// of the same server is used. AIFOLIO_IT_MINIO_IMAGE overrides it.
const defaultMinioImage = "bitnamilegacy/minio:2025.7.23-debian-12-r5"

const (
	minioUser   = "aifolio"
	minioPass   = "aifolio-secret"
	minioBucket = "aifolio-test"
)

// TestIntegration runs the blob contract against a real MinIO server. It needs
// Docker and is skipped unless AIFOLIO_IT is set.
func TestIntegration(t *testing.T) {
	s := newMinIOStore(t)
	blobtest.Exercise(t, s)

	t.Run("reader_kinds", func(t *testing.T) {
		ctx := t.Context()
		root := domain.NewID()

		// A plain io.Reader has no length: it is buffered and counted exactly once.
		key := root + "/streamed"
		if n, err := s.Put(ctx, key, io.MultiReader(strings.NewReader("hel"), strings.NewReader("lo"))); err != nil || n != 5 {
			t.Fatalf("Put of a non-seekable body = %d, %v; want 5, nil", n, err)
		}
		if got, err := s.Get(ctx, key); err != nil || string(got) != "hello" {
			t.Fatalf("Get of a non-seekable body = %q, %v", got, err)
		}

		// A seekable body is sent from its current position, like io.Copy would.
		key = root + "/section"
		if n, err := s.Put(ctx, key, io.NewSectionReader(strings.NewReader("skip|payload"), 5, 7)); err != nil || n != 7 {
			t.Fatalf("Put of an offset body = %d, %v; want 7, nil", n, err)
		}
		if got, err := s.Get(ctx, key); err != nil || string(got) != "payload" {
			t.Fatalf("Get of an offset body = %q, %v", got, err)
		}

		// An empty body is a valid zero-byte object.
		key = root + "/empty"
		if n, err := s.Put(ctx, key, strings.NewReader("")); err != nil || n != 0 {
			t.Fatalf("Put of an empty body = %d, %v; want 0, nil", n, err)
		}
		if got, err := s.Get(ctx, key); err != nil || len(got) != 0 {
			t.Fatalf("Get of an empty body = %q, %v", got, err)
		}
	})

	t.Run("exact_key_as_prefix", func(t *testing.T) {
		// Prefixes are plain string prefixes and keys come back unmodified.
		// MinIO answers a prefix that names an existing object with that object
		// alone, where S3 also returns the keys that extend it, so only the
		// inclusion is asserted there. (MinIO also hides "child" keys of an
		// existing object from listings; application keys never nest that way.)
		ctx := t.Context()
		root := domain.NewID()
		dir := root + "/k/"
		for _, key := range []string{dir + "child", dir + "child2"} {
			if _, err := s.Put(ctx, key, strings.NewReader("x")); err != nil {
				t.Fatalf("Put %q: %v", key, err)
			}
		}
		got, err := s.List(ctx, dir)
		if err != nil || len(got) != 2 || got[0].Key != dir+"child" || got[1].Key != dir+"child2" {
			t.Fatalf("List(%q) = %+v, %v; want child then child2", dir, got, err)
		}
		got, err = s.List(ctx, dir+"child")
		if err != nil {
			t.Fatalf("List by exact key: %v", err)
		}
		if len(got) == 0 || got[0].Key != dir+"child" {
			t.Errorf("List by exact key = %+v; want it to start with %q", got, dir+"child")
		}
		for _, info := range got {
			if !strings.HasPrefix(info.Key, dir+"child") {
				t.Errorf("List returned %q, which is outside the prefix", info.Key)
			}
		}
		if got, err := s.List(ctx, dir+"child2"); err != nil || len(got) != 1 || got[0].Key != dir+"child2" {
			t.Errorf("List by exact key = %+v, %v; want only %q", got, err, dir+"child2")
		}
	})

	t.Run("ping", func(t *testing.T) {
		if err := s.Ping(t.Context()); err != nil {
			t.Fatalf("Ping: %v", err)
		}
	})
}

// newMinIOStore starts MinIO in a container, creates the bucket and returns a
// store over it. The container is removed when the test ends.
func newMinIOStore(t *testing.T) *Store {
	t.Helper()
	if !integration() {
		t.Skip("set AIFOLIO_IT=1 to run integration tests (needs Docker)")
	}
	// t.Context is cancelled before cleanup functions run, so the container's
	// setup and teardown use a background context instead.
	ctx := context.Background()
	image := os.Getenv("AIFOLIO_IT_MINIO_IMAGE")
	if image == "" {
		image = defaultMinioImage
	}
	ctr, err := minio.Run(ctx, image,
		minio.WithUsername(minioUser),
		minio.WithPassword(minioPass),
		// The image runs unprivileged: its data directory needs a writable tmpfs.
		testcontainers.WithTmpfs(map[string]string{"/data": ""}),
	)
	if err != nil {
		t.Fatalf("start minio: %v", err)
	}
	t.Cleanup(func() { _ = ctr.Terminate(ctx) })
	hostPort, err := ctr.ConnectionString(ctx)
	if err != nil {
		t.Fatalf("minio endpoint: %v", err)
	}
	cfg := config.S3Config{
		Endpoint:  "http://" + hostPort, // ConnectionString returns host:port without a scheme
		Bucket:    minioBucket,
		Region:    "us-east-1",
		AccessKey: minioUser,
		SecretKey: minioPass,
		PathStyle: true,
	}
	createBucket(t, ctx, cfg)
	s, err := New(ctx, cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// createBucket provisions the bucket with a throw-away client: creating buckets
// is deployment work, not the store's.
func createBucket(t *testing.T, ctx context.Context, cfg config.S3Config) {
	t.Helper()
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion(cfg.Region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, "")),
		awsconfig.WithBaseEndpoint(cfg.Endpoint),
	)
	if err != nil {
		t.Fatalf("load AWS config: %v", err)
	}
	admin := s3.NewFromConfig(awsCfg, func(o *s3.Options) { o.UsePathStyle = true })
	if _, err := admin.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(cfg.Bucket)}); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
}
