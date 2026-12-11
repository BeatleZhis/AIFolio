package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// HTTPTransfer speaks the service's internal endpoints. It is what the
// containers of a render Job use; the capability is the only credential.
type HTTPTransfer struct {
	// BaseURL is the service origin, e.g. http://aifolio-api:8080.
	BaseURL string
	// MaxBody is the largest response accepted, in bytes.
	MaxBody int64
	Client  *http.Client
}

func NewHTTPTransfer(baseURL string) *HTTPTransfer {
	return &HTTPTransfer{BaseURL: strings.TrimRight(baseURL, "/"), MaxBody: 110 << 20, Client: &http.Client{
		Timeout: 2 * time.Minute,
		// Never follow a redirect: a redirect would leak the capability.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (t *HTTPTransfer) call(ctx context.Context, method, p, capability string, body io.Reader, contentType string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, t.BaseURL+p, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+capability)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := t.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return nil, fmt.Errorf("%s %s: %s", method, p, strings.TrimSpace(string(msg)+" ("+res.Status+")"))
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, t.MaxBody+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > t.MaxBody {
		return nil, errors.New("transfer exceeds the size limit")
	}
	return data, nil
}

func (t *HTTPTransfer) FetchSource(ctx context.Context, buildID, capability string) ([]byte, error) {
	return t.call(ctx, http.MethodGet, "/internal/builds/"+buildID+"/source", capability, nil, "")
}

func (t *HTTPTransfer) PutResult(ctx context.Context, buildID, capability string, html []byte) error {
	_, err := t.call(ctx, http.MethodPut, "/internal/builds/"+buildID+"/result", capability, bytes.NewReader(html), "text/html; charset=utf-8")
	return err
}

func (t *HTTPTransfer) PutError(ctx context.Context, buildID, capability, message string) error {
	body, _ := json.Marshal(map[string]string{"error": message})
	_, err := t.call(ctx, http.MethodPost, "/internal/builds/"+buildID+"/error", capability, bytes.NewReader(body), "application/json")
	return err
}

// JobEnv is the environment every container of a render Job receives.
type JobEnv struct {
	BuildID string
	Token   string
	URL     string
	Work    string
}

// JobEnvFromEnviron reads the Job environment; AIFOLIO_WORK defaults to /work.
func JobEnvFromEnviron() (JobEnv, error) {
	env := JobEnv{BuildID: os.Getenv("BUILD_ID"), Token: os.Getenv("TRANSFER_TOKEN"), URL: os.Getenv("TRANSFER_URL"), Work: os.Getenv("AIFOLIO_WORK")}
	if env.Work == "" {
		env.Work = "/work"
	}
	if env.BuildID == "" || env.Token == "" || env.URL == "" {
		return env, errors.New("BUILD_ID, TRANSFER_TOKEN and TRANSFER_URL are required")
	}
	return env, nil
}

// Fetch writes the build's source package to work/source.zip.
func Fetch(ctx context.Context, t *HTTPTransfer, env JobEnv) error {
	data, err := t.FetchSource(ctx, env.BuildID, env.Token)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(env.Work, "source.zip"), data, 0o640)
}

// Upload waits for the renderer to finish, then posts the page or its error.
// The renderer only ever writes files; it holds no credential.
func Upload(ctx context.Context, t *HTTPTransfer, env JobEnv, wait time.Duration, maxHTML int64) error {
	finished := filepath.Join(env.Work, "finished")
	deadline := time.Now().Add(wait)
	for {
		if _, err := os.Stat(finished); err == nil {
			break
		}
		if time.Now().After(deadline) {
			return t.PutError(ctx, env.BuildID, env.Token, "render did not complete")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	page := filepath.Join(env.Work, "index.html")
	if info, err := os.Lstat(page); err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= maxHTML {
		data, err := os.ReadFile(page)
		if err != nil {
			return err
		}
		return t.PutResult(ctx, env.BuildID, env.Token, data)
	}
	message := "render failed"
	if info, err := os.Lstat(filepath.Join(env.Work, "error.txt")); err == nil && info.Mode().IsRegular() {
		if data, err := os.ReadFile(filepath.Join(env.Work, "error.txt")); err == nil {
			message = clip(string(data), 16000)
		}
	}
	return t.PutError(ctx, env.BuildID, env.Token, message)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
