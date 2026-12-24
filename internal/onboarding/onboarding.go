// Package onboarding ships the welcome document every new account receives.
package onboarding

import (
	_ "embed"
	"strings"
)

//go:embed overview.md
var overview string

//go:embed overview.en.md
var overviewEn string

// Title is the document's display title.
const Title = "Знакомство с AIFolio"

// IDempotencyKey makes seeding repeatable: a second run returns the same artifact.
const IDempotencyKey = "onboarding-v1"

// IDempotencyKeyEn is the English document's key: an account that signed in
// in English once keeps its English document.
const IDempotencyKeyEn = "onboarding-v1-en"

// Overview returns the welcome document in the given language ("ru", "en")
// with the service's public URL in place of the placeholder; an unknown
// language gets the Russian document.
func Overview(baseURL, lang string) string {
	text := overview
	if lang == "en" {
		text = overviewEn
	}
	return strings.ReplaceAll(text, "__BASE_URL__", strings.TrimRight(baseURL, "/"))
}

// Key is the idempotency key of the welcome document in the language.
func Key(lang string) string {
	if lang == "en" {
		return IDempotencyKeyEn
	}
	return IDempotencyKey
}
