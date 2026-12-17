package maintenance

import (
	"context"
	"os"
	"testing"

	"github.com/BeatleZhis/AIFolio/internal/config"
	"github.com/BeatleZhis/AIFolio/internal/store"
	"github.com/BeatleZhis/AIFolio/internal/store/blobpg"
	"github.com/BeatleZhis/AIFolio/internal/store/blobs3"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/minio"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// The images match the other integration tests and the compose stack;
// AIFOLIO_IT_*_IMAGE overrides them.
const (
	defaultPostgresImage = "postgres:18.3-alpine"
	defaultMinioImage    = "bitnamilegacy/minio:2025.7.23-debian-12-r5"
)

func integration() bool {
	v, ok := os.LookupEnv("AIFOLIO_IT")
	return ok && v != "0"
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// TestIntegration runs the retention policy against the two remote storage
// presets: bodies in Postgres and bodies in S3. The disk preset is covered by
// the unit tests. It needs Docker and is skipped unless AIFOLIO_IT is set.
func TestIntegration(t *testing.T) {
	if !integration() {
		t.Skip("set AIFOLIO_IT=1 to run integration tests (needs Docker)")
	}
	t.Run("postgres bodies", func(t *testing.T) {
		st, blobs, stop := newPostgresPreset(t)
		defer stop()
		exercise(t, st, blobs)
	})
	t.Run("s3 bodies", func(t *testing.T) {
		st, blobs, stop := newPostgresS3Preset(t)
		defer stop()
		exercise(t, st, blobs)
	})
}

func openPostgres(t *testing.T) (context.Context, store.Store, string) {
	t.Helper()
	ctx := context.Background()
	ctr, err := postgres.Run(ctx, envOr("AIFOLIO_IT_POSTGRES_IMAGE", defaultPostgresImage),
		postgres.BasicWaitStrategies(),
		postgres.WithDatabase("aifolio"),
		postgres.WithUsername("aifolio"),
		postgres.WithPassword("aifolio"),
	)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	t.Cleanup(func() { _ = ctr.Terminate(ctx) })
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("postgres DSN: %v", err)
	}
	st, err := store.Open(ctx, store.MetaConfig{Driver: "postgres", PostgresDSN: dsn})
	if err != nil {
		t.Fatalf("open metadata: %v", err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return ctx, st, dsn
}

func newPostgresPreset(t *testing.T) (store.Store, store.BlobStore, func()) {
	t.Helper()
	ctx, st, dsn := openPostgres(t)
	blobs, err := blobpg.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open postgres blobs: %v", err)
	}
	return st, blobs, func() { _ = blobs.Close() }
}

func newPostgresS3Preset(t *testing.T) (store.Store, store.BlobStore, func()) {
	t.Helper()
	ctx, st, _ := openPostgres(t)
	ctr, err := minio.Run(ctx, envOr("AIFOLIO_IT_MINIO_IMAGE", defaultMinioImage),
		minio.WithUsername("aifolio"),
		minio.WithPassword("aifolio-secret"),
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
		Endpoint:  "http://" + hostPort,
		Bucket:    "aifolio-test",
		Region:    "us-east-1",
		AccessKey: "aifolio",
		SecretKey: "aifolio-secret",
		PathStyle: true,
	}
	createBucket(t, ctx, cfg)
	blobs, err := blobs3.New(ctx, cfg)
	if err != nil {
		t.Fatalf("open s3 blobs: %v", err)
	}
	return st, blobs, func() { _ = blobs.Close() }
}

// createBucket provisions the bucket with a throw-away client: creating
// buckets is deployment work, not the store's.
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
