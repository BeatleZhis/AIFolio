// Package domain holds the service's core types: entities, value objects and
// the error vocabulary shared by the HTTP API and the MCP tool surface.
package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Format is the source format an artifact is published in.
type Format string

const (
	FormatMarkdown Format = "markdown"
	FormatQuarto   Format = "qmd"
	FormatHTML     Format = "html"
)

// ParseFormat validates a user-supplied format name.
func ParseFormat(s string) (Format, error) {
	switch f := Format(s); f {
	case FormatMarkdown, FormatQuarto, FormatHTML:
		return f, nil
	}
	return "", Badf("unknown format %q: expected markdown, qmd or html", s)
}

type Visibility string

const (
	// VisibilityLink lets anyone who knows the artifact UUID read it.
	VisibilityLink Visibility = "link"
	// VisibilityPrivate is reserved for a later release; nothing sets it yet.
	VisibilityPrivate Visibility = "private"
)

type BuildStatus string

const (
	// BuildStaging: the build row exists but its source is still being written.
	BuildStaging   BuildStatus = "staging"
	BuildQueued    BuildStatus = "queued"
	BuildRunning   BuildStatus = "running"
	BuildSucceeded BuildStatus = "succeeded"
	BuildFailed    BuildStatus = "failed"
	BuildCancelled BuildStatus = "cancelled"
	// BuildPruned marks an old successful revision whose content the revision
	// limit removed; the row remains as a tombstone.
	BuildPruned BuildStatus = "pruned"
)

// Terminal reports whether no further state change is expected.
func (s BuildStatus) Terminal() bool {
	return s == BuildSucceeded || s == BuildFailed || s == BuildCancelled || s == BuildPruned
}

// Error is the single error type crossing package boundaries. Kind maps
// one-to-one onto both an HTTP status and an MCP tool error prefix.
type Error struct {
	Kind       Kind
	Message    string
	RetryAfter time.Duration
}

func (e *Error) Error() string { return string(e.Kind) + ": " + e.Message }

type Kind string

const (
	KindNotFound        Kind = "not_found"
	KindVersionConflict Kind = "version_conflict"
	KindPrecondition    Kind = "precondition_required"
	KindConflict        Kind = "conflict"
	KindQuota           Kind = "quota_exceeded"
	KindBusy            Kind = "busy"
	KindInvalid         Kind = "invalid"
	KindForbidden       Kind = "forbidden"
	KindUnauthorized    Kind = "unauthorized"
	KindRateLimited     Kind = "rate_limited"
	// KindGone marks an expired build capability (HTTP 410).
	KindGone Kind = "gone"
)

func E(kind Kind, format string, args ...any) *Error {
	return &Error{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

// Badf builds an invalid-input error.
func Badf(format string, args ...any) *Error { return E(KindInvalid, format, args...) }

// NotFound reports a missing resource without leaking whether it exists
// under another owner.
func NotFound(what string) *Error { return E(KindNotFound, "%s not found", what) }

// IsKind reports whether err is a domain error of the given kind.
func IsKind(err error, kind Kind) bool {
	e, ok := As(err)
	return ok && e.Kind == kind
}

// As extracts an *Error from err.
func As(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

// HTTPStatus maps an error to an HTTP status code.
func HTTPStatus(err error) int {
	if e, ok := As(err); ok {
		switch e.Kind {
		case KindNotFound:
			return 404
		case KindVersionConflict:
			return 412
		case KindPrecondition:
			return 428
		case KindConflict:
			return 409
		case KindQuota:
			return 429
		case KindBusy:
			return 429
		case KindInvalid:
			return 422
		case KindForbidden:
			return 403
		case KindUnauthorized:
			return 401
		case KindRateLimited:
			return 429
		case KindGone:
			return 410
		}
	}
	return 500
}

type Role string

const RoleAdmin Role = "admin"

type User struct {
	ID          string
	Email       string
	DisplayName string
	Roles       []Role
	// BytesUsed is the quota accounting for stored sources and results.
	BytesUsed int64
	CreatedAt time.Time
}

func (u *User) HasRole(role Role) bool {
	for _, r := range u.Roles {
		if r == role {
			return true
		}
	}
	return false
}

// ConnectionKind distinguishes a personal token from an OAuth-authorized client.
type ConnectionKind string

const (
	ConnectionPAT   ConnectionKind = "pat"
	ConnectionOAuth ConnectionKind = "oauth"
	// ConnectionSystem publishes on the user's behalf without an agent.
	ConnectionSystem ConnectionKind = "system"
)

type Connection struct {
	ID     string
	UserID string
	Kind   ConnectionKind
	Label  string
	// TokenHash is the sha256 of a personal token; nil for OAuth clients.
	TokenHash *string
	// ClientID is the OAuth client id; nil for personal tokens.
	ClientID   *string
	CreatedAt  time.Time
	ExpiresAt  *time.Time
	RevokedAt  *time.Time
	LastUsedAt *time.Time
}

// ActiveAt reports whether the connection may be used at the given time.
func (c *Connection) ActiveAt(now time.Time) bool {
	if c.RevokedAt != nil {
		return false
	}
	return c.ExpiresAt == nil || c.ExpiresAt.After(now)
}

type Session struct {
	ID        string
	UserID    string
	TokenHash string
	CreatedAt time.Time
	ExpiresAt time.Time
}

type Artifact struct {
	ID           string
	OwnerID      string
	ConnectionID string
	Title        string
	Format       Format
	Visibility   Visibility
	// Version is the optimistic-concurrency counter; it increments on every
	// accepted mutation.
	Version           int64
	DesiredBuildID    *string
	PublishedBuildID  *string
	PublishedByteSize int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
	FirstPublishedAt  *time.Time
	DeletedAt         *time.Time
}

func (a *Artifact) URL(base string) string { return base + "/d/" + a.ID + "/" }

// CanRead is the single authorization gate for reading an artifact. Every
// future visibility mode must be added here and nowhere else.
func (a *Artifact) CanRead(userID string) bool {
	if a.DeletedAt != nil || a.PublishedBuildID == nil {
		return false
	}
	switch a.Visibility {
	case VisibilityLink:
		return true
	case VisibilityPrivate:
		return userID != "" && userID == a.OwnerID
	default:
		return false
	}
}

type Build struct {
	ID         string
	ArtifactID string
	Status     BuildStatus
	// SourceKey / SourceInline are mutually exclusive: small sources are kept
	// in the row, larger ones in the blob store.
	SourceKey    string
	SourceInline []byte
	SourceSize   int64
	HTMLKey      string
	HTMLInline   []byte
	HTMLSize     int64
	SHA256       string
	// Idempotency is sha256("<connection>:<key>").
	Idempotency string
	RequestHash string
	Error       string
	CreatedAt   time.Time
	StartedAt   *time.Time
	FinishedAt  *time.Time
}

// StoredBytes is the build's share of its owner's quota: source plus
// result. An html artifact stores one body that serves as both and was
// charged once.
func (b *Build) StoredBytes() int64 {
	if b.SourceSize == 0 {
		return b.HTMLSize
	}
	if b.HTMLSize == 0 {
		return b.SourceSize
	}
	if b.SourceKey != "" && b.SourceKey == b.HTMLKey {
		return b.SourceSize
	}
	if b.SourceKey == "" && b.HTMLKey == "" && bytes.Equal(b.SourceInline, b.HTMLInline) {
		return b.SourceSize
	}
	return b.SourceSize + b.HTMLSize
}

// Limits are the service quotas; config supplies the values.
type Limits struct {
	MaxSourceBytes         int64
	MaxHTMLBytes           int64
	MaxQueued              int
	MaxArtifactsPerUser    int64
	MaxBytesPerUser        int64
	MaxVersionsPerArtifact int
	RetryAfter             time.Duration
}

// MarshalRoles encodes roles for storage.
func MarshalRoles(roles []Role) string {
	b, _ := json.Marshal(roles)
	if b == nil {
		b = []byte("[]")
	}
	return string(b)
}

// UnmarshalRoles decodes stored roles; an empty value yields no roles.
func UnmarshalRoles(s string) []Role {
	var roles []Role
	_ = json.Unmarshal([]byte(s), &roles)
	return roles
}

// NormalizeEmail lower-cases and trims an email address.
func NormalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }
