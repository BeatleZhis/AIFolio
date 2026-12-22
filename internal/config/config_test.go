package config

import (
	"strings"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/domain"
)

func devConfig(base string) *Config {
	return &Config{PublicBaseURL: base,
		Meta:      MetaConfig{Driver: "sqlite"},
		Blob:      BlobConfig{Driver: "disk", InlineMax: 4096},
		Retention: RetentionConfig{Interval: time.Hour, FailedBuilds: 7 * 24 * time.Hour, ClosedArtifacts: 30 * 24 * time.Hour, OrphanGrace: time.Hour},
		Limits:    domain.Limits{MaxQueued: 5},
		Build:     BuildConfig{Executor: "local", MaxRunning: 1, RenderTimeout: time.Minute, TotalDeadline: time.Minute},
		Auth:      AuthConfig{SessionSecret: strings.Repeat("s", 32), DevLoginEmail: "dev@example.com"}}
}

// The dev login is a backdoor by design, so it must never leave loopback.
func TestDevLoginIsConfinedToLoopback(t *testing.T) {
	for _, base := range []string{"https://aifolio.example.com", "http://192.168.1.5:8080", "http://aifolio.example.com:8080"} {
		c := devConfig(base)
		if c.PublicHosts == nil {
			c.PublicHosts = []string{}
		}
		err := c.Validate("serve")
		if err == nil || !strings.Contains(err.Error(), "loopback") {
			t.Errorf("%s: want a loopback refusal, got %v", base, err)
		}
	}
	for _, base := range []string{"http://localhost:8080", "http://127.0.0.1:8080", "http://[::1]:8080"} {
		if err := devConfig(base).Validate("serve"); err != nil {
			t.Errorf("%s: want acceptance, got %v", base, err)
		}
	}
}

// Public document links point at the reader host when one is configured and
// at the service's own origin otherwise; the scheme always follows the base.
func TestReaderURL(t *testing.T) {
	c := &Config{PublicBaseURL: "https://aifolio.example.com"}
	if got := c.ReaderURL(); got != "https://aifolio.example.com" {
		t.Fatalf("without a reader host: %s", got)
	}
	c.PublicHosts = []string{"read.aifolio.example.com", "read2.aifolio.example.com"}
	if got := c.ReaderURL(); got != "https://read.aifolio.example.com" {
		t.Fatalf("with reader hosts the first one is used: %s", got)
	}
	c.PublicBaseURL = "http://localhost:8080"
	if got := c.ReaderURL(); got != "http://read.aifolio.example.com" {
		t.Fatalf("the scheme follows the base URL: %s", got)
	}
}

func TestPublicHostsMustBeBareHostnames(t *testing.T) {
	for _, bad := range []string{"https://read.example.com", "read.example.com/d", "user@read.example.com", " read.example.com", ""} {
		c := devConfig("http://localhost:8080")
		c.PublicHosts = []string{bad}
		if err := c.Validate("serve"); err == nil || !strings.Contains(err.Error(), "PUBLIC_HOSTS") {
			t.Fatalf("%q accepted (%v)", bad, err)
		}
	}
	c := devConfig("http://localhost:8080")
	c.PublicHosts = []string{"read.localhost:8099"}
	if err := c.Validate("serve"); err != nil {
		t.Fatalf("a host with a port is a hostname too: %v", err)
	}
}

// The retention settings come from AIFOLIO_RETENTION_* with the documented
// defaults; the window and the grace must be positive, the pass can be off.
func TestRetentionSettings(t *testing.T) {
	c := devConfig("http://localhost:8080")
	c.Retention = RetentionConfig{}
	if err := c.Validate("serve"); err == nil || !strings.Contains(err.Error(), "AIFOLIO_RETENTION_CLOSED_ARTIFACTS") || !strings.Contains(err.Error(), "AIFOLIO_RETENTION_ORPHAN_GRACE") {
		t.Fatalf("a zero window and grace must be refused by name: %v", err)
	}
	c.Retention = RetentionConfig{Interval: 0, FailedBuilds: 0, ClosedArtifacts: time.Hour, OrphanGrace: time.Hour}
	if err := c.Validate("serve"); err != nil {
		t.Fatalf("a switched-off pass and unlimited failures are allowed: %v", err)
	}
	set := func(k, v string) {
		t.Setenv(k, v)
	}
	set("AIFOLIO_RETENTION_INTERVAL", "30m")
	set("AIFOLIO_RETENTION_FAILED_BUILDS", "0")
	set("AIFOLIO_RETENTION_CLOSED_ARTIFACTS", "48h")
	set("AIFOLIO_RETENTION_ORPHAN_GRACE", "10m")
	set("AIFOLIO_RETENTION_AUDIT", "8760h")
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := RetentionConfig{Interval: 30 * time.Minute, FailedBuilds: 0, ClosedArtifacts: 48 * time.Hour, OrphanGrace: 10 * time.Minute, Audit: 365 * 24 * time.Hour}
	if got.Retention != want {
		t.Fatalf("retention: %+v, want %+v", got.Retention, want)
	}
}
