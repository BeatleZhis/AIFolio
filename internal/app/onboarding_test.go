package app

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/onboarding"
)

// Every account starts with the welcome document, exactly once.
func TestOnboarding(t *testing.T) {
	h := newHarness(t)
	h.t = t
	ctx := context.Background()

	first, err := h.app.Onboard(ctx, h.user.ID, "ru")
	if err != nil || first.Reused || first.Artifact.Title != onboarding.Title {
		t.Fatalf("first onboarding: %v %+v", err, first)
	}
	if done := h.settle(first.Build.ID); done.Status != domain.BuildSucceeded {
		t.Fatalf("welcome build: %+v", done)
	}
	p := strings.TrimPrefix(first.Artifact.URL("http://aifolio.test"), "http://aifolio.test")
	status, _, body := h.do("GET", p, "", nil, nil)
	if status != http.StatusOK || !strings.Contains(body, "Добро пожаловать") || !strings.Contains(body, "http://aifolio.test/mcp") {
		t.Fatalf("welcome page: %d %q", status, body[:min(len(body), 300)])
	}

	again, err := h.app.Onboard(ctx, h.user.ID, "ru")
	if err != nil || !again.Reused || again.Artifact.ID != first.Artifact.ID {
		t.Fatalf("second onboarding must reuse: %v %+v", err, again)
	}

	// The backfill reaches only accounts without artifacts.
	bob, err := h.app.Accounts.CreateUser(ctx, "bob@example.com", "Bob")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.app.OnboardAll(ctx); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{h.user.ID, bob.ID} {
		items, err := h.app.Svc.ListArtifacts(ctx, &auth.Principal{UserID: u}, 10, 0)
		if err != nil || len(items) != 1 || items[0].Title != onboarding.Title {
			t.Fatalf("user %s: %v %d artifacts", u, err, len(items))
		}
	}
	// The system connection is shared by repeated runs and is not a token.
	conns, err := h.app.Accounts.ListConnections(ctx, bob.ID)
	if err != nil || len(conns) != 1 || conns[0].Kind != domain.ConnectionSystem || conns[0].TokenHash != nil {
		t.Fatalf("system connections: %v %+v", err, conns)
	}
}
