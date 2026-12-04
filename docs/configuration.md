---
description: "Reference for Ember's environment variables and runtime admin settings: required and optional vars, summarization backends, Docker Compose and reverse proxy."
---

# Configuration

Ember reads configuration from environment variables at startup. A handful of settings can also be changed at runtime via the admin UI and persist in the `app_settings` table.

## Required env vars

| Var | Description |
| --- | --- |
| `EMBER_SESSION_KEY` | securecookie key, 32+ random bytes. Generate via `openssl rand -base64 48`. Also seeds (domain-separated) the HMAC key that signs image-proxy URLs. |
| `EMBER_ADMIN_PASSWORD` | First-run admin password. Used only when the `users` table is empty; change via Settings → Profile after first login. **Must be at least 8 characters** — a shorter or empty value makes the container **exit on startup** with `bootstrap admin: …must be at least 8 characters` rather than starting with no usable account. |

## Optional env vars

| Var | Default | Notes |
| --- | --- | --- |
| `EMBER_ADDR` | `:8080` | Bind address. |
| `EMBER_DB_PATH` | `/data/ember.db` | SQLite file path. |
| `EMBER_ADMIN_USER` | `admin` | First-run admin username. |
| `EMBER_OLLAMA_URL` | `http://ollama:11434` | Ollama API endpoint. Used by the `ollama` backend only. Must be `http` or `https` — any other scheme fails at boot. |
| `EMBER_OLLAMA_MODEL` | `qwen2.5:0.5b` | Initial active model for the `ollama` backend. The admin UI can swap to any pulled model live. |
| `EMBER_SUMMARY_BACKEND` | `ollama` | Which summarization backend to start on: `ollama`, `openai`, or `anthropic`. Sets the boot-time default for the `summarize_backend` setting; an admin changes it at runtime in **Settings → Language model → Backend** and the choice wins from then on. An unrecognized value **fails at boot** rather than silently falling back. See [Summarization backends](#summarization-backends). |
| `EMBER_SUMMARY_BASE_URL` | — | Endpoint root for the `openai` backend, e.g. `https://api.groq.com/openai/v1` or `http://vllm:8000`. The `/v1` segment is appended when absent. Must be `http` or `https`. Ignored by the other two backends (`ollama` uses `EMBER_OLLAMA_URL`; `anthropic` uses the SDK default). |
| `EMBER_SUMMARY_API_KEY` | — | API key / bearer token for the `openai` and `anthropic` backends. Optional for self-hosted OpenAI-compatible servers that take no credential; **required** for `anthropic`. Rotatable at runtime in **Settings → Language model → Backend** — the stored key wins over this once set, and is never echoed back to the browser. |
| `EMBER_SUMMARY_MODEL` | — | Model id for the `openai` and `anthropic` backends, e.g. `gpt-4o-mini` or `claude-opus-5`. **Required for `openai`** — without it that backend is not usable and summaries stay off. Optional for `anthropic`, which falls back to `claude-opus-5`. The `ollama` backend keeps using `EMBER_OLLAMA_MODEL`. |
| `EMBER_DISABLE_SUMMARIES` | `0` | Seeds the boot-time default for the persisted `summaries_enabled` setting; an admin can flip it at runtime in Settings. While off, articles still surface (poller stamps `summary_model='disabled'`). |
| `EMBER_SUMMARY_GRACE_SECONDS` | `120` | How long a new article waits for its AI summary before being shown anyway. The wait stops a story appearing before the model has looked at it; the bound stops slow inference from leaving the reader empty. `0` shows articles as soon as they're fetched. Range **0–3600**. Ignored when summaries are disabled. Runtime-tunable in **Settings → Language model → Article visibility**. |
| `EMBER_SUMMARY_TIMEOUT_SECONDS` | `90` | How long one summarization request may run before Ember abandons it and marks the article `skipped`. The deadline covers the backend client's internal retry, so a timed-out article is generated once, not twice. Raise it for CPU-only inference or a slow hosted model. Range **10–900**. Runtime-tunable in **Settings → Language model → Article visibility**. |
| `EMBER_DISABLE_IMAGES` | `0` | Drop article hero images at ingest. |
| `EMBER_DISABLE_UPDATE_CHECK` | `0` | Turn off the daily check that asks GitHub whether a newer Ember release exists. Sets the boot-time default for the runtime toggle in **Settings → (Feeds/Data) → Check for updates**. The check sends no data about your instance — it's a plain unauthenticated `GET` of the public releases API — and only admins ever see the "update available" hint. |
| `EMBER_ALLOW_PRIVATE_URLS` | `0` | Bypass the SSRF private-IP block so feeds on RFC1918 / loopback addresses can be subscribed. The scheme allowlist and the non-web service-port block still apply. **Only set this if you trust every user who can add feeds.** |
| `EMBER_PUBLIC_URL` | — | Canonical `scheme://host` users hit, e.g. `https://reader.example.com`. Required to enable passkey / WebAuthn sign-in. |
| `EMBER_PASSKEY_REQUIRE_UV` | `0` | Require user verification (PIN, fingerprint, face) at passkey sign-in instead of merely preferring it, making a passkey two factors rather than possession alone. Sets the boot-time default for the runtime toggle in **Settings → Passkeys → Require device verification**. Leave off unless every registered passkey can verify — a security key with no PIN configured stops working and has to be re-registered. Phones and laptops (Touch ID, Windows Hello) always verify, so they're unaffected. |
| `EMBER_SECURE_COOKIES` | `1` | `Secure` flag on the session + CSRF cookies. Ember serves plain HTTP and expects a TLS-terminating proxy in front, so leave this on. Set `0` **only** for a deliberate plain-HTTP deployment (e.g. private VPN) — otherwise browsers drop the cookies over HTTP and login silently fails. |
| `EMBER_TRUSTED_PROXIES` | — | Comma/space-separated CIDRs or IPs of the proxy in front of Ember. `X-Real-IP` (rate-limit keying) and `X-Forwarded-Proto` (HTTPS detection for HSTS) are honored **only** from these peers. Empty = trust nobody (Ember is the edge; reads the real client from the connection). The bundled compose sets this to the Caddy bridge range. |
| `EMBER_SMTP_HOST` | — | SMTP server hostname. Required to enable the daily-digest email feature. Can also be set per-server in **Settings → Email / SMTP** (admin), which takes precedence. |
| `EMBER_SMTP_PORT` | `587` | SMTP port. Overrideable in **Settings → Email / SMTP**. |
| `EMBER_SMTP_USER` | — | SMTP auth username (optional; omit for relays without auth). Overrideable in **Settings → Email / SMTP**. |
| `EMBER_SMTP_PASSWORD` | — | SMTP auth password. Overrideable in **Settings → Email / SMTP** (stored write-only — never echoed back to the UI). |
| `EMBER_SMTP_FROM` | — | `From:` address used on digest emails. Overrideable in **Settings → Email / SMTP**. |
| `EMBER_SMTP_STARTTLS` | `1` | STARTTLS on submission ports (587). When on, the server **must** offer STARTTLS or the send fails (no silent plaintext downgrade). Set `0` only for a **loopback** relay (`localhost` / `127.0.0.1` / `::1`) — plain SMTP to any remote host is refused so credentials never cross the network in the clear. Overrideable in **Settings → Email / SMTP**. |
| `EMBER_FRESH_WINDOW` | `6h` | How recent an article must be to appear in the "Fresh" smart view. Fresh lists recent **unread** articles, matching its sidebar badge. |
| `EMBER_POLL_CONCURRENCY` | `8` | Number of feed-fetch worker goroutines. |
| `EMBER_POLL_TICK` | `60s` | How often the poller scans for feeds due to fetch. |
| `EMBER_POLL_MIN_INTERVAL` | `30m` | Floor for the adaptive per-feed fetch interval ("check feeds every…"). Active feeds settle near this value; quiet feeds back off up to 6h. Range-validated **5m–24h**. Admins can change it at runtime in **Settings → (Email/Data) → Feed check interval** (persisted in `app_settings`, overrides this env default, no restart needed). |
| `EMBER_SESSION_TTL` | `24h` | Lifetime of a freshly-issued session cookie. Go duration (e.g. `30m`, `12h`, `168h`). Range-validated (5m–90d). Admin UI override in **Settings → Sessions** takes precedence when set. |
| `EMBER_LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error`. |
| `EMBER_TEST_MODE` | `0` | Seeds fake admin + articles; loosens cookie Secure flag; and (when `EMBER_SESSION_KEY` is unset) falls back to a **hardcoded, publicly-known session signing key** — session cookies become forgeable. Logs a loud warning at startup. **Never enable in production.** |
| `EMBER_HSTS_PRELOAD` | `0` | Appends `; preload` to the `Strict-Transport-Security` header. Long-term, browser-level commitment — only set after the domain is (or will be) submitted to the [HSTS preload list](https://hstspreload.org). |
| `EMBER_EMAIL_DOMAIN` | — | Enables the per-user newsletter inbox. Without it, the SMTP listener doesn't start and the inbox endpoints return `enabled: false`. See [Email newsletter inbox](/email-inbox) for the operator setup. |
| `EMBER_EMAIL_LISTEN_ADDR` | `:2525` | Inbound SMTP bind address for the newsletter inbox. Front with Caddy layer4 / haproxy / nginx stream to publish on port 25. |
| `EMBER_EMAIL_MAX_BYTES` | `26214400` (25 MiB) | Per-message size cap on inbound newsletter mail. |

## Summarization backends

Summaries can be generated by three different transports. Ollama is the default
and is what every existing install already uses; the other two exist because the
summarizer used to speak only Ollama's native `/api/generate` and never sent an
`Authorization` header, which ruled out every hosted provider.

| Backend | What it talks to | Needs | Model source |
| --- | --- | --- | --- |
| `ollama` (default) | Ollama's native `/api/generate` on `EMBER_OLLAMA_URL` | a reachable Ollama daemon and a model | `EMBER_OLLAMA_MODEL`, or the model picker in Settings |
| `openai` | `/v1/chat/completions` on **any** compatible endpoint — OpenAI, OpenRouter, Groq, Mistral, Gemini's compatibility endpoint, vLLM, llama.cpp's server, LiteLLM | `EMBER_SUMMARY_BASE_URL` **and** `EMBER_SUMMARY_MODEL`; an API key only if the server wants one | `EMBER_SUMMARY_MODEL` / the Model field |
| `anthropic` | Anthropic's Messages API | `EMBER_SUMMARY_API_KEY` | `EMBER_SUMMARY_MODEL` / the Model field, default `claude-opus-5` |

Ollama-only features, because they have no equivalent on a hosted provider:

- **Model pull and delete** (`/api/admin/llm/{pull,delete}`) — a hosted provider
  has no local model cache to manage. They answer `503 not_ollama` on the other
  backends.
- **The installed-model list and the active-model picker.**
- **The host recommendation** ("this box has 8 GB, use qwen2.5:3b").
- **Temperature / Top P / Context window tuning** — these map to
  `/api/generate`'s `options` block.

Selecting a backend that cannot answer is refused: `openai` without a base URL,
`anthropic` without an API key, or a base URL that isn't `http`/`https` all
return `400`. A backend that is selected but not yet fully configured leaves
summarization switched off — incoming articles are stamped `disabled` (visible
immediately) rather than queued at a dead endpoint, and **Settings → Language
model → Summarization queue → Requeue drained articles** puts them back in line
once the configuration is finished.

> **Privacy.** The `openai` and `anthropic` backends send article title and text
> to the provider you point them at. Ember's "no article content leaves the
> host" guarantee applies to the default **Ollama** backend only. The Settings
> UI says so at the point of choice, and the API key is stored write-only — it
> is never sent back to the browser.

## Runtime settings (persist across restarts)

Stored in the `app_settings` KV. Edit via the admin UI in **Settings → ...**.

| Setting | Where to change |
| --- | --- |
| Summaries on/off (`summaries_enabled`, default from `EMBER_DISABLE_SUMMARIES`; turning it off drains the pending queue) | Language model |
| Summarization backend + base URL + API key + model (`summarize_backend`, `summarize_base_url`, `summarize_api_key`, `summarize_model`; override `EMBER_SUMMARY_*`) | Language model → Backend |
| Active LLM model | Language model |
| Temperature / Top P / Context window | Language model → Tuning |
| Session cookie TTL (overrides `EMBER_SESSION_TTL`) | Sessions |
| Require device verification for passkey sign-in (`passkey_require_uv`, overrides `EMBER_PASSKEY_REQUIRE_UV`) | Passkeys |
| Summary grace window (`summary_grace_seconds`, default 120, range 0–3600; overrides `EMBER_SUMMARY_GRACE_SECONDS`) | Language model → Article visibility |
| Summary request timeout (`summary_timeout_seconds`, default 90, range 10–900; overrides `EMBER_SUMMARY_TIMEOUT_SECONDS`) | Language model → Article visibility |
| What gets summarized (`summarize_mode`, default `all`; `on_demand` waits for a star, read-later, or board pin). Individual feeds override it in their **⋯** menu — see [Summarization](summarization.md#choosing-what-gets-summarized) | Language model → Summaries |
| App name, page title, favicon URL | Branding |
| Backup schedule + retention (`db_backup_keep`, default 7) | Database |
| Backup directory (`db_backup_dir`, default `/data/backups`) | Database → Backups → Directory ([setup](#custom-backup-directory)) |
| Cleanup schedule + window (`db_cleanup_older_days`, default 90) | Database |
| OPML export directory + schedule + retention (`opml_export_dir` default `/data/exports`, `opml_keep` default 12) | Database → OPML export ([setup](#custom-backup-directory)) |
| SMTP host / port / username / password / from / STARTTLS | Email / SMTP |
| Initial feed-backlog window (default **24 hours**; 0 = no gate, still capped at the 1-week retention) | Email / SMTP → Initial backlog window |
| Reading window (default 24h; range 24–168h) | Feeds → Reading window |
| Search window (default 48h; range 24–168h) | Feeds → Search window |

### Custom backup directory

Database backups — the manual **Back up now** button and the scheduled job — are
written to `/data/backups` by default, inside the container's `/data` volume. To
put them on a host path you control (a specific disk, a NAS mount, a directory
you already back up off-box), change the path **and** bind-mount it:

1. **Bind-mount a host directory** into the ember service in
   `deploy/docker-compose.yml`. Alongside the existing `ember-data:/data`
   volume, add a bind mount — `host path : container path`:

   ```yaml
   services:
     ember:
       volumes:
         - ember-data:/data
         - /srv/ember/backups:/backups   # ← your host path : container path
   ```

   The host directory must be **writable by the container's user**. Ember's
   image runs as the distroless `nonroot` user (UID **65532**), and a bind mount
   keeps the host's ownership — unlike the `/data` named volume, which is set up
   for you. Create the directory and hand it to that user before starting:

   ```sh
   sudo mkdir -p /srv/ember/backups
   sudo chown -R 65532:65532 /srv/ember/backups
   ```

   Use `-R` so any snapshots already in the directory (e.g. created by an
   earlier run under a different user) are re-owned too. This matters for
   **deleting** as well as creating: removing a file needs the *directory*
   writable by UID 65532. Without the right ownership, "Back up now" fails with
   `… is not writable by the server (running as uid 65532)`, and the per-file
   **Delete** button reports *"the backup directory isn't writable by the
   server …"*.

   ::: warning Docker Desktop / WSL2
   A bind mount pointing at a **Windows** path (`/mnt/c/…`, `C:\…`) ignores
   `chown` — ownership is synthesized by the filesystem driver, so the container
   user can never be made the owner. Use a directory on the Linux filesystem, or
   keep backups on the `/data` named volume, if you want to manage them from the
   UI.
   :::

2. **Point Ember at it.** In **Settings → Database → Backups → Directory**, enter
   the container-side path (`/backups` in the example), then **Save schedule**.
   It must be an absolute path the container can write to. Leave it empty to
   reset to `/data/backups`.

::: warning Bind-mount it first
The directory only persists on the host if you've bind-mounted it. Ember can't
create the host mount for you — add it to the compose file and recreate the
container **before** entering the container path in the UI. A path that isn't
backed by a mount is lost when the container is recreated.
:::

The same directory is used by both the scheduled job and the manual button;
**Keep** prunes the oldest snapshots beyond the count you set.

::: tip Retention only ever touches Ember's own files
Pruning and per-file delete match **only** the `ember-<timestamp>.db` /
`ember-<timestamp>.opml` names Ember generates — not every `.db` or `.opml` in
the directory. That matters because these directories are admin-settable: point
one at a directory that also holds a live database and a "match any `.db`"
rule could delete the file in use. Anything else you keep alongside them is left
alone.
:::

The **OPML export directory** (**Settings → Database → OPML export → Directory**,
default `/data/exports`) works exactly the same way — bind-mount the host path,
`chown -R` it to UID 65532 (same ownership caveat for creating *and* deleting
exports, and the same Windows-path limitation), then enter the container path.
Its **Keep** prunes old exports the same way.

### Time windows, retention, and counts

Ember keeps articles for a **fixed rolling 1-week (168h) retention window**, then prunes
them automatically (a daily delete-only sweep). Starred, Read-Later, board-pinned, tagged,
and shared articles are exempt and kept indefinitely. Unsubscribing never takes a shared
article away from its recipient: when the last subscriber leaves a feed, the feed is kept
(no longer polled) while any of its articles is shared, and removed by the daily sweep once
nothing is. This retention window is **not**
configurable — it's the hard ceiling for the two settings below, because you can't surface
what's already been pruned.

- **Ingest** — a brand-new feed pulls only the last 24h on its first fetch (the *initial
  backlog window*). Existing feeds only add genuinely new items (GUID + content-hash dedup),
  so reposts don't reappear. Entries published before the retention window are skipped on
  every poll, so an old item a feed keeps listing isn't re-added after it was pruned.
- **Reading window** (default 24h, extendable to 168h) — the *floor* for how far back the
  unread views and counts reach. *Today* always shows exactly this window, newest first.
  A feed, a category, and *All Unread* show at least this window but **extend back to your
  previous login** when you've been away longer (so time away surfaces everything new since),
  clamped at the retention window. Older articles stay in the database (searchable) but are
  hidden from these views. Because a feed/category list and its sidebar badge share this one
  cutoff, the badge counts exactly the set the column pages through — the list loads 50 at a
  time with a **Load more** button (search loads 25 at a time), so the badge is the running
  total and "Load more" reveals the rest.
- **Search window** (default 48h, extendable to 168h) — full-text search matches articles
  published within this window. Results older than 24h are tagged with a date pill showing
  when they were polled. The window can't exceed retention — that's the safeguard.

Sidebar badges (All Unread, per-folder, per-feed) are computed server-side with the **same**
window, summary gate, and cross-feed dedup as the article list, so a badge always matches the
column it summarizes. Reading an article updates the badge immediately in the browser and the
server's count is re-fetched a moment later to confirm — that local adjustment honors the same
window, so reading something older than the window (from *Starred*, *Read Later*, *Shared*, or
a board, none of which are windowed) doesn't move a badge that never counted it. When AI summarization is enabled, a new article is held back from every view and
count until the summarizer has processed it **or** until the summary grace window
(`summary_grace_seconds`, default 120s) has passed, whichever comes first — so a
slow model delays an article but can never hide it indefinitely. When
summarization is disabled, nothing is gated.

Summaries can also be turned off for a single feed, from that feed's **⋯** menu in the
sidebar (**Don't summarize** / **Summarize**). This is per-account, not an admin setting,
and the entry only appears while AI summaries are enabled on the server. Turning it off
stops Ember spending inference on that feed and hides existing summaries from your view;
turning it back on re-queues the articles that were skipped while it was off. Because a
summary is stored once and shared by everyone subscribed to the feed, Ember only skips the
work when *every* subscriber has opted out — otherwise it still summarizes, and your copy
simply arrives without the summary card.

Each user also has client-side preferences stored in browser `localStorage`:

| Preference | Default | Key |
| --- | --- | --- |
| Theme | Auto (OS) | `ember:theme` |
| Article density | Cards | `ember:density` |
| Sidebar collapsed | Open | `ember:sidebar` |
| AI summary card visible | On | `ember:show-summary` |
| Summary card collapsed | Open | `ember:summary-collapsed` |
| Custom theme palette | n/a | `ember:custom` |

## Hardware-aware model recommendation

Run `ember probe` (or open the admin Language model page) to see a recommendation based on detected RAM, CPU count, and GPU.

| RAM | GPU | Recommended |
| --- | --- | --- |
| < 2 GiB | — | Disable summaries |
| 2–4 GiB | — | `qwen2.5:0.5b` |
| 4–8 GiB | — | `qwen2.5:0.5b` |
| 8–16 GiB | — | `qwen2.5:1.5b` |
| 16 GiB+ | — | `qwen2.5:3b` |
| any | NVIDIA / Apple Silicon | `qwen2.5:7b` |

## Stack-level env vars (docker-compose)

These configure the bundled `deploy/docker-compose.yml` stack rather than the Ember binary itself. The variables in the tables above go in the same `deploy/.env` — the compose file passes each one through to the container, and a line you leave commented out keeps the default listed here. `EMBER_ADDR`, `EMBER_DB_PATH` and `EMBER_OLLAMA_URL` are the exceptions — the stack sets them itself to wire the containers together — as is `EMBER_TEST_MODE`, which the stack deliberately doesn't expose.

| Var | Default | Notes |
| --- | --- | --- |
| `EMBER_HOSTNAME` | `localhost` | Hostname Caddy serves. Real DNS name → automatic Let's Encrypt. |
| `CADDY_EMAIL` | `admin@localhost` | Email registered with Let's Encrypt for ACME notifications. Set this when using a real hostname. |
| `EMBER_HTTP_PORT` | `80` | Host port Caddy publishes for HTTP. Change when 80 is taken locally. |
| `EMBER_HTTPS_PORT` | `443` | Host port Caddy publishes for HTTPS. Change when 443 is taken locally. |
| `EMBER_DISABLE_HTTPS_REDIRECT` | _(unset)_ | Set to `1` to turn off Caddy's default 80 → 443 redirect. Use when an upstream proxy already terminates TLS. |

If you change the ports, reach the site at the mapped port — e.g. `EMBER_HTTPS_PORT=8443` → visit `https://localhost:8443`. Inside the container Caddy still listens on 80/443; only the host-side mapping changes.

### Let's Encrypt

Caddy fetches a free Let's Encrypt cert automatically when **all three** of these are true:

1. `EMBER_HOSTNAME` is a real DNS name that resolves to this server (e.g. `ember.example.com`).
2. `CADDY_EMAIL` is a valid email address.
3. The public internet can reach port `80` (HTTP-01 challenge) or port `443` (TLS-ALPN-01 challenge) on this host.

If you remap `EMBER_HTTP_PORT` / `EMBER_HTTPS_PORT` *and* expect Let's Encrypt to issue certs, ensure your public ingress (router / upstream proxy / Cloudflare) still terminates on 80/443 and forwards to your mapped host ports. For homelab use with `tls internal` in the Caddyfile, any ports work fine.

### HTTP → HTTPS redirect

Caddy redirects port 80 to 443 by default for any site with managed TLS. Set `EMBER_DISABLE_HTTPS_REDIRECT=1` in `.env` to turn this off — needed when Ember sits behind another reverse proxy (Traefik, nginx, Cloudflare Tunnel, etc.) that already handles the redirect or terminates TLS upstream.

## Reverse proxy

Ember expects TLS to be terminated upstream. The reference `Caddyfile` in `deploy/Caddyfile` covers:

- Automatic Let's Encrypt for a real hostname (default).
- `tls internal` for self-signed homelab certs.
- `EMBER_DISABLE_HTTPS_REDIRECT` toggle for the 80 → 443 redirect.
- Forwarding `X-Real-IP` + `X-Forwarded-Proto` (Ember honors these **only** from peers listed in `EMBER_TRUSTED_PROXIES`; the bundled compose sets it to the Caddy bridge range). Without it, Ember treats itself as the edge and ignores both headers.

If you front Ember with Cloudflare, set the [authenticated origin pull](https://developers.cloudflare.com/ssl/origin-configuration/authenticated-origin-pull/) so only Cloudflare can reach your origin.
