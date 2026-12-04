package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/mail"
	"strconv"
	"strings"

	"github.com/brandonhon/ember/internal/auth"
	"github.com/brandonhon/ember/internal/store"
	"github.com/brandonhon/ember/internal/updatecheck"
)

const maxSettingsJSON = 64 << 10 // 64 KiB

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (d *Dependencies) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "username and password required")
		return
	}
	u, err := d.Auth.Login(r.Context(), w, r, req.Username, req.Password)
	if writeThrottled(w, err) {
		return
	}
	if errors.Is(err, auth.ErrInvalidCredentials) {
		slog.Default().Warn("failed login",
			"username", req.Username, "ip", remoteIP(r, d.trustedNets))
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		return
	}
	if err != nil {
		internalError(w, "internal", err)
		return
	}
	// Return an explicit, minimal shape rather than the raw models.User — the
	// SPA discards this body and re-pulls /api/me anyway, and enumerating the
	// fields means a future sensitive field on User can't silently leak out of
	// the login endpoint.
	writeData(w, http.StatusOK, loginResponse{
		ID: u.ID, Username: u.Username, IsAdmin: u.IsAdmin, CreatedAt: u.CreatedAt,
	}, nil)
}

// writeThrottled emits the 429 for a throttled credential check and reports
// whether it did. Shared by login and the re-auth paths so all three answer a
// backoff identically. Retry-After lets a well-behaved client wait exactly
// long enough. The message stays generic: it reveals that this username has
// recent failures, which an attacker already knows they caused, and never
// whether the account exists.
func writeThrottled(w http.ResponseWriter, err error) bool {
	wait, throttled := auth.AsTooManyAttempts(err)
	if !throttled {
		return false
	}
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	writeError(w, http.StatusTooManyRequests, "too_many_attempts",
		"too many failed attempts, try again shortly")
	return true
}

// loginResponse is the login endpoint's allowlisted view of the user.
type loginResponse struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	IsAdmin   bool   `json:"is_admin"`
	CreatedAt int64  `json:"created_at"`
}

func (d *Dependencies) handleLogout(w http.ResponseWriter, r *http.Request) {
	if err := d.Auth.DestroySession(r.Context(), w, r); err != nil {
		internalError(w, "internal", err)
		return
	}
	writeOK(w)
}

// meResponse extends the user record with derived fields the SPA needs (Fever
// api_key for mobile clients, etc).
type meResponse struct {
	User        any    `json:"user"`
	FeverAPIKey string `json:"fever_api_key"`
	Version     string `json:"version"`
	// FreshWindowSeconds lets the SPA's isFresh() use the same cutoff the
	// server uses for the Fresh badge + Fresh list. Zero/missing on the
	// client falls back to 6h to match the server's own fallback.
	FreshWindowSeconds int64 `json:"fresh_window_seconds"`
	// UnreadWindowSeconds is the width of the All-Unread window (the reading
	// window, widened to reach back to the previous login, clamped to
	// retention). The SPA needs it for the same reason it needs
	// FreshWindowSeconds: when it optimistically adjusts the All-Unread badge
	// after a read, it must only count articles the badge actually included.
	// Views without a window — Starred, Read Later, Shared, boards — can show
	// articles far older than this, and decrementing for those drives the
	// badge below the server's true count.
	UnreadWindowSeconds int64 `json:"unread_window_seconds"`
	// SummariesEnabled tells the SPA whether AI summarization is active on
	// this server. False when no Ollama summarizer is configured (e.g. test
	// mode) or when an admin has switched summaries off in Settings (whose
	// boot-time default is the negation of EMBER_DISABLE_SUMMARIES). The
	// Sidebar uses this to hide the per-feed "Resummarize" action that would
	// otherwise enqueue work nothing will process. Resolved through the same
	// summariesOn helper the summary gate uses, so /api/me and the gate can
	// never disagree.
	SummariesEnabled bool `json:"summaries_enabled"`
	// Update carries the latest-release check result, populated only for admin
	// users (updating the image is an operator action). Nil/omitted when the
	// check is disabled, hasn't completed, or the user isn't an admin.
	Update *updatecheck.Result `json:"update,omitempty"`
}

// Version is populated by main.go at startup so /api/me can surface it.
var Version = "dev"

func (d *Dependencies) handleMe(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.FromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "no user")
		return
	}
	// Lazily backfill a random Fever API token if this user doesn't have
	// one. Old users predate the column; new users without the migration
	// applied also land here.
	if u.FeverToken == "" {
		token, err := randomToken()
		if err != nil {
			internalError(w, "me/fever-token", err)
			return
		}
		if err := d.Store.SetFeverToken(r.Context(), u.ID, token); err != nil {
			internalError(w, "me/fever-token-store", err)
			return
		}
		u.FeverToken = token
	}
	// Report the window as a width rather than an absolute cutoff: the server
	// recomputes `now - width` on every request, so a width stays correct in
	// the client as time passes while a timestamp would go stale.
	unreadWindow := d.Store.Now().Unix() - d.Store.UnreadCutoff(r.Context(), u.ID)
	resp := meResponse{
		User:                u,
		FeverAPIKey:         u.FeverToken,
		Version:             Version,
		FreshWindowSeconds:  int64(d.freshWindow().Seconds()),
		UnreadWindowSeconds: unreadWindow,
		SummariesEnabled:    d.summariesOn(r.Context()),
	}
	// Surface the update hint to admins only; readers can't act on it.
	if u.IsAdmin && d.UpdateChecker != nil {
		if res, ok := d.UpdateChecker.Latest(); ok {
			resp.Update = &res
		}
	}
	writeData(w, http.StatusOK, resp, nil)
}

// randomToken returns 32 cryptographically random bytes hex-encoded (64 chars).
func randomToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// rotateFeverToken replaces a user's Fever API key with a fresh random one and
// returns it. The key is a bearer credential readable from /api/me, so every
// path that revokes sessions on a password change must revoke it too —
// otherwise whoever once read it keeps /fever access indefinitely.
func (d *Dependencies) rotateFeverToken(ctx context.Context, userID int64) (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	if err := d.Store.SetFeverToken(ctx, userID, token); err != nil {
		return "", err
	}
	return token, nil
}

type rotateFeverKeyReq struct {
	CurrentPassword string `json:"current_password"`
}

// handleRotateFeverKey issues the caller a new Fever API key, invalidating the
// old one. Re-authenticates first (throttled like login) so a stolen session
// can't swap the key out from under the owner's mobile clients.
func (d *Dependencies) handleRotateFeverKey(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.FromContext(r.Context())
	var req rotateFeverKeyReq
	if !decodeJSON(w, r, &req) {
		return
	}
	err := d.Auth.Reauthenticate(r.Context(), u, req.CurrentPassword)
	if writeThrottled(w, err) {
		return
	}
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "current password is wrong")
		return
	}
	token, err := d.rotateFeverToken(r.Context(), u.ID)
	if err != nil {
		internalError(w, "fever-key/rotate", err)
		return
	}
	writeData(w, http.StatusOK, map[string]string{"fever_api_key": token}, nil)
}

// PasswordChangeReq carries the old + new password for a self-service password
// change.
type passwordChangeReq struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

// handleChangePassword lets a user update their own password. Requires the
// current password to be supplied so a stolen session can't quietly take over
// the account.
func (d *Dependencies) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.FromContext(r.Context())
	var req passwordChangeReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.NewPassword == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "new_password required")
		return
	}
	if len(req.NewPassword) < 8 {
		writeError(w, http.StatusBadRequest, "weak_password", "new password must be at least 8 characters")
		return
	}
	// Reauthenticate (not VerifyPassword) so a wrong guess here is throttled
	// exactly like a wrong login — see Auth.Reauthenticate.
	err := d.Auth.Reauthenticate(r.Context(), u, req.OldPassword)
	if writeThrottled(w, err) {
		return
	}
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "current password is wrong")
		return
	}
	hash, err := d.Auth.HashPassword(req.NewPassword)
	if err != nil {
		internalError(w, "internal", err)
		return
	}
	if mapStoreError(w, d.Store.UpdateUser(r.Context(), u.ID, store.UpdateUserPatch{PasswordHash: &hash})) {
		return
	}
	if _, err := d.rotateFeverToken(r.Context(), u.ID); err != nil {
		internalError(w, "password-change/rotate-fever-token", err)
		return
	}
	// Invalidate every existing session for this user. Re-issue one for the
	// current browser so the user stays logged in here.
	if err := d.Auth.DeleteUserSessions(r.Context(), u.ID); err != nil {
		internalError(w, "password-change/delete-sessions", err)
		return
	}
	if _, err := d.Auth.CreateSession(r.Context(), w, r, u.ID); err != nil {
		internalError(w, "password-change/recreate-session", err)
		return
	}
	writeOK(w)
}

type updateSettingsReq struct {
	SettingsJSON string `json:"settings_json"`
}

func (d *Dependencies) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.FromContext(r.Context())
	var req updateSettingsReq
	if !decodeJSON(w, r, &req) {
		return
	}
	settings := req.SettingsJSON
	if settings == "" {
		settings = "{}"
	}
	if len(settings) > maxSettingsJSON {
		writeError(w, http.StatusBadRequest, "bad_request", "settings too large (max 64 KiB)")
		return
	}
	if !json.Valid([]byte(settings)) {
		writeError(w, http.StatusBadRequest, "bad_request", "settings must be valid JSON")
		return
	}
	if mapStoreError(w, d.Store.UpdateUser(r.Context(), u.ID, store.UpdateUserPatch{SettingsJSON: &settings})) {
		return
	}
	writeOK(w)
}

type updateEmailReq struct {
	Email           string `json:"email"`
	CurrentPassword string `json:"current_password"`
}

// handleUpdateEmail lets a signed-in user set or clear their own profile email
// (used for the daily digest + account contact). Empty clears it; a non-empty
// value must parse as a single RFC 5322 address. Self-service only — the admin
// Users section can still set anyone's email.
func (d *Dependencies) handleUpdateEmail(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.FromContext(r.Context())
	var req updateEmailReq
	if !decodeJSON(w, r, &req) {
		return
	}
	// Re-authenticate with the current password: a stolen session shouldn't be
	// able to silently redirect the account's digest email. Mirrors the
	// password-change requirement, throttle included.
	err := d.Auth.Reauthenticate(r.Context(), u, req.CurrentPassword)
	if writeThrottled(w, err) {
		return
	}
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "current password is wrong")
		return
	}
	email := strings.TrimSpace(req.Email)
	if len(email) > 254 {
		writeError(w, http.StatusBadRequest, "bad_request", "email too long")
		return
	}
	if email != "" {
		if _, err := mail.ParseAddress(email); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "not a valid email address")
			return
		}
	}
	err = d.Store.UpdateUser(r.Context(), u.ID, store.UpdateUserPatch{Email: &email})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", "that email address is already in use")
		return
	}
	if mapStoreError(w, err) {
		return
	}
	writeData(w, http.StatusOK, map[string]string{"email": email}, nil)
}
