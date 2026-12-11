package config

import (
	"strings"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/domain"
)

func devConfig(base string) *Config {
	return &Config{PublicBaseURL: base,
		Meta:   MetaConfig{Driver: "sqlite"},
		Blob:   BlobConfig{Driver: "disk", InlineMax: 4096},
		Limits: domain.Limits{MaxQueued: 5},
		Build:  BuildConfig{Executor: "local", MaxRunning: 1, RenderTimeout: time.Minute, TotalDeadline: time.Minute},
		Auth:   AuthConfig{SessionSecret: strings.Repeat("s", 32), DevLoginEmail: "dev@example.com"}}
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
