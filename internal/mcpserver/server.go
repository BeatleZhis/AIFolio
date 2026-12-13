// Package mcpserver exposes the publishing workflow as MCP tools and prompts
// over Streamable HTTP. Errors come back as tool results, never as protocol
// failures, so a model can read the reason and recover.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/artifacts"
	"github.com/BeatleZhis/AIFolio/internal/auth"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Deps struct {
	Svc *artifacts.Service
	// Base is the service's public origin, used in the curl recipe.
	Base    string
	Version string
	// MaxBody bounds one request; artifacts arrive as tool arguments.
	MaxBody     int64
	WaitDefault time.Duration
	WaitMax     time.Duration
}

const toolDocs = "This is aifolio: a self-hosted store for AI work artifacts. Agents publish documents here and get a permanent public link; humans browse and comment on them in the dashboard."

// New returns the Streamable HTTP handler. Requests must already carry a
// principal in their context, which the API's auth middleware provides.
func New(d Deps) http.Handler {
	if d.WaitDefault <= 0 {
		d.WaitDefault = 15 * time.Second
	}
	if d.WaitMax <= 0 {
		d.WaitMax = 120 * time.Second
	}
	if d.MaxBody <= 0 {
		d.MaxBody = 24 << 20
	}
	svc := d.Svc
	server := mcp.NewServer(&mcp.Implementation{Name: "aifolio", Title: "AIFolio", Version: d.Version}, nil)

	type whoamiArgs struct{}
	mcp.AddTool(server, &mcp.Tool{Name: "whoami", Description: "Report which account and connection this token authenticates. Use it to verify the connection works."}, func(ctx context.Context, _ *mcp.CallToolRequest, _ whoamiArgs) (*mcp.CallToolResult, whoamiOut, error) {
		p, err := principal(ctx)
		if err != nil {
			return fail[whoamiOut](err)
		}
		return ok(whoamiOut{UserID: p.UserID, Email: p.Email, Name: p.Name, Kind: p.Kind, Via: p.Via, ConnectionID: p.ConnectionID})
	})

	type publishArgs struct {
		Content        string `json:"content" jsonschema:"The document to publish. markdown: Markdown text. qmd: Quarto source (plain fenced code blocks only; executable cells are disabled). html: one complete self-contained HTML page."`
		Format         string `json:"format" jsonschema:"One of markdown, qmd, html."`
		Title          string `json:"title,omitempty" jsonschema:"Display title. Defaults to the front-matter title, else Untitled."`
		IdempotencyKey string `json:"idempotency_key" jsonschema:"Required, 1-128 characters, unique per attempt, e.g. a slug plus date. A retry with the same key returns the same build instead of a duplicate."`
		WaitSeconds    *int   `json:"wait_seconds,omitempty" jsonschema:"Seconds to wait for the render before returning, 0-120 (default 15)."`
	}
	publishDoc := `Publish a new artifact and get its permanent public link. ` + toolDocs +
		` Markdown and qmd are rendered by Quarto into a single self-contained HTML page: fenced code, Mermaid diagrams and $math$ work; Python and R never run. ` +
		`An html artifact must be self-contained: inline CSS and JavaScript, images as data: URIs. External resources, iframes, forms and meta refresh are rejected. ` +
		`The result carries build.status. When it is queued or running, call get_build until it is succeeded or failed; the URL serves the newest successful build. If the content is too large to generate in one tool call, use the upload_large_artifact prompt.`
	mcp.AddTool(server, &mcp.Tool{Name: "publish_artifact", Description: publishDoc}, func(ctx context.Context, _ *mcp.CallToolRequest, a publishArgs) (*mcp.CallToolResult, publishOut, error) {
		p, err := principal(ctx)
		if err != nil {
			return fail[publishOut](err)
		}
		res, err := svc.Publish(ctx, artifacts.PublishInput{Principal: p, IdempotencyKey: a.IdempotencyKey, Title: a.Title,
			Source: artifacts.Source{Data: []byte(a.Content), Format: domain.Format(a.Format)}})
		if err != nil {
			return fail[publishOut](err)
		}
		out, err := settle(ctx, svc, p, res, d.wait(a.WaitSeconds))
		if err != nil {
			return fail[publishOut](err)
		}
		return ok(out)
	})

	type updateArgs struct {
		ArtifactID     string `json:"artifact_id" jsonschema:"The artifact to update, from publish_artifact or list_artifacts."`
		Content        string `json:"content" jsonschema:"The complete new document."`
		BaseVersion    int64  `json:"base_version" jsonschema:"The artifact's current version (get_artifact). A mismatch is rejected with version_conflict naming the current version; retry with it."`
		Format         string `json:"format,omitempty" jsonschema:"Changes the format; omit to keep it."`
		Title          string `json:"title,omitempty" jsonschema:"Changes the title; omit to keep it."`
		IdempotencyKey string `json:"idempotency_key" jsonschema:"Required, 1-128 characters, unique per attempt, as for publish_artifact: a retry with the same key returns the same build instead of a duplicate revision."`
		WaitSeconds    *int   `json:"wait_seconds,omitempty" jsonschema:"Seconds to wait for the render, 0-120 (default 15)."`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "update_artifact", Description: `Update an artifact you own, keeping its link. The previous page stays live until the new revision renders successfully; a failed render changes nothing. ` + toolDocs}, func(ctx context.Context, _ *mcp.CallToolRequest, a updateArgs) (*mcp.CallToolResult, publishOut, error) {
		p, err := principal(ctx)
		if err != nil {
			return fail[publishOut](err)
		}
		res, err := svc.Publish(ctx, artifacts.PublishInput{Principal: p, IdempotencyKey: a.IdempotencyKey, Title: a.Title, ArtifactID: a.ArtifactID, BaseVersion: a.BaseVersion,
			Source: artifacts.Source{Data: []byte(a.Content), Format: domain.Format(a.Format)}})
		if err != nil {
			return fail[publishOut](err)
		}
		out, err := settle(ctx, svc, p, res, d.wait(a.WaitSeconds))
		if err != nil {
			return fail[publishOut](err)
		}
		return ok(out)
	})

	type artifactArgs struct {
		ArtifactID     string `json:"artifact_id" jsonschema:"The artifact to read."`
		IncludeContent bool   `json:"include_content,omitempty" jsonschema:"Include the published HTML page in the result."`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "get_artifact", Description: "Read an artifact's metadata, current version and latest build; optionally the published page."}, func(ctx context.Context, _ *mcp.CallToolRequest, a artifactArgs) (*mcp.CallToolResult, artifactOut, error) {
		p, err := principal(ctx)
		if err != nil {
			return fail[artifactOut](err)
		}
		info, content, err := svc.GetArtifact(ctx, p, a.ArtifactID, a.IncludeContent)
		if err != nil {
			return fail[artifactOut](err)
		}
		return ok(artifactOut{Artifact: info, Content: string(content)})
	})

	type listArgs struct {
		Limit  int `json:"limit,omitempty" jsonschema:"Maximum rows, default 50, at most 200."`
		Offset int `json:"offset,omitempty" jsonschema:"Rows to skip, for paging."`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "list_artifacts", Description: "List the artifacts of this account, most recently updated first."}, func(ctx context.Context, _ *mcp.CallToolRequest, a listArgs) (*mcp.CallToolResult, listOut, error) {
		p, err := principal(ctx)
		if err != nil {
			return fail[listOut](err)
		}
		items, err := svc.ListArtifacts(ctx, p, a.Limit, a.Offset)
		if err != nil {
			return fail[listOut](err)
		}
		return ok(listOut{Artifacts: items})
	})

	type buildArgs struct {
		BuildID string `json:"build_id" jsonschema:"The build to check, from publish_artifact or update_artifact."`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "get_build", Description: "Check a render: queued, running, succeeded, failed or cancelled, with the reason when it failed."}, func(ctx context.Context, _ *mcp.CallToolRequest, a buildArgs) (*mcp.CallToolResult, artifacts.BuildInfo, error) {
		p, err := principal(ctx)
		if err != nil {
			return fail[artifacts.BuildInfo](err)
		}
		info, err := svc.GetBuild(ctx, p, a.BuildID)
		if err != nil {
			return fail[artifacts.BuildInfo](err)
		}
		return ok(info)
	})

	server.AddPrompt(&mcp.Prompt{Name: "publish_artifact", Description: "Guidance for publishing content with the right artifact format.",
		Arguments: []*mcp.PromptArgument{{Name: "content", Description: "The content to publish.", Required: true}, {Name: "title", Description: "A display title; inferred when empty."}}},
		func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			title := req.Params.Arguments["title"]
			if title == "" {
				title = "(infer a short, descriptive title from the content)"
			}
			return prompt("Publishing content to aifolio", publishPrompt(title, req.Params.Arguments["content"])), nil
		})
	server.AddPrompt(&mcp.Prompt{Name: "upload_large_artifact", Description: "Publish a file too large to generate as tool output by calling the HTTP API with curl.",
		Arguments: []*mcp.PromptArgument{{Name: "content_path", Description: "Local path of the file to publish.", Required: true}, {Name: "format", Description: "markdown, qmd or html.", Required: true}, {Name: "title", Description: "A display title."}}},
		func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return prompt("Uploading a large artifact with curl", uploadPrompt(d.Base, req.Params.Arguments["content_path"], req.Params.Arguments["format"], req.Params.Arguments["title"])), nil
		})

	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: d.MaxBody})
}

// ---- wire types ----

type whoamiOut struct {
	UserID       string `json:"user_id"`
	Email        string `json:"email"`
	Name         string `json:"name" jsonschema:"The connection label for agents."`
	Kind         string `json:"kind" jsonschema:"human or agent"`
	Via          string `json:"via" jsonschema:"How the caller authenticated: pat, oauth."`
	ConnectionID string `json:"connection_id"`
}

type publishOut struct {
	Artifact artifacts.ArtifactInfo `json:"artifact"`
	Build    artifacts.BuildInfo    `json:"build"`
	Reused   bool                   `json:"reused" jsonschema:"True when an earlier request with the same idempotency key already created this build."`
}

type artifactOut struct {
	Artifact artifacts.ArtifactInfo `json:"artifact"`
	Content  string                 `json:"content,omitempty" jsonschema:"The published HTML page; empty unless include_content was set."`
}

type listOut struct {
	Artifacts []artifacts.ArtifactInfo `json:"artifacts"`
}

// ---- helpers ----

func ok[Out any](out Out) (*mcp.CallToolResult, Out, error) {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, out, nil
}

func fail[Out any](err error) (*mcp.CallToolResult, Out, error) {
	text := "internal: the request could not be completed"
	if e, ok := domain.As(err); ok {
		text = e.Error()
	} else if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		text = "cancelled: the call was interrupted"
	}
	var zero Out
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}, zero, nil
}

func principal(ctx context.Context) (*auth.Principal, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok || p == nil {
		return nil, auth.ErrUnauthorized
	}
	return p, nil
}

// wait maps the argument onto a duration: nil selects the default, zero
// returns at once, anything else is capped at WaitMax.
func (d Deps) wait(seconds *int) time.Duration {
	if seconds == nil {
		return d.WaitDefault
	}
	if *seconds <= 0 {
		return 0
	}
	if time.Duration(*seconds)*time.Second > d.WaitMax {
		return d.WaitMax
	}
	return time.Duration(*seconds) * time.Second
}

// settle refreshes the artifact and, when asked to wait, the build.
func settle(ctx context.Context, svc *artifacts.Service, p *auth.Principal, res *artifacts.Published, wait time.Duration) (publishOut, error) {
	if res.Reused || res.Build.Status.Terminal() || wait == 0 {
		info, _, err := svc.GetArtifact(ctx, p, res.Artifact.ID, false)
		if err != nil {
			return publishOut{}, err
		}
		build, err := svc.BuildStatus(ctx, res.Build.ID)
		if err != nil {
			return publishOut{}, err
		}
		return publishOut{Artifact: info, Build: build, Reused: res.Reused}, nil
	}
	if _, err := svc.Wait(ctx, res.Build.ID, wait); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return publishOut{}, err
	}
	info, _, err := svc.GetArtifact(ctx, p, res.Artifact.ID, false)
	if err != nil {
		return publishOut{}, err
	}
	build, err := svc.BuildStatus(ctx, res.Build.ID)
	if err != nil {
		return publishOut{}, err
	}
	return publishOut{Artifact: info, Build: build}, nil
}

func prompt(description string, messages ...string) *mcp.GetPromptResult {
	res := &mcp.GetPromptResult{Description: description}
	for _, m := range messages {
		res.Messages = append(res.Messages, &mcp.PromptMessage{Role: mcp.Role("user"), Content: &mcp.TextContent{Text: m}})
	}
	return res
}

func publishPrompt(title, content string) string {
	var b strings.Builder
	b.WriteString("Publish the content below with the `publish_artifact` tool.\n\nFormat:\n")
	b.WriteString("- Prefer `markdown` for text, tables, code blocks, Mermaid diagrams and $math$: it is rendered server-side by Quarto into one self-contained page.\n")
	b.WriteString("- Use `qmd` for Quarto features such as a theme or table of contents (set in the YAML front matter). Executable cells are disabled; write plain fenced code blocks.\n")
	b.WriteString("- Use `html` only when a custom layout or script is essential. The page must be self-contained: inline CSS and JavaScript, images as data: URIs. External resources, iframes, forms and meta refresh are rejected.\n")
	b.WriteString("- Pass a unique `idempotency_key` (a slug plus date works). If the call times out, retry with the same key to get the same build back.\n")
	b.WriteString("- Read `build.status` in the result. Until it is `succeeded`, poll `get_build`; the URL serves the newest successful build.\n")
	fmt.Fprintf(&b, "\nTitle: %s\n\nContent to publish:\n---\n%s\n---\n", title, content)
	return b.String()
}

func uploadPrompt(base, contentPath, format, title string) string {
	if base == "" {
		base = "__BASE__"
	}
	if title == "" {
		title = "(infer a short, descriptive title from the content)"
	}
	return fmt.Sprintf("The file at `%s` is too large to pass as a tool argument in one response. Publish it by calling the HTTP API with curl, "+
		"streaming the content off disk. This needs local shell access. "+toolDocs+"\n\n"+
		"Set AIFOLIO_TOKEN in your environment first; never put the token on a command line. Then:\n\n"+
		"```bash\n"+
		"BASE=%q\n"+
		"CURL_CFG=$(mktemp); trap 'rm -f \"$CURL_CFG\"' EXIT\n"+
		"printf 'header = \"Authorization: Bearer %%s\"\\n' \"$AIFOLIO_TOKEN\" > \"$CURL_CFG\"\n\n"+
		"jq -n --rawfile content %q --arg format %q --arg title %q --arg key \"$(date +%%Y%%m%%d-%%H%%M%%S)\" \\\n"+
		"  '{format:$format, title:$title, idempotency_key:$key, content:$content}' \\\n"+
		"| curl -sS -X POST \"$BASE/api/v1/artifacts\" -K \"$CURL_CFG\" -H \"Content-Type: application/json\" -d @-\n"+
		"```\n\n"+
		"The response is JSON with .artifact and .build. Poll GET $BASE/api/v1/builds/<build.build_id> with the same Authorization header "+
		"until .status is succeeded or failed; .artifact.url is the public link. For a ZIP with local resources send multipart/form-data "+
		"instead: field file plus format, title and idempotency_key.",
		contentPath, base, contentPath, format, title)
}
