// Command aifolio runs the artifact service: `serve` (API, MCP, dashboard),
// `worker`, the render-Job helpers `render` and `transfer`, and admin commands.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/accounts"
	"github.com/BeatleZhis/AIFolio/internal/app"
	"github.com/BeatleZhis/AIFolio/internal/auth/password"
	"github.com/BeatleZhis/AIFolio/internal/build"
	"github.com/BeatleZhis/AIFolio/internal/config"
	"github.com/BeatleZhis/AIFolio/internal/domain"
	"github.com/BeatleZhis/AIFolio/internal/render"
	"github.com/BeatleZhis/AIFolio/internal/storagecheck"
	"github.com/BeatleZhis/AIFolio/internal/worker"
)

// version is set at build time with -ldflags.
var version = "0.1.0"

const usage = `usage: aifolio <command> [flags]

  serve      run the API, MCP endpoint and dashboard
               --worker   also run the build worker in-process (development)
  worker     run the build worker
  migrate    apply database migrations and exit
  render     render Job entrypoint (reads $AIFOLIO_WORK/source.zip)
  transfer   transfer Job entrypoint: fetch | upload
  storage    verify — check the metadata against the blob store (read-only)
  user       create --email <email> [--name <name>]
  token      create --email <email> --label <name> [--ttl 2160h]
             list --email <email>
             revoke --email <email> --id <connection id>
  version    print the version
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "serve":
		err = serve(ctx, args)
	case "worker":
		err = runWorker(ctx)
	case "migrate":
		err = withStore(ctx, func(_ *app.App) error { return nil })
	case "render":
		err = renderJob(ctx)
	case "transfer":
		err = transferJob(ctx, args)
	case "storage":
		err = storageCmd(ctx, args)
	case "user":
		err = userCmd(ctx, args)
	case "token":
		err = tokenCmd(ctx, args)
	case "version", "-v", "--version":
		fmt.Println("aifolio " + version)
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		// storage verify has already printed its report: the exit code is the answer.
		if !errors.Is(err, storagecheck.ErrMismatch) {
			slog.Error("aifolio failed", "command", os.Args[1], "err", err)
		}
		os.Exit(1)
	}
}

func setupLogger(level string) {
	var lv slog.Level
	if err := lv.UnmarshalText([]byte(level)); err != nil {
		lv = slog.LevelInfo
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lv})))
}

func serve(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	withWorker := fs.Bool("worker", false, "also run the build worker in-process (development)")
	_ = fs.Parse(args)
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.Validate("serve"); err != nil {
		return err
	}
	setupLogger(cfg.LogLevel)
	a, err := app.Open(ctx, app.Options{Cfg: cfg, Version: version})
	if err != nil {
		return err
	}
	defer a.Close()
	// The administrator account is in place before the first request.
	if err := a.EnsureAdmin(ctx); err != nil {
		return err
	}
	if err := a.OnboardAll(ctx); err != nil {
		slog.Warn("onboarding backfill failed", "err", err)
	}

	var wk *worker.Worker
	if *withWorker {
		if wk, err = a.Worker(); err != nil {
			return err
		}
		go func() { _ = wk.Run(ctx) }()
	}
	srv := &http.Server{Addr: cfg.ListenAddr, Handler: a.Handler(readyProbe(wk)), ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10}
	errs := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", cfg.ListenAddr, "public", cfg.PublicBaseURL, "version", version)
		errs <- srv.ListenAndServe()
	}()
	select {
	case err := <-errs:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

// readyProbe lets /readyz report a stalled in-process worker.
func readyProbe(wk *worker.Worker) func() error {
	if wk == nil {
		return nil
	}
	return func() error { return wk.Ready(context.Background(), 30*time.Second) }
}

func runWorker(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.Validate("worker"); err != nil {
		return err
	}
	setupLogger(cfg.LogLevel)
	a, err := app.Open(ctx, app.Options{Cfg: cfg, Version: version})
	if err != nil {
		return err
	}
	defer a.Close()
	w, err := a.Worker()
	if err != nil {
		return err
	}
	// The worker ends some builds itself (cancellations, deadlines, lost
	// renders) and, with the local executor, accepts the results too: those
	// counters live here, so the worker serves /metrics on its own port.
	if cfg.WorkerListenAddr != "" {
		metrics := &http.Server{Addr: cfg.WorkerListenAddr, Handler: a.Metrics.Handler(), ReadHeaderTimeout: 10 * time.Second}
		go func() {
			slog.Info("metrics listening", "addr", cfg.WorkerListenAddr)
			if err := metrics.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("metrics listener failed", "err", err)
			}
		}()
		defer func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = metrics.Shutdown(shutdownCtx)
		}()
	}
	return w.Run(ctx)
}

// withStore opens storage with migrations applied, for the admin commands.
func withStore(ctx context.Context, fn func(a *app.App) error) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.Validate(""); err != nil {
		return err
	}
	a, err := app.Open(ctx, app.Options{Cfg: cfg, Version: version})
	if err != nil {
		return err
	}
	defer a.Close()
	return fn(a)
}

const storageUsage = "usage: aifolio storage verify"

// storageCmd runs read-only storage checks. `storage verify` compares the
// metadata with the blob store and exits 1 on any discrepancy; it opens the
// stores without migrating, so it changes nothing.
func storageCmd(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] != "verify" {
		return errors.New(storageUsage)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.Validate(""); err != nil {
		return err
	}
	st, blobs, closeStores, err := app.OpenStorage(ctx, cfg)
	if err != nil {
		return err
	}
	defer closeStores()
	report, err := storagecheck.Verify(ctx, st, blobs)
	if err != nil {
		return err
	}
	report.Write(os.Stdout)
	if !report.OK() {
		return storagecheck.ErrMismatch
	}
	return nil
}

const userUsage = "usage: aifolio user create --email <email> [--name <name>] | aifolio user set-password --email <email> --password-stdin"

func userCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(userUsage)
	}
	if args[0] == "set-password" {
		return userSetPassword(ctx, args[1:])
	}
	if args[0] != "create" {
		return errors.New(userUsage)
	}
	// The subcommand comes first; flags are parsed from what follows it.
	fs := flag.NewFlagSet("user create", flag.ExitOnError)
	email := fs.String("email", "", "account email")
	name := fs.String("name", "", "display name")
	_ = fs.Parse(args[1:])
	return withStore(ctx, func(a *app.App) error {
		u, err := a.Accounts.CreateUser(ctx, domain.NormalizeEmail(*email), *name)
		if err != nil {
			if errors.Is(err, accounts.ErrTaken) {
				return fmt.Errorf("an account with %s already exists", *email)
			}
			return err
		}
		fmt.Printf("created user %s (%s)\n", u.ID, u.Email)
		// The account starts with the welcome document in its queue.
		if _, err := a.Onboard(ctx, u.ID, "ru"); err != nil {
			return fmt.Errorf("user created, but the welcome document could not be queued: %w", err)
		}
		return nil
	})
}

// userSetPassword sets the password of the built-in dashboard login. The
// password comes from standard input, so it never appears in a process list
// or a shell history.
func userSetPassword(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("user set-password", flag.ExitOnError)
	email := fs.String("email", "", "account email")
	fromStdin := fs.Bool("password-stdin", false, "read the password from standard input")
	_ = fs.Parse(args)
	if *email == "" || !*fromStdin {
		return errors.New("usage: aifolio user set-password --email <email> --password-stdin  (printf '%s' \"$p\" | ...)")
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, password.MaxLen+2))
	if err != nil {
		return err
	}
	secret := strings.TrimSpace(string(raw))
	if !password.Valid(secret) {
		return fmt.Errorf("the password must be %d to %d characters", password.MinLen, password.MaxLen)
	}
	hash, err := password.Hash(secret)
	if err != nil {
		return err
	}
	return withStore(ctx, func(a *app.App) error {
		user, err := a.Accounts.FindUser(ctx, *email)
		if err != nil {
			return fmt.Errorf("no account for %s: %w", *email, err)
		}
		if err := a.Accounts.SetPassword(ctx, user.ID, hash); err != nil {
			return err
		}
		fmt.Printf("password set for %s\n", user.Email)
		return nil
	})
}

func tokenCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: aifolio token create|list|revoke ...")
	}
	action, rest := args[0], args[1:]
	fs := flag.NewFlagSet("token "+action, flag.ExitOnError)
	email := fs.String("email", "", "account email or id; create makes the account when it does not exist")
	label := fs.String("label", "", "connection label")
	id := fs.String("id", "", "connection id")
	ttl := fs.Duration("ttl", 0, "token lifetime, e.g. 2160h")
	_ = fs.Parse(rest)
	if *email == "" {
		return errors.New("--email is required")
	}
	return withStore(ctx, func(a *app.App) error {
		var user *domain.User
		var err error
		if action == "create" {
			// Minting the first token is the bootstrap: the account is created
			// on the spot, with the welcome document queued.
			var created bool
			user, created, err = a.EnsureAccount(ctx, *email, "")
			if err != nil {
				return err
			}
			if created {
				fmt.Fprintf(os.Stderr, "created account %s\n", user.Email)
			}
		} else {
			user, err = a.Accounts.FindUser(ctx, *email)
			if err != nil {
				return fmt.Errorf("no account for %s: %w", *email, err)
			}
		}
		switch action {
		case "create":
			// The value is printed exactly once; only its hash is stored.
			token, _, err := a.Accounts.CreatePAT(ctx, user.ID, *label, *ttl, "cli")
			if err != nil {
				return err
			}
			fmt.Println(token)
			return nil
		case "list":
			conns, err := a.Accounts.ListConnections(ctx, user.ID)
			if err != nil {
				return err
			}
			for _, c := range conns {
				state := "active"
				if c.ExpiresAt != nil && !c.ExpiresAt.After(time.Now()) {
					state = "expired"
				}
				fmt.Printf("%s  %-20s %-6s created %s  expires %s  %s\n", c.ID, c.Label, c.Kind,
					c.CreatedAt.Local().Format("2006-01-02"), when(c.ExpiresAt), state)
			}
			return nil
		case "revoke":
			if *id == "" {
				return errors.New("--id is required")
			}
			return a.Accounts.RevokeConnection(ctx, user.ID, *id, "cli")
		}
		return fmt.Errorf("unknown token action %q", action)
	})
}

func when(t *time.Time) string {
	if t == nil {
		return "never"
	}
	return t.Local().Format("2006-01-02")
}

// renderJob is the renderer container's entrypoint: it never holds a credential.
func renderJob(ctx context.Context) error {
	work := os.Getenv("AIFOLIO_WORK")
	if work == "" {
		work = "/work"
	}
	finished := func() { _ = os.WriteFile(work+"/finished", nil, 0o640) }
	cfg, err := config.Load()
	if err != nil {
		finished()
		return err
	}
	source, err := os.ReadFile(work + "/source.zip")
	if err != nil {
		_ = os.WriteFile(work+"/error.txt", []byte(err.Error()), 0o640)
		finished()
		return nil
	}
	page, err := render.Run(ctx, work, source, render.Options{QuartoBin: cfg.Build.QuartoBin, VendorDir: cfg.Build.VendorDir,
		Timeout: cfg.Build.RenderTimeout, MaxHTML: cfg.Limits.MaxHTMLBytes})
	if err != nil {
		_ = os.WriteFile(work+"/error.txt", []byte(clip(err.Error(), 16000)), 0o640)
		finished()
		return nil
	}
	err = os.WriteFile(work+"/index.html", page, 0o640)
	finished()
	return err
}

func transferJob(ctx context.Context, args []string) error {
	env, err := build.JobEnvFromEnviron()
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	t := build.NewHTTPTransfer(env.URL)
	if len(args) == 0 {
		return errors.New("usage: aifolio transfer fetch|upload")
	}
	switch args[0] {
	case "fetch":
		return build.Fetch(ctx, t, env)
	case "upload":
		// The render container gets its timeout plus slack to write "finished".
		return build.Upload(ctx, t, env, cfg.Build.RenderTimeout+150*time.Second, cfg.Limits.MaxHTMLBytes)
	}
	return fmt.Errorf("unknown transfer mode %q", args[0])
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
