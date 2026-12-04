---
# Internal audit tracker, linked from CHANGELOG.md. Reachable, but kept
# out of search results and the sitemap.
head:
  - - meta
    - name: robots
      content: noindex, follow
---

# Ember Security Findings Tracker

**Audit date:** 2026-06-06  
**Frameworks:** MITRE ATT&CK v14 · NIST CSF 2.0 · MITRE ATLAS · MITRE D3FEND · NIST AI RMF  
**Status key:** `open` · `in_progress` · `fixed` · `wont_fix` · `accepted_risk`

---

## CRITICAL (2)

### C-1 — DNS-Rebinding TOCTOU: Discovery Client Missing `GuardedTransport`
**Status:** `fixed`  
**File:** `internal/api/feed_handlers.go:63–68, 124–128`  
**ATT&CK:** T1090.003 | **NIST CSF:** PR.DS-5, ID.RA-1 | **D3FEND:** D3-NTA, D3-OAM

Both `handleAddFeed` and `handleDiscoverFeeds` build an `http.Client` with only `CheckRedirect` set, using `http.DefaultTransport`. `urlcheck.Check` resolves the hostname at pre-flight, but the standard transport re-resolves independently at dial time. An attacker who controls DNS can return a public IP to the pre-flight and `169.254.169.254` (or any private address) to the actual dial — bypassing the SSRF guard entirely.

The poller path at `poller.go:528` correctly uses `urlcheck.GuardedTransport`. The fix is identical:

```go
disco := &http.Client{
    Timeout:       10 * time.Second,
    Transport:     urlcheck.GuardedTransport(d.AllowPrivateURLs),
    CheckRedirect: feed.RedirectGuard(...),
}
```

---

### C-2 — Content-Type Confusion: `text/xml`/`application/xml` Accepted as Feed → Stored XSS Surface
**Status:** `fixed`  
**File:** `internal/feed/discover.go:244–251`  
**ATT&CK:** T1059.007, T1190 | **NIST CSF:** PR.DS-2, PR.IP-1 | **D3FEND:** D3-SAOR, D3-SAN

`isFeedContentType` accepts `application/xml` and `text/xml`, which also match SVG, XHTML, SOAP, and arbitrary XML APIs. A malicious site serves crafted XML under `text/xml` that `gofeed` parses with attacker-controlled `Title`, `SiteURL`, `Author`, and `Tags` fields — none of which are sanitized before storage (only `ContentHTML` goes through bluemonday).

Fix: Remove `application/xml` and `text/xml` from `isFeedContentType`; keep only `application/rss+xml`, `application/atom+xml`, and `application/feed+json`.

---

## HIGH (13)

### H-1 — Prompt Injection via Feed Content into Ollama LLM
**Status:** `fixed`  
**File:** `internal/summarize/ollama.go:242–245`  
**ATT&CK:** T1059.007 | **ATLAS:** AML.T0051, AML.T0048 | **NIST CSF:** GV.SC-07, PR.DS-02, DE.CM-09 | **D3FEND:** D3-IBAR, D3-OAM | **AI RMF:** GOVERN 1.2, MAP 1.5, MEASURE 2.5

Article `title` and `text` are inserted directly into `promptTemplate` via `fmt.Sprintf` with no structural separation. An attacker who controls a feed can craft content with embedded LLM instructions. Because the CLEANED section output is stored and rendered by the SPA, a successful injection can escalate to stored XSS even though bluemonday runs afterward — the attacker controls the model's output, not the sanitization input.

Fix:
1. Inject article content via an XML wrapper the prompt designates as inviolable (e.g. `<article>…</article>`).
2. Before paragraphizing model output: if `res.Cleaned` contains `<`, apply `html.EscapeString` to the entire string — treat model output as plaintext unconditionally.

---

### H-2 — TT-RSS Live-Pull API Client Missing `GuardedTransport` + Credential Exfil
**Status:** `fixed`  
**File:** `internal/ttrss/api.go:100–111`  
**ATT&CK:** T1190, T1078 | **NIST CSF:** PR.DS-5, PR.AC-3 | **D3FEND:** D3-NTA, D3-OAM

`apiClient()` uses `http.DefaultTransport` in production — same DNS-rebinding TOCTOU as C-1. Critically, the TT-RSS import sends a plaintext `password` field to the resolved address, making this a credential-exfiltration vector in addition to SSRF.

Fix: `Transport: urlcheck.GuardedTransport(false)` (or thread `allowPrivate` through `Service`) in `apiClient`.

---

### H-3 — SSRF via Aggregator Feed Body External Links
**Status:** `fixed`  
**File:** `internal/poller/poller.go:501–519`  
**ATT&CK:** T1090.001, T1210 | **NIST CSF:** PR.PS-05, PR.IR-01 | **D3FEND:** D3-UA, D3-NTF

`enrichWithReadability` extracts URLs from raw feed HTML using a regex and fetches them for readability processing. Feed publishers control these URLs. When `AllowPrivateURLs=true` (common homelab config) the `urlcheck` guard and `GuardedTransport` are disabled — an attacker-controlled aggregator feed causes Ember to fetch any LAN address.

Fix: Replace `hrefRE` with `golang.org/x/net/html` tokenizer for href extraction; add WARN-level logging when aggregator fallback triggers.

---

### H-4 — TT-RSS SSRF Guard Nil-Default Is Unsafe
**Status:** `fixed`  
**File:** `internal/ttrss/ttrss.go:52–55`, `internal/ttrss/api.go:97–110`  
**ATT&CK:** T1090.001, T1602 | **NIST CSF:** PR.PS-05, ID.RA-01 | **D3FEND:** D3-NTF, D3-UA

`Service.ValidateURL` is nil by default, which disables the redirect guard entirely. The production wiring sets it, but the type's zero-value is unsafe-by-default. A future caller constructing `&ttrss.Service{Store: s}` without setting `ValidateURL` would have no SSRF guard.

Fix: Invert the default — make SSRF blocking unconditional; add an explicit `AllowAllURLs bool` opt-in instead of nil-means-skip.

---

### H-5 — TT-RSS `h.Link` Not Sanitized via `SafeHTTPURL` → `javascript:` URL Stored
**Status:** `fixed`  
**File:** `internal/ttrss/api.go:126–133`  
**ATT&CK:** T1059.007 | **NIST CSF:** PR.DS-2, PR.IP-1 | **D3FEND:** D3-SAN

The live TT-RSS API pull path stores `h.Link` verbatim without calling `feed.SafeHTTPURL`. A TT-RSS server returning a `javascript:` or `data:` scheme in the link field stores it as an `<a href>` rendered by the SPA.

Fix: `link: feed.SafeHTTPURL(h.Link)` in the `normItem` construction.

---

### H-6 — `urlcheck` Error Strings Returned to Clients — Internal IP Oracle
**Status:** `fixed`  
**File:** `internal/api/feed_handlers.go:54, 74, 119, 135`  
**ATT&CK:** T1590, T1046 | **NIST CSF:** PR.DS-5, DE.CM-1 | **D3FEND:** D3-EHB

`err.Error()` from `urlcheck.Check` (which includes resolved IPs like `"urlcheck: URL resolves to private address: 10.0.0.5"`) is forwarded verbatim to the API response. Any authenticated user can enumerate private IP space by observing rejection messages.

Fix: Return `"URL is not allowed"` to the client; log the full error server-side.

---

### H-7 — Ollama BaseURL Not SSRF-Validated
**Status:** `fixed`  
**File:** `internal/config/config.go:117–119`, `internal/summarize/ollama.go:42–51`  
**ATT&CK:** T1090.002, T1602 | **NIST CSF:** PR.AA-05, ID.RA-01 | **D3FEND:** D3-NTF, D3-UA

`EMBER_OLLAMA_URL` is stored verbatim. An admin or compromised config can point it at `http://169.254.169.254/` or `http://127.0.0.1:2375/` (Docker API). All pull/generate/delete/list operations hit that address.

Fix: At config load time, parse the URL and validate the scheme is `http`/`https`. For non-homelab deployments, apply the same private-IP block as `urlcheck` unless `AllowPrivateURLs` is set.

---

### H-8 — Model Pull Endpoint: 30-Minute Blocking Call, No Concurrency Guard
**Status:** `fixed`  
**File:** `internal/api/llm_handlers.go:176–213`  
**ATT&CK:** T1499.001 | **NIST CSF:** PR.IR-04, DE.CM-01 | **D3FEND:** D3-RTSD

Each admin-triggered `handlePullLLMModel` blocks for up to 30 minutes. No mutex prevents concurrent pulls. The handler extends the connection deadline to 35 minutes, bypassing the global 60-second middleware timeout.

Fix: Atomic in-progress flag; return HTTP 409 if a pull is already running; expose status in `handleGetLLM`.

---

### H-9 — Fever Authentication Uses MD5-Derived Token
**Status:** `accepted_risk`  
**File:** `internal/api/fever.go:17`  
**ATT&CK:** T1110.002, T1552.001 | **NIST CSF:** PR.AA-03, PR.DS-02 | **D3FEND:** D3-SPP, D3-MFA

The Fever protocol mandates `md5(username:password)` as the API key. MD5 is broken — a compromised DB token is trivially reversible offline. This cannot be fixed without breaking protocol compatibility.

Mitigations: (1) Mandate TLS at the edge when Fever is enabled. (2) Add a per-user Fever enable/disable toggle. (3) Document as accepted protocol-level risk in `docs/security.md`.

---

### H-10 — WebAuthn `TakeWebAuthnSession` TOCTOU Race
**Status:** `fixed`  
**File:** `internal/store/passkeys.go:171`  
**ATT&CK:** T1550 | **NIST CSF:** PR.AA-05 | **D3FEND:** D3-OTP

SELECT then DELETE is not atomic. Two concurrent requests with the same session ID can both read the row before either DELETE fires, enabling ceremony replay. `DELETE … RETURNING` (SQLite 3.35+, supported by `modernc.org/sqlite` v1.50+) makes this atomic.

---

### H-11 — `FinishRegister` Resolves Target User from Session, Not Auth Context
**Status:** `fixed`  
**File:** `internal/auth/webauthn.go:141–188`, `internal/api/passkey_handlers.go:93–121`  
**ATT&CK:** T1556, T1550 | **NIST CSF:** PR.AA-05 | **D3FEND:** D3-UAM

`handlePasskeyRegisterFinish` is behind `RequireAuth` but never verifies the authenticated caller's ID matches `sess.UserID`. Session ID entropy (128-bit) makes guessing infeasible, but the binding check is architecturally absent.

Fix: Pass `callerID` from the auth context into `FinishRegister` and assert `sess.UserID.Int64 == callerID`.

---

### H-12 — Summary Backfill on Restart Can Saturate LLM
**Status:** `fixed`  
**File:** `internal/poller/poller.go:596–615`  
**ATT&CK:** T1499.002 | **NIST CSF:** PR.IR-04, DE.CM-01 | **AI RMF:** GOVERN 1.2, MAP 1.5

`enqueuePendingSummaries` at startup enqueues up to 256 articles. With a 90-second Ollama timeout each, this is potentially 6+ hours of sustained load against a shared Ollama instance with no rate limiting or backpressure.

Fix: Token-bucket rate limiter in the summary worker loop; log the backfill count at startup.

---

### H-13 — LLM-Cleaned HTML Stored Without Structural Output Validation
**Status:** `fixed`  
**File:** `internal/poller/poller.go:653–661`  
**ATLAS:** AML.T0048, AML.T0056 | **AI RMF:** MEASURE 2.5, MANAGE 2.4 | **D3FEND:** D3-OAM, D3-IBAR

`paragraphizePlain` applies `htmlEscape` to individual lines but not to paragraph-split boundaries. A prompt-injected model output containing `</p><script>…</script><p>` across a chunk boundary can survive `htmlEscape` and reach bluemonday as the sole XSS defense.

Fix: If `res.Cleaned` contains `<`, apply `html.EscapeString` to the entire string before paragraphizing — treat model output as plaintext unconditionally.

---

## MEDIUM (16)

| ID | Status | File | Issue | ATT&CK |
|----|--------|------|-------|--------|
| M-1 | `fixed` | `internal/api/render.go:96` | JSON decode errors returned verbatim — Go struct field names leaked to unauthenticated callers. Fix: return `"invalid request body"`, log detail server-side. | T1592 |
| M-2 | `fixed` | `internal/api/auth_handlers.go:159` | `settings_json` stored without `json.Valid()` check or size cap (max 64 KiB recommended). | T1565.001 |
| M-3 | `fixed` | `internal/api/user_handlers.go:102` | Admin `PATCH /api/users/{id}` bypasses the 8-char password minimum enforced on create/change-password paths. | T1098 |
| M-4 | `fixed` | `internal/api/user_handlers.go:111` | Admin can self-demote (set own `is_admin=false`) with no guard — causes permanent lockout if sole admin. | T1078.003 |
| M-5 | `fixed` | `internal/api/middleware.go:255` | CSRF: passkey login relies on implicit bypass (no session cookie) rather than explicit path allowlist. `ember_session` hardcoded instead of `auth.CookieName`. | T1606 |
| M-6 | `fixed` | `internal/api/middleware.go:44–53` | CSP: no explicit `script-src` directive; `data:` in `img-src` (tracking-pixel exfil); `'unsafe-inline'` in `style-src` (CSS injection). | T1059.007 |
| M-7 | `fixed` | `internal/api/share_handlers.go:44` | Unbounded `limit` parameter on inbox endpoint — no upper cap. Add `const maxInboxLimit = 200`. | T1499.002 |
| M-8 | `fixed` | `internal/store/dbops.go:38` | `VACUUM INTO` uses `fmt.Sprintf` with single-quote escape — safe today since `dir` is a constant, fragile if `dir` is ever exposed to user input. Add an assertion that `dir` is server-controlled. | T1190 |
| M-9 | `fixed` | `internal/feed/sanitize.go:17` | bluemonday UGC policy allows `target="_blank"` without requiring `rel="noopener noreferrer"` — enables tab-napping. | T1185 |
| M-10 | `accepted_risk` | `internal/ttrss/api.go:173` | TT-RSS credentials transmitted without TLS enforcement — `feed.NormalizeInputURL` already upgrades bare `http://` input to `https://`; explicit error for intentional http:// is low-value for homelab use. | T1040, T1557 |
| M-11 | `fixed` | `internal/digest/digest.go:294` | MIME boundary is timestamp-derived (`time.Now().UnixNano()`), not cryptographically random. Fix: `"ember-" + hex.EncodeToString(rand16bytes)`. | — |
| M-12 | `fixed` | `internal/digest/digest.go:283` | `isLoopbackHost` checks literal string/IP only — does not resolve hostnames. A Docker service name resolving to `127.x` is not caught. | — |
| M-13 | `fixed` | `internal/poller/poller.go:409` | `hrefRE` regex parses raw HTML for href extraction instead of an HTML parser — bypassable with single-quoted attrs, comments, userinfo-in-host trick. Fixed as side-effect of H-3 (HTML tokenizer). | T1190 |
| M-14 | `fixed` | `internal/summarize/noop.go` | Noop summarizer has no guard against accidental production use — add a startup log line identifying the active Summarizer implementation. | — (AI RMF: GOVERN 1.7) |
| M-15 | `fixed` | `internal/ttrss/api.go:100` | Redirect guard inherits import request context — cancellation produces misleading SSRF rejection logs. Use a separate background context with per-redirect timeout. | — |
| M-16 | `fixed` | `internal/api/fever.go:85–113` | Fever items endpoint: store errors silently swallowed with `_, _`; mark errors captured and logged. | T1530 |

---

## LOW (8)

| ID | Status | File | Issue |
|----|--------|------|-------|
| L-1 | `fixed` | `internal/api/middleware.go:30` | HSTS header omits `preload` — first-visit MITM window for public deployments. Added `EMBER_HSTS_PRELOAD=true` env var; appends `; preload` when set. |
| L-2 | `fixed` | `internal/api/middleware.go:255` | CSRF exemption for passkey login is implicit (no-session bypass) rather than explicit path allowlist — fixed as part of M-5 with an explicit path list. |
| L-3 | `fixed` | `internal/api/fever.go:140` | `feverFindUser` does full-table scan on every Fever request. Added `UNIQUE INDEX ON users(fever_token)` (migration 0013) and `GetUserByFeverToken` store method; direct lookup replaces table scan. |
| L-4 | `fixed` | `internal/store/admin_settings.go:117` | SMTP password stored plaintext in SQLite — documented in `docs/security.md` (Secrets at rest section) with filesystem permission guidance. |
| L-5 | `accepted_risk` | `internal/api/health.go:13` | `/readyz` returns HTTP 503 when DB is down — binary oracle. Changing to always-200 would break Docker/Kubernetes orchestrator healthchecks. Acceptable for homelab; the leaked state (DB availability) carries minimal attacker value. |
| L-6 | `fixed` | `cmd/ember/db_maintenance.go:93` | `os.Create` replaced with `os.OpenFile(..., 0o600)` so OPML exports are owner-readable only, not world-readable. |
| L-7 | `fixed` | `internal/feed/discover.go:38, 120` | `http.DefaultClient` fallback removed from `Discover`/`DiscoverAll` — both now return an error when `c == nil`. |
| L-8 | `fixed` | `internal/feed/discover.go:318–321` | `<?xml` body sniff replaced with `<rdf:rdf` — limits feed detection to RSS, Atom, and RSS 1.0/RDF only. |

---

## Fix Priority Order

```
IMMEDIATE — fix before next release:
  C-1   GuardedTransport on feed discovery HTTP client
  C-2   Remove text/xml and application/xml from isFeedContentType
  H-2   GuardedTransport on TT-RSS apiClient
  H-5   SafeHTTPURL on h.Link in TT-RSS live pull

HIGH — next sprint:
  H-1   Structural separation in Ollama prompt (prompt injection)
  H-13  Treat LLM CLEANED output as plaintext before paragraphizing
  H-3   Replace hrefRE with html.Parse in enrichWithReadability
  H-4   Invert TT-RSS SSRF guard to fail-safe default
  H-6   Redact urlcheck error strings from API responses
  H-7   Validate EMBER_OLLAMA_URL scheme at config load
  H-8   Concurrency guard on model pull endpoint (HTTP 409)
  H-10  Atomic TakeWebAuthnSession via DELETE...RETURNING
  H-11  Bind FinishRegister caller ID from auth context
  H-12  Rate-limit summary backfill worker

MEDIUM — hardening sprint:
  M-1, M-2, M-3, M-4, M-5   Input validation and admin path gaps
  M-6                         CSP tightening (explicit script-src, remove data: from img-src)
  M-7                         Inbox limit cap
  M-9                         bluemonday: require noopener on target=_blank
  M-10                        Enforce HTTPS for TT-RSS credential transmission
  M-16                        Fever pagination and error handling
  M-11, M-12, M-13, M-14, M-15   Remaining medium items

LOW — opportunistic:
  L-1 through L-8
```

---

## Followup Review — 2026-06-07

A second, independent Go-review pass over the post-v0.8.4 tree. Verified all 39 prior findings remediated and surfaced 3 additional issues — one parallel of an already-closed HIGH that was missed on a sibling handler, plus two opportunistic LOW items.

**Prior remediations:** 39/39 verified intact, 0 regressions.

### N-1 — Push Subscription Handler Leaks `urlcheck` Error to Client
**Severity:** MEDIUM | **Status:** `fixed`
**File:** `internal/api/push_handlers.go:48–53`
**ATT&CK:** T1590, T1046 | **NIST CSF:** PR.DS-5, DE.CM-1 | **D3FEND:** D3-EHB

`handleCreatePushSubscription` returned `"endpoint rejected: " + err.Error()` verbatim to the authenticated caller. The `urlcheck` error string embeds the resolved IP (e.g. `"URL resolves to a private or loopback address: 10.0.0.5 -> 169.254.169.254"`). This is the same class as H-6, which was closed on the feed-handler paths but missed on push. While only reachable by authenticated users, it still turns the endpoint into a blind internal-IP oracle for any logged-in account.

Fix: log the underlying error server-side; return a generic `"endpoint is not allowed"` to the client.

---

### N-2 — `GenerateHandle` Modulo-Bias Invariant Not Asserted
**Severity:** LOW | **Status:** `fixed`
**File:** `internal/emailinbox/handle.go:14–25`
**NIST CSF:** PR.DS-2

`GenerateHandle` maps each random byte to the 32-character alphabet via `int(b) % len(handleAlphabet)`. The mapping is currently bias-free because `256 % 32 == 0`, but the invariant is implicit — any future change to a non-power-of-two alphabet length would silently reintroduce bias. Added a compile-time assertion (`var _ = [1]struct{}{}[len(handleAlphabet)&(len(handleAlphabet)-1)]`) that breaks the build if the alphabet length is ever not a power of two.

---

### N-3 — Fever Mark-Item Errors Silently Discarded
**Severity:** LOW | **Status:** `fixed`
**File:** `internal/api/fever.go:138–140`
**NIST CSF:** DE.CM-1

Per the Fever protocol, mark requests always return HTTP 200 — clients treat any other status as an auth failure. M-16 added `markErr` capture but the existing code immediately discarded it with `_ = markErr`. If `Store.SetRead`/`SetStarred` fails (DB locked, schema mismatch), the operator has no visibility while the client silently believes the state mutated. Now logs via `slog.Warn` with user/mark/as/id context before discarding for the protocol response.

---

## Review #3 — 2026-06-10

A third full Go-review pass over the develop tree (settings-rebuild + reading-window + edit-feed superset). **No CRITICAL/HIGH** — no RCE, SQLi, auth bypass, cross-user IDOR, or stored XSS; all prior remediations intact. Surfaced 2 MEDIUM + a LOW hardening cluster, **all fixed**. One reported "gzip decompression bomb in the feed fetcher" was investigated and **rejected**: Go's transport transparently decompresses, so the existing 16 MiB `io.LimitReader` already caps the *decompressed* body.

### V3-1 — Readability Enrichment Fetch Had No Response-Size Cap
**Severity:** MEDIUM | **Status:** `fixed`
**File:** `internal/feed/readability.go:44`
**ATT&CK:** T1499.001 | **NIST CSF:** PR.IR-04 | **D3FEND:** D3-RTSD

`ExtractFromURL` passed `resp.Body` straight into the readability parser with no `io.LimitReader` (the feed fetcher caps at 16 MiB). Reached via the poller enrichment path for short/aggregator articles, where the fetched URL comes from feed content. A hostile page — or a gzip bomb the HTTP stack transparently inflates — could stream an unbounded body into a full DOM and OOM the single-process server for all users. Fix: `readability.FromReader(io.LimitReader(resp.Body, 8<<20), u)`.

### V3-2 — `PATCH /api/feeds/{id}` URL-Repoint Outbound Fetch Not Rate-Limited
**Severity:** MEDIUM | **Status:** `fixed`
**File:** `internal/api/server.go` (route), `internal/api/feed_handlers.go:168–193`
**ATT&CK:** T1499.001, T1046 | **NIST CSF:** PR.IR-04 | **D3FEND:** D3-RTSD, D3-NTA

Every feed route that fetches outbound carried `expensiveLimiter` except the new edit-feed `PATCH /api/feeds/{id}`, whose `url` field runs `urlcheck.Check` + `feed.Discover`. An authenticated user could loop PATCH over their subscription ids unthrottled — an outbound-request amplifier and (with V3-4) a faster port-scan oracle. SSRF guard still blocks private IPs. Fix: add `expensiveLimiter.LimitMiddleware` to the route.

### Review #3 — LOW cluster

| ID | Status | File | Issue & fix |
|----|--------|------|-------------|
| V3-3 | `fixed` | `internal/api/feed_handlers.go` | "Refresh all" spawned an unbounded detached goroutine per request, contending on the shared SQLite writer outside the poller pool. Fix: a global `refreshAllSem` (cap 3) bounds concurrent walkers. |
| V3-4 | `fixed` | `internal/urlcheck/urlcheck.go` | SSRF guard had no port restriction → authenticated blind port-scan oracle against public IPs (`:22`, `:6379`, …). Fix: curated `blockedPorts` denylist (WHATWG bad-ports subset), applied even under `EMBER_ALLOW_PRIVATE_URLS`. |
| V3-5 | `fixed` | `internal/api/auth_handlers.go`, `internal/store/users.go`, migration `0020` | Self-service email change required no re-auth (stolen-session digest redirect) and email had no uniqueness constraint. Fix: `VerifyPassword` on email change (+ web password field); `UNIQUE` index on `email` (NOCASE) → 409 on collision. |
| V3-6 | `fixed` | `internal/store/feeds.go` | `UpdateSubscription` accepted any `category_id`; the FK only proved existence, so a user could file their subscription under another user's folder id (self data-corruption; no cross-user read). Fix: verify the category belongs to the caller. |
| V3-7 | `fixed` | `internal/api/feed_handlers.go` | OPML / TT-RSS import + multipart-parse errors returned raw `err.Error()` (SQLite/XML/temp-path detail) to clients. Fix: generic message; detail to `slog`. |
| V3-8 | `fixed` | `internal/summarize/ollama.go` | Ollama client followed redirects with the default transport. Fix: `CheckRedirect` rejects redirects — closes redirect-to-internal without an IP block, which would break localhost Ollama. |
| V3-9 | `fixed` | `internal/feed/sanitize.go`, `parse.go`, `readability.go` | `image_url` wasn't scheme-filtered (unlike the article link). Fix: `SafeImageURL` allows `http(s)` + `data:image/`, drops `javascript:`/`data:text/`. |
| V3-10 | `fixed` | `internal/api/search_handlers.go` | Search `limit`/`offset` weren't bounded at the handler. Fix: clamp `limit ≤ 100`, `offset ≤ 10000`. |
| V3-11 | `fixed` | `internal/api/passkey_handlers.go` | Passkey login-begin skipped the timing equalization the password path has → weak username-enum oracle. Fix: throwaway `ListPasskeys(0)` on the not-found path. |
| V3-12 | `fixed` | `internal/emailinbox/parse.go` | base64/quoted-printable MIME parts decoded with no cap (~33 MiB from a 25 MiB message, ×connections). Fix: `io.LimitReader(16 MiB)` per decoded part. |

---

## Review #4 (2026-06-22) — full audit, no exploitable findings

Full Go audit (login bypass, SQL injection, transport/HTTP-vs-HTTPS, RCE, SSRF) via parallel reviewers + `go vet`/`golangci-lint`/`govulncheck` (all clean). **No CRITICAL/HIGH/exploitable issues.** Confirmed clean: every dynamic SQL builder is parameter-safe; the only `os/exec` is a probe-only `LookPath("nvidia-smi")`; no `InsecureSkipVerify`; all outbound fetches `urlcheck`-guarded; email-inbox stored XSS (prior H) remains remediated. The seven items below are defense-in-depth hardening that was applied anyway.

| ID | Status | File | Hardening |
| --- | --- | --- | --- |
| V4-1 | `fixed` | `internal/api/auth_handlers.go` | `handleLogin` returns an allowlisted `loginResponse{id,username,is_admin,created_at}` instead of the raw `models.User`, so a future model field can't silently leak from the auth endpoint. |
| V4-2 | `fixed` | `internal/api/search_handlers.go` | FTS5 query length-capped (`maxSearchQueryLen = 500`) — already `?`-parameterized + rate-limited; this just bounds SQLite's work. |
| V4-3 | `fixed` | `internal/api/filter_handlers.go` | Filter-validation errors surfaced via `publicFilterErr()`, stripping the internal `filters:` package prefix while keeping the user-facing detail. |
| V4-4 | `fixed` | `internal/api/middleware.go` | CSRF cookie raised from `SameSite=Lax` to `Strict`, matching the session cookie. |
| V4-5 | `fixed` | `internal/api/branding_handlers.go` | Admin `favicon_url` restricted to empty / same-origin `/path` / `https://` — rejects `javascript:`/`data:` schemes the SPA would set as a `<link rel="icon">` href. |
| V4-6 | `fixed` | `internal/api/article_handlers.go` | `handleMarkAllRead` returns 404 for an unknown/foreign `board_id`/`category_id` (ownership lookup) instead of a silent `count:0`. |
| V4-7 | `fixed` | `cmd/ember/main.go` | Image-proxy HMAC keyed on the resolved session key (test-mode fallback applied), never on an empty string. |

---

## Review #5 (2026-07-27) — package-by-package `internal/` sweep

A consolidation pass over all 18 `internal/` packages, driven by characterization tests rather than a threat model, which surfaced eight latent defects. Every finding below was **mutation-verified**: the fix was reverted and a test confirmed to fail, so none of these are speculative. Four are security-relevant, four are correctness/data-loss. Dead-code result was 18 for 18 — none.

| ID | Severity | Status | File | Finding |
| --- | --- | --- | --- | --- |
| V5-1 | HIGH | `fixed` | `internal/urlcheck/urlcheck.go` | **SSRF bypass.** `http://[::]/` and IPv4-compatible `http://[::127.0.0.1]/` passed the private-address check in both `Check` and `DialContext`. Go's `net.IP.To4()` normalizes only the IPv4-**mapped** form (`::ffff:a.b.c.d`), so `IPNet.Contains` silently missed the IPv4-**compatible** form while the dial still reached loopback. Fixed by blocking `::/96` wholesale. |
| V5-2 | MEDIUM | `fixed` | `internal/push/notify.go` | **Data race.** One `json.Marshal` buffer was shared across the goroutines fanning out to each subscribed device; `webpush-go` wraps the caller's slice in `bytes.NewBuffer` and writes into its spare capacity, so concurrent sends could corrupt each other's payloads. Each send now gets a `bytes.Clone`. |
| V5-3 | MEDIUM | `fixed` | `internal/web/embed.go` | **Information disclosure.** `http.FileServer` rendered a directory index for `/assets/`, enumerating every built asset filename — and the `/assets/` prefix applies a year-long `immutable` cache header, so the listing was cached as if it were a content-hashed file. Directory requests now 404 before any cache header is set. |
| V5-4 | MEDIUM | `fixed` | `internal/digest/render.go` | **Forgeable MIME parts.** The `multipart/alternative` boundary was predictable and `renderText` writes feed/article titles raw (only `renderHTML` escapes). A crafted title could close the part early and inject MIME sections. Boundary now from `crypto/rand`, failing the send closed rather than falling back to a fixed value. |
| V5-5 | HIGH | `fixed` | `internal/store/dbops.go` | **Potential data loss.** `PruneBackups` matched any `.db`/`.opml` file in the configured directory. Both directories are admin-settable, so pointing one at a directory holding the live `ember.db` could delete the database in use. Now matches only the generated `ember-<timestamp>.<ext>` pattern. |
| V5-6 | HIGH | `fixed` | `internal/emailinbox/server.go` | **Silent mail loss.** The SMTP `Rcpt` handler overwrote the recipient instead of accumulating, so a message addressed to several Ember inboxes reached only the last one. The sender saw `250 OK` and nothing bounced. Found by driving a real SMTP conversation, not by unit-testing `Rcpt` in isolation. |
| V5-7 | MEDIUM | `fixed` | `internal/poller/poller.go` | **Abusive outbound traffic.** Only fetch failures widened the retry interval; a feed returning 200 with unparseable content was re-requested at the floor interval forever (~48 requests/day at the default, at a third-party origin). Parse failures now back off on the same curve. |
| V5-8 | LOW | `fixed` | `internal/opml/opml.go` | **Misreported count.** Import returned "feeds processed" while documenting itself as returning new subscriptions, so re-importing the same file claimed to have added everything again. |
| V5-9 | LOW | `fixed` | `internal/poller/lasterror.go` | **Information disclosure.** `feeds.last_error` stored the raw fetch error and is read by every subscriber of that feed via `GET /api/feeds`. Go transport errors embed the resolved address — `dial tcp 10.0.0.5:443: connect: connection refused` exposes part of the server's internal network map, and redirect chains can add internal hostnames. Now stores a classified summary (HTTP status, timeout, DNS, TLS, connect, redirect loop, parse failure, SSRF-guard reasons); the full error still goes to the log. The mapping is **fail-closed** — an unrecognised error yields a generic message rather than falling through to `err.Error()`. |

**Accepted / not changed:** a latent (not live) lazy-write race on `Ollama.HTTPClient` exists only for a hand-constructed summarizer; production always goes through `NewOllama`.

**Since fixed:** `Feed.LastError` was originally left carrying raw `err.Error()` text — flagged here as diagnostics-vs-disclosure and deferred. It has since been **fixed** (V5-9 below).

---

## Followup (2026-08-05) — cross-user category reference on add-feed

Found while adding the folder picker to the add-feed form, not by an audit: exposing an existing request field in the UI prompted a check of who validates it. Mutation-verified (the fix was reverted and the test confirmed to fail: `cross-user category on add = 201, want 404`).

| ID | Severity | Status | File | Finding |
| --- | --- | --- | --- | --- |
| V6-1 | LOW | `fixed` | `internal/api/feed_handlers.go` | **Cross-user object reference on write.** `POST /api/feeds` passed the caller-supplied `category_id` straight to `store.Subscribe`, which — unlike `store.UpdateSubscription` — does no ownership lookup. A caller could file their own new subscription under **another user's** folder id. Not a disclosure: every list query is `user_id`-scoped, so the victim never sees the row and the attacker gains no read access; the practical effect is self-inflicted (the subscription is grouped under a category the owner's sidebar never renders, so it silently disappears) plus a weak existence oracle for foreign category ids (404 vs 201). `handleAddFeed` now does the same `GetCategory(ctx, u.ID, id)` check `UpdateSubscription` does. Same class as V4-6, which fixed `handleMarkAllRead` but didn't sweep the other `category_id` consumers. |
| V6-2 | LOW | `fixed` | `internal/api/feed_handlers.go` | **Error-class confusion.** `category_id: 0` on `POST /api/feeds` and `PATCH /api/feeds/{id}` reached SQLite as a `FOREIGN KEY constraint failed` and surfaced as a 500 `internal`, logging a store error for what is a malformed request. Both now return 400 naming `clear_category` as the way to remove a folder. |

---

## Review #6 (2026-09-15) — RCE + login focus

A targeted pass over everything that could execute, evaluate, deserialize, write files, or authenticate, on `develop` after the login hardening and the OpenAI/Claude summarizer backends landed. **No remote-code-execution path**: the only `os/exec` use is an argument-free `exec.LookPath("nvidia-smi")` probe; there are no templates or gob/yaml/archive decoders; the one interpolated SQL statement (`VACUUM INTO`) takes an admin-only, absolute, quote-rejected directory and a server-generated filename; both `{@html}` sinks in the reader are fed exclusively through the bluemonday sanitizer, including the LLM-produced cleaned body. One login finding, **mutation-verified** (against the pre-fix handlers the test reports `password change after 5 misses: status 200, want 429` — the attacker's password change went through).

| ID | Severity | Status | File | Finding |
| --- | --- | --- | --- | --- |
| V7-1 | MEDIUM | `fixed` | `internal/api/auth_handlers.go`, `internal/api/server.go`, `internal/auth/auth.go` | **Re-auth endpoints bypassed both login throttles.** `POST /api/me/password` and `PATCH /api/me/email` verify the current password with a bare `VerifyPassword`: no per-IP login limiter on the route and no per-username backoff, and their misses never reached the `login_failures` counter. A stolen session could therefore guess the account password at argon2 speed (~20–40/s across the hash slots) and, on a hit, change it and lock the owner out. Probe: 30 wrong `old_password` → 30 × 401, zero 429, and a subsequent login still had its full free allowance. Both handlers now go through `Auth.Reauthenticate`, which runs the same `checkThrottle → VerifyPassword → recordFailure / ClearLoginFailures` sequence as `Login`, and both routes carry `loginLimiter`. Tests: `TestReauthenticate_SharesLoginThrottle` (auth) and `TestReauth_SharesLoginThrottle` (api). |

**Verified sound, not changed:** the per-username throttle keys on the exact username (binary collation, so case variants don't dodge it); session cookies are HMAC-signed with the DB row as the validity gate; passkey ceremonies are atomic single-use with credential↔user binding and clone-counter rejection; CSRF is double-submit with a constant-time compare and an exact-match pre-session bypass list; the Fever token is compared in constant time; the test-mode session key is unreachable without `EMBER_TEST_MODE`.

---

## Review #7 (2026-12-04) — whole-codebase logic + auth-bypass review

Six parallel reviewers on `develop`: auth/session, cross-user object references, store logic, ingestion/outbound services, and the web client, plus a size survey. Every finding was **proven** by a throwaway probe test before it was reported, and every fix landed with a regression test that failed on the old code (#294, #295). **No unauthenticated access, privilege escalation, cross-user read or write, stored XSS, or SSRF bypass** was found; the findings below need an already-stolen session, a hostile or misbehaving remote, or a shared browser.

| ID | Severity | Status | File | Finding |
| --- | --- | --- | --- | --- |
| V8-1 | MEDIUM | `fixed` | `internal/api/auth_handlers.go`, `internal/api/user_handlers.go` | **Fever API key outlived a password change.** Password change and admin reset revoked every session but kept `fever_token`, so anyone who had read the key from `GET /api/me` kept read and mark access through `/fever` indefinitely; nothing could rotate it. The key is now replaced alongside the session sweep, and `POST /api/me/fever-key/rotate` (re-auth, login throttles) rotates it on demand. |
| V8-2 | MEDIUM | `fixed` | `internal/api/passkey_handlers.go` | **Passkey enrolment needed only a session.** A stolen session could register an attacker-held passkey that survives a password change. `register/begin` now requires the current password through `Auth.Reauthenticate` and sits behind `loginLimiter`. |
| V8-3 | MEDIUM | `fixed` | `internal/filters/filters.go` | **Unbounded regex cache.** `Match.Validate` cached every distinct valid pattern for the life of the process, and `POST /api/filters/preview` validates arbitrary input with no per-user cap (probe: 2,000 patterns ≈ 188 MiB retained). Validation no longer caches and the apply-path cache is bounded. |
| V8-4 | MEDIUM | `fixed` | `web/src/lib/stores.ts`, `web/public/sw.js` | **Sign-out left the previous user's data in the tab.** Only `user` was cleared: the next user to sign in on the same tab reloaded the previous view (including a search query) and briefly saw the previous list; cached `/api` responses stayed in Cache Storage. Sign-out now resets all per-user state and deletes the service worker's API cache. |
| V8-5 | LOW | `fixed` | `internal/api/render.go` | **Login CSRF.** `decodeJSON` ignored `Content-Type`, so a cross-site `enctype=text/plain` form could post a JSON-shaped body to the CSRF-exempt login and sign a visitor into the attacker's account. JSON endpoints now return `415` unless the body is `application/json`. |
| V8-6 | LOW | `fixed` | `internal/store/state.go` | **Title oracle through sibling mark-read.** `MarkReadWithSiblings` didn't scope its source ids, so another user's article id could be used to learn whether one of the caller's own articles shared its title or link. Sources must now be subscribed or shared to the caller. |
| V8-7 | LOW | `fixed` | `internal/api/feed_handlers.go` | **Outbound fetch before ownership check.** Editing a feed URL ran discovery and created the target feed before checking the subscription was the caller's, so a foreign id triggered a fetch and left a feed that was polled forever. Ownership is now checked first and subscriber-less feeds aren't polled. |
| V8-8 | LOW | `fixed` | `internal/push/notify.go`, `internal/digest/digest.go` | **Unbounded outbound sessions.** Push delivery followed redirects without a hop limit and had no client timeout (probe: ~13,700 hops in 2 s); SMTP delivery had no dial or session deadline. Now 10 hops / 30 s for push and 30 s dial / 2 min session for SMTP. |
| V8-9 | LOW | `fixed` | `internal/urlcheck/urlcheck.go` | **Blocklist gaps.** Local-use NAT64, SIIT, Teredo, multicast, reserved and benchmarking ranges passed the private-address check. All are now refused. |
| V8-10 | LOW | `fixed` | `internal/feed/parse.go`, `internal/opml/opml.go` | **Non-web site links stored.** A channel `<link>` or OPML `htmlUrl` of `javascript:…` was stored and passed on to Fever clients and OPML exports. Site URLs are now dropped unless `http(s)`. |

**Verified sound, not changed:** route table (path-normalisation tricks all 404 before any handler), admin gating re-read per request, deleted-user sessions rejected, every ID-taking handler scoped to the caller (probed with a second user), image proxy HMAC + SSRF guard, email-inbox handle entropy, `{@html}` sinks fed only bluemonday output, every `target=_blank` has `rel=noopener`. CodeQL alert #45 (`go/log-injection` on the new Fever mark-read warning) was dismissed as a false positive: the value is a structured slog attribute escaped by the JSON handler, as with the earlier alerts of this rule.

---

## Static Analysis Baseline (2026-06-10)

- `go vet ./...` — clean
- `go test -race -count=1 ./...` — all packages pass
- `golangci-lint run` (v2.11.4 / go1.26.4) — clean (the 4 pre-existing `SA5011` false-positives in `internal/ttrss/ttrss_test.go` were cleared by restructuring the nil-pointer lookups)
- `govulncheck` — run in CI (the go.mod toolchain is go1.26.4; a locally-installed govulncheck must be built with a matching toolchain)

## Static Analysis Baseline (2026-06-07)

- `go vet ./...` — clean
- `golangci-lint run` — clean (one expected dev-only embed stub for the SPA `dist/` when the web bundle hasn't been built)
- `govulncheck ./...` — no known vulnerabilities

---

## Positive Security Baseline (no action needed)

- **argon2id** — correct params (64 MiB / 3 iter / 2 parallel), `crypto/rand` salt, constant-time verify, timing equalization on missing user
- **Session management** — 256-bit random IDs, HMAC-signed gorilla cookies, `HttpOnly` + `SameSiteStrict`, server-side expiry, session rotation on login
- **CSRF** — double-submit cookie with constant-time compare; Fever shim correctly excluded
- **Parameterized SQL everywhere** — zero string concatenation in query paths; FTS5 injection handled correctly
- **SSRF on primary poller path** — `GuardedTransport` with DNS pinning, redirect guard, scheme allowlist
- **HTML sanitization** — bluemonday on all ingested content; `SafeHTTPURL` on all feed-supplied links in the main parse path
- **SMTP hardening** — CRLF-stripping on all headers, StartTLS enforced for non-loopback relays, TLS 1.2 minimum
- **Admin route protection** — all `/api/admin/*` and `/metrics` behind `RequireAdmin`
- **IDOR prevention** — every store method scopes its *reads* to `user_id`; no object reference leakage found. Note that scoping reads is not sufficient on its own for a **caller-supplied foreign key** (e.g. `category_id` on a subscription): those need an explicit ownership lookup on write, which V4-6 and V6-1 added to the two endpoints that were missing one
- **Password hash never serialized** — `PasswordHash` and `FeverToken` both tagged `json:"-"`
