package render

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Options configure one render.
type Options struct {
	QuartoBin string
	// VendorDir holds pinned offline assets (mathjax.js, header.html). When
	// absent, math is rendered without the vendored MathJax.
	VendorDir string
	Timeout   time.Duration
	MaxHTML   int64
	// Wrapper, when it is on PATH, runs Quarto under a system-call filter that
	// denies it the network. The renderer image ships it as "offline"; where it
	// is absent, for example on a developer's machine, Quarto runs as is.
	Wrapper string
}

// ErrNotRegular marks a result file that is missing, a symlink or empty.
var ErrNotRegular = errors.New("result is not a regular non-empty file")

// Run unpacks a normalized package into work/source, renders it with Quarto
// and returns the standalone page. Everything the renderer writes stays under
// work, so the caller controls disk quotas and cleanup.
func Run(ctx context.Context, work string, source []byte, o Options) ([]byte, error) {
	if !IsPackage(source) {
		return nil, invalid("source is not a package")
	}
	if o.VendorDir == "" {
		// The renderer image ships its pinned assets here.
		if info, err := os.Stat("/opt/vendor"); err == nil && info.IsDir() {
			o.VendorDir = "/opt/vendor"
		}
	}
	src := filepath.Join(work, "source")
	if err := os.MkdirAll(src, 0o750); err != nil {
		return nil, err
	}
	if err := unpack(source, src); err != nil {
		return nil, err
	}
	if o.VendorDir != "" {
		if err := copyTree(o.VendorDir, filepath.Join(src, "publisher-vendor")); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(filepath.Join(src, "_quarto.yml"), []byte(quartoConfig(filepath.Join(src, "publisher-vendor"))), 0o640); err != nil {
		return nil, err
	}
	logPath := filepath.Join(work, "render.log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	// No execution: Python and R cells never run, resources are embedded.
	argv := []string{o.QuartoBin, "render", EntryName, "--to", "html", "--no-execute", "--embed-resources", "--output", "index.html"}
	// The wrapper closes the network for Quarto before handing over to it.
	if o.Wrapper != "" {
		if _, err := exec.LookPath(o.Wrapper); err == nil {
			argv = append([]string{o.Wrapper}, argv...)
		}
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = src
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=/tmp", "LANG=C.UTF-8",
		"DENO_NO_UPDATE_CHECK=1", "QUARTO_DENO_EXTRA_OPTIONS=--no-remote",
	}
	cmd.Stdout, cmd.Stderr = log, log
	runErr := cmd.Run()
	log.Close()
	if runErr != nil {
		tail, _ := os.ReadFile(logPath)
		return nil, fmt.Errorf("quarto render failed: %v: %s", runErr, tailOf(tail, 14000))
	}
	output := filepath.Join(src, "index.html")
	info, err := os.Lstat(output)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, invalid("rendered HTML is missing or invalid")
	}
	if info.Size() > o.MaxHTML {
		return nil, invalid("rendered HTML exceeds %d MiB", o.MaxHTML>>20)
	}
	content, err := os.ReadFile(output)
	if err != nil {
		return nil, err
	}
	content, err = Standalone(content)
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > o.MaxHTML {
		return nil, invalid("embedded output exceeds %d MiB", o.MaxHTML>>20)
	}
	return content, nil
}

func tailOf(b []byte, n int) string {
	s := strings.ToValidUTF8(string(b), "")
	if len(s) > n {
		s = s[len(s)-n:]
	}
	return s
}

// unpack extracts a package that Normalize already vetted; the checks are
// repeated here as defense against tampered transfer packages.
func unpack(source []byte, dst string) error {
	zr, err := zip.NewReader(bytes.NewReader(source), int64(len(source)))
	if err != nil {
		return invalid("invalid ZIP")
	}
	for _, f := range zr.File {
		if !fs.ValidPath(f.Name) || !f.Mode().IsRegular() {
			return invalid("unsafe source path")
		}
		target := filepath.Join(dst, filepath.FromSlash(f.Name))
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o640); err != nil {
			return err
		}
	}
	return nil
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o640)
	})
}

// quartoConfig is the only Quarto configuration a document may run with.
func quartoConfig(vendor string) string {
	cfg := "execute:\n  enabled: false\nformat:\n  html:\n    embed-resources: true\n"
	mathjax, err1 := os.Lstat(filepath.Join(vendor, "mathjax.js"))
	header, err2 := os.Lstat(filepath.Join(vendor, "header.html"))
	if err1 != nil || err2 != nil || !mathjax.Mode().IsRegular() || !header.Mode().IsRegular() {
		return cfg
	}
	return cfg + "    self-contained-math: true\n" +
		"    html-math-method:\n      method: mathjax\n      url: publisher-vendor/mathjax.js\n" +
		"    include-in-header: publisher-vendor/header.html\n"
}
