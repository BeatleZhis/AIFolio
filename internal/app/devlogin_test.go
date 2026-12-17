package app

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/config"
	"github.com/BeatleZhis/AIFolio/internal/domain"
)

// On a laptop the dashboard is reachable through the dev login alone.
func TestDevLogin(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		PublicBaseURL: "http://localhost:8080",
		Meta:          config.MetaConfig{Driver: "sqlite", SQLitePath: filepath.Join(dir, "meta.db")},
		Blob:          config.BlobConfig{Driver: "disk", DiskDir: filepath.Join(dir, "blobs"), InlineMax: 4096},
		Limits:        domain.Limits{MaxSourceBytes: 1 << 20, MaxHTMLBytes: 1 << 20, MaxQueued: 5, MaxArtifactsPerUser: 5, MaxBytesPerUser: 8 << 20},
		Build:         config.BuildConfig{Executor: "local", MaxRunning: 1, RenderTimeout: time.Minute, TotalDeadline: time.Minute, PollInterval: 10 * time.Millisecond, StagingTTL: time.Minute},
		Retention:     config.RetentionConfig{Interval: time.Hour, FailedBuilds: 7 * 24 * time.Hour, ClosedArtifacts: 30 * 24 * time.Hour, OrphanGrace: time.Hour},
		Auth:          config.AuthConfig{SessionSecret: strings.Repeat("s", 32), SessionTTL: time.Hour, DevLoginEmail: "dev@example.com"},
	}
	a, err := Open(context.Background(), Options{Cfg: cfg, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	server := httptest.NewServer(a.Handler(nil))
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	client := server.Client()
	client.Jar = jar
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	res, err := client.Get(server.URL + "/login/dev")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/dashboard" {
		t.Fatalf("dev login: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	res, err = client.Get(server.URL + "/dashboard")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "dev@example.com") || !strings.Contains(string(body), "Мои артефакты") || !strings.Contains(string(body), "Знакомство с AIFolio") {
		t.Fatalf("dashboard after dev login: %d %s", res.StatusCode, body)
	}
	// A second login must reuse the account rather than fail on the unique email.
	res, err = client.Get(server.URL + "/login/dev")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("second dev login: %d", res.StatusCode)
	}
	user, err := a.Accounts.FindUser(context.Background(), "dev@example.com")
	if err != nil || user.Roles == nil {
		t.Fatalf("dev account: %v %+v", err, user)
	}
}
