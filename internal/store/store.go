// Package store defines the persistence contracts: a transactional metadata
// store and a blob store for artifact bodies.
package store

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"
)

// BlobInfo describes a stored object.
type BlobInfo struct {
	Key     string
	Size    int64
	ModTime time.Time
}

// BlobStore keeps immutable artifact bodies outside the metadata database.
type BlobStore interface {
	Put(ctx context.Context, key string, r io.Reader) (int64, error)
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
	List(ctx context.Context, prefix string) ([]BlobInfo, error)
}

// ErrBlobNotFound is returned by Get for a missing key.
var ErrBlobNotFound = errors.New("blob not found")

// Store is the transactional metadata store. Every read or write runs inside
// InTx; Q carries the statements.
type Store interface {
	InTx(ctx context.Context, fn func(ctx context.Context, q *Q) error) error
	Migrate(ctx context.Context) error
	Ping(ctx context.Context) error
	Dialect() string
	Close() error
}

// Bodies splits a body between the row (inline) and the blob store.
type Bodies struct {
	Blobs     BlobStore
	InlineMax int
}

// Put stores data and returns the column values to persist.
func (b *Bodies) Put(ctx context.Context, key string, data []byte) (keyOut string, inline []byte, err error) {
	if len(data) <= b.InlineMax {
		return "", data, nil
	}
	n, err := b.Blobs.Put(ctx, key, bytes.NewReader(data))
	if err != nil {
		return "", nil, err
	}
	if n != int64(len(data)) {
		return "", nil, errors.New("short blob write")
	}
	return key, nil, nil
}

// Get returns the body from wherever it lives.
func (b *Bodies) Get(ctx context.Context, key string, inline []byte) ([]byte, error) {
	if len(inline) > 0 {
		return inline, nil
	}
	if key == "" {
		return nil, nil
	}
	return b.Blobs.Get(ctx, key)
}

// Delete removes an external body; inline bodies vanish with their row.
func (b *Bodies) Delete(ctx context.Context, key string) error {
	if key == "" {
		return nil
	}
	return b.Blobs.Delete(ctx, key)
}
