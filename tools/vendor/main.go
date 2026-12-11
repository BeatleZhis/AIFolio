// Command vendor fetches the pinned JavaScript assets that the renderer
// embeds into pages (MathJax, Plotly, Vega), verifying each archive against
// the SHA-512 recorded in the lock file. It runs at image build time only.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type item struct {
	Package   string `json:"package"`
	Version   string `json:"version"`
	URL       string `json:"url"`
	Integrity string `json:"integrity"`
	Member    string `json:"member"`
	Target    string `json:"target"`
}

func main() {
	if len(os.Args) != 3 {
		fatalf("usage: vendor <vendor.lock.json> <output dir>")
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fatalf("%v", err)
	}
}

func run(lockPath, out string) error {
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return err
	}
	var items []item
	if err := json.Unmarshal(raw, &items); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	var header []byte
	for _, it := range items {
		res, err := client.Get(it.URL)
		if err != nil {
			return fmt.Errorf("%s: %w", it.Package, err)
		}
		archive, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: download status %d", it.Package, res.StatusCode)
		}
		sum := sha512.Sum512(archive)
		if got := "sha512-" + base64.StdEncoding.EncodeToString(sum[:]); got != it.Integrity {
			return fmt.Errorf("%s: integrity mismatch", it.Package)
		}
		content, err := member(archive, it.Member)
		if err != nil {
			return fmt.Errorf("%s: %w", it.Package, err)
		}
		if err := os.WriteFile(filepath.Join(out, it.Target), content, 0o644); err != nil {
			return err
		}
		if it.Target != "mathjax.js" {
			header = append(header, `<script src="publisher-vendor/`...)
			header = append(header, it.Target...)
			header = append(header, `"></script>
`...)
		}
	}
	return os.WriteFile(filepath.Join(out, "header.html"), header, 0o644)
}

// member extracts one file from an npm tarball.
func member(archive []byte, name string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("member %s not found", name)
		}
		if err != nil {
			return nil, err
		}
		if h.Name == name {
			return io.ReadAll(tr)
		}
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "vendor: "+format+"\n", args...)
	os.Exit(1)
}
