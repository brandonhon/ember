// ember is a self-hosted RSS/Atom reader. The binary embeds a Svelte SPA,
// runs the JSON API + Fever shim, and runs a background poller.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/brandonhon/ember/internal/api"
	"github.com/brandonhon/ember/internal/auth"
	"github.com/brandonhon/ember/internal/config"
	"github.com/brandonhon/ember/internal/db"
	"github.com/brandonhon/ember/internal/digest"
	"github.com/brandonhon/ember/internal/emailinbox"
	"github.com/brandonhon/ember/internal/feed"
	"github.com/brandonhon/ember/internal/opml"
	"github.com/brandonhon/ember/internal/poller"
	"github.com/brandonhon/ember/internal/push"
	"github.com/brandonhon/ember/internal/store"
	"github.com/brandonhon/ember/internal/summarize"
	"github.com/brandonhon/ember/internal/sysinfo"
	"github.com/brandonhon/ember/internal/ttrss"
	"github.com/brandonhon/ember/internal/updatecheck"
	"github.com/brandonhon/ember/internal/urlcheck"
	"github.com/brandonhon/ember/internal/web"
)

// version is set via -ldflags at build time.
var version = "dev"

// loginFailureRetention is how long a login-throttle row outlives its last
// failure before the hourly sweep drops it. Comfortably longer than the
// maximum backoff (auth.LoginBackoffCap), so reaping never shortens an active
// penalty — it only collects rows that can no longer affect a decision.
const loginFailureRetention = 24 * time.Hour

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "-v", "--version", "version":
			fmt.Printf("ember %s\n", version)
			return
		case "probe":
			runProbe()
			return
		case "seed":
			// Populate the database with the full-feature fixture set used by
			// `make sandbox`. Reads the same env/config as the server.
			runSeedFull()
			return
		}
	}
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "ember: %v\n", err)
		os.Exit(1)
	}
}

// runProbe prints detected host specs and a recommended Ollama model. Useful
// at install time: `docker run --rm ember probe`.
func runProbe() {
	s := sysinfo.Detect()
	rec := sysinfo.Recommend(s)
	gib := float64(s.RAMBytes) / (1024 * 1024 * 1024)
	fmt.Printf("System:\n")
	if s.RAMBytes > 0 {
		fmt.Printf("  RAM:        %.1f GiB\n", gib)
	} else {
		fmt.Printf("  RAM:        unknown (set EMBER_OLLAMA_MODEL manually)\n")
	}
	fmt.Printf("  CPUs:       %d\n", s.CPUs)
	if s.GPU != "" {
		fmt.Printf("  GPU:        %s\n", s.GPU)
	} else {
		fmt.Printf("  GPU:        none detected\n")
	}
	fmt.Printf("  OS:         %s\n\n", s.OS)
	if rec.DisableLLM {
		fmt.Printf("Recommendation: disable summaries (EMBER_DISABLE_SUMMARIES=1)\n")
		fmt.Printf("Reason: %s\n", rec.Reason)
		return
	}
	fmt.Printf("Recommended model: %s\n", rec.Model)
	fmt.Printf("Reason: %s\n\n", rec.Reason)
	fmt.Printf("To use it:\n")
	fmt.Printf("  export EMBER_OLLAMA_MODEL=%s\n", rec.Model)
	fmt.Printf("  (or set it in your compose env file)\n")
}

// warnDirectExposure logs a hardening warning when the process looks like it's
// exposed without the TLS-terminating reverse proxy it's designed to sit
// behind. ember serves plain HTTP only; the supported deployment puts Caddy in
// front. Bound to a non-loopback address with Secure cookies on and no trusted
// proxy configured, browsers will drop the (Secure) session cookie over plain
// HTTP and auth silently breaks — so surface it at startup rather than letting
// the operator chase a mystery login loop.
func warnDirectExposure(cfg config.Config, logger *slog.Logger) {
	if cfg.TestMode {
		return
	}
	host := cfg.Addr
	if i := strings.LastIndex(host, ":"); i >= 0 {
		host = host[:i]
	}
	host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	// Empty host (":8080") binds all interfaces; an explicit loopback address
	// (literal IP or the name "localhost") is the only clearly-safe case.
	// net.ParseIP("localhost") is nil, so check the name explicitly too.
	loopback := strings.EqualFold(host, "localhost") ||
		(host != "" && net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback())
	if loopback {
		return
	}
	if cfg.SecureCookies && len(cfg.TrustedProxies) == 0 {
		logger.Warn("ember binds a non-loopback address with Secure cookies and no EMBER_TRUSTED_PROXIES; "+
			"it serves plain HTTP and expects a TLS-terminating proxy (e.g. Caddy) in front. "+
			"If exposed directly over HTTP, browsers will drop the Secure session cookie and login will fail. "+
			"Put a TLS proxy in front (recommended), or set EMBER_SECURE_COOKIES=false for a deliberate plain-HTTP deployment.",
			"addr", cfg.Addr)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)

	api.Version = version
	logger.Info("ember starting", "version", version, "addr", cfg.Addr, "db", cfg.DBPath, "test_mode", cfg.TestMode)

	// Ensure DB directory exists when not in-memory.
	if cfg.DBPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o750); err != nil {
			return fmt.Errorf("mkdir db: %w", err)
		}
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	dbh, err := db.Open(ctx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("db open: %w", err)
	}
	defer dbh.Close()

	st := store.New(dbh)

	// Second, read-only pool over the same file. The write handle is capped at
	// one connection (SQLite has a single writer), which also serialises every
	// read behind whatever the poller is currently writing. WAL serves readers
	// concurrently with the writer, so the heavy list/count/search queries get
	// their own pool. Opened with query_only, so a write routed here fails
	// loudly rather than silently contending. Non-fatal: on failure we simply
	// keep using the write handle for reads, exactly as before.
	if readDB, rerr := db.OpenRead(ctx, cfg.DBPath); rerr != nil {
		logger.Warn("read pool unavailable; serving reads from the write handle", "err", rerr)
	} else {
		defer readDB.Close()
		st.ReadDB = readDB
	}

	// One-shot backfill for articles inserted before the 0013 migration:
	// populates canonical_url + cluster_id so cross-feed dedup catches
	// historical rows too. Runs in a goroutine so server start isn't gated
	// on a large historical corpus; the dedup query gracefully skips rows
	// with cluster_id='' until the backfill catches up.
	st.BackfillClustersAsync(ctx, logger)

	a, sessionKey, err := buildAuth(ctx, cfg, st, logger)
	if err != nil {
		return err
	}

	// WebAuthn (passkeys). Optional — requires EMBER_PUBLIC_URL so the relying
	// party ID + origin can be set. Passkey endpoints return 503 when absent.
	var webAuthn *auth.WebAuthn
	if cfg.PublicURL != "" {
		w, werr := auth.NewWebAuthn(st, cfg.PublicURL, "Ember")
		if werr != nil {
			logger.Warn("webauthn disabled", "err", werr)
		} else {
			webAuthn = w
			logger.Info("webauthn enabled", "rp", cfg.PublicURL)
		}
	}

	// Web Push (VAPID). Generates the keypair on first start, persists to
	// app_settings. Subject is the SMTP From address so push services have a
	// contact for delivery problems; empty falls back to a localhost address
	// with a warn. Failure here is non-fatal — push endpoints just
	// return 503 and the rest of the app keeps working.
	var pushNotifier *push.Notifier
	if keys, kerr := push.LoadOrCreateKeys(ctx, st); kerr != nil {
		logger.Warn("push notifications disabled", "err", kerr)
	} else {
		// VAPID subject contact — fall back to SMTPFrom (operator already
		// configured it as a deliverability contact for outbound email).
		// Empty falls through to NewNotifier's localhost default + warn.
		pushNotifier = push.NewNotifier(keys, cfg.SMTPFrom, st, logger, cfg.AllowPrivateURLs)
		logger.Info("push notifications enabled")
	}

	// Inbound email inbox (newsletter feature). Only starts when
	// EMBER_EMAIL_DOMAIN is configured. The listener runs in a goroutine;
	// we join on it during shutdown alongside the other background workers.
	emailSrv := emailinbox.NewServer(emailinbox.Config{
		Domain:     cfg.EmailDomain,
		ListenAddr: cfg.EmailListenAddr,
		MaxBytes:   cfg.EmailMaxBytes,
	}, st, logger)
	if emailSrv != nil {
		go func() {
			if err := emailSrv.Start(); err != nil {
				logger.Error("smtp listener", "err", err)
			}
		}()
		defer emailSrv.Stop()
	}

	// Test mode seeds a deterministic admin + feed + articles so the e2e
	// harness has known data to assert against. In normal mode, do the
	// usual first-run admin bootstrap.
	if cfg.TestMode {
		if err := seedTestData(ctx, st, a, logger); err != nil {
			logger.Warn("test mode seed failed", "err", err)
		}
	} else if cfg.AdminUser != "" && cfg.AdminPassword != "" {
		u, created, err := a.BootstrapAdmin(ctx, cfg.AdminUser, cfg.AdminPassword)
		if err != nil {
			// Fail fast: a bad first-run admin (e.g. too-short password) leaves
			// the app with no usable account. Surface it at startup instead of
			// limping on with login broken.
			return fmt.Errorf("bootstrap admin: %w", err)
		} else if created {
			logger.Warn("created first-run admin — change the password!", "user", u.Username)
		}
	}

	op := opml.NewService(st)
	op.ValidateURL = func(ctx context.Context, raw string) error {
		return urlcheck.Check(ctx, raw, cfg.AllowPrivateURLs)
	}
	tt := ttrss.NewService(st)
	tt.AllowPrivateURLs = cfg.AllowPrivateURLs
	tt.ValidateURL = func(ctx context.Context, raw string) error {
		return urlcheck.Check(ctx, raw, cfg.AllowPrivateURLs)
	}

	// Summarization backend: noop in test mode, otherwise whichever transport
	// the persisted summarize_* settings select, falling back to the env vars.
	// Ollama is the default and keeps taking its endpoint and model from
	// EMBER_OLLAMA_URL / the ollama_model row, so existing installs are
	// unaffected by the new selector (issue #200).
	//
	// The poller and the API are both handed the Switcher, never a concrete
	// backend, so the admin endpoint can swap what is behind it at runtime with
	// a single atomic store — no restart, no coordinated shutdown of the
	// summary worker.
	//
	// EMBER_DISABLE_SUMMARIES is the boot-time DEFAULT for the summaries_enabled
	// setting, not a hard kill switch: the backend is still constructed so an
	// admin can turn summaries on at runtime without editing the environment
	// and restarting. The poller and the API both consult
	// ResolveSummariesEnabled per call, so nothing is summarized while the
	// setting is off.
	backend, ollamaSum, backendFallbacks := buildSummarizer(ctx, cfg, st, logger)

	// Block redirects to private/internal addresses on every feed fetch — the
	// guard is baked into the fetcher at construction.
	fetcher := feed.NewFetcher(30*time.Second, func(rawURL string) error {
		return urlcheck.Check(ctx, rawURL, cfg.AllowPrivateURLs)
	})
	// IP-pinning transport closes the DNS-rebind window between the pre-flight
	// urlcheck and the actual dial (the redirect guard only covers 3xx hops).
	fetcher.Client.Transport = urlcheck.GuardedTransport(cfg.AllowPrivateURLs)
	p := poller.New(st, fetcher, backend, poller.Config{
		Tick:        cfg.PollTick,
		Concurrency: cfg.PollConcurrency,
		// The worker exists whenever a summarizer does, so a runtime enable has
		// something to run; it does no work while the setting is off because
		// enqueuePendingSummaries returns early and summarizeOne stamps.
		SummaryWorker:                 !cfg.TestMode,
		EnrichOnIngest:                !cfg.TestMode,
		DisableImages:                 cfg.DisableImages,
		AllowPrivateURLs:              cfg.AllowPrivateURLs,
		InitialBacklogHoursFallback:   store.DefaultInitialBacklogHours,
		MinIntervalFallback:           cfg.PollMinInterval,
		SummaryTimeoutSecondsFallback: cfg.SummaryTimeoutSeconds,
		SummariesEnabledFallback:      !cfg.DisableSummaries,
		SummarizeModeFallback:         store.ModeAll,
		// The Switcher is never nil, so the poller's own nil-Summarizer checks
		// can no longer tell "no backend" apart from "a working one". This is
		// how it learns: an unconfigured backend stamps articles 'disabled'
		// (recoverable with Requeue) instead of 'skipped' (terminal).
		SummarizerReady: backend.Configured,
	}, logger.With("component", "poller"))

	// Background workers are tracked in a WaitGroup so shutdown can wait for an
	// in-flight DB backup / digest send to finish its current iteration instead
	// of the process exiting mid-write. Each worker already returns on ctx.Done().
	var bgWG sync.WaitGroup
	runBG := func(fn func()) {
		bgWG.Add(1)
		go func() {
			defer bgWG.Done()
			fn()
		}()
	}

	// The GitHub-releases update checker is only created for a clean tagged
	// build; nil otherwise, which makes /api/me omit the update hint. Started
	// below alongside the other background workers.
	var updChecker *updatecheck.Checker
	if updatecheck.IsReleaseVersion(version) {
		updChecker = updatecheck.New(version, "brandonhon/ember", logger.With("component", "update-check"))
	}

	// Env-derived SMTP settings: the digest sender's fallback below and the
	// admin settings endpoints' default (see deps).
	smtpFallback := store.SMTPSettings{
		Host: cfg.SMTPHost, Port: cfg.SMTPPort,
		Username: cfg.SMTPUser, Password: cfg.SMTPPassword,
		From: cfg.SMTPFrom, StartTLS: cfg.SMTPStartTLS,
	}

	// Background poller. Skipped in test mode — articles are pre-seeded and
	// the fake feed URL doesn't resolve.
	if !cfg.TestMode {
		runBG(func() { p.Run(ctx) })
		// Scheduled DB maintenance: a single goroutine that ticks every hour
		// and runs the backup / cleanup actions when their app_setting cadence
		// says it's time. Failures log and continue.
		runBG(func() { runDBMaintenance(ctx, st, op, logger.With("component", "db-maintenance")) })
		// Daily digest sender. Always runs; each tick resolves the live SMTP
		// config from app_settings overlaid on the env-derived fallback, so
		// admins can configure SMTP via Settings without restarting. When
		// SMTP isn't configured (no host/port/from), the tick is a no-op.
		sender := &digest.Sender{Store: st}
		runBG(func() { runDigestSender(ctx, st, sender, smtpFallback, logger.With("component", "digest")) })
		runBG(func() { reapWebAuthnSessions(ctx, st) })
		runBG(func() { reapSessions(ctx, a, st, logger) })
		// Background update check. Only meaningful for a clean tagged build —
		// dev/dirty builds have nothing to compare against. The enabled callback
		// resolves the live setting each cycle so an admin can toggle it at
		// runtime; EMBER_DISABLE_UPDATE_CHECK sets the boot-time default.
		if updChecker != nil {
			runBG(func() {
				updChecker.Run(ctx, updatecheck.DefaultInterval, func() bool {
					return st.ResolveUpdateCheckEnabled(ctx, !cfg.DisableUpdateCheck)
				})
			})
		}
	}

	// Embedded static SPA.
	staticH, err := web.Handler()
	if err != nil {
		logger.Warn("embedded SPA unavailable; serving without it", "err", err)
	}

	deps := api.Dependencies{
		Store: st, Auth: a, Poller: p, Metrics: p, OPML: op, TTRSS: tt,
		StaticH: staticH, TestMode: cfg.TestMode,
		// Backend is the same Switcher the poller holds, so a backend change
		// takes effect for both at once. Ollama is non-nil only while the
		// Ollama backend is active — it drives model management, nothing else.
		Backend: backend, BackendFallbacks: backendFallbacks, Ollama: ollamaSum,
		WebAuthn: webAuthn,
		// Test mode uses synthetic .test hostnames that don't resolve; the
		// SSRF DNS check would reject them. Production stays strict.
		AllowPrivateURLs: cfg.AllowPrivateURLs || cfg.TestMode,
		// CIDRs whose X-Real-IP / X-Forwarded-Proto we trust. Empty = the app is
		// the edge (trust the connection peer, ignore the headers).
		TrustedProxies: cfg.TrustedProxies,
		HSTSPreload:    cfg.HSTSPreload,
		// FreshWindow makes EMBER_FRESH_WINDOW actually take effect — the
		// Fresh-view article list, the sidebar's Fresh count, and the
		// client-side isFresh() all read from this single source.
		FreshWindow: cfg.FreshWindow,
		// Env-derived SMTP and backlog defaults. The /api/admin/settings
		// endpoints overlay app_settings rows on these so an admin can
		// change them at runtime without restarting.
		SMTPFallback:                smtpFallback,
		InitialBacklogHoursFallback: store.DefaultInitialBacklogHours,
		PollMinIntervalFallback:     cfg.PollMinInterval,
		// Handlers that spawn detached goroutines (initial feed refresh on
		// starter-pack import / add-feed) derive their context from this
		// parent so they don't outlive process shutdown and end up making
		// DB calls against a closed handle.
		BackgroundCtx: ctx,
		// Web Push fan-out. Nil disables the /api/me/push-* endpoints
		// (they return 503). Configured above near WebAuthn.
		Push: pushNotifier,
		// Email inbox domain (e.g. mail.example.com). Empty disables the
		// inbox endpoints. The SMTP listener for this domain is started
		// above when configured.
		EmailDomain: cfg.EmailDomain,
		// Signing key for the same-origin image proxy (/api/img); derived,
		// never used as the raw session key. Use the resolved sessionKey (with
		// the test-mode fallback applied), not cfg.SessionKey — otherwise the
		// proxy would key its HMAC on an empty string in test mode.
		SessionKey: sessionKey,
		// The fallback mirrors the env opt-out so the settings echo reads
		// correctly before any admin override.
		UpdateCheckEnabledFallback:    !cfg.DisableUpdateCheck,
		PasskeyRequireUVFallback:      cfg.PasskeyRequireUV,
		SummaryGraceSecondsFallback:   cfg.SummaryGraceSeconds,
		SummaryTimeoutSecondsFallback: cfg.SummaryTimeoutSeconds,
		SummariesEnabledFallback:      !cfg.DisableSummaries,
	}
	// Set the update checker only when one exists (dev/dirty builds have none).
	// Assigning a typed-nil *Checker to the interface field would make it
	// non-nil and panic on the nil-pointer Latest() call.
	if updChecker != nil {
		deps.UpdateChecker = updChecker
	}
	router := api.NewRouter(deps)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       120 * time.Second,
		// Cap request headers at 64 KiB (stdlib default is 1 MiB). Without a
		// fronting proxy to buffer/limit, this bounds header-bomb memory; no
		// legitimate request needs anywhere near this.
		MaxHeaderBytes: 64 << 10,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-errCh:
		return err
	}

	shutdown(srv, &bgWG, logger)
	logger.Info("ember stopped")
	return nil
}

// buildAuth constructs the session authenticator: the signing key (with the
// test-mode fallback), the cookie Secure flag and the session TTL (env, then
// the persisted app_setting). It returns the resolved session key, which the
// image proxy also derives its HMAC key from.
func buildAuth(ctx context.Context, cfg config.Config, st *store.Store, logger *slog.Logger) (*auth.Auth, string, error) {
	sessionKey := cfg.SessionKey
	if sessionKey == "" && cfg.TestMode {
		// Test mode falls back to a hardcoded, publicly-known signing key so
		// e2e runs don't need a generated key. Anyone with this key can forge
		// session cookies — so this path must NEVER be hit in production. Warn
		// loudly; the operator should see it even at default log level.
		sessionKey = "00000000000000000000000000000000-ember-test-mode-key"
		logger.Warn("TEST MODE: using a hardcoded, publicly-known session signing key — " +
			"session cookies are forgeable. Never run EMBER_TEST_MODE in production. " +
			"Set EMBER_SESSION_KEY and unset EMBER_TEST_MODE for any real deployment.")
	}
	a, err := auth.New(st, sessionKey)
	if err != nil {
		return nil, "", fmt.Errorf("auth: %w", err)
	}
	// Cookie Secure flag: honor EMBER_SECURE_COOKIES (default true); test mode
	// always forces it off for plain-HTTP e2e runs.
	a.SecureCookies = cfg.SecureCookies
	if cfg.TestMode {
		a.SecureCookies = false
	}
	// Direct-exposure guardrail: the app serves plain HTTP and expects a
	// TLS-terminating proxy in front. Warn loudly if it looks like it's bound
	// to a public interface with Secure cookies on (→ browsers drop the cookie,
	// auth breaks) and no trusted proxy configured.
	warnDirectExposure(cfg, logger)
	// Apply operator-configured session lifetime if EMBER_SESSION_TTL was set.
	// Zero (cfg.SessionTTL not parsed) and out-of-range values fall through
	// to auth.DefaultSessionTTL — SetSessionTTL returns an error rather than
	// silently accepting bad values.
	if cfg.SessionTTL > 0 {
		if err := a.SetSessionTTL(cfg.SessionTTL); err != nil {
			logger.Warn("EMBER_SESSION_TTL rejected, using default",
				"requested", cfg.SessionTTL, "err", err,
				"min", auth.MinSessionTTL, "max", auth.MaxSessionTTL)
		}
	}
	// Admin-set session TTL persisted in app_settings overrides the env var
	// so changes via Settings → Sessions survive a restart. Same validation
	// as the HTTP handler — a hand-edited DB row with a 1-second TTL would
	// be rejected here instead of silently breaking session issuance.
	if v, _ := st.GetAppSetting(ctx, "session_ttl_seconds"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			if e := a.SetSessionTTL(time.Duration(n) * time.Second); e != nil {
				logger.Warn("session_ttl_seconds app_setting rejected",
					"seconds", n, "err", e,
					"min_seconds", int64(auth.MinSessionTTL.Seconds()),
					"max_seconds", int64(auth.MaxSessionTTL.Seconds()))
			} else {
				logger.Info("loaded session_ttl_seconds from app_settings", "seconds", n)
			}
		}
	}
	return a, sessionKey, nil
}

// buildSummarizer resolves the summarization backend behind a Switcher (noop in
// test mode). It also returns the Ollama handle (nil unless Ollama is active)
// and the env-derived fallbacks the admin endpoints re-resolve against.
func buildSummarizer(ctx context.Context, cfg config.Config, st *store.Store, logger *slog.Logger) (*summarize.Switcher, *summarize.Ollama, api.BackendFallbacks) {
	backendFallbacks := api.BackendFallbacks{
		Backend:       cfg.SummaryBackend,
		APIKey:        cfg.SummaryAPIKey,
		OllamaBaseURL: cfg.OllamaURL,
		OllamaModel:   cfg.OllamaModel,
		HostedBaseURL: cfg.SummaryBaseURL,
		HostedModel:   cfg.SummaryModel,
	}
	backend := &summarize.Switcher{}
	var ollamaSum *summarize.Ollama
	switch {
	case cfg.TestMode:
		logger.Warn("AI summarizer: using noop (test mode) — set EMBER_OLLAMA_URL for real summaries")
		backend.Set(summarize.Noop{})
	default:
		live := api.ResolveBackend(ctx, st, backendFallbacks)
		sum, oll := api.BuildBackend(live)
		backend.Set(sum)
		ollamaSum = oll
		if oll != nil {
			// Load any persisted generation tunables so they survive a restart.
			// Ollama-only: they map to /api/generate's options block, which the
			// hosted backends have no equivalent for.
			opts := summarize.Options{}
			if v, _ := st.GetAppSetting(ctx, "llm_temperature"); v != "" {
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					opts.Temperature = f
				}
			}
			if v, _ := st.GetAppSetting(ctx, "llm_top_p"); v != "" {
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					opts.TopP = f
				}
			}
			if v, _ := st.GetAppSetting(ctx, "llm_num_ctx"); v != "" {
				if n, err := strconv.Atoi(v); err == nil {
					opts.NumCtx = n
				}
			}
			oll.SetOptions(opts)
		}
		// The API key is deliberately absent from this line and every other
		// one: it is a paid credential and logs outlive the process.
		logger.Info("AI summarizer configured", "backend", live.Backend,
			"base_url", live.BaseURL, "model", live.Model, "ready", sum != nil)
		if sum == nil {
			logger.Warn("AI summarizer: backend selected but not usable yet — finish configuring it in Settings → Language model",
				"backend", live.Backend)
		}
	}
	if cfg.DisableSummaries {
		logger.Info("AI summaries default to off (EMBER_DISABLE_SUMMARIES); an admin can enable them in Settings")
	}
	return backend, ollamaSum, backendFallbacks
}

// reapWebAuthnSessions deletes stale WebAuthn ceremony rows (created_at <
// now-5m) every 15 minutes until ctx is done. Cheap.
func reapWebAuthnSessions(ctx context.Context, st *store.Store) {
	t := time.NewTicker(15 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = st.CleanupWebAuthnSessions(ctx)
		}
	}
}

// reapSessions deletes expired sessions hourly until ctx is done. Cookies are
// deleted lazily on access, but never-revisited rows (logged-out browsers,
// rotated cookies) would otherwise accumulate forever.
func reapSessions(ctx context.Context, a *auth.Auth, st *store.Store, logger *slog.Logger) {
	t := time.NewTicker(1 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := a.CleanupExpiredSessions(ctx); err != nil {
				logger.Warn("session cleanup failed", "err", err)
			} else if n > 0 {
				logger.Info("expired sessions reaped", "deleted", n)
			}
			// Drop login-throttle rows that have long since decayed to a
			// zero backoff. Without this the table grows one row per
			// distinct username an attacker ever sprayed.
			if _, err := st.PruneLoginFailures(ctx, loginFailureRetention); err != nil {
				logger.Warn("login failure cleanup failed", "err", err)
			}
		}
	}
}

// shutdown drains the HTTP server, then waits for background workers to finish
// their current iteration. Each step is bounded at 15s.
func shutdown(srv *http.Server, bgWG *sync.WaitGroup, logger *slog.Logger) {
	shutdownCtx, cancelSh := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelSh()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("http shutdown error", "err", err)
	}

	// Wait for background workers to finish their current iteration (e.g. an
	// in-flight DB backup / VACUUM or digest send) before exiting, bounded so a
	// stuck worker can't hang shutdown forever.
	bgDone := make(chan struct{})
	go func() {
		bgWG.Wait()
		close(bgDone)
	}()
	select {
	case <-bgDone:
	case <-time.After(15 * time.Second):
		logger.Warn("background workers did not stop within timeout")
	}
}
