package api

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/brandonhon/ember/internal/auth"
	"github.com/brandonhon/ember/internal/digest"
	"github.com/brandonhon/ember/internal/store"
)

// adminSettings is what the Settings UI reads. The SMTP password is never
// echoed back — instead we send a boolean so the UI can show "stored ✓" and
// offer a Clear button. The "fresh"-style defaults (initial_backlog_hours)
// are reflected so the UI can pre-fill.
type adminSettings struct {
	SMTP struct {
		Host        string `json:"host"`
		Port        int    `json:"port"`
		Username    string `json:"username"`
		PasswordSet bool   `json:"password_set"`
		From        string `json:"from"`
		StartTLS    bool   `json:"starttls"`
	} `json:"smtp"`
	InitialBacklogHours int `json:"initial_backlog_hours"`
	// PollMinIntervalSeconds is the adaptive fetch-interval floor ("check feeds
	// every…"), in seconds. The floor/ceil are echoed so the UI can bound its
	// control without hardcoding them.
	PollMinIntervalSeconds      int `json:"poll_min_interval_seconds"`
	PollMinIntervalFloorSeconds int `json:"poll_min_interval_floor_seconds"`
	PollMinIntervalCeilSeconds  int `json:"poll_min_interval_ceil_seconds"`
	// Reading-view + search windows in hours, with their shared bounds echoed
	// so the UI can constrain its inputs. RetentionHours is the fixed ceiling.
	ReadingWindowHours int `json:"reading_window_hours"`
	SearchWindowHours  int `json:"search_window_hours"`
	WindowHoursFloor   int `json:"window_hours_floor"`
	WindowHoursCeil    int `json:"window_hours_ceil"`
	// UpdateCheckEnabled reflects whether the background GitHub-releases update
	// check runs. Defaults to the negation of EMBER_DISABLE_UPDATE_CHECK.
	UpdateCheckEnabled bool `json:"update_check_enabled"`
	// PasskeyRequireUV reflects whether passkey sign-in demands user
	// verification (PIN/biometric) rather than merely preferring it. Defaults
	// to EMBER_PASSKEY_REQUIRE_UV.
	PasskeyRequireUV bool `json:"passkey_require_uv"`
	// SummaryGraceSeconds is how long an article stays hidden waiting for its
	// AI summary before being shown anyway. Only meaningful when summaries are
	// enabled — SummariesEnabled lets the UI hide the control otherwise.
	SummaryGraceSeconds      int `json:"summary_grace_seconds"`
	SummaryGraceSecondsFloor int `json:"summary_grace_seconds_floor"`
	SummaryGraceSecondsCeil  int `json:"summary_grace_seconds_ceil"`
	// SummariesEnabled is the global AI-summarization switch: writable, and
	// persisted so it survives a restart. Reads back as false whenever no
	// summarization backend is configured, since the setting cannot turn on
	// what isn't wired up.
	SummariesEnabled bool `json:"summaries_enabled"`
	// SummaryTimeoutSeconds bounds one summarization request. Surfaced with its
	// bounds so the UI constrains the input without hardcoding them.
	SummaryTimeoutSeconds      int `json:"summary_timeout_seconds"`
	SummaryTimeoutSecondsFloor int `json:"summary_timeout_seconds_floor"`
	SummaryTimeoutSecondsCeil  int `json:"summary_timeout_seconds_ceil"`
	// SummarizeMode is the server-wide WHEN: store.ModeAll summarizes every
	// article as it arrives, store.ModeOnDemand waits for a reader to star,
	// save, or pin one. Only ever one of those two — the third value,
	// store.ModeInherit, is a per-subscription "no opinion" that resolves
	// through to this one, so it can never be the answer here.
	SummarizeMode string `json:"summarize_mode"`
}

func (d *Dependencies) handleGetAdminSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	smtp := d.Store.ResolveSMTPSettings(ctx, d.SMTPFallback)
	backlog := d.Store.ResolveBacklogHours(ctx, d.InitialBacklogHoursFallback)

	var out adminSettings
	out.SMTP.Host = smtp.Host
	out.SMTP.Port = smtp.Port
	out.SMTP.Username = smtp.Username
	out.SMTP.PasswordSet = smtp.Password != ""
	out.SMTP.From = smtp.From
	out.SMTP.StartTLS = smtp.StartTLS
	out.InitialBacklogHours = backlog
	out.PollMinIntervalSeconds = int(d.Store.ResolvePollMinInterval(ctx, d.PollMinIntervalFallback).Seconds())
	out.PollMinIntervalFloorSeconds = int(store.PollMinIntervalFloor.Seconds())
	out.PollMinIntervalCeilSeconds = int(store.PollMinIntervalCeil.Seconds())
	out.ReadingWindowHours = d.Store.ResolveReadingWindowHours(ctx, store.DefaultReadingWindowHours)
	out.SearchWindowHours = d.Store.ResolveSearchWindowHours(ctx, store.DefaultSearchWindowHours)
	out.WindowHoursFloor = store.WindowHoursFloor
	out.WindowHoursCeil = store.WindowHoursCeil
	out.UpdateCheckEnabled = d.Store.ResolveUpdateCheckEnabled(ctx, d.UpdateCheckEnabledFallback)
	out.PasskeyRequireUV = d.Store.ResolvePasskeyRequireUV(ctx, d.PasskeyRequireUVFallback)
	out.SummaryGraceSeconds = d.Store.ResolveSummaryGraceSeconds(ctx, d.SummaryGraceSecondsFallback)
	out.SummaryGraceSecondsFloor = store.SummaryGraceSecondsFloor
	out.SummaryGraceSecondsCeil = store.SummaryGraceSecondsCeil
	out.SummariesEnabled = d.summariesOn(ctx)
	out.SummaryTimeoutSeconds = d.Store.ResolveSummaryTimeoutSeconds(ctx, d.SummaryTimeoutSecondsFallback)
	out.SummaryTimeoutSecondsFloor = store.SummaryTimeoutSecondsFloor
	out.SummaryTimeoutSecondsCeil = store.SummaryTimeoutSecondsCeil
	out.SummarizeMode = d.globalSummarizeMode(ctx)
	writeData(w, http.StatusOK, out, nil)
}

// checkIntBounds validates an admin-settings integer against its inclusive
// bounds, writing a 400 that names the field and echoes the range on failure.
func checkIntBounds(w http.ResponseWriter, field string, n, lo, hi int) bool {
	if n < lo || n > hi {
		writeError(w, http.StatusBadRequest, "bad_request",
			field+" must be between "+strconv.Itoa(lo)+" and "+strconv.Itoa(hi))
		return false
	}
	return true
}

// checkEnum validates an admin-settings string against the values the setting
// accepts, writing a 400 that names the field and lists them on failure. The
// string counterpart to checkIntBounds, in the same shape and for the same
// reason: the caller gets a message specific enough to show verbatim instead
// of a bare "bad request", and the check reads identically at every call site.
// Values are quoted because the empty string is a legitimate member of some of
// these sets ("inherit"), and an unquoted list would render it as nothing.
func checkEnum(w http.ResponseWriter, field, v string, allowed ...string) bool {
	quoted := make([]string, 0, len(allowed))
	for _, a := range allowed {
		if v == a {
			return true
		}
		quoted = append(quoted, strconv.Quote(a))
	}
	writeError(w, http.StatusBadRequest, "bad_request",
		field+" must be one of: "+strings.Join(quoted, ", "))
	return false
}

// setAdminSettingsReq is a pointer-bag so only fields the caller sends get
// updated — matches the branding handler's patch semantics.
type setAdminSettingsReq struct {
	SMTP *struct {
		Host          *string `json:"host,omitempty"`
		Port          *int    `json:"port,omitempty"`
		Username      *string `json:"username,omitempty"`
		Password      *string `json:"password,omitempty"`
		ClearPassword bool    `json:"clear_password,omitempty"`
		From          *string `json:"from,omitempty"`
		StartTLS      *bool   `json:"starttls,omitempty"`
	} `json:"smtp,omitempty"`
	InitialBacklogHours    *int  `json:"initial_backlog_hours,omitempty"`
	PollMinIntervalSeconds *int  `json:"poll_min_interval_seconds,omitempty"`
	ReadingWindowHours     *int  `json:"reading_window_hours,omitempty"`
	SearchWindowHours      *int  `json:"search_window_hours,omitempty"`
	UpdateCheckEnabled     *bool `json:"update_check_enabled,omitempty"`
	PasskeyRequireUV       *bool `json:"passkey_require_uv,omitempty"`
	SummaryGraceSeconds    *int  `json:"summary_grace_seconds,omitempty"`
	SummaryTimeoutSeconds  *int  `json:"summary_timeout_seconds,omitempty"`
	// SummariesEnabled is the global AI-summarization switch. Writable (issue
	// #198): before this, the only way to stop summarization was an env var
	// and a restart, and the switch users actually found in the UI was a
	// per-user display preference that never touched the queue.
	SummariesEnabled *bool `json:"summaries_enabled,omitempty"`
	// SummarizeMode is the server-wide default for WHEN articles get
	// summarized (issue #199). Only the two concrete modes are accepted;
	// store.ModeInherit has no meaning server-wide, and letting it through
	// would persist a row that ResolveSummarizeMode then has to treat as
	// corrupt.
	SummarizeMode *string `json:"summarize_mode,omitempty"`
}

func (d *Dependencies) handleSetAdminSettings(w http.ResponseWriter, r *http.Request) {
	var req setAdminSettingsReq
	if !decodeJSON(w, r, &req) {
		return
	}
	// Validate every field before writing any: a 400 must mean nothing was
	// saved, not that the fields ahead of the bad one already were.
	// Capped at retention: older entries are skipped at ingest anyway, and a
	// huge value overflows the poller's hours*time.Hour into a future cutoff.
	if req.InitialBacklogHours != nil &&
		!checkIntBounds(w, "initial_backlog_hours", *req.InitialBacklogHours, 0, store.RetentionHours) {
		return
	}
	if req.PollMinIntervalSeconds != nil {
		floor, ceil := int(store.PollMinIntervalFloor.Seconds()), int(store.PollMinIntervalCeil.Seconds())
		if !checkIntBounds(w, "poll_min_interval_seconds", *req.PollMinIntervalSeconds, floor, ceil) {
			return
		}
	}
	// The reading and search windows share one bounds pair: neither can reach
	// past what retention keeps.
	if req.ReadingWindowHours != nil &&
		!checkIntBounds(w, "reading_window_hours", *req.ReadingWindowHours, store.WindowHoursFloor, store.WindowHoursCeil) {
		return
	}
	if req.SearchWindowHours != nil &&
		!checkIntBounds(w, "search_window_hours", *req.SearchWindowHours, store.WindowHoursFloor, store.WindowHoursCeil) {
		return
	}
	if req.SummaryGraceSeconds != nil {
		n := *req.SummaryGraceSeconds
		if n < store.SummaryGraceSecondsFloor || n > store.SummaryGraceSecondsCeil {
			writeError(w, http.StatusBadRequest, "bad_request",
				"summary_grace_seconds must be between "+strconv.Itoa(store.SummaryGraceSecondsFloor)+
					" and "+strconv.Itoa(store.SummaryGraceSecondsCeil))
			return
		}
	}
	if req.SummaryTimeoutSeconds != nil &&
		!checkIntBounds(w, "summary_timeout_seconds", *req.SummaryTimeoutSeconds,
			store.SummaryTimeoutSecondsFloor, store.SummaryTimeoutSecondsCeil) {
		return
	}
	if req.SummarizeMode != nil &&
		!checkEnum(w, "summarize_mode", *req.SummarizeMode, store.ModeAll, store.ModeOnDemand) {
		return
	}
	ctx := r.Context()
	if req.SMTP != nil {
		u := store.SMTPUpdate{
			Host:          req.SMTP.Host,
			Port:          req.SMTP.Port,
			Username:      req.SMTP.Username,
			Password:      req.SMTP.Password,
			ClearPassword: req.SMTP.ClearPassword,
			From:          req.SMTP.From,
			StartTLS:      req.SMTP.StartTLS,
		}
		if err := d.Store.PutSMTPSettings(ctx, u); err != nil {
			internalError(w, "internal", err)
			return
		}
	}
	if req.InitialBacklogHours != nil {
		if err := d.Store.PutBacklogHours(ctx, *req.InitialBacklogHours); err != nil {
			internalError(w, "internal", err)
			return
		}
	}
	if req.PollMinIntervalSeconds != nil {
		if err := d.Store.PutPollMinInterval(ctx, time.Duration(*req.PollMinIntervalSeconds)*time.Second); err != nil {
			internalError(w, "internal", err)
			return
		}
	}
	if req.ReadingWindowHours != nil {
		if err := d.Store.PutReadingWindowHours(ctx, *req.ReadingWindowHours); err != nil {
			internalError(w, "internal", err)
			return
		}
	}
	if req.SearchWindowHours != nil {
		if err := d.Store.PutSearchWindowHours(ctx, *req.SearchWindowHours); err != nil {
			internalError(w, "internal", err)
			return
		}
	}
	if req.UpdateCheckEnabled != nil {
		if err := d.Store.PutUpdateCheckEnabled(ctx, *req.UpdateCheckEnabled); err != nil {
			internalError(w, "internal", err)
			return
		}
	}
	if req.PasskeyRequireUV != nil {
		if err := d.Store.PutPasskeyRequireUV(ctx, *req.PasskeyRequireUV); err != nil {
			internalError(w, "internal", err)
			return
		}
	}
	if req.SummaryGraceSeconds != nil {
		if err := d.Store.PutSummaryGraceSeconds(ctx, *req.SummaryGraceSeconds); err != nil {
			internalError(w, "internal", err)
			return
		}
	}
	if req.SummaryTimeoutSeconds != nil {
		if err := d.Store.PutSummaryTimeoutSeconds(ctx, *req.SummaryTimeoutSeconds); err != nil {
			internalError(w, "internal", err)
			return
		}
	}
	if req.SummarizeMode != nil {
		// Read the current mode before overwriting it: the backfill below is
		// owed to a real change, and a no-op save (already 'all', saving
		// 'all') must not re-queue the world.
		prior := d.globalSummarizeMode(ctx)
		if err := d.Store.PutSummarizeMode(ctx, *req.SummarizeMode); err != nil {
			internalError(w, "internal", err)
			return
		}
		if *req.SummarizeMode == store.ModeAll && prior != store.ModeAll {
			// Back to "every article": recover what on-demand deliberately
			// left as 'deferred', the same way re-enabling summaries recovers
			// what was stamped 'disabled'. Without this the switch does
			// nothing to the existing backlog and only affects articles that
			// arrive later — the complaint the per-feed opt-out already had to
			// fix once. Best-effort: the setting write has already succeeded,
			// and the poller's enqueuePendingSummaries picks up whatever the
			// in-memory queue drops.
			if ids, err := d.Store.ResetAllDeferred(ctx); err != nil {
				slog.Default().Warn("settings: reset deferred summaries", "err", err)
			} else if n := d.enqueueSummaries(ids); n > 0 {
				slog.Default().Info("settings: re-enqueued summaries after switching to all", "count", n)
			}
		}
	}
	if req.SummariesEnabled != nil {
		if err := d.Store.PutSummariesEnabled(ctx, *req.SummariesEnabled); err != nil {
			internalError(w, "internal", err)
			return
		}
		if *req.SummariesEnabled {
			// Back on: re-queue what was finalized while it was off, so the
			// toggle isn't a no-op until new articles arrive. Best-effort —
			// the setting write already succeeded, and the poller's
			// enqueuePendingSummaries picks up anything the in-memory queue
			// drops on the floor.
			if ids, err := d.Store.ResetDisabledSummaries(ctx); err != nil {
				slog.Default().Warn("settings: reset disabled summaries", "err", err)
			} else if n := d.enqueueSummaries(ids); n > 0 {
				slog.Default().Info("settings: re-enqueued summaries after enabling", "count", n)
			}
		} else {
			// Off: drain the queue instead of freezing it. Without this the
			// pending rows keep summary_model NULL, which hides them behind
			// the summary gate and counts them in "Summarizing N articles"
			// while no worker is willing to touch them — issue #198's core
			// symptom, which survived even a container restart. Stamping a
			// terminal marker makes them readable now and empties the queue.
			if n, err := d.Store.MarkUnsummarizedDisabled(ctx); err != nil {
				slog.Default().Warn("settings: drain summary queue", "err", err)
			} else if n > 0 {
				slog.Default().Info("settings: drained summary queue", "count", n)
			}
		}
	}
	// Echo the resolved (post-update) view so the UI can reconcile.
	d.handleGetAdminSettings(w, r)
}

type testEmailReq struct {
	To string `json:"to"`
}

// handleTestEmail sends a minimal multipart/alternative message to the
// supplied recipient (or the admin's own email if blank). Uses the live SMTP
// config (env fallback overlaid with app_settings) — same path the digest
// sender uses, so a passing test is a real green light.
func (d *Dependencies) handleTestEmail(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.FromContext(r.Context())

	var req testEmailReq
	if r.ContentLength > 0 {
		if !decodeJSON(w, r, &req) {
			return
		}
	}
	to := strings.TrimSpace(req.To)
	if to == "" {
		to = u.Email
	}
	if to == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "no recipient (set ?to= or set your account email)")
		return
	}

	live := d.Store.ResolveSMTPSettings(r.Context(), d.SMTPFallback)
	cfg := digest.SMTPConfig{
		Host: live.Host, Port: live.Port,
		Username: live.Username, Password: live.Password,
		From: live.From, StartTLS: live.StartTLS,
	}
	if !cfg.Configured() {
		writeError(w, http.StatusBadRequest, "smtp_not_configured", "SMTP host, port, and from are all required")
		return
	}

	if err := digest.SendTestMessage(cfg, to, "Ember"); err != nil {
		// Log the full error server-side for diagnosis; return a generic message.
		// Raw net/smtp / TLS errors can carry server banners, internal
		// hostnames, or AUTH-exchange fragments that shouldn't cross the API
		// boundary even to an admin. 502 (not 500) since the upstream relay /
		// config is the likely culprit, not ember itself.
		slog.Default().Warn("smtp test send failed", "host", cfg.Host, "port", cfg.Port, "err", err)
		writeError(w, http.StatusBadGateway, "smtp_send_failed",
			"SMTP test failed — check the server logs for details (auth, DNS, or TLS).")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"sent_to": to}, nil)
}
