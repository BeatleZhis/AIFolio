package store

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// DiskBlobs keeps bodies as files under a root directory, one path per key.
type DiskBlobs struct {
	root string
}

func NewDiskBlobs(root string) (*DiskBlobs, error) {
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, err
	}
	return &DiskBlobs{root: root}, nil
}

// resolve maps a key onto a path inside the root.
func (d *DiskBlobs) resolve(key string) (string, error) {
	// Every segment must be a plain name: no empty, "." or ".." parts, so a
	// key can never point outside the root.
	if key == "" || strings.ContainsAny(key, "\x00\\") {
		return "", errors.New("invalid blob key")
	}
	for _, part := range strings.Split(key, "/") {
		if part == "" || part == "." || part == ".." {
			return "", errors.New("invalid blob key")
		}
	}
	return filepath.Join(d.root, filepath.FromSlash(key)), nil
}

func (d *DiskBlobs) Put(_ context.Context, key string, r io.Reader) (int64, error) {
	p, err := d.resolve(key)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, r)
	if err != nil {
		tmp.Close()
		return 0, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	// Keys are immutable: an existing object is never rewritten.
	if _, err := os.Lstat(p); err == nil {
		return n, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return 0, err
	}
	return n, nil
}

func (d *DiskBlobs) Get(_ context.Context, key string) ([]byte, error) {
	p, err := d.resolve(key)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrBlobNotFound
	}
	return b, err
}

func (d *DiskBlobs) Delete(_ context.Context, key string) error {
	p, err := d.resolve(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// Prune directories left empty; errors here are cosmetic.
	for dir := filepath.Dir(p); dir != d.root && strings.HasPrefix(dir, d.root); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil {
			break
		}
	}
	return nil
}

func (d *DiskBlobs) List(_ context.Context, prefix string) ([]BlobInfo, error) {
	prefix = strings.TrimSuffix(prefix, "/")
	dir := d.root
	if prefix != "" {
		base, err := d.resolve(prefix + "/x")
		if err != nil {
			return nil, err
		}
		dir = filepath.Dir(base)
	}
	var out []BlobInfo
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(d.root, p)
		if err != nil {
			return err
		}
		if strings.HasPrefix(e.Name(), ".tmp-") {
			return nil
		}
		out = append(out, BlobInfo{Key: filepath.ToSlash(rel), Size: info.Size(), ModTime: info.ModTime().UTC()})
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return out, err
}
