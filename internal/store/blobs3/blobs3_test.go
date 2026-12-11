package blobs3

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/BeatleZhis/AIFolio/internal/config"

	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// goodConfig is a complete configuration; New sends no request, so it works
// without a running service.
func goodConfig() config.S3Config {
	return config.S3Config{
		Endpoint:  "http://127.0.0.1:9000",
		Bucket:    "aifolio",
		Region:    "us-east-1",
		AccessKey: "aifolio-key",
		SecretKey: "aifolio-secret-value",
		PathStyle: true,
	}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*config.S3Config)
		want   string
	}{
		{"no endpoint", func(c *config.S3Config) { c.Endpoint = "" }, "endpoint is required"},
		{"host only", func(c *config.S3Config) { c.Endpoint = "127.0.0.1:9000" }, "absolute http(s) URL"},
		{"ftp scheme", func(c *config.S3Config) { c.Endpoint = "ftp://example.com" }, "absolute http(s) URL"},
		{"credentials in URL", func(c *config.S3Config) { c.Endpoint = "http://ak:sk@example.com" }, "absolute http(s) URL"},
		{"no bucket", func(c *config.S3Config) { c.Bucket = "" }, "bucket is required"},
		{"bucket with slash", func(c *config.S3Config) { c.Bucket = "a/b" }, "bucket must not contain"},
		{"no access key", func(c *config.S3Config) { c.AccessKey = "" }, "access key is required"},
		{"no secret key", func(c *config.S3Config) { c.SecretKey = "" }, "secret key is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := goodConfig()
			tc.mutate(&cfg)
			_, err := New(context.Background(), cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("New() error = %v, want it to mention %q", err, tc.want)
			}
			// The error names the setting, never the credential value.
			if cfg.SecretKey != "" && strings.Contains(err.Error(), cfg.SecretKey) {
				t.Fatalf("New() error leaks the secret key: %v", err)
			}
			if cfg.AccessKey != "" && strings.Contains(err.Error(), cfg.AccessKey) {
				t.Fatalf("New() error leaks the access key: %v", err)
			}
		})
	}
}

func TestNewBuildsWithoutNetwork(t *testing.T) {
	s, err := New(context.Background(), goodConfig())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if s.bucket != "aifolio" {
		t.Fatalf("bucket = %q", s.bucket)
	}
	if got := s.client.Options().Region; got != "us-east-1" {
		t.Fatalf("region = %q", got)
	}
	if ep := s.client.Options().BaseEndpoint; ep == nil || *ep != "http://127.0.0.1:9000" {
		t.Fatalf("base endpoint = %v", ep)
	}
	if !s.client.Options().UsePathStyle {
		t.Fatal("path-style addressing must be enabled by config")
	}

	cfg := goodConfig()
	cfg.Region, cfg.PathStyle, cfg.Endpoint = "", false, "http://127.0.0.1:9000/"
	s2, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got := s2.client.Options().Region; got != DefaultRegion {
		t.Fatalf("empty region must default to %q, got %q", DefaultRegion, got)
	}
	if s2.client.Options().UsePathStyle {
		t.Fatal("virtual-hosted addressing must be kept when PathStyle is false")
	}
	if ep := s2.client.Options().BaseEndpoint; ep == nil || *ep != "http://127.0.0.1:9000" {
		t.Fatalf("trailing slash must be trimmed from base endpoint, got %v", ep)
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

func TestRejectsInvalidKeysBeforeAnyRequest(t *testing.T) {
	// A store without a client proves the checks run before the SDK is used:
	// touching the client would panic.
	s := &Store{}
	for _, key := range invalidKeys {
		ctx := context.Background()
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
		if _, err := s.List(context.Background(), prefix); !errors.Is(err, ErrInvalidKey) {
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

func TestSeekable(t *testing.T) {
	cases := []struct {
		name    string
		r       io.Reader
		want    string
		wantErr error
	}{
		{name: "seekable from the start", r: bytes.NewReader([]byte("hello")), want: "hello"},
		{name: "seekable from an offset", r: io.NewSectionReader(strings.NewReader("skip|payload"), 5, 7), want: "payload"},
		{name: "empty", r: bytes.NewReader(nil), want: ""},
		{
			name: "non-seekable is buffered",
			r:    io.MultiReader(strings.NewReader("hel"), strings.NewReader("lo")),
			want: "hello",
		},
		{name: "failing non-seekable", r: struct{ io.Reader }{iotest.ErrReader(io.ErrUnexpectedEOF)}, wantErr: io.ErrUnexpectedEOF},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body, n, err := seekable(tc.r)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("seekable() error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if n != int64(len(tc.want)) {
				t.Fatalf("length = %d, want %d", n, len(tc.want))
			}
			got, err := io.ReadAll(body)
			if err != nil || string(got) != tc.want {
				t.Fatalf("body = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
	if _, _, err := seekable(nil); !errors.Is(err, errNilBody) {
		t.Fatalf("nil reader error = %v, want errNilBody", err)
	}
}

func responseError(status int, err error) error {
	return &awshttp.ResponseError{
		ResponseError: &smithyhttp.ResponseError{
			Response: &smithyhttp.Response{Response: &http.Response{StatusCode: status}},
			Err:      err,
		},
	}
}

func TestIsNotFound(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain", errors.New("boom"), false},
		{"NoSuchKey", &types.NoSuchKey{}, true},
		{"NotFound", &types.NotFound{}, true},
		{"wrapped NoSuchKey", responseError(404, &types.NoSuchKey{}), true},
		{"bare 404", responseError(404, errors.New("not found")), true},
		{"NoSuchBucket", &types.NoSuchBucket{}, false},
		{"403", responseError(403, &types.AccessDenied{}), false},
		{"500", responseError(500, errors.New("internal")), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isNotFound(tc.err); got != tc.want {
				t.Fatalf("isNotFound(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// integration reports whether the Docker-backed tests were requested.
func integration() bool {
	v, ok := os.LookupEnv("AIFOLIO_IT")
	return ok && v != "0"
}
