# Ember

A self-hosted RSS/Atom reader. One Go binary with the web app built in, SQLite storage, and optional AI summaries that can run entirely on your own machine.

**[Live demo](https://ember-rss.com/demo/)** · **[Docs](https://ember-rss.com/getting-started)** · **[Releases](https://github.com/brandonhon/ember/releases)**

## Try it in one command

```sh
docker run --rm -p 8080:8080 \
  -e EMBER_SESSION_KEY="$(openssl rand -base64 48)" \
  -e EMBER_ADMIN_PASSWORD="change-me" \
  -e EMBER_DISABLE_SUMMARIES=1 \
  -v ember-data:/data \
  ghcr.io/brandonhon/ember:latest
```

Open <http://localhost:8080> and sign in as `admin` / `change-me`. Pick a starter pack or import an OPML file and you're reading.

## Run it for real

The full stack adds HTTPS (Caddy) and local AI summaries (Ollama):

```sh
git clone https://github.com/brandonhon/ember.git
cd ember/deploy
cp .env.example .env    # set EMBER_SESSION_KEY and EMBER_ADMIN_PASSWORD
docker compose up -d
```

Then open <https://localhost>. Prefer a plain binary or systemd? See [Getting started](https://ember-rss.com/getting-started).

## What you get

- Three-pane reader that works on phones, with smart views (Today, Fresh, Unread, Starred, Read Later)
- Full-text search, saved searches, and filter rules (mark read, star, hide, tag)
- AI summaries via local Ollama, any OpenAI-compatible API, or Claude — or switched off entirely
- Folders, OPML import/export, Tiny Tiny RSS migration, subscribe by homepage URL
- Passkeys, multiple users, daily digest email, newsletter inbox
- Fever API for mobile apps (Reeder, FeedMe, …): copy the URL and key from **Settings → Mobile clients**
- 8 themes plus a custom one, installable as a PWA

**About AI:** with the default Ollama backend, no article text leaves your server. The OpenAI-compatible and Claude backends send article text to that provider. Set `EMBER_DISABLE_SUMMARIES=1` to turn summaries off.

## Docs

- [Getting started](https://ember-rss.com/getting-started): install options, first run, upgrades
- [Configuration](https://ember-rss.com/configuration): every environment variable and setting
- [Summarization](https://ember-rss.com/summarization): picking a backend and model
- [Security](https://ember-rss.com/security) · [Architecture](https://ember-rss.com/architecture) · [Upgrading](https://ember-rss.com/upgrading)

## Development

```sh
make web-install && make embed build    # builds ./bin/ember
EMBER_TEST_MODE=1 ./bin/ember           # http://localhost:8080, admin / admintest
```

Tests, hot reload and the e2e suite are in [CONTRIBUTING.md](CONTRIBUTING.md).

---

Primary repo on [GitHub](https://github.com/brandonhon/ember); mirrored to [Tangled](https://tangled.org/nodnarb.tngl.sh/ember).
