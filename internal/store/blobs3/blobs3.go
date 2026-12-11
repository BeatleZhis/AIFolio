// Package blobs3 keeps artifact bodies in S3-compatible object storage
// (Amazon S3, MinIO) and implements store.BlobStore.
package blobs3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/BeatleZhis/AIFolio/internal/config"
	"github.com/BeatleZhis/AIFolio/internal/store"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// DefaultRegion signs requests when the configuration names none; S3-compatible
// services ignore it but the SigV4 signer requires one.
const DefaultRegion = "us-east-1"

// ErrInvalidKey rejects a key outside the space every blob driver accepts.
var ErrInvalidKey = errors.New("invalid blob key")

// errNilBody guards against a nil reader, which would otherwise panic.
var errNilBody = errors.New("nil blob body")

// Store is a store.BlobStore backed by one S3 bucket. It is safe for
// concurrent use.
type Store struct {
	client *s3.Client
	bucket string
}

var _ store.BlobStore = (*Store)(nil)

// New builds a client for cfg. No request is sent: call Ping to check that the
// bucket is reachable with the given credentials.
func New(ctx context.Context, cfg config.S3Config) (*Store, error) {
	if err := validate(cfg); err != nil {
		return nil, err
	}
	region := cfg.Region
	if region == "" {
		region = DefaultRegion
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion(region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, "")),
	)
	if err != nil {
		return nil, fmt.Errorf("blobs3: load AWS config: %w", err)
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		// The base endpoint points the SDK at MinIO or another self-hosted
		// gateway; path-style addressing is what those usually expect.
		o.BaseEndpoint = aws.String(strings.TrimSuffix(cfg.Endpoint, "/"))
		o.UsePathStyle = cfg.PathStyle
	})
	return &Store{client: client, bucket: cfg.Bucket}, nil
}

// validate reports the missing or malformed settings without echoing any of
// the credential values.
func validate(cfg config.S3Config) error {
	var errs []string
	switch u, err := url.Parse(cfg.Endpoint); {
	case cfg.Endpoint == "":
		errs = append(errs, "endpoint is required")
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil:
		errs = append(errs, "endpoint must be an absolute http(s) URL without embedded credentials")
	}
	switch {
	case cfg.Bucket == "":
		errs = append(errs, "bucket is required")
	case strings.ContainsAny(cfg.Bucket, " /\\") || cfg.Bucket != strings.TrimSpace(cfg.Bucket):
		errs = append(errs, "bucket must not contain spaces or slashes")
	}
	if cfg.AccessKey == "" {
		errs = append(errs, "access key is required")
	}
	if cfg.SecretKey == "" {
		errs = append(errs, "secret key is required")
	}
	if len(errs) > 0 {
		return errors.New("blobs3: invalid S3 configuration: " + strings.Join(errs, "; "))
	}
	return nil
}

// validateKey applies the same rules as the disk store so that every driver
// accepts the same key space: non-empty, no NUL or backslash, and no empty,
// "." or ".." segment.
func validateKey(key string) error {
	if key == "" || strings.ContainsAny(key, "\x00\\") {
		return ErrInvalidKey
	}
	for _, part := range strings.Split(key, "/") {
		if part == "" || part == "." || part == ".." {
			return ErrInvalidKey
		}
	}
	return nil
}

// validatePrefix accepts everything validateKey does plus the empty prefix
// (list all) and one trailing slash.
func validatePrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	return validateKey(strings.TrimSuffix(prefix, "/"))
}

// Ping reports whether the bucket exists and the credentials can reach it.
func (s *Store) Ping(ctx context.Context) error {
	if _, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(s.bucket)}); err != nil {
		return fmt.Errorf("blobs3: head bucket: %w", err)
	}
	return nil
}

func (s *Store) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	if err := validateKey(key); err != nil {
		return 0, err
	}
	body, n, err := seekable(r)
	if err != nil {
		return 0, err
	}
	// Keys are immutable, so overwriting a key with identical content is a no-op
	// in practice; S3 itself has no such guarantee (that is Object Lock's job).
	if _, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(key),
		Body:          body,
		ContentLength: aws.Int64(n),
	}); err != nil {
		return 0, fmt.Errorf("blobs3: put object: %w", err)
	}
	return n, nil
}

// seekable returns r as a body the SDK can send together with its length in
// bytes. S3 requires Content-Length, which the SDK can only derive from an
// io.Seeker, and the signer and checksum middleware read the body more than
// once, so the count is taken up front rather than from the wire. A reader
// that cannot seek is buffered in memory; upload limits bound that size.
func seekable(r io.Reader) (io.ReadSeeker, int64, error) {
	if r == nil {
		return nil, 0, errNilBody
	}
	if rs, ok := r.(io.ReadSeeker); ok {
		start, err := rs.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, 0, fmt.Errorf("blobs3: seek body: %w", err)
		}
		end, err := rs.Seek(0, io.SeekEnd)
		if err != nil {
			return nil, 0, fmt.Errorf("blobs3: seek body: %w", err)
		}
		if _, err := rs.Seek(start, io.SeekStart); err != nil {
			return nil, 0, fmt.Errorf("blobs3: seek body: %w", err)
		}
		// Only the bytes from the current position are the caller's body.
		return rs, end - start, nil
	}
	cr := &countingReader{r: r}
	data, err := io.ReadAll(cr)
	if err != nil {
		return nil, 0, fmt.Errorf("blobs3: read body: %w", err)
	}
	return bytes.NewReader(data), cr.n, nil
}

// countingReader counts the bytes read through it.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	if err := validateKey(key); err != nil {
		return nil, err
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		if isNotFound(err) {
			return nil, store.ErrBlobNotFound
		}
		return nil, fmt.Errorf("blobs3: get object: %w", err)
	}
	defer func() { _ = out.Body.Close() }()
	data, err := io.ReadAll(out.Body)
	if err != nil {
		return nil, fmt.Errorf("blobs3: read object: %w", err)
	}
	return data, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if err := validateKey(key); err != nil {
		return err
	}
	// S3 already answers a missing key with success; the check covers
	// implementations that answer 404 instead.
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil && !isNotFound(err) {
		return fmt.Errorf("blobs3: delete object: %w", err)
	}
	return nil
}

// List returns every object whose key starts with prefix, in key order.
func (s *Store) List(ctx context.Context, prefix string) ([]store.BlobInfo, error) {
	if err := validatePrefix(prefix); err != nil {
		return nil, err
	}
	pages := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(s.bucket),
		Prefix: aws.String(prefix),
	})
	var out []store.BlobInfo
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("blobs3: list objects: %w", err)
		}
		for _, obj := range page.Contents {
			if obj.Key == nil {
				continue
			}
			info := store.BlobInfo{Key: *obj.Key}
			if obj.Size != nil {
				info.Size = *obj.Size
			}
			if obj.LastModified != nil {
				info.ModTime = obj.LastModified.UTC()
			}
			out = append(out, info)
		}
	}
	return out, nil
}

// Close releases nothing: the client holds no resources of its own.
func (s *Store) Close() error { return nil }

// isNotFound reports whether err is the service's answer for a missing object.
// S3 signals it as NoSuchKey; other implementations only expose a bare 404.
// A missing bucket is a configuration error and must not look like a missing blob.
func isNotFound(err error) bool {
	var noBucket *types.NoSuchBucket
	if errors.As(err, &noBucket) {
		return false
	}
	var noKey *types.NoSuchKey
	if errors.As(err, &noKey) {
		return true
	}
	var notFound *types.NotFound
	if errors.As(err, &notFound) {
		return true
	}
	var resp *awshttp.ResponseError
	return errors.As(err, &resp) && resp.HTTPStatusCode() == http.StatusNotFound
}
