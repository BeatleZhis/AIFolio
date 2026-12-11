// Package onboarding ships the welcome document every new account receives.
package onboarding

import (
	_ "embed"
	"strings"
)

//go:embed overview.md
var overview string

// Title is the document's display title.
const Title = "Знакомство с AIFolio"

// IDempotencyKey makes seeding repeatable: a second run returns the same artifact.
const IDempotencyKey = "onboarding-v1"

// Overview returns the welcome document with the service's public URL in
// place of the placeholder.
func Overview(baseURL string) string {
	return strings.ReplaceAll(overview, "__BASE_URL__", strings.TrimRight(baseURL, "/"))
}
