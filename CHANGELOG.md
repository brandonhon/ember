# Changelog

All notable user-facing changes to Ember are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and Ember adheres to
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Per-tag [GitHub Releases](https://github.com/brandonhon/ember/releases) hold the
full commit-level list; this file curates the highlights and behavior changes.

From 0.9.6 onward, build-infrastructure dependency bumps (pinned GitHub Actions
and the like) are recorded too, under **Changed** and labelled as such. They
don't reach the released binaries or container image — they're listed so the
provenance of the build is auditable from one file. Releases before 0.9.6 omit
them.

## [Unreleased]

### Changed

- Bumped runtime dependencies: `golang.org/x/crypto` 0.61.0 → 0.62.0 and
  `golang.org/x/net` 0.64.0 → 0.65.0. The web UI moved to Svelte 5.61.1;
  web tooling to jsdom 31.3.0 and svelte-check 4.8.1 (dev-only).
- The `busybox` image used while building the release container (to
  prepare `/data`) moved to its current digest, still a multi-arch index.
- Bumped pinned actions: `github/codeql-action` 4.39.5 → 4.39.7 (all three
  of `init`, `autobuild` and `analyze` together), `actions/setup-node`
  7.1.0 → 7.2.0, `actions/upload-artifact` 7.0.1 → 7.0.2,
  `docker/login-action` 4.7.0 → 4.8.0 and `softprops/action-gh-release`
  3.0.3 → 3.0.6; the website build's image tool `sharp` moved 0.35.5 →
  0.35.6. Build infrastructure only — none of them reaches the released
  binaries or container image.
- A weekly `govulncheck` run on `main` (`.github/workflows/vulncheck.yml`)
  catches new Go advisories between code changes. Build infrastructure only.

## [0.9.11] - 2026-12-18

### Security

- The docs site's build tool moved to Vite 6.4.6 (pinned under VitePress
  1.6.4, which asks for Vite 5) to clear the critical dev-server
  remote-code-execution advisory GHSA-p4f5-76q4-ffq7, which has no fixed
  Vite 5. Only `vitepress dev` exposed to a network was affected. Website
  build only — nothing here reaches the Ember binary or container image,
  which are unchanged from 0.9.10.

## [0.9.10] - 2026-12-18

### Changed

- **A shorter README** (227 → 63 lines): a one-command `docker run` to try
  Ember, the full-stack quick start, a feature summary and links to the
  docs site, which already holds the configuration reference, architecture
  and development notes.
- The web app's JavaScript is 60% smaller (749 KB → 302 KB, 213 KB → 86 KB
  gzipped): the public demo's sample data no longer ships in the regular
  build.
- **New home page for the project website.** ember-rss.com now opens on a
  demo-first landing page: the live demo is the primary call to action,
  followed by a short tour of the reader, AI summaries, rules and themes, a
  reader-vs-self-hoster split and the install commands. It follows the site's
  light/dark toggle and has its own phone layout. The site went live from
  `develop` on 2026-11-23; this release brings `main` in line so a later
  deploy from `main` doesn't roll it back.
- The website now has a sitemap, a `robots.txt`, a canonical URL and its own
  description and link-preview tags on every page, and schema.org structured
  data on the home page. Home-page screenshots are served as WebP
  (the largest drops from 1.4 MB to 127 KB), and the link-preview image was
  redrawn to match the new home page. Website only — nothing here
  reaches the Ember binary or container image.
- **The public live demo is no longer indexed by search engines.** Its build
  now carries `noindex`; the app you self-host is unchanged.
- Bumped runtime dependencies: `modernc.org/sqlite` 1.61.1 → 1.64.0,
  `pressly/goose` 3.29.0 → 3.30.2 (the schema-migration runner),
  `emersion/go-smtp` 0.25.1 → 0.26.0, `mmcdole/gofeed` 1.5.0 → 1.7.0 (the
  feed parser), `golang.org/x/crypto` 0.58.0 → 0.61.0,
  `golang.org/x/mod` 0.42.0 → 0.44.0 and `golang.org/x/net` 0.62.0 → 0.64.0
  (HTTP/2 fixes). The web UI moved to Svelte 5.60.2. Web tooling moved to
  Vite 8.4.4, jsdom 31.2.0, Playwright 1.66.0, Vitest 5.1.2,
  `@sveltejs/vite-plugin-svelte` 7.3.3, svelte-check 4.8.0,
  `@axe-core/playwright` 4.14.1 and `@testing-library/jest-dom` 8.0.0
  (dev-only, not bundled into the Ember binary).
- The `node:26-alpine` and `golang:1.26-alpine` base images moved to their
  current digests, still multi-arch indexes covering amd64 and arm64.
- Bumped pinned actions: `github/codeql-action` 4.39.1 → 4.39.5 (all three of
  `init`, `autobuild` and `analyze` to the same commit), `actions/setup-go`
  7.0.0 → 7.1.0 and `actions/download-artifact` 8.0.1 → 8.0.2; the website
  build's image tool `sharp` moved 0.34.5 → 0.35.5. Build infrastructure
  only — none of them reaches the released binaries or container image.

### Fixed

- Unsubscribing no longer deletes articles you shared with someone. When the
  last subscriber left a feed, its articles were removed, taking the
  recipient's share, star, tags and board pins with them. The feed is now kept
  (and no longer polled) while any of its articles is shared, and removed by
  the daily maintenance job once nothing is shared any more.
- Email-inbox (newsletter) feeds and the TT-RSS import feed are no longer
  polled as if they were RSS, which logged a fetch error on every poll. A
  manual "Refresh feeds now" also no longer restarts polling of the import
  feed.
- The Shared view no longer lists an article twice (or counts it twice) when it
  was shared with you more than once.
- Startup no longer spins forever re-checking articles whose titles are too
  short to fingerprint for duplicate detection (once there were 500 or more of
  them).
- Fever clients' **mark feed as read** and **mark group as read** now work;
  they returned success without changing anything, so the items came back
  unread on the next sync.

- **Tagged articles now survive the 7-day prune and the admin cleanup**, like
  starred, Read Later, board-pinned and shared articles.
- `POST /api/articles/mark-all-read` with a view it doesn't support (such as
  `starred`) now returns `400` instead of marking every article read. The web
  app never sent one.
- Fever **mark feed/group as read** requires the `before` timestamp the Fever
  spec defines; a request without it changes nothing.
- The `initial_backlog_hours` setting is now limited to the 7-day retention
  window; a huge value overflowed and made every new feed's first fetch drop
  all its articles.
- Filtering the list by tag is no longer case-sensitive (`?tag=AI` finds
  `ai`); a tag that is only whitespace is rejected; editing an unknown filter
  with an empty change returns "not found"; search results with equal scores
  keep a stable order across pages.
- Pressing Enter while **Cancel** has focus in a confirmation dialog no longer
  confirms the action, and Enter can't run it a second time while it's still
  working.
- Web app timing fixes: **Mark all read** no longer reloads the view you just
  left; the Starred and Read Later counts no longer jump back to an old value;
  the background check for new articles no longer undoes a star or read change
  you just made; a tag added just before switching articles no longer shows on
  the next one; search-box **Load more** no longer appends results for an
  earlier query.
- If loading a view fails, the list now empties instead of showing the
  previous view's articles under the new heading.
- Keyboard shortcuts no longer act on the article behind an open dialog.
- When sign-in is throttled, the login form now shows the message alone
  instead of prefixing it with `ApiError:`.

### Security

- **Built with Go 1.26.12** (from 1.26.11), which fixes five standard-library
  vulnerabilities reachable from Ember's HTTP handlers: excessive allocations
  in media-type parsing (GO-2026-7037), large `Content-Disposition` headers
  pinned in memory by multipart forms (GO-2026-7039), an HTTP/2 proxy
  connection pooled under the wrong authority (GO-2026-7049), and CPU
  exhaustion in IDNA processing (GO-2026-7051) and `ReverseProxy` trailer
  forwarding (GO-2026-7052).
- Vite moved past the critical dev-server remote-code-execution advisory
  (GHSA-p4f5-76q4-ffq7, fixed in 8.3.7). Only `npm run dev` with the dev
  server exposed to the network was affected; the Ember binary and container
  image never include Vite.
- **The Fever API key now changes whenever your password does.** A password
  change (yours, or an admin reset) used to sign out every session but leave
  the Fever key valid, so anyone who had seen it kept read and mark access to
  the account through `/fever`. The key is now replaced on every password
  change, and **Settings → Mobile clients** has a **Rotate API key** button
  (current password required). After a password change, copy the new key into
  your Fever apps (Reeder, FeedMe, …).
- **Adding a passkey now asks for your current password**, like changing your
  email or password already did. A stolen session could previously enroll an
  attacker's passkey, which outlived a password change. Wrong guesses count
  toward the same per-username lockout as the login form.
- **One user can no longer exhaust server memory through filter previews.**
  Every distinct regular expression checked by the filter preview or import
  was cached for the life of the process; validation no longer caches, and the
  cache used while filtering incoming articles is now bounded.
- **Signing out now clears the previous user's data from the browser tab**:
  the open view (including a search query), article list, selected article,
  feeds and counts, plus the service worker's cached API responses. Before, a
  second person signing in on the same tab briefly saw the first user's view
  and could re-run their search.

- **Login can no longer be forged from another website.** The JSON API now
  requires `Content-Type: application/json` and answers anything else with
  `415`. Before, a cross-site HTML form could submit a JSON-shaped body to the
  login endpoint and sign a visitor into an attacker's account. Scripts that
  call the API with `curl -d` must add `-H 'Content-Type: application/json'`.
- Marking an article read "with its duplicates" now ignores article ids you
  can't see. Sending another user's article id could reveal whether one of
  your own articles had the same title or link.
- Editing a feed's URL now checks that the subscription is yours before
  fetching anything. Another user's id used to trigger an outbound fetch and
  leave behind a stray feed that was polled forever.
- Push notifications now stop after 10 redirects and time out after 30
  seconds; a self-redirecting endpoint kept the server fetching indefinitely.
- The outbound-request guard now also blocks multicast, reserved (`240.0.0.0/4`,
  `198.18.0.0/15`) and IPv6 translation/tunnel ranges (`64:ff9b:1::/48`,
  SIIT, Teredo, `ff00::/8`).
- A feed's or OPML file's site link is dropped unless it is `http(s)`, so a
  `javascript:` link can't reach Fever clients or an OPML export.
- Digest email delivery now times out (30 s to connect, 2 min per message)
  instead of hanging on a relay that stops responding.

## [0.9.9] - 2026-11-16

### Changed

- Bumped runtime dependencies: `modernc.org/sqlite` 1.60.1 → 1.61.1,
  `anthropic-sdk-go` 1.82.0 → 1.84.0, `emersion/go-smtp` 0.25.0 → 0.25.1 and
  `fxamacker/cbor` 2.9.6 → 2.10.0. Web tooling moved to Vite 8.3.6, Vitest
  5.1.0, Svelte 5.57.3, svelte-check 4.7.8, jsdom 31.0.0 and Playwright
  1.65.0 (dev-only, not bundled into the Ember binary).
- **Go toolchain 1.26.10 → 1.26.11** (`go.mod` and the `golang:1.26-alpine`
  builder digest together) — see Security below. The `node:26-alpine` and
  `busybox` base images moved to their current digests.
- Bumped pinned actions: `github/codeql-action` 4.38.2 → 4.39.1 (all three of
  `init`, `autobuild` and `analyze` to the same commit), `actions/setup-node`
  7.0.0 → 7.1.0 and `docker/login-action` 4.6.0 → 4.7.0. Build
  infrastructure only — none of them reaches the released binaries or
  container image.
- **Share → Copy link copies straight away.** Choosing the *Copy link* tab
  now puts the article link on the clipboard in the same click; the second
  *Copy link* button is gone. The link is still shown, so it can be copied
  by hand if the browser blocks clipboard access.
- The bundled `deploy/docker-compose.yml` now runs **Caddy 2.11.9** (from
  2.11.7), pinned by digest like before. Only affects you if you deploy with
  that compose file; pull and recreate the `caddy` service to pick it up.

### Fixed

- **Feeds now really poll adaptively.** The per-feed check interval was
  computed every fetch but never saved, so every feed was checked about every
  45 minutes regardless of activity. Busy feeds now settle near the configured
  floor and quiet ones back off toward 6 hours, as documented. Errors still
  back off separately and don't disturb the learned interval.
- **A new feed whose first fetch fails no longer dumps its whole history.**
  The first-ingest backlog limit used to switch off after any fetch attempt,
  successful or not.
- **Old items still listed in a feed are no longer re-added every day.** An
  entry older than the 7-day retention window was pruned, then re-ingested as
  new on the next poll (re-summarized, filters re-run, read state lost).
  Entries past retention are now skipped at ingest.
- **TT-RSS migration imports every subscription.** With many feeds, a few at
  each page boundary were skipped.
- **Adding a feed URL served as `application/xml` or `text/xml` subscribes to
  that feed**, instead of falling back to a different feed found at the site
  root.
- **Article titles keep literal angle brackets** such as `Vec<T>` or
  `<bool>` instead of losing them as if they were HTML.
- **OPML export/import round-trips empty folders and renamed feeds.**
- Two tracking parameters (`trkCampaign`, `hsCtaTracking`) are now stripped
  for duplicate detection; a case mismatch meant they never were.
- **Mark all read only marks what the list shows.** It no longer marks
  articles from muted feeds or articles still hidden while their summary is
  being written, which the user would otherwise never have seen unread.
- **Articles shared with you from feeds you don't follow** can now be
  opened, starred and marked read; those actions used to report success and
  do nothing.
- Tag views no longer hide a tagged article behind an untagged duplicate, and
  muting a feed no longer removes its articles from your boards.
- **Admin database cleanup rejects an `older_days` value above 3650.** A very
  large value overflowed and deleted every unprotected article, including
  ones fetched minutes earlier. The store also refuses a non-positive age now.
- Editing a feed with an invalid folder no longer changes its URL before
  failing, and an admin settings save that fails validation no longer saves
  the fields listed before the bad one.
- Editing a nonexistent feed or folder with an empty change returns 404
  instead of 200.
- An admin changing their own password from the Users screen stays signed in
  (other sessions are still revoked).
- **Digests scheduled late in the day are no longer skipped**, nor are days
  missed across a restart. Articles that were still being summarized at send
  time, or that had old publish dates, are no longer dropped from every
  digest: each digest now covers articles fetched up to an hour before it is
  sent, so the newest hour rolls into the next one.
- **A digest that fails to send is retried instead of skipped.** A failed
  send (SMTP down, bad credentials) used to be recorded as sent, so its
  articles never reached any digest. It is now retried every 30 minutes until
  it goes through, and that digest covers everything since the last one that
  was delivered.
- Daily and weekly maintenance jobs (backup, prune, export) no longer drift an
  hour later on every run.
- **Email-inbox addresses are case-insensitive**, so newsletters sent to a
  lower-cased address are delivered instead of bounced.
- In the reader: a background refresh during *Load more* or a view switch no
  longer drops a page or shows another feed's articles; a slow response for a
  view you already left no longer replaces the current one; feed unread badges
  no longer drift low after reading older or already-read articles; a failed
  mark-as-read is undone instead of showing the article as read; and the
  search dropdown, article tags and filter preview no longer show stale
  results.

### Security

- **A summary containing certain non-ASCII letters could crash the server.**
  Label parsing assumed upper-casing never changes a string's byte length;
  some characters (e.g. `ȿ`) do, and the resulting panic in the summary worker
  took the process down, repeatedly, since the article was re-queued on
  restart.
- **Concurrent login attempts could bypass the per-account throttle.** Parallel
  attempts sent once a backoff expired were each given a password check; they
  are now serialized per account, so the throttle holds.
- **The outbound URL guard's blocked-port list could be bypassed with leading
  zeros** (`:025`). Ports are now compared numerically, and also checked at
  dial time.
- **A trusted proxy written as an IPv4-mapped IPv6 address** (`::ffff:10.0.0.5`)
  trusted the wrong range (`::/32`, including `::1`) to set client-IP headers.
- Starring or saving an article you can't access now returns 404. Before, it
  returned 200 and could clear another user's deferred-summary marker and
  queue summary work.
- **Go 1.26.11** fixes GO-2026-6859 (CVE-2026-97054), a race in
  `http.MaxBytesReader` header handling that can crash an HTTP/1 server.
  Ember's server reaches the affected code, so the fix ships in the binary
  and the container image.
- **`golang.org/x/net` 0.61.0 → 0.62.0** fixes GO-2026-6866 (CVE-2026-97045,
  raw-text namespace handling when rendering HTML) and GO-2026-6860
  (CVE-2026-78661, quadratic time when parsing HTML with many adjacent text
  nodes). Ember parses and re-renders feed HTML with this package, so both
  reach the binary and the container image.

## [0.9.8] - 2026-10-27

### Added

- **Filters accept a comma-separated list of values.** A rule using
  *contains*, *equals* or *starts with* can now list several keywords —
  `crypto, nft, web3` — and matches when any one of them does, so muting a
  topic no longer takes a rule per word. Each listed term is trimmed. A value
  without a comma is still used exactly as typed (spaces included), so
  existing rules behave as before unless their value already contained a
  comma. Regex rules are unchanged: a comma there is part of the pattern, and
  `|` already means "any of". Preview counts use the same matching.

### Changed

- The documentation site is rebuilt after every full release, so the live
  demo's **About** version now matches the release just published. Build
  infrastructure only. The rebuild was meant to run on the *release published*
  event, but a release published by the release workflow itself never triggers
  it — GitHub doesn't start workflows for events caused by the workflow token —
  so the site was only ever rebuilt by the merge to `main`, which happens
  before the tag exists; the demo kept reporting the previous version until
  someone redeployed by hand (0.9.7 shipped showing 0.9.6). The release
  workflow now asks for the rebuild explicitly once the release is public.
- **The container's SPA build stage moved from Node 20 to Node 26**
  (`node:26-alpine`, Node 20 having reached end of life in April 2026), and
  the distroless runtime base moved to its current digest. Nothing in the
  published image's contents or behaviour changes; the multi-arch build was
  verified against the new digests.
- **Go toolchain 1.26.7 → 1.26.10** (`go.mod` and the `golang:1.26-alpine`
  builder digest together, so the release tarballs and the container are still
  compiled by the same toolchain). Bug-fix and security patches — see
  Security below for the HTTP/2 fix. Dependabot is now told not to propose a
  new Go minor for the image on its own (it offered `golang:1.27`): that is a
  deliberate bump of `go.mod` and the image together, so one release can't
  ship two toolchains. The `busybox` base digest moved to its current build.
- Bumped runtime dependencies: `modernc.org/sqlite` 1.58.0 → 1.60.1,
  `go-webauthn/webauthn` 0.18.1 → 0.18.2 (stricter attestation and session
  challenge validation), `mmcdole/gofeed` 1.4.2 → 1.5.0 (author parsing fixes,
  response size limit enforced through the end of the body, no panic on null
  JSON Feed items), `anthropic-sdk-go` 1.72.0 → 1.82.0,
  `fxamacker/cbor` 2.9.3 → 2.9.6, `go-chi/chi` 5.3.2 → 5.5.0,
  `pressly/goose` 3.28.0 → 3.29.0, and `golang.org/x/crypto` 0.57.0 → 0.58.0,
  `x/mod` 0.41.0 → 0.42.0, `x/net` 0.59.0 → 0.61.0. Web tooling moved to Vite 8.3.4, Vitest
  5.0.5, Svelte 5.57.2, svelte-check 4.7.7, jsdom 30.1.3 and Playwright
  1.64.1 (dev-only, not bundled into the Ember binary).
- Bumped pinned actions: `github/codeql-action` 4.37.9 → 4.38.2 (all three of
  `init`, `autobuild` and `analyze` to the same commit, as they must be),
  `docker/build-push-action` 7.3.0 → 7.4.0, `docker/setup-buildx-action`
  4.3.0 → 4.4.1 and `dorny/paths-filter` 4.0.2 → 4.0.3. Build infrastructure
  only — none of them reaches the released binaries or container image.
- The bundled `deploy/docker-compose.yml` now runs **Caddy 2.11.7** (from
  2.11.4), pinned by digest like before. Only affects you if you deploy with
  that compose file; pull and recreate the `caddy` service to pick it up.

### Fixed

- **A backed-up summary queue no longer summarizes the same article several
  times** (#260). The backfill re-queues every still-pending article on each
  tick, so with slow inference one article could sit in the queue many times
  over, and each copy made a full LLM call and overwrote the summary just
  saved. The worker now skips an article that already has a summary, so a
  stale duplicate costs a database lookup instead of a model call, and
  `summaries_total` no longer counts them.
- **Article cards announce just their headline to assistive technology.** The
  button that opens an article was labelled "Open article: <title>" while
  also wrapping the source, time, tags, thumbnail and excerpt, so the name a
  voice-control user would speak didn't match the text on screen (WCAG
  2.5.3). The button now wraps only the title and takes its name from it;
  clicking anywhere on the card still opens the article, and keyboard focus
  still outlines the whole card. This let the accessibility test tooling move
  to axe-core 4.14, which enforces that rule.

### Security

- **Go 1.26.10 and `golang.org/x/net` 0.61.0** fix GO-2026-6617
  (CVE-2026-97032), an HPACK encoder race that can crash an HTTP/2 server.
  Ember's server and its outbound HTTP clients both reach the affected code,
  so this one does ship in the binary and the container image.
- Vite 8.3.0 → 8.3.4 (GHSA-rq7h-c2jc-7f22, GHSA-vfpm-58rq-9qcg,
  GHSA-r825-w8mm-5pxw, GHSA-587h-7wmj-h5pm, GHSA-698v-4r3x-3vcv — dev-server
  file exposure and `launch-editor` command handling), `@vitest/mocker`
  5.0.1 → 5.0.5 (GHSA-qxg6-89mg-rqv8, GHSA-xp26-3454-mjgp) and `devalue`
  5.8.1 → 5.9.4 (GHSA-j22f-vq7h-c4qm, GHSA-r9w8-h9r3-54w4, GHSA-4q55-j62x-fr9h,
  GHSA-hx4r-w6wj-j8fg, GHSA-wf3x-273g-mvxv) in the web build and test
  toolchain. Dev-only: none of them is shipped in the Ember binary or the web
  bundle.
- `undici` 8.9.0 → 8.12.2 in the web test toolchain (pulled in by jsdom),
  fixing six advisories (GHSA-w293-vg96-wgc3, GHSA-2jfj-6hjv-fm6j,
  GHSA-pmjh-fq2x-6v4x, GHSA-8436-99hf-9mmv, GHSA-r53p-7pc4-xj5r,
  GHSA-2gqq-gqf2-x968). Dev-only: undici is used by the test runner and never
  ships in the Ember binary or the web bundle.
- `source-map-js` 1.2.1 → 1.2.2 (GHSA-68fv-2mgg-jv7q, denial of service via
  crafted source maps) in the web and documentation build toolchains, and
  Vue 3.5.34 → 3.5.43 in the documentation site's toolchain. Build-time only;
  neither is shipped in the Ember binary.

## [0.9.7] - 2026-09-15

### Added

- **Summarize only the articles you mean to read.** Per-feed *Don't summarize*
  solved the all-or-nothing feed, but most feeds are mixed: you skim most of
  the articles and read the rest, and which is which is only clear after
  seeing the title. **Settings → Language model → Summaries → When I mark it**
  switches the server to on-demand: articles arrive readable straight away and
  get summarized when you star one, save it for later, or pin it to a board —
  the same signals that already keep an article past the retention window.
  Individual feeds can override the default in their **⋯** menu, and a board
  used for filing rather than reading can opt out of triggering summaries. On
  local inference that stops minutes of CPU going to articles nobody opens; on
  a metered or free-tier API it stops the spend and the quota going the same
  way; and either way the queue stays short enough that a summary you asked
  for is ready when you want it.

- **Summaries can be generated by any OpenAI-compatible endpoint, or by Claude,
  not just Ollama.** The summarizer only spoke Ollama's native `/api/generate`
  and never sent an `Authorization` header, which ruled out every hosted backend
  and left a translating proxy as the only workaround. **Settings → Language
  model → Backend** now offers Ollama (unchanged, still the default),
  **OpenAI-compatible** — a base URL plus an optional bearer token, which covers
  OpenAI, OpenRouter, Groq, Mistral, Gemini's compatibility endpoint, vLLM,
  llama.cpp and LiteLLM — and **Claude**. The choice is persisted and takes
  effect on the next article without a restart, and the API key is stored
  write-only (never sent back to the browser). Model pull and delete stay
  Ollama-only; they have no equivalent on a hosted backend. Article text is sent
  to the provider when you pick one of the hosted backends, so the local-only
  guarantee applies to the Ollama backend only.

- The **Add feed** form now has a **Folder** picker, so a new feed can be filed
  as it's added instead of being dragged into place afterwards. It defaults to
  the folder you're currently viewing (and to "No folder" from any other view);
  when a site publishes several feeds, every feed picked lands in the chosen
  folder.
- **The push deliverability warning named an environment variable that doesn't
  exist.** On startup without a contact address Ember logged "set
  `EMBER_ADMIN_EMAIL`" — nothing has ever read that name, so following the
  advice changed nothing and the warning kept appearing. The address comes from
  `EMBER_SMTP_FROM` (or Settings → Email), which is what it now says.
- **Turn push notifications off from the device that has them on.** Settings →
  Notifications offered no way back: the button always said *Enable*, and
  revoking a device from the list below removed the server's record while
  leaving the browser itself subscribed. The row now reflects the device you're
  on and switches to **Turn off**, which unsubscribes this browser and removes
  its entry in one step. Revoking your current device from the list does the
  same thing.
- **Move to folder…** in a feed's **⋯** menu files it without dragging: pick
  from the list of folders, or **No folder** to take it out of one. The folder
  it's in now is ticked. Dragging still works and is often quicker with a mouse,
  but it needs a pointer — HTML5 drag-and-drop receives no events from touch —
  so this is the way to reorganise feeds on a phone or tablet.
- **The 90-second summarization timeout is now a setting.** It was hardcoded,
  which is below what a slow backend legitimately needs — CPU-only inference
  costs minutes on a long article, and hosted free tiers routinely take more
  than a minute. **Settings → Language model → Article visibility** now has a
  *Give up on a summary after* field (10–900 s, default 90), also settable at
  install with `EMBER_SUMMARY_TIMEOUT_SECONDS`.
- **Summaries can be switched off from Settings, and the switch sticks.** There
  was no server-side toggle at all: the only durable way to stop summarization
  was `EMBER_DISABLE_SUMMARIES=1` at install, and the *AI summary card* switch
  in Reading — the obvious candidate — is a per-user display preference that
  never stopped the model. **Settings → Language model → Summaries** now has a
  real on/off that persists across restarts. Turning it off also **drains** the
  queue: every article that was waiting is marked finished-without-a-summary and
  appears in your lists straight away, instead of sitting invisible behind the
  summary gate with nothing left to process it. Turning it back on re-queues
  exactly those articles.
- **Drain queue / Requeue drained articles**, in the same place, for recovering
  from a backlog without touching the database. Previously a stuck "Summarizing
  314 articles…" needed hand-written SQL, and the intuitive fix (blanking
  `summary`) did nothing, because the state lives in `summary_model`. That
  column's states are now documented in **docs/summarization.md**.

### Security

- `POST /api/feeds` now verifies that a supplied `category_id` names a folder
  belonging to the caller. It previously accepted any category id, so a
  subscription could be filed under another user's folder. The folder list and
  article views are filtered per user, so no other user's content was exposed;
  the affected subscription simply became invisible in its owner's sidebar.
- **Changing your password or email now counts against the login throttle.**
  Both forms ask for the current password, but a wrong answer there was neither
  rate-limited nor counted toward the per-account backoff that protects the
  login form — so anyone holding a stolen session cookie could guess the
  account password as fast as the server would hash, and a correct guess let
  them change it and lock the real owner out. The two endpoints now share the
  login backoff (five free misses, then a doubling wait up to a minute,
  returned as `429` with `Retry-After`) and the per-IP login limiter, and a
  miss on one counts on all three. Nothing changes for a correct password.
- **The login backoff's first tier could be skipped.** Failure times are
  stored in whole seconds, and the throttle measured the wait from that
  rounded-down value, so a failure at the end of a second looked older than
  it was. The first tier is only one second, so in the worst case it vanished
  entirely: a sixth attempt 100 ms after the fifth failure went through
  unthrottled. The wait is now measured from the end of the stored second,
  which can only ever hold an attempt slightly longer, never release it early;
  `Retry-After` is derived from the same figure so it still matches what is
  enforced.

### Fixed

- **Settings you put in `.env` were ignored by the Docker stack.** The bundled
  `deploy/docker-compose.yml` listed the environment it handed to the
  container explicitly, and a `.env` file only feeds Compose's variable
  substitution — so anything the compose file didn't name never reached
  Ember. Following the docs and setting `EMBER_EMAIL_DOMAIN`,
  `EMBER_PUBLIC_URL` or `EMBER_SUMMARY_BACKEND` in `.env` changed nothing,
  with no error to explain why, and the newsletter inbox and passkeys — which
  have no admin-UI equivalent — were unreachable from the stack entirely.
  Every operator-facing variable is now passed through, and
  `deploy/.env.example` documents the ones it had grown out of date on
  (`EMBER_OLLAMA_MODEL`, `EMBER_TRUSTED_PROXIES`, `EMBER_VERSION`) along with
  the rest. An unset variable still arrives as "not set", so an existing
  `.env` behaves exactly as it did. The documentation of the hosted
  summarization backends was corrected while going through them: the
  OpenAI-compatible backend needs a model id as well as a base URL, and
  without one it isn't usable — which shows up as summaries quietly staying
  off, not as an error at boot.
- **A timed-out summary could be generated twice.** The 90-second summarization
  timeout (now a setting, see Added) used to live on the HTTP client rather
  than on the request itself, so hitting it left the request looking
  retryable and the backend regenerated the same article before Ember gave
  up. It's now enforced as a single deadline that covers that retry too, so
  a timed-out article is generated once, not twice.
- **The sidebar no longer claims to be "Summarizing N articles…" on a server
  that isn't summarizing anything.** With summaries off (`EMBER_DISABLE_SUMMARIES`
  or the Settings switch) the footer could sit at a fixed count forever — a
  shutdown landing mid-poll left articles marked as awaiting a summary that no
  worker would ever write, and nothing healed them on restart — and the
  15-second refresh kept re-requesting that unchanging number every tick.
  Startup now marks those stranded articles as not needing a summary, and the
  footer and its refresh are both gated on summaries actually being enabled.
- **Drag-and-drop no longer silently refuses the drop in Firefox.** The folder
  would highlight as you dragged over it, then the feed sprang back and nothing
  moved. The sidebar was reading the details of the drag from a variable the
  browser is free to clear before it delivers the drop; when that happened the
  drop was declined outright, which is what produced the spring-back. The drag's
  own payload is now read from the drag event itself, so the order the browser
  chooses to fire things in no longer matters. Affects folder reordering and
  moving feeds equally.
- **Dropping a feed anywhere inside a folder now files it there.** Only the
  folder's title row and its individual feed rows accepted a drop, so releasing
  a feed over the folder's open space — the gap beside or below the feeds, which
  is where "drop it in the folder" naturally lands — did nothing and the feed
  sprang back. The whole folder is now a target, and its title row highlights to
  show which folder will take it.
- **Reordering folders works the same way.** A folder only swapped places when
  it was released precisely on another folder's title row; released over that
  folder's contents or open space it did nothing. Dropping a folder anywhere on
  another folder now moves it to that folder's position.
- **A feed can be dragged back out of a folder.** The Uncategorized section only
  existed once something was already in it, so with every feed filed there was
  nothing to drop onto. It now appears for the duration of a feed drag.
- Dragging a feed onto a feed row in another folder now actually moves it. The
  subscription's folder was saved on the server, but the sidebar kept showing
  the feed under its old folder — and its position within the new folder was
  never saved — until the page was reloaded.
- Dropping a feed onto **Uncategorized** no longer fails with a server error;
  the sidebar now clears the folder instead of sending an invalid folder id.
- `category_id: 0` on the feed endpoints now returns 400 with an explanatory
  message instead of a 500. Zero is not a folder id — removing a feed's folder
  is `clear_category: true`.

### Changed

- Publishing a prerelease no longer rebuilds the documentation site. This is
  build infrastructure only: it changes when the site deploys, not anything in
  the released binaries or container image. GitHub's `release: published` event
  fires for prereleases as well as full releases, so tagging an `-rc` would have
  rebuilt the public site from the release candidate's tree — putting
  documentation for unreleased behaviour in front of readers running the last
  stable version. The site now tracks the latest full release. Pushes to `main`,
  full releases and manual workflow dispatches deploy exactly as before.
- Release binaries and checksums are now attached to a draft release, which
  is then published, instead of being uploaded to an already-published one.
  Build infrastructure only. Releases in this repository are immutable — their
  assets seal at publish time — and prereleases seal on the same event, so
  `v0.9.7-rc.1`, the first prerelease ever cut, was published with no binaries
  attached (`Cannot upload asset … to an immutable release`). Full releases
  had always uploaded in time, but they now take the same path so every
  release candidate rehearses exactly what the release that follows it does.
- Bumped the pinned `actions/checkout` from 6.0.2 to 7.0.1 across all five
  workflows. This is build infrastructure only: it changes how CI checks the
  repository out, not anything in the released binaries or container image.
  Version 7 stops fork pull-request code being checked out under
  `pull_request_target` / `workflow_run`; Ember uses neither trigger, so the
  behaviour of every workflow is unchanged.
- Bumped three more pinned actions: `github/codeql-action` 4.37.3 → 4.37.9,
  `docker/setup-buildx-action` 4.2.0 → 4.3.0, and `softprops/action-gh-release`
  3.0.2 → 3.0.3. Build infrastructure only — none of it reaches the released
  binaries or container image. The CodeQL bump carries scanner bundle 2.26.2 →
  2.26.4 plus a fix for `init` aborting rather than retrying when the bundle
  download stalls mid-stream; the other two are maintenance releases. All three
  CodeQL sub-actions (`init`, `autobuild`, `analyze`) move to the same commit,
  which is what keeps a scan internally consistent.
- **The bundled Caddy proxy is now pinned by digest** (`2.11.4-alpine`) instead
  of following the `caddy:2-alpine` tag. Which Caddy you run was previously
  decided by when your host last pulled, so two deployments on the same version
  of Ember could differ; it is now fixed by the compose file. Proxy updates
  therefore arrive with Ember releases rather than on their own — Dependabot
  tracks new Caddy builds and moves the pin, and `docs/caddy-hardening.md`
  explains how to check and apply one yourself if you've vendored the file.
  Ember itself is unaffected, and deployments that don't use the bundled
  `deploy/docker-compose.yml` are too.
- Bumped `modernc.org/sqlite` 1.55.0 → 1.58.0 (and its transitive
  `modernc.org/libc` 1.74.3 → 1.75.6, `modernc.org/memory` 1.11.0 → 1.12.1 and
  `github.com/mattn/go-isatty` 0.0.23 → 0.0.24). This is the pure-Go SQLite
  driver Ember stores everything in; the full suite passes against it locally
  and in CI.
- Bumped the remaining runtime dependencies: `go-webauthn/webauthn` 0.17.4 →
  0.18.0, `pressly/goose/v3` 3.27.3 → 3.28.0, `golang.org/x/crypto` 0.54.0 →
  0.56.0, and `anthropics/anthropic-sdk-go` 1.66.0 → 1.71.0 — the passkey
  library, the migration runner, the crypto behind session and password
  handling, and the Claude summarization backend. The passkey bump is the
  substantial one; see the entry below.
- **Two kinds of feed that silently failed to parse now work.** The feed parser
  (`mmcdole/gofeed`) went 1.4.0 → 1.4.2. A JSON feed larger than the 4 KB window
  Ember reads to work out what format it is wasn't recognised as JSON at all, so
  parsing it failed; it's now detected and read in full. An RSS document that
  declares an unknown default namespace on its `<rss>` root — which some
  generators emit — was parsed as something other than RSS, and now parses
  natively while recognised extension namespaces keep their meaning. Atom `self`
  and WebSub hub links embedded in an RSS feed also survive parsing now, even
  when the feed uses a local default namespace or an unexpected prefix. Nothing
  needs re-subscribing; the next poll reads an affected feed correctly.
- Bumped the rest of the runtime libraries: `go-chi/chi/v5` 5.3.1 → 5.3.2 (the
  HTTP router), `emersion/go-smtp` 0.24.0 → 0.25.0 (the email-inbox listener),
  `fxamacker/cbor/v2` 2.9.2 → 2.9.3 (CBOR decoding in the passkey attestation
  path), `golang.org/x/net` 0.57.0 → 0.58.0, `golang.org/x/mod` 0.38.0 → 0.40.0
  (the semver comparison behind the update check), and the transitive
  `golang.org/x/text` 0.40.0 → 0.41.0. Maintenance releases with no behaviour
  change Ember relies on.
- Bumped `go-webauthn/webauthn` 0.18.0 → 0.18.1, `anthropics/anthropic-sdk-go`
  1.71.0 → 1.72.0, `golang.org/x/crypto` 0.56.0 → 0.57.0, `golang.org/x/net`
  0.58.0 → 0.59.0 and `golang.org/x/mod` 0.40.0 → 0.41.0 (with the transitive
  `x/sys`, `x/sync` and `x/text`). Patch and minor maintenance releases of the
  passkey library, the Claude backend, and the crypto, HTTP and semver libraries
  underneath sessions, feed fetching and the update check; no behaviour change
  Ember relies on, and the full suite passes against them.
- **The released binaries and container image are built with Go 1.26.7**, up
  from the 1.26.5 that built 0.9.6. Ember's own code is unchanged; what moves is
  the standard library compiled into it. Go 1.26.6 closed six advisories that
  `govulncheck` reports as reachable from Ember's code — two in `net/http`, and
  one each in `crypto/tls`, `net/url`, `encoding/xml` and `encoding/asn1` —
  which between them cover TLS handshakes, request handling, URL parsing, and
  the XML decoding every feed poll goes through. There's nothing to do beyond
  taking the release; if you build Ember yourself, use 1.26.7 or newer.
- **Ember now says so at startup when passkeys can't work on your URL.** The
  relying-party identifier passkeys are bound to is the hostname of
  `EMBER_PUBLIC_URL`, and WebAuthn requires that to be a real domain name. A
  bare IP address (`https://192.168.1.50:8080`), a single-label host
  (`https://ember:8080`, the usual Docker service name), or a fully-qualified
  name written with a trailing dot was accepted at startup and then rejected by
  the browser when someone actually tried to register a passkey — so the
  feature looked available and simply never worked. Ember now logs
  `webauthn disabled` with the reason on startup instead, and the passkey
  endpoints return 503 rather than pretending. Nothing else changes: the rest
  of Ember starts and runs exactly as before, passwords are unaffected, and any
  deployment already reachable at a domain name — or at `localhost`, which
  stays valid — sees no difference. If you were in that position, the fix is to
  put a hostname in `EMBER_PUBLIC_URL`; the passkeys themselves were never
  registered, so there is nothing to migrate.
- Bumped SPA build/dev tooling: Vite 8.2.0 → 8.2.1,
  `@sveltejs/vite-plugin-svelte` 7.2.0 → 7.3.0, svelte-check 4.7.4 → 4.7.5,
  `@types/node` 26.1.2 → 26.5.1, and Playwright 1.62.1 → 1.63.0. Dev-only — none
  of it is bundled into the Ember binary, and TypeScript stays held at 6.x for
  the reason given under 0.9.6.
- Bumped Vite 8.2.2 → 8.3.0 (and its bundler `rolldown` 1.2.5 → 1.2.8). Dev-only
  build tooling, not shipped in the binary.
- Bumped Vitest 4.1.11 → 5.0.1, the unit-test runner for the SPA. A major
  release taken on its own rather than inside a grouped bump so any fallout
  would be attributable; in the event none was needed — the 63-test suite passes
  unchanged and no configuration moved. Dev-only, not shipped in the binary.
- Bumped Svelte 5.56.10 → 5.57.0. Unlike the tooling above this one does reach
  the released binary — the framework runtime is compiled into the bundled SPA —
  so it is listed separately. A minor release within the 5.x line with no
  behaviour change Ember relies on; the unit and browser suites pass against it.
- **The container build's base images are pinned by digest too** — `node` and
  `golang` for the build stages, `busybox` and `distroless` for the runtime.
  Rebuilding an old commit now reproduces the image it originally produced, and
  the Go toolchain a given release was compiled with is readable from the repo
  instead of being whatever the build host had pulled that day. Dependabot
  proposes the bumps as a single grouped PR, and a `check-pins` gate — local via
  `make security`, and the `Image pins` CI job — fails if a pin is ever dropped. Nothing about the published image's contents or
  behaviour changes.

## [0.9.6] - 2026-08-04

### Security

- **Feed error messages no longer expose server network details.** When a feed
  fails to fetch, the reason shown in the sidebar tooltip is read by every
  subscriber of that feed. It was the raw Go error, which embeds whatever the
  connection resolved to — e.g. `dial tcp 10.0.0.5:443: connect: connection
  refused`, handing any user a piece of your internal network map. Subscribers
  now see a plain summary ("could not connect to the server", "the server
  responded 404", "the server's TLS certificate could not be verified"), while
  the complete error is still written to the server log for operators. The
  mapping is fail-closed: an unrecognised error reports a generic message
  rather than falling back to the raw text.
- Bumped `golang.org/x/text` to 0.40.0, picking up the fix for `GO-2026-5970`
  (an infinite loop on invalid input). Ember reached the affected code when
  draining an Ollama model-pull response.
- **Repeated failed logins are now throttled per account, not just per IP.**
  Ember already rate-limited the login endpoint per source address, which does
  nothing against a credential-stuffing run spread across many addresses. Each
  username now also gets an escalating backoff: the first five consecutive
  failures are free, after which every further attempt has to wait — 1s, 2s,
  4s, doubling up to a one-minute ceiling — returned as `429` with a
  `Retry-After` header. A successful sign-in clears it immediately. This is
  deliberately a delay and not a lockout: a hard lock would let anyone who
  knows your username keep you out of your own reader. Failed attempts past the
  free allowance are now logged with the username and client IP so an attack in
  progress is visible.
- **A passkey whose signature counter stops advancing is now rejected.** That
  is the WebAuthn spec's signal of a cloned authenticator or a replayed
  assertion; Ember previously recorded it and signed the user in anyway.
  Authenticators that don't implement a counter at all (most phones and
  laptops) are unaffected, as the spec requires.
- **Hardened the login endpoint against memory exhaustion.** Every attempt runs
  a 64 MiB argon2id derivation — including attempts for usernames that don't
  exist — and nothing bounded how many could run at once, so enough concurrent
  attempts could push the process into an out-of-memory kill. Derivations are
  now capped at four in flight; the rest queue.
- The login rate-limiter's internal table is now bounded, so traffic spread
  across a large address range can't grow it without limit.
- **Closed two SSRF bypasses in the private-address block.** `http://[::]/` and
  IPv4-compatible addresses like `http://[::127.0.0.1]/` slipped past the guard
  that stops Ember fetching internal hosts, because Go only normalizes the
  IPv4-*mapped* form (`::ffff:a.b.c.d`) when comparing against IPv4 ranges — so
  the loopback check never matched, while the connection itself reached
  localhost. The whole `::/96` range is now blocked (nothing routable lives
  there). Affected every outbound fetch: adding a feed, discovery, the poller,
  and the image proxy.
- **Web Push notifications had a data race that could corrupt payloads.** A
  single encoded notification was shared across the goroutines fanning out to
  each of your devices, and the push library writes into the spare capacity of
  the buffer it's handed — so concurrent sends could scribble over each other.
  Each send now gets its own copy.
- **Directory listings are no longer served for static asset paths.** Requesting
  `/assets/` returned an index of every built file, and because that path also
  carries a year-long `immutable` cache header, the listing was cached as if it
  were a content-hashed asset. Directory requests now return 404; single-page-app
  routes are unaffected.
- **Digest emails now use an unpredictable MIME boundary.** The boundary was
  guessable, and article titles are written into the plain-text part unescaped,
  so a crafted title could close the part early and forge additional MIME
  sections in the message. Boundary generation now fails the send outright
  rather than falling back to a fixed value.

### Changed

- **The interface stays responsive while feeds are being fetched.** Ember opens
  a single SQLite connection because the database allows only one writer, which
  meant every *read* — the article list, sidebar counts, search — had to queue
  behind whatever the background poller happened to be writing. Reads now go
  through a second, read-only connection pool that runs alongside the writer, so
  a refresh in progress no longer stalls the UI. Worst-case read latency during
  a feed fetch drops from ~166ms to ~23ms, roughly 1.45x faster on a typical
  sidebar load. Note for operators: this raises Ember's SQLite page-cache
  budget from 64 MiB to about 128 MiB (the read pool is deliberately capped at
  four connections of 16 MiB rather than inheriting the writer's 64 MiB each).
  If the read pool can't be opened for any reason, Ember logs a warning and
  serves reads from the write connection exactly as before.
- Bumped Go runtime dependencies: `github.com/mmcdole/gofeed` 1.3.0 → 1.4.0
  (which moves to `goxpp/v2` and drops five transitive dependencies),
  `github.com/pressly/goose/v3` 3.27.2 → 3.27.3, `golang.org/x/crypto`
  0.53.0 → 0.54.0, `golang.org/x/net` 0.56.0 → 0.57.0, and
  `modernc.org/sqlite` 1.53.0 → 1.55.0.
- Bumped SPA build/dev tooling: Svelte 5.56.4 → 5.56.8, Vite 8.1.3 → 8.2.0,
  `@sveltejs/vite-plugin-svelte` 7.1.4 → 7.2.0, svelte-check 4.7.1 → 4.7.4,
  `@testing-library/jest-dom` 6 → 7, `@types/node` 26.1.0 → 26.1.2, jsdom
  29 → 30.0.1, and `@playwright/test` 1.61.1 → 1.62.1. These are dev-only and are
  not bundled into the Ember binary. TypeScript is deliberately held at 6.x:
  svelte-check 4.7.4 supports TypeScript 7 only with both TypeScript 6 and 7
  installed side by side and an extra `--tsgo` flag, which is a build-tooling
  migration rather than a version bump.

### Fixed

- **Scheduled OPML exports written before noon UTC are no longer lost.** The
  export filename was built from a Go time layout that had `.opml` folded into
  it, and Go reads the `pm` in that extension as the AM/PM marker — so every
  export produced between 00:00 and 11:59 UTC was written as `.oaml` instead.
  Those files landed on disk but never matched the `.opml` filter behind the
  admin export list, leaving them invisible in **Settings → Database** and
  impossible to download or delete from the UI. Affects 0.9.4 and 0.9.5;
  existing `.oaml` files can be renamed to `.opml` to bring them back into the
  list.
- **Articles no longer stay hidden waiting for their AI summary.** When
  summaries are enabled, a new article was held back until the model had
  finished with it — with no time limit. On CPU-only inference that meant
  minutes of an apparently empty reader, and an article dropped from a full
  summary queue stayed invisible until Ember was restarted. Articles now appear
  once they've waited longer than a grace window (2 minutes by default), with
  the summary filling in when it's ready. Tune it in **Settings → Language
  model → Article visibility** or with `EMBER_SUMMARY_GRACE_SECONDS`; `0` shows
  articles as soon as they're fetched. (#162)
- **Articles dropped from a busy summary queue are picked back up.** The queue
  is bounded, and when it was full the article was silently skipped — it then
  had no summary, so the gate above hid it, and the only thing that retried was
  a sweep that ran once at startup. That sweep now runs every poll cycle.
- **Turning on the daily digest works again.** Saving from Settings → Digest
  always failed with a generic "invalid request body" error, so the feature
  could not be enabled at all from the UI. Ember was rejecting a request its
  own interface had built: the settings it sends back on save included two
  read-only fields (`user_id`, `last_sent_at`) that the save endpoint didn't
  accept. The endpoint now accepts and ignores them — so fetching your digest
  settings, changing one, and saving them back works from any client — and the
  interface no longer sends them in the first place. Which account the settings
  belong to is still taken from your session, never from the request, so the
  accepted field can't be used to change someone else's digest.
  Thanks to @Zaptorg for the report and the root-cause analysis (#161).
- **The All Unread badge could drift below the real count while you read.**
  Marking an article read from *Starred*, *Read Later*, *Shared*, or a board
  decremented the All Unread badge even when that article was older than the
  unread window — so the badge subtracted something it had never counted, and
  showed fewer unread articles than the All Unread list actually contained.
  Those four views are deliberately not windowed (they show saved items of any
  age), which is why only they were affected. The badge self-corrected on the
  next server refresh, but that refresh is debounced and restarts on every
  read, so while you were scrolling through a list it stayed wrong.
- **Newsletter mail addressed to several of your inboxes was being dropped.**
  The inbound SMTP server overwrote the recipient on each `RCPT TO` instead of
  collecting them, so when one message was addressed to multiple Ember inboxes
  only the last one received it. Nothing bounced — the sender saw a normal
  success — so the loss was silent.
- **Feeds that return unparseable content no longer get retried forever.** Only
  *fetch* failures widened the retry interval; a feed that fetched fine but
  failed to parse kept being re-requested at the floor interval indefinitely
  (~48 requests a day at the default, aimed at someone else's origin). Parse
  failures now back off on the same curve as fetch failures.
- **OPML import now reports how many subscriptions it actually added.** It
  previously counted every feed in the file, so re-importing the same OPML
  claimed to have added everything again when it had added nothing.
- **Backup and OPML-export retention only touches files Ember created.** The
  prune and delete paths matched any `.db` / `.opml` file in the configured
  directory. Since both directories are admin-settable, pointing one at a
  directory holding the live `ember.db` could have deleted the database in use.
  They now match only Ember's own `ember-<timestamp>.db` / `.opml` naming.

### Added

- **Turn AI summaries off for a single feed.** Feeds you skim don't need a
  summary, and on CPU-only inference they cost minutes of work each. The feed's
  **⋯** menu in the sidebar gains **Don't summarize** — the feed keeps updating
  normally, it just stops being sent to the model, and its existing summary
  cards disappear from your view. Switching it back on re-queues the articles
  that were skipped while it was off, so you don't have to wait for the feed to
  publish something new. The entry only appears while AI summaries are enabled
  on the server. It's a per-account choice: because a summary is stored once and
  shared by everyone subscribed to a feed, Ember only skips the inference when
  every subscriber has opted out — otherwise the work still happens and your
  copy simply arrives without the summary card. The "Summarizing N articles"
  indicator no longer counts work for feeds you've opted out of.

- **Optional device verification for passkey sign-in.** A new **Require device
  verification** toggle in Settings → Passkeys (or `EMBER_PASSKEY_REQUIRE_UV=1`)
  makes passkey sign-in demand a PIN, fingerprint, or face scan, so a passkey
  becomes two factors rather than possession alone. Off by default, because a
  passkey enrolled on a security key with no PIN configured would stop working
  and need re-registering — turn it on once you know every registered passkey
  can verify. Phones and laptops (Touch ID, Windows Hello) always verify, so
  they're unaffected either way.

## [0.9.5] - 2026-07-09

### Added

- **Clear every unread article in one click.** The **All Unread** row in the
  sidebar gains a hover **"Mark all as read"** button that marks your whole
  unread set read — not just the articles currently loaded on screen. (The
  article-list "Mark all read" pill still marks only what you've paged in, so
  both affordances remain available.)
- **Update notifications.** Ember now checks once a day whether a newer release
  is out and shows admins an **"update available"** hint in Settings → About
  plus a dismissible banner (dismissal is remembered per version). The check is
  a plain, unauthenticated read of the public GitHub releases API — no data
  about your instance is ever sent, and only admins see the hint. Turn it off
  with `EMBER_DISABLE_UPDATE_CHECK=1` or the **Check for updates** toggle in
  Settings.

### Changed

- **Staying logged in no longer kicks you out mid-session.** Sign-ins used to
  expire a fixed 24 hours after login even if you were actively reading. The
  24-hour window is now an *idle timeout* that slides forward every time you use
  Ember, so an active session keeps itself alive — up to 30 days from the
  original sign-in, after which you'll re-authenticate. Admins can still tune the
  idle window (env `EMBER_SESSION_TTL` or Settings → Sessions); the 30-day
  ceiling is fixed. Session cookies remain persistent — they survive a browser
  restart, while a private/incognito window still discards them when it closes.
- Bumped runtime dependencies: `github.com/go-chi/chi/v5` 5.3.0 → 5.3.1,
  `github.com/pressly/goose/v3` 3.27.1 → 3.27.2, and the Svelte SPA runtime
  5.56.3 → 5.56.4. Build/dev tooling was also updated (Vite 8.0.16 → 8.1.3,
  Vitest 4.1.9 → 4.1.10, `@sveltejs/vite-plugin-svelte` 7.1.2 → 7.1.4,
  svelte-check 4.6.0 → 4.7.1, `@types/node` 26.0.0 → 26.1.0, Playwright) — these
  are dev-only, not bundled into the Ember binary.

### Security

- Bumped the Go toolchain to 1.26.5 to pick up the standard-library fix for
  `GO-2026-5856` (an Encrypted Client Hello privacy leak in `crypto/tls`). Ember
  doesn't use ECH, but the bump keeps the bundled runtime current with the Go
  security release.

## [0.9.4] - 2026-06-29

### Added

- **Back up and restore your filters.** Settings → Filters → the filter editor
  now has **Export** (downloads your rules as a JSON file) and **Import** (loads
  them back, e.g. on another instance). Imported rules are validated like a
  manual add; anything invalid or beyond the per-user cap is skipped and
  reported.
- **The database backup directory is now configurable.** Set a custom absolute
  path in **Settings → Database → Backups → Directory** instead of the fixed
  `/data/backups`. Point it at a bind-mounted host path so backups live on a
  disk you control (the UI reminds you, and the docs walk through the compose
  bind-mount setup). Empty resets to the default; the scheduled job and the
  manual "Back up now" both honor it.
- **The OPML export gains the same controls as DB backups** — a configurable
  **Directory** (`opml_export_dir`, default `/data/exports`) and **Keep**
  retention (`opml_keep`) under Settings → Database → OPML export (set up the
  same way: bind-mount + chown), plus a manual **Export now** button and a list
  of recent exports.
- **Delete individual backups and OPML exports** from Settings → Database — each
  file in the list now has a Delete button (name-validated server-side, so it
  can't reach anything outside the configured directory).

### Fixed

- **Deleting a backup or OPML export now explains a permissions failure.** When
  the backup/export directory isn't writable by the server (the common case for
  a bind-mounted host path that hasn't been made owned by the container user,
  UID 65532), the Delete button now reports an actionable message instead of a
  generic "internal error" — matching the existing "Back up now" / "Export now"
  behavior.
- **Settings → Mobile clients**: the Fever URL and API-key boxes now line up —
  the key row's longer hint was squeezing its input narrower than the URL row's.
- **Settings → Database**: the "Clean up now" button now uses the same filled
  style as the other action buttons (it was an odd outline variant) and reuses
  the scheduled cleanup window instead of a separate, redundant days field.
- **The filter editor's buttons now match the rest of Settings.** The filter
  editor used an older button style; its buttons now use the standard Settings
  look with the same hover states, and **Export**/**Import** are the primary
  orange like **Add filter**. The Settings segmented toggles (e.g. Cards /
  Compact, On / Off) also gained a hover state.
- **Settings → Import & migrate**: importing an OPML file is now independent of
  the Tiny Tiny RSS section. It shows its own status in the OPML card — the
  button reads "Importing…" while it runs and reports the result right there —
  instead of surfacing under TT-RSS and disabling that form with no nearby
  feedback. The Tiny Tiny RSS card was also flattened — the live-migration form
  shows directly with **Start migration** and **Upload export file** side by
  side, replacing the segmented tabs whose inactive tab looked like a dead
  button.
- A story you'd already read could reappear as unread when a **duplicate**
  arrived later — a second feed publishing the same story, or the same feed
  re-publishing it under a new id. Cross-feed dedup previously only swept
  duplicates that existed at the moment you read; copies ingested afterward came
  in unread and the read original couldn't suppress them. Ingest now inherits the
  read state from an already-read cluster sibling, so a read story's late
  duplicates stay read instead of resurfacing in Fresh / All Unread.

### Security

- Defense-in-depth hardening from a full security audit (which found no
  exploitable issues): the login endpoint now returns an explicit allowlisted
  field set rather than the raw user record (so a future model field can't
  silently leak), search queries are length-capped before reaching SQLite, and
  filter-validation errors no longer surface the internal package prefix. Also:
  the CSRF cookie is now `SameSite=Strict` (matching the session cookie), the
  admin favicon URL is restricted to a same-origin path or `https://` (no
  `javascript:`/`data:`), and a "mark all read" scoped to an unknown board or
  category id returns 404 instead of a silent no-op.
- **The new per-file Delete (backups / OPML exports) is hardened against path
  traversal.** The server resolves the file by matching the requested name
  against the directory's own listing before removing it, so the request value
  never reaches the filesystem call and a crafted name can't escape the
  configured directory. Defense-in-depth — valid deletes are unaffected.

### Changed

- Bumped Go runtime dependencies `golang.org/x/crypto` 0.52.0 → 0.53.0,
  `golang.org/x/net` 0.55.0 → 0.56.0, and `modernc.org/sqlite` 1.52.0 → 1.53.0
  (plus transitive `x/sync`, `x/sys`, `x/text`, `modernc.org/libc`).

## [0.9.3] - 2026-06-22

### Added

- **Article images load through Ember instead of the publisher's CDN** — the
  card thumbnail and the reader's lead image are now served from Ember's own
  origin (`/api/img`) rather than fetched directly from a publisher CDN. Content
  blockers and tracker-blockers (uBlock Origin, Privacy Badger, …) match on
  those CDN domains and were silently stripping lead images (e.g. Fox News'
  `a57.foxnews.com`); routed same-origin they load normally. Source URLs are
  signed by the server, so the endpoint only fetches images Ember itself
  selected — it's not an open proxy.
- **Links in articles open in a new tab** — every link inside an article's body
  now opens in a separate browser tab (with `rel="noopener noreferrer"`), so
  following a link no longer navigates you out of Ember.

### Changed

- **"Mark all read" lets you finish the article you're reading** — marking
  everything read while an article is open now greys that card out but keeps it
  in the list (and in the reader pane) so you can keep reading. The next "Mark
  all read" hides it.
- **New articles no longer interrupt your scroll** — while you're browsing Fresh
  or All Unread, articles that arrive in the background are held back instead of
  being inserted into the list under your cursor. They load with the next batch
  of cards — for example when you hit "Mark all read" — so you never have to
  scroll back to the top to find them. "Refresh feeds now" still surfaces them
  immediately.

### Fixed

- **News articles whose image is delivered via Media RSS now show a picture** —
  many publishers (e.g. Fox News) attach the lead image as a `<media:content>`
  or `<media:thumbnail>` element rather than an enclosure or an inline `<img>`.
  The parser didn't read those, so those articles came through image-less. It
  now extracts the image from Media RSS. Applies to newly-fetched articles.
- **BleepingComputer articles no longer carry in-body ads** — BleepingComputer's
  feed ships only a short excerpt, so Ember extracts the full story from the
  page, which dragged in sponsored banners and an end-of-article promo block.
  Those are now stripped via a curated per-publisher rule; feeds we haven't
  vetted are left untouched. Applies to newly-fetched articles.
- **OPML import now keeps your folders** — feeds nested inside a folder were
  imported uncategorized: the folder (category) was created but the feeds landed
  outside it. They're now filed under their folder's category, so an imported
  subscription list comes in organized the way it was exported. Nested
  sub-folders flatten into their top-level folder (Ember categories are flat).

### Security

- **Bumped `undici` 7.26.0 → 7.28.0** (transitive devDep via `jsdom`) to patch
  [GHSA-vmh5-mc38-953g](https://github.com/advisories/GHSA-vmh5-mc38-953g)
  (TLS certificate validation bypass via dropped `requestTls` in SOCKS5
  `ProxyAgent`, high) and
  [GHSA-pr7r-676h-xcf6](https://github.com/advisories/GHSA-pr7r-676h-xcf6)
  (cross-user information disclosure via shared cache whitespace bypass,
  medium). Dev-only — `undici` is not bundled into the Ember binary.

## [0.9.2] - 2026-06-15

### Fixed

- **Opening a syndicated story no longer leaves a duplicate in the list** — when
  a story runs in two feeds you follow, the list shows one copy. Opening it
  marked only that copy read, so a few seconds later the background refresh
  surfaced the other feed's copy as a "new" unread duplicate of the article you
  were already reading. Reading a story now marks its cross-feed copies read as a
  unit (the same way "Mark all read" already does), so the duplicate no longer
  pops up. Starring, saving for later, and tagging still apply to the single copy
  you chose.

## [0.9.1] - 2026-06-15

### Added

- **Lead image in the reader** — when a feed provides an article image (the same
  one shown on the list card) but the article body has no inline image, the
  reader now shows it as a lead image at the top, so the story no longer looks
  image-less.

### Changed

- **"Mark all read" clears Fresh and All Unread as you go.** In the unread-only
  views (Fresh, All Unread), marking read now drops the read cards and pages in
  the next unread batch, so the column reflects what's left to read. Today,
  Starred, Read Later, and Shared keep their cards, since those views show read
  and unread together. Duplicated stories are cleared as a unit — marking the
  shown copy read also marks its hidden cross-feed copies read, so a duplicate
  doesn't pop back as unread.

### Fixed

- **Unread badges no longer collapse to zero when a story has a read or
  out-of-window duplicate** — cross-feed dedup was suppressing every visible
  unread copy of a story whenever any lower-id duplicate existed anywhere in the
  database, even if that duplicate was already read or outside the reading
  window. Fresh, All Unread, and per-category badges could drop to 0 while the
  per-feed badges still showed counts. Dedup now matches duplicates against the
  same unread/window/summary filter as the view, so a row is only hidden behind
  a copy you would actually see. Per-feed badges and columns now dedup too, so
  each duplicated story is counted and shown once and the per-feed badges sum to
  the All Unread total.
- **Article titles no longer show raw HTML entities** — feeds that encode their
  titles (e.g. Atom `type="html"` with `&#8217;` curly quotes, or entity-escaped
  ampersands) were stored verbatim and rendered as plain text, so titles like
  "Roblox exec says it is &#8216;not enough anymore&#8217;" leaked the entity
  codes. Titles are now decoded to display text on ingest, matching how article
  bodies are already handled. Affects newly fetched articles.
- **Unread/fresh badges stay consistent with the lists they label** — several
  sidebar and header counts fell back to a non-deduped, non-windowed value when
  the server's authoritative deduped + windowed count was legitimately 0 (or a
  zero-count folder was omitted from the per-category map), so a badge could
  disagree with the cards it summarizes. Badges now honor a genuine server 0,
  treat a missing folder as 0 (not "unknown"), count the rendered list rather
  than the raw loaded page, and reconcile against the server after optimistic
  read toggles.
- **Starred / Read Later badges match their lists** — these two counts ignored
  the muted-feed exclusion and cross-feed deduplication their lists apply, so a
  badge could exceed the cards shown when a starred/saved item lived in a muted
  feed or was duplicated across feeds; they now share the same filters.
- **Sidebar counts no longer lag after "Mark all read"** — a slower, in-flight
  count request could overwrite the up-to-date numbers with stale ones, leaving
  e.g. "All Unread 53" hanging over an empty column until the next poll. The
  newest count now always wins.
- **New articles appear right after Refresh** — clicking Refresh briefly polls
  for the feeds it just kicked off, so freshly-pulled articles surface without
  reselecting the view or reloading the page.
- **Reading position kept on mobile** — returning from an article to the list no
  longer jumps back to the top of the column.
- **Fever sync completeness** — `unread_item_ids` / `saved_item_ids` now return
  the complete set (they were capped at 200) and are no longer cross-feed
  deduplicated, so a Fever client's unread tally matches what Ember actually
  holds. The `items` call honors `since_id` / `max_id` / `with_ids` paging and
  reports the true `total_items`, letting clients sync the full backlog instead
  of only the latest 50.

## [0.9.0] - 2026-06-10

### Added

- **Create folders** — a **+** in the sidebar Folders header makes a new folder
  and drops straight into renaming it.
- **Collapse / expand all folders** — a one-click toggle in the Folders header;
  the collapsed state is remembered across reloads.
- **Drag feeds into any folder** — every folder header (including empty ones and
  Uncategorized) is now a drop target, so a feed can be moved into a folder that
  has no rows to drop onto.
- **Keyboard search preview** — the type-ahead dropdown is arrow-key navigable
  (↑/↓ to highlight, Enter to open) with a **Load more** row that fetches the
  next 6 previews.
- **Edit feed** — the sidebar feed menu now has an _Edit_ option to change a
  feed's title, folder, or **source URL**. Changing the URL re-points the
  subscription to the new feed (validated and re-fetched) without affecting
  other subscribers.
- **Load more paging** — article columns load 50 at a time (search results 25)
  behind a _Load more_ button instead of a fixed cap.
- **Reading & search windows** — admin settings under **Settings → Feeds** bound
  how far back the reading views (default 24h) and full-text search (default
  48h) reach, both capped at a fixed rolling 1-week retention window.
- **Automatic retention** — articles past the 1-week window are pruned daily;
  starred, read-later, board-pinned, and shared articles are kept indefinitely.

### Changed

- **"Mark all read" now marks only the loaded articles.** With Load more paging,
  the article-column _Mark all read_ marks the cards currently shown, not the
  entire view — anything behind _Load more_ stays unread. The sidebar's per-feed
  _Mark feed read_ still marks the whole feed.
- **Unread counts and windows are unified.** Sidebar badges (All Unread,
  per-folder, per-feed) use the same window, summary gate, and cross-feed dedup
  as the list they summarize, so a badge always matches its column. The unread
  window extends back to your previous login (floored at the reading window,
  capped at retention).
- **New feeds pull only the last 24 hours** on first fetch (was 48h); existing
  feeds add only genuinely new items.

### Fixed

- **"Refresh feeds now"** now triggers an actual fetch of every subscribed feed
  to pull new articles, instead of only re-reading already-stored ones.
- Renaming a folder (and editing a feed's title) **pre-selects** the existing
  text so you can type the new name without clearing it first.
- The empty reading pane is centered and no longer shows the redundant "Pick a
  story" heading.
- Settings links use the brand link color instead of default browser blue, and
  the email-inbox setup-docs link now points at the live docs page (was a dead
  `/docs/...` path).

### Security

- **Changing your email now requires your current password**, and email
  addresses must be unique — a borrowed session can't quietly redirect your
  digest mail, and two accounts can't share an address.
- **Hardening pass.** The outbound-fetch SSRF guard now also refuses non-web
  service ports (SSH, databases, Redis, …); the readability extractor and
  decoded inbound-email parts are size-capped to prevent memory exhaustion;
  editing a feed's source URL is rate-limited like adding one; OPML/TT-RSS
  import errors no longer echo internal detail; and search paging is bounded.
  See [docs/SECURITY_FINDINGS.md](docs/SECURITY_FINDINGS.md) (Review #3).

## [0.8.7] - 2026-06-08

TT-RSS full migration (subscriptions, folders, starred/archived) and fail-fast
admin bootstrap. See the
[v0.8.7 release](https://github.com/brandonhon/ember/releases/tag/v0.8.7).

[Unreleased]: https://github.com/brandonhon/ember/compare/v0.9.11...develop
[0.9.11]: https://github.com/brandonhon/ember/compare/v0.9.10...v0.9.11
[0.9.10]: https://github.com/brandonhon/ember/compare/v0.9.9...v0.9.10
[0.9.9]: https://github.com/brandonhon/ember/compare/v0.9.8...v0.9.9
[0.9.8]: https://github.com/brandonhon/ember/compare/v0.9.7...v0.9.8
[0.9.7]: https://github.com/brandonhon/ember/compare/v0.9.6...v0.9.7
[0.9.6]: https://github.com/brandonhon/ember/compare/v0.9.5...v0.9.6
[0.9.5]: https://github.com/brandonhon/ember/compare/v0.9.4...v0.9.5
[0.9.4]: https://github.com/brandonhon/ember/compare/v0.9.3...v0.9.4
[0.9.3]: https://github.com/brandonhon/ember/compare/v0.9.2...v0.9.3
[0.9.2]: https://github.com/brandonhon/ember/compare/v0.9.1...v0.9.2
[0.9.1]: https://github.com/brandonhon/ember/compare/v0.9.0...v0.9.1
[0.9.0]: https://github.com/brandonhon/ember/compare/v0.8.9...v0.9.0
[0.8.7]: https://github.com/brandonhon/ember/releases/tag/v0.8.7
