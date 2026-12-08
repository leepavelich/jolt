# Jolt

A lightweight, blazing-fast Jira web client written in Go with an embedded SPA frontend. Built for people who just want to move tickets across boards, shuffle sprints, and edit issues at Linear speed—without waiting on Jira's UI.

## Why Jolt Feels Instant

- **Single-shot board hydration + local SQLite WAL cache:** Active boards, sprints, backlog, and users live locally in SQLite so loads and reads take `<1ms`.
- **0ms optimistic UI + write-behind queue:** Dragging cards across columns, re-ranking, moving tickets between sprints/backlog (individually or in bulk), and inline field edits apply instantaneously in the browser and SQLite while Jira API writes execute asynchronously in Go.
- **Automatic rollback via SSE:** If Jira rejects a mutation (e.g., missing workflow transition field or permission error), Go restores the previous authoritative state and pushes a live rollback event + toast to the browser.
- **Atlassian OAuth 2.0 (3LO):** Sign in with your Atlassian account directly—no manually exporting API keys. Rotating refresh tokens are handled atomically in SQLite. Use your own OAuth app, or a stateless [auth broker](broker/README.md) so local installs never hold a client secret.
- **Single binary:** Frontend assets are embedded directly into the Go binary via `//go:embed`.

---

## Quick Start

### Try Interactive Demo Mode (Zero Setup)

```bash
make build
./jolt --demo
# Open http://localhost:8080 and click "Launch Interactive Demo"
```

### Connect to Your Real Jira Cloud Site

Jolt signs in with Atlassian OAuth 2.0 in one of two ways. Pick one on Jolt's setup screen (saved in SQLite, applies without a restart) or with environment variables.

#### Option A: Through an auth broker (no client secret on your machine)

Someone (you or your team) deploys [`broker/`](broker/README.md), a stateless Cloudflare Worker that holds the Atlassian client secret. Each local Jolt then needs only the broker URL:

```bash
make build
JOLT_AUTH_BROKER_URL=https://jolt-auth-broker.example.workers.dev ./jolt
```

Or start `./jolt` and paste the URL on the setup screen. Jolt proves each sign-in to the broker with PKCE (S256); the broker only redirects to `http://localhost:<port>/auth/callback` or `http://127.0.0.1:<port>/auth/callback`, so broker mode is for Jolt running on your own machine. Release builds can bake in a default broker with `-ldflags "-X github.com/leepavelich/jolt/internal/config.DefaultAuthBrokerURL=https://..."`.

#### Option B: With your own Atlassian OAuth app

1. Go to the [Atlassian Developer Console](https://developer.atlassian.com/console/myapps/) and click **Create → OAuth 2.0 integration**.
2. Under **Authorization → OAuth 2.0 (3LO)**, add your callback URL:
   ```
   http://localhost:8080/auth/callback
   ```
3. Under **Permissions**, add **Jira API** and configure the following scopes:
   - **Classic scopes (Jira platform REST API):**
     - `read:jira-work`
     - `write:jira-work`
     - `read:jira-user`
   - **Granular scopes (Jira Software / Agile REST API):**
     - `read:project:jira`
     - `read:issue-details:jira`
     - `read:jql:jira`
     - `read:board-scope:jira-software`
     - `read:board-scope.admin:jira-software`
     - `write:board-scope:jira-software`
     - `read:sprint:jira-software`
     - `write:sprint:jira-software`
     - `read:issue:jira-software`
     - `write:issue:jira-software`
   *(Note: `offline_access` is requested automatically during authorization for rotating refresh tokens.)*
4. Copy your **Client ID** and **Secret** from **Settings** into `.env` (or `~/.config/jolt/.env`):
   ```bash
   cp .env.example .env
   # Fill in ATLASSIAN_CLIENT_ID and ATLASSIAN_CLIENT_SECRET
   ```
5. Build and run:
   ```bash
   make build
   ./jolt
   ```
   Open [http://localhost:8080](http://localhost:8080) and click **Sign in with Atlassian**.

---

## Keyboard Shortcuts

| Shortcut | Action |
|---|---|
| `⌘K` / `Ctrl+K` | Command palette (jump to ticket, switch board, actions) |
| `/` | Focus instant search |
| `1` / `2` | Switch between **Board** and **Backlog & Sprints** |
| `j` / `k` / `h` / `l` | Navigate cards across and within columns |
| `Enter` | Open focused ticket drawer |
| `c` | Quick-create new issue |
| `m` | Toggle "Assigned to Me" filter |
| `o` | Open focused/active ticket in Jira web |
| `r` | Force immediate background sync |
| `Esc` | Close drawer/modal or clear multi-selection |

---

## Configuration

Jolt loads `.env` from the current directory and `~/.config/jolt/.env` automatically (without overriding existing environment variables):

| Env Var | Flag | Default | Description |
|---|---|---|---|
| `ATLASSIAN_CLIENT_ID` | — | — | Atlassian OAuth 2.0 Client ID |
| `ATLASSIAN_CLIENT_SECRET` | — | — | Atlassian OAuth 2.0 Client Secret |
| `JOLT_ADDR` | `--addr` | `127.0.0.1:8080` | HTTP listen address |
| `JOLT_BASE_URL` | `--base-url` | `http://localhost:8080` | Public base URL (used for OAuth callback & secure cookie detection) |
| `JOLT_DB_PATH` | `--db` | `~/.config/jolt/jolt.db` | SQLite database file path |
| `JOLT_SYNC_INTERVAL` | `--sync-interval` | `20s` | Background delta sync interval for active boards |
| `JOLT_DEMO` | `--demo` | `false` | Enable interactive in-memory demo mode |
| `JOLT_AUTH_BROKER_URL` | `--auth-broker-url` | build-time `DefaultAuthBrokerURL` (empty) | Sign in through a [jolt auth broker](broker/README.md) instead of `ATLASSIAN_CLIENT_ID/SECRET`. An explicit broker URL wins over client credentials; the build-time default does not |
| `JOLT_LOCK_AUTH_CONFIG` | `--lock-auth-config` | `false` | Disable `POST /api/auth/config` (the setup screen's sign-in settings). Set this on any Jolt reachable by other people |

Sign-in settings saved from the app are used when neither `JOLT_AUTH_BROKER_URL` nor both `ATLASSIAN_CLIENT_*` variables are set.

---

## Development

```bash
# Run Go tests with race detector
make test

# Run Go backend (demo mode) + Vite HMR dev server in two terminals:
go run ./cmd/jolt --demo
cd web && bun run dev

# Build single self-contained binary
make build

# Auth broker (Cloudflare Worker) tests
cd broker && bun install && bun test
```

## License

MIT
