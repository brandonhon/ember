package store

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// app_settings keys for runtime-mutable admin-edited values. Env vars supply
// the boot-time defaults; admin edits via the UI persist here and override.
const (
	keySMTPHost     = "smtp_host"
	keySMTPPort     = "smtp_port"
	keySMTPUser     = "smtp_user"
	keySMTPPassword = "smtp_password"
	keySMTPFrom     = "smtp_from"
	keySMTPStartTLS = "smtp_starttls"

	// Initial backlog window applied on a feed's very first ingest. Articles
	// published more than N hours ago are dropped. 0 disables the gate. The
	// motivation: adding a feed shouldn't dump months of history into your
	// reader. Subsequent polls of the same feed never apply this gate.
	keyInitialBacklogHours = "initial_backlog_hours"

	// Default backlog when no env override is set and no DB row exists. A new
	// feed pulls only the last 24h on its first fetch.
	DefaultInitialBacklogHours = 24

	// Reading-view window: Today / a feed / a category / All Unread only show
	// (and count) articles published within this many hours. Admin-configurable
	// up to the retention cap. Default 24h.
	keyReadingWindowHours     = "reading_window_hours"
	DefaultReadingWindowHours = 24

	// Search window: full-text search only matches articles published within
	// this many hours. Default 48h, extendable up to the retention cap.
	keySearchWindowHours     = "search_window_hours"
	DefaultSearchWindowHours = 48

	// Floor for the adaptive per-feed fetch interval (the "check feeds every…"
	// knob). Admin-configurable via the UI / EMBER_POLL_MIN_INTERVAL, clamped
	// to [PollMinIntervalFloor, PollMinIntervalCeil]. The default (30m) gives
	// readers time to work through Fresh without new items piling in.
	keyPollMinIntervalSeconds = "poll_min_interval_seconds"

	// Whether the background GitHub-releases update check runs. The env var
	// EMBER_DISABLE_UPDATE_CHECK sets the boot-time default; an admin can
	// override it at runtime via Settings.
	keyUpdateCheckEnabled = "update_check_enabled"

	// Whether AI summarization runs at all. EMBER_DISABLE_SUMMARIES sets the
	// boot-time default (negated); an admin can override it at runtime in
	// Settings and the choice survives a restart (issue #198).
	keySummariesEnabled = "summaries_enabled"

	// Which summarization backend is active and how to reach it. The API key
	// is stored here rather than only in an env var so it can be rotated from
	// the UI; it is NEVER echoed back to the SPA (the API sends api_key_set
	// instead), matching how the SMTP password is handled.
	keySummarizeBackend = "summarize_backend"
	keySummarizeBaseURL = "summarize_base_url"
	keySummarizeAPIKey  = "summarize_api_key"
	keySummarizeModel   = "summarize_model"

	// BackendOllama talks Ollama's native /api/generate and is the default: it
	// is what every existing install already uses, and it keeps model pull and
	// delete, which have no equivalent elsewhere.
	BackendOllama = "ollama"
	// BackendOpenAI talks /v1/chat/completions to any compatible endpoint.
	BackendOpenAI = "openai"
	// BackendAnthropic talks Anthropic's Messages API.
	BackendAnthropic = "anthropic"

	// Whether passkey sign-in demands user verification (PIN/biometric) rather
	// than merely preferring it. EMBER_PASSKEY_REQUIRE_UV sets the boot-time
	// default; an admin can override it at runtime via Settings.
	keyPasskeyRequireUV = "passkey_require_uv"

	// How long an article may stay hidden waiting for its AI summary before it
	// is shown anyway. EMBER_SUMMARY_GRACE_SECONDS sets the boot-time default; admins
	// tune it live in Settings. 0 disables the wait (articles appear as soon as
	// they are fetched); the ceiling stops a typo from hiding a feed for a day.
	keySummaryGraceSeconds     = "summary_grace_seconds"
	DefaultSummaryGraceSeconds = 120
	SummaryGraceSecondsFloor   = 0
	SummaryGraceSecondsCeil    = 3600

	// How long one summarization request may run before it is abandoned.
	// EMBER_SUMMARY_TIMEOUT_SECONDS sets the boot-time default; admins tune it
	// live in Settings. The deadline is applied by the poller as a context
	// deadline covering the backend call AND its internal retry, so a slow
	// backend costs at most this much wall-clock per article and is never asked
	// to generate the same article twice.
	keySummaryTimeoutSeconds     = "summary_timeout_seconds"
	DefaultSummaryTimeoutSeconds = 90
	// Floor: below ~10s even a hosted model cannot answer, so a lower value
	// would just disable summaries in a confusing way. Ceiling: 15 minutes
	// bounds how long one article can occupy the single summary worker.
	SummaryTimeoutSecondsFloor = 10
	SummaryTimeoutSecondsCeil  = 900

	// Server-wide summarization mode (issue #199).
	//
	//   ModeAll      summarize every article as it arrives (the default, and
	//                what every install did before this setting existed)
	//   ModeOnDemand summarize only what a reader stars, saves for later, or
	//                pins to a board
	//
	// ModeInherit is not valid here — it is the per-subscription "no opinion"
	// value that falls through to this setting.
	keySummarizeMode = "summarize_mode"
	ModeAll          = "all"
	ModeOnDemand     = "on_demand"
	ModeInherit      = ""
)

// Bounds + default for the admin-configurable adaptive-fetch floor. Canonical
// here so the poller, the env-var parser, and the settings API all agree.
const (
	DefaultPollMinInterval = 30 * time.Minute
	PollMinIntervalFloor   = 5 * time.Minute
	PollMinIntervalCeil    = 24 * time.Hour
)

// RetentionHours is the fixed rolling retention window. Articles older than
// this are pruned from the database (except starred / read-later / pinned /
// shared). It is the hard ceiling for both the reading-window and search-
// window settings — you can't surface what's already been pruned. Not
// admin-configurable by design.
const RetentionHours = 7 * 24

// Bounds for the two window settings. Floor is 24h (the unread/count logic
// assumes at least a day); the ceiling is the retention window.
const (
	WindowHoursFloor = 24
	WindowHoursCeil  = RetentionHours
)

func clampInt(n, lo, hi int) int {
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

// ResolveReadingWindowHours returns the effective reading-view window in hours
// (DB row wins, clamped to [WindowHoursFloor, WindowHoursCeil]), else fallback.
func (s *Store) ResolveReadingWindowHours(ctx context.Context, fallback int) int {
	if v, _ := s.GetAppSetting(ctx, keyReadingWindowHours); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return clampInt(n, WindowHoursFloor, WindowHoursCeil)
		}
	}
	return clampInt(fallback, WindowHoursFloor, WindowHoursCeil)
}

// PutReadingWindowHours persists the reading-view window (clamped).
func (s *Store) PutReadingWindowHours(ctx context.Context, n int) error {
	n = clampInt(n, WindowHoursFloor, WindowHoursCeil)
	return s.PutAppSetting(ctx, keyReadingWindowHours, strconv.Itoa(n))
}

// ResolveSearchWindowHours returns the effective search window in hours (DB
// row wins, clamped to [WindowHoursFloor, WindowHoursCeil]), else fallback.
func (s *Store) ResolveSearchWindowHours(ctx context.Context, fallback int) int {
	if v, _ := s.GetAppSetting(ctx, keySearchWindowHours); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return clampInt(n, WindowHoursFloor, WindowHoursCeil)
		}
	}
	return clampInt(fallback, WindowHoursFloor, WindowHoursCeil)
}

// PutSearchWindowHours persists the search window (clamped).
func (s *Store) PutSearchWindowHours(ctx context.Context, n int) error {
	n = clampInt(n, WindowHoursFloor, WindowHoursCeil)
	return s.PutAppSetting(ctx, keySearchWindowHours, strconv.Itoa(n))
}

// ResolvePollMinInterval returns the admin-set minimum fetch interval from
// app_settings (clamped to the hard bounds), or fallback when unset/invalid.
func (s *Store) ResolvePollMinInterval(ctx context.Context, fallback time.Duration) time.Duration {
	if v, _ := s.GetAppSetting(ctx, keyPollMinIntervalSeconds); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			return clampDuration(time.Duration(n)*time.Second, PollMinIntervalFloor, PollMinIntervalCeil)
		}
	}
	return fallback
}

// PutPollMinInterval persists the minimum fetch interval (clamped to the hard
// bounds), stored as whole seconds.
func (s *Store) PutPollMinInterval(ctx context.Context, d time.Duration) error {
	d = clampDuration(d, PollMinIntervalFloor, PollMinIntervalCeil)
	return s.PutAppSetting(ctx, keyPollMinIntervalSeconds, strconv.FormatInt(int64(d.Seconds()), 10))
}

func clampDuration(d, lo, hi time.Duration) time.Duration {
	if d < lo {
		return lo
	}
	if d > hi {
		return hi
	}
	return d
}

// SMTPSettings mirrors the shape of digest.SMTPConfig — kept here so the store
// layer doesn't import digest (would be a backwards dependency). cmd/ember and
// the api handlers translate between the two shapes.
type SMTPSettings struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	StartTLS bool
}

// ResolveSMTPSettings returns the effective SMTP config: app_settings rows
// override fields in the fallback (env-derived) settings. An empty app_settings
// value for a string field means "use fallback"; for booleans/ints an empty
// row also falls back. This lets an admin edit only some fields and inherit
// the rest from .env.
func (s *Store) ResolveSMTPSettings(ctx context.Context, fallback SMTPSettings) SMTPSettings {
	out := fallback
	if v, _ := s.GetAppSetting(ctx, keySMTPHost); v != "" {
		out.Host = v
	}
	if v, _ := s.GetAppSetting(ctx, keySMTPPort); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			out.Port = n
		}
	}
	if v, _ := s.GetAppSetting(ctx, keySMTPUser); v != "" {
		out.Username = v
	}
	if v, _ := s.GetAppSetting(ctx, keySMTPPassword); v != "" {
		out.Password = v
	}
	if v, _ := s.GetAppSetting(ctx, keySMTPFrom); v != "" {
		out.From = v
	}
	if v, _ := s.GetAppSetting(ctx, keySMTPStartTLS); v != "" {
		// Accept "1"/"0"/"true"/"false".
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			out.StartTLS = true
		case "0", "false", "no", "off":
			out.StartTLS = false
		}
	}
	return out
}

// SMTPUpdate is the pointer-bag the admin UI sends in. Nil = no change; an
// empty string clears the override (falls back to env). Password has an
// extra flag because "" means "no change" for that field — admins typically
// don't want to round-trip the existing password back to the SPA.
type SMTPUpdate struct {
	Host          *string
	Port          *int
	Username      *string
	Password      *string
	ClearPassword bool
	From          *string
	StartTLS      *bool
}

// PutSMTPSettings persists the supplied updates. Nil pointers are skipped,
// matching the branding handler's "patch only what's provided" convention.
func (s *Store) PutSMTPSettings(ctx context.Context, u SMTPUpdate) error {
	if u.Host != nil {
		if err := s.PutAppSetting(ctx, keySMTPHost, strings.TrimSpace(*u.Host)); err != nil {
			return err
		}
	}
	if u.Port != nil {
		if err := s.PutAppSetting(ctx, keySMTPPort, strconv.Itoa(*u.Port)); err != nil {
			return err
		}
	}
	if u.Username != nil {
		if err := s.PutAppSetting(ctx, keySMTPUser, strings.TrimSpace(*u.Username)); err != nil {
			return err
		}
	}
	// Password write rules:
	//   - ClearPassword=true → explicit clear (write empty string).
	//   - Password != nil and != ""   → store the new value.
	//   - Password == nil, ClearPassword=false → no change.
	if u.ClearPassword {
		if err := s.PutAppSetting(ctx, keySMTPPassword, ""); err != nil {
			return err
		}
	} else if u.Password != nil && *u.Password != "" {
		if err := s.PutAppSetting(ctx, keySMTPPassword, *u.Password); err != nil {
			return err
		}
	}
	if u.From != nil {
		if err := s.PutAppSetting(ctx, keySMTPFrom, strings.TrimSpace(*u.From)); err != nil {
			return err
		}
	}
	if u.StartTLS != nil {
		v := "0"
		if *u.StartTLS {
			v = "1"
		}
		if err := s.PutAppSetting(ctx, keySMTPStartTLS, v); err != nil {
			return err
		}
	}
	return nil
}

// ResolveBacklogHours returns the effective initial-ingest backlog window in
// hours. The DB row wins if set; otherwise the env-derived fallback (typically
// DefaultInitialBacklogHours). 0 means "no gate" — feeds ingest their full
// upstream history on first fetch. The result is capped at RetentionHours: the
// poller skips older entries regardless, and the poller's hours*time.Hour
// overflows into a future cutoff (dropping every entry) for huge values.
func (s *Store) ResolveBacklogHours(ctx context.Context, fallback int) int {
	n := fallback
	if v, _ := s.GetAppSetting(ctx, keyInitialBacklogHours); v != "" {
		if stored, err := strconv.Atoi(v); err == nil && stored >= 0 {
			n = stored
		}
	}
	return min(n, RetentionHours)
}

// PutBacklogHours persists the new window. Out-of-range inputs are rejected by
// the caller's HTTP-layer validation; we clamp to [0, RetentionHours] here for
// safety.
func (s *Store) PutBacklogHours(ctx context.Context, n int) error {
	n = max(0, min(n, RetentionHours))
	return s.PutAppSetting(ctx, keyInitialBacklogHours, strconv.Itoa(n))
}

// ResolveUpdateCheckEnabled reports whether the update check should run. The
// fallback (derived from EMBER_DISABLE_UPDATE_CHECK) applies until an admin
// sets an explicit value via Settings.
func (s *Store) ResolveUpdateCheckEnabled(ctx context.Context, fallback bool) bool {
	if v, _ := s.GetAppSetting(ctx, keyUpdateCheckEnabled); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return fallback
}

// PutUpdateCheckEnabled persists the admin's explicit on/off choice.
func (s *Store) PutUpdateCheckEnabled(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	return s.PutAppSetting(ctx, keyUpdateCheckEnabled, v)
}

// ResolveSummariesEnabled reports whether AI summarization should run. The
// fallback (derived from EMBER_DISABLE_SUMMARIES) applies until an admin sets
// an explicit value via Settings.
func (s *Store) ResolveSummariesEnabled(ctx context.Context, fallback bool) bool {
	if v, _ := s.GetAppSetting(ctx, keySummariesEnabled); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return fallback
}

// PutSummariesEnabled persists the admin's explicit on/off choice.
func (s *Store) PutSummariesEnabled(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	return s.PutAppSetting(ctx, keySummariesEnabled, v)
}

// ResolveSummarizeMode returns the effective server-wide summarization mode:
// the app_settings row if it names one of the two valid values, else fallback.
//
// A corrupt or pre-migration row (empty, or some stale/unrecognized value)
// falls back to ModeAll rather than ModeOnDemand — ModeAll is what every
// install did before this setting existed, so an unreadable row must not
// silently start deferring summaries nobody asked to defer.
func (s *Store) ResolveSummarizeMode(ctx context.Context, fallback string) string {
	if v, _ := s.GetAppSetting(ctx, keySummarizeMode); v == ModeAll || v == ModeOnDemand {
		return v
	}
	if fallback == ModeAll || fallback == ModeOnDemand {
		return fallback
	}
	return ModeAll
}

// PutSummarizeMode persists the admin's explicit mode choice. Rejects anything
// but the two valid values — ModeInherit has no meaning at the server-wide
// level, it is only ever a per-subscription "no opinion".
func (s *Store) PutSummarizeMode(ctx context.Context, mode string) error {
	if mode != ModeAll && mode != ModeOnDemand {
		return errors.New("store: invalid summarize mode")
	}
	return s.PutAppSetting(ctx, keySummarizeMode, mode)
}

// ResolvePasskeyRequireUV reports whether passkey sign-in must demand user
// verification (a PIN, biometric, or equivalent) rather than merely preferring
// it. Off by default: with it on, a credential enrolled on an authenticator
// that cannot verify — a security key with no PIN set — stops working and has
// to be re-enrolled, so turning it on is an operator decision made once every
// registered passkey is known to verify.
func (s *Store) ResolvePasskeyRequireUV(ctx context.Context, fallback bool) bool {
	if v, _ := s.GetAppSetting(ctx, keyPasskeyRequireUV); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return fallback
}

// PutPasskeyRequireUV persists the admin's explicit user-verification choice.
func (s *Store) PutPasskeyRequireUV(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	return s.PutAppSetting(ctx, keyPasskeyRequireUV, v)
}

// ResolveSummaryGraceSeconds returns how many seconds an unsummarized article
// stays hidden before the summary gate lets it through. DB row wins, clamped
// to [floor, ceil]; otherwise the env-derived fallback (also clamped).
func (s *Store) ResolveSummaryGraceSeconds(ctx context.Context, fallback int) int {
	if v, _ := s.GetAppSetting(ctx, keySummaryGraceSeconds); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return clampInt(n, SummaryGraceSecondsFloor, SummaryGraceSecondsCeil)
		}
	}
	return clampInt(fallback, SummaryGraceSecondsFloor, SummaryGraceSecondsCeil)
}

// PutSummaryGraceSeconds persists the summary grace window (clamped).
func (s *Store) PutSummaryGraceSeconds(ctx context.Context, n int) error {
	n = clampInt(n, SummaryGraceSecondsFloor, SummaryGraceSecondsCeil)
	return s.PutAppSetting(ctx, keySummaryGraceSeconds, strconv.Itoa(n))
}

// ResolveSummaryTimeoutSeconds returns how many seconds one summarization
// request may run before it is abandoned. DB row wins, clamped to
// [floor, ceil]; otherwise the env-derived fallback (also clamped).
func (s *Store) ResolveSummaryTimeoutSeconds(ctx context.Context, fallback int) int {
	if v, _ := s.GetAppSetting(ctx, keySummaryTimeoutSeconds); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return clampInt(n, SummaryTimeoutSecondsFloor, SummaryTimeoutSecondsCeil)
		}
	}
	return clampInt(fallback, SummaryTimeoutSecondsFloor, SummaryTimeoutSecondsCeil)
}

// PutSummaryTimeoutSeconds persists the request timeout (clamped).
func (s *Store) PutSummaryTimeoutSeconds(ctx context.Context, n int) error {
	n = clampInt(n, SummaryTimeoutSecondsFloor, SummaryTimeoutSecondsCeil)
	return s.PutAppSetting(ctx, keySummaryTimeoutSeconds, strconv.Itoa(n))
}

// BackendSettings is the resolved summarization backend configuration: which
// transport is active and everything needed to reach it. The APIKey field is
// for the process's own use only — it must never be serialized back to the
// SPA (the API sends api_key_set instead), exactly like the SMTP password.
type BackendSettings struct {
	Backend string
	BaseURL string
	APIKey  string
	Model   string
}

// ValidBackend reports whether s names a backend Ember can build. Callers
// reject anything else at the API boundary with a 400 rather than storing it,
// because an unrecognized value would silently fall through to Ollama at the
// next restart and summarize against the wrong endpoint.
func ValidBackend(s string) bool {
	switch s {
	case BackendOllama, BackendOpenAI, BackendAnthropic:
		return true
	}
	return false
}

// ResolveBackendChoice returns just the selected backend. It exists separately
// from ResolveBackendSettings because the caller has to know which backend is
// active before it can decide which env vars supply the fallback URL and model
// — the Ollama backend has always taken those from EMBER_OLLAMA_URL /
// EMBER_OLLAMA_MODEL, the hosted ones from EMBER_SUMMARY_BASE_URL /
// EMBER_SUMMARY_MODEL. A row naming a backend we can't build is ignored rather
// than honored: it is the same as none at all.
func (s *Store) ResolveBackendChoice(ctx context.Context, fallback string) string {
	if v, _ := s.GetAppSetting(ctx, keySummarizeBackend); ValidBackend(v) {
		return v
	}
	if ValidBackend(fallback) {
		return fallback
	}
	return BackendOllama
}

// ResolveBackendSettings returns the effective backend configuration:
// app_settings rows override the fields of the env-derived fallback, an empty
// row meaning "inherit". Mirrors ResolveSMTPSettings so an admin can change one
// field in the UI and leave the rest coming from .env.
func (s *Store) ResolveBackendSettings(ctx context.Context, fallback BackendSettings) BackendSettings {
	out := fallback
	out.Backend = s.ResolveBackendChoice(ctx, fallback.Backend)
	if v, _ := s.GetAppSetting(ctx, keySummarizeBaseURL); v != "" {
		out.BaseURL = v
	}
	if v, _ := s.GetAppSetting(ctx, keySummarizeAPIKey); v != "" {
		out.APIKey = v
	}
	if v, _ := s.GetAppSetting(ctx, keySummarizeModel); v != "" {
		out.Model = v
	}
	return out
}

// BackendUpdate is the pointer-bag the admin UI sends in. Nil = no change; an
// empty string clears the override (the field falls back to the env default).
// APIKey has the extra flag for the same reason SMTPUpdate.Password does: the
// key is never round-tripped to the SPA, so an empty string arriving from it
// means "leave the stored key alone", not "erase it". Without ClearAPIKey
// there would be no way to express an erase at all.
type BackendUpdate struct {
	Backend     *string
	BaseURL     *string
	APIKey      *string
	ClearAPIKey bool
	Model       *string
}

// PutBackendSettings persists the supplied updates. Nil pointers are skipped.
// An invalid backend name is never written — callers validate with ValidBackend
// and 400 first; this is the last line of defence.
//
// It also refuses to store a base URL or model for the Ollama backend. That
// invariant lives here, at the layer that owns these rows, rather than only at
// the caller, because enforcing it at one call site has already failed once:
// the fallback selection was fixed and the same bug re-entered through a
// different writer.
func (s *Store) PutBackendSettings(ctx context.Context, u BackendUpdate) error {
	// Everything is validated BEFORE the first write, so a rejected update
	// persists nothing at all rather than half of itself.
	backend := ""
	if u.Backend != nil {
		backend = strings.TrimSpace(*u.Backend)
		if !ValidBackend(backend) {
			return errors.New("store: unknown summarization backend")
		}
	} else if v, _ := s.GetAppSetting(ctx, keySummarizeBackend); ValidBackend(v) {
		// A caller changing only the URL or the model must still be checked
		// against the backend that will actually be in force afterwards.
		//
		// An absent or unreadable row deliberately leaves backend "" and the
		// guard below stands down. The store cannot see EMBER_SUMMARY_BACKEND,
		// so on an install that has never saved a backend the in-force one may
		// well be hosted — assuming Ollama here would reject a legitimate write.
		backend = v
	}
	// The Ollama backend does not own these two rows: its endpoint is
	// EMBER_OLLAMA_URL and its model is the ollama_model row the model picker
	// writes. Anything stored here for Ollama resurfaces through
	// ResolveBackendSettings, which overlays these rows AFTER the caller has
	// chosen the Ollama fallback pair, and builds
	// NewOllama("<hosted url>", "<hosted model>") — a non-nil client, so
	// Configured() is true, the poller's readiness gate never fires, every
	// article fails, and each is stamped 'skipped', which is terminal.
	//
	// This is an error rather than a silent blanking on purpose, and the
	// asymmetry with the API handler is deliberate. The handler blanks because
	// a segment change in the UI legitimately carries the previous backend's
	// values — expected input, not a mistake. The only way to reach this layer
	// with non-empty values is a caller that forgot the rule, and a backstop
	// that quietly swallows a programming error teaches nobody.
	if backend == BackendOllama {
		if u.BaseURL != nil && strings.TrimSpace(*u.BaseURL) != "" {
			return errors.New("store: the ollama backend takes its endpoint from EMBER_OLLAMA_URL; summarize_base_url must be empty")
		}
		if u.Model != nil && strings.TrimSpace(*u.Model) != "" {
			return errors.New("store: the ollama backend takes its model from ollama_model; summarize_model must be empty")
		}
	}
	if u.Backend != nil {
		if err := s.PutAppSetting(ctx, keySummarizeBackend, backend); err != nil {
			return err
		}
	}
	if u.BaseURL != nil {
		if err := s.PutAppSetting(ctx, keySummarizeBaseURL, strings.TrimSpace(*u.BaseURL)); err != nil {
			return err
		}
	}
	// API-key write rules, identical to the SMTP password's:
	//   - ClearAPIKey=true          → explicit erase (write empty string).
	//   - APIKey != nil and != ""   → store the new value.
	//   - APIKey nil or "", no flag → no change.
	if u.ClearAPIKey {
		if err := s.PutAppSetting(ctx, keySummarizeAPIKey, ""); err != nil {
			return err
		}
	} else if u.APIKey != nil && *u.APIKey != "" {
		if err := s.PutAppSetting(ctx, keySummarizeAPIKey, *u.APIKey); err != nil {
			return err
		}
	}
	if u.Model != nil {
		if err := s.PutAppSetting(ctx, keySummarizeModel, strings.TrimSpace(*u.Model)); err != nil {
			return err
		}
	}
	return nil
}
