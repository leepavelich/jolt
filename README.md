# Jolt

**A fast, stripped-down Jira Cloud web client in a single Go binary.**

Jira's web app makes you wait 500–1,500 ms for almost every click. Jolt keeps your active boards, sprints, and backlog in a local SQLite WAL cache, applies drag-and-drop transitions, sprint moves, and edits in **0 ms** on screen, and syncs to Jira Cloud in the background with live Server-Sent Events (SSE) confirmation and automatic rollback if Jira rejects a change.

It covers the 95% you do every day—moving cards on boards, planning sprints, triaging the backlog, and editing tickets—with a one-keystroke (`o`) escape hatch to open the ticket in Jira web for everything else.

![Jolt Board View (Dark Mode)](docs/screenshots/board-dark.png)

---

## Highlights

- **Sub-16 ms UI, single-shot hydration:** One request (`GET /api/boards/{id}/state`) loads the board config, sprints, issues, and users from local SQLite in ~2 ms. Search, filters, board switching, and opening tickets happen in memory with zero round-trips.
- **0 ms optimistic writes + automatic rollback:** Dragging cards across columns, re-ranking, bulk-moving tickets between sprints, and inline edits update the UI and SQLite immediately while a serialized Go worker commits to Jira. If Jira rejects a workflow transition or field edit, Jolt restores the previous state and pushes a rollback toast over SSE.
- **Atlassian OAuth 2.0 (3LO) — no API keys to export:** Sign in with your Atlassian account (corporate SSO like Google Workspace, Okta, and Microsoft Entra works automatically). Includes both an in-app Direct OAuth setup (no `.env` editing or restart) and a stateless Cloudflare Worker PKCE broker (`broker/`) for 1-click team sign-in.
- **Single self-contained binary (~12 MB):** Pure-Go SQLite (`modernc.org/sqlite`, zero CGO) + React/Vite frontend embedded via `//go:embed`.

---

## Tour

### Board View

Columns are built directly from your Jira board configuration, with live story-point and cost-estimate rollups per column. Pan smoothly in 2D by clicking and dragging any non-ticket area, scroll anywhere vertically with sticky column headers, or drag tickets between columns and positions with 4-edge auto-scroll.

![Jolt Board View (Light Mode)](docs/screenshots/board-light.png)

### Backlog & Sprint Planning

Built for fast sprint shuffling: expand Active Sprints, Planned Sprints, and Backlog together, drag individual tickets or entire multi-selections (`Shift+Click` or `x`) between sprints, or use the floating bulk action bar to move up to 50 tickets per Jira API call. Edit status, story points, cost estimates, assignee, and priority inline without opening a modal.

![Jolt Backlog & Sprint Planning with Bulk Move Bar](docs/screenshots/backlog-sprints.png)

### Zero-Latency Ticket Drawer

Click any card or row to slide open the detail drawer instantaneously (click the same ticket again or press `Esc` to close). Edit the summary, status, sprint, assignee, story points, cost estimate, priority, labels, Markdown description (converted to/from Jira's Atlassian Document Format), and comments.

![Jolt Ticket Detail Drawer](docs/screenshots/issue-drawer.png)

### Keyboard-First Command Palette (`⌘K`)

Fuzzy-search across every ticket on the active board, jump to another board, toggle filters, switch views, or force an immediate sync without touching the mouse.

![Jolt Command Palette](docs/screenshots/command-palette.png)

### In-App OAuth & Demo Mode

Configure either a shared **SSO Broker** URL or your own **Direct Atlassian OAuth** credentials directly in the browser—saved immediately to SQLite with no `.env` editing or server restart—or launch the built-in in-memory demo mode to try every feature with fake data.

![Jolt Setup and Sign-In Screen](docs/screenshots/setup-sso.png)

---

## How It Works

```
Browser (React SPA, ~109 KB gz)            Go Binary (net/http + SQLite WAL)            Jira Cloud
───────────────────────────────            ─────────────────────────────────            ──────────
1. Single-shot GET /boards/:id/state  ──►  SQLite read (<2 ms) + background poll   ◄──  /rest/agile/1.0/...
2. Drag / edit -> 0 ms local state    ──►  Optimistic SQLite write (~2 ms)              /rest/api/3/search/jql
3. Listen on SSE /api/events          ◄──  Write worker executes Jira API call     ──►  Transitions / Rank /
                                      ◄──  Broadcasts mutation.committed or             Sprint moves (batch 50)
                                           mutation.failed + rollbackIssues
```

- **Custom field discovery:** Automatically discovers Story Points, Sprint, LexoRank, Epic Link, and numeric Cost Estimate (`Estimated Cost` / `Cost Estimate`) fields from `/rest/api/3/field`—no hardcoded field IDs.
- **ADF ↔ Markdown:** Converts Jira's Atlassian Document Format to clean Markdown and back, preserving unsupported Jira media/embed nodes inside hidden `<!-- adf:... -->` comments so edits don't strip attachments.
- **Rotating refresh tokens:** Atlassian invalidates old refresh tokens on every refresh; Jolt serializes refreshes per session with a mutex and persists rotated tokens atomically in SQLite.

---

## Quick Start

### 1. Try Interactive Demo Mode (No Jira Account Needed)

Requires [Go 1.24+](https://go.dev/) and [Bun](https://bun.sh/).

```bash
git clone https://github.com/leepavelich/jolt.git
cd jolt
make build
./jolt --demo
```

Open [http://localhost:8080](http://localhost:8080) and click **Launch Interactive Demo**. Everything runs against a local in-memory mock Jira with 2 boards, 24+ tickets, realistic 150 ms write latency, and automatic rollback demos (try dragging any `needs-resolution` ticket straight to **Done**).

---

### 2. Connect to Your Real Jira Cloud Site

#### Option A: Direct Atlassian OAuth 2.0 (Fastest for Personal Use)

1. Go to the [Atlassian Developer Console](https://developer.atlassian.com/console/myapps/) and click **Create → OAuth 2.0 integration**.
2. Under **Authorization → OAuth 2.0 (3LO)**, add the callback URL:
   ```
   http://localhost:8080/auth/callback
   ```
3. Under **Permissions**, add **Jira API** and enable:
   - **Classic scopes:**
     - `read:jira-work`
     - `write:jira-work`
     - `read:jira-user`
   - **Granular scopes:**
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
   *(Jolt requests `offline_access` automatically for rotating refresh tokens.)*
4. Run `./jolt`, open [http://localhost:8080](http://localhost:8080), switch to **Direct OAuth**, paste your **Client ID** and **Secret** from **Settings**, and click **Save & Continue → Sign in with Atlassian**.

*(You can also supply `ATLASSIAN_CLIENT_ID` and `ATLASSIAN_CLIENT_SECRET` via `.env` or `~/.config/jolt/.env`.)*

#### Option B: 1-Click Team SSO via Stateless Cloudflare Worker Broker

Atlassian OAuth 2.0 (3LO) requires a `client_secret` on token exchange, so local binaries can't ship a secret safely. If you want teammates to download `./jolt` and sign in with one click (zero Developer Console setup), deploy the stateless PKCE broker in [`broker/`](broker/README.md) once:

```bash
cd broker
bun install && bunx wrangler login && bunx wrangler deploy
bunx wrangler secret put ATLASSIAN_CLIENT_ID
bunx wrangler secret put ATLASSIAN_CLIENT_SECRET
openssl rand -base64 48 | bunx wrangler secret put BROKER_SIGNING_SECRET
```

Set your Atlassian app's callback URL to `https://<your-worker>.workers.dev/callback`, turn on **Distribution → Sharing**, and paste the Worker URL into Jolt's **SSO Broker** tab (or bake it into release binaries with `-ldflags "-X github.com/leepavelich/jolt/internal/config.DefaultAuthBrokerURL=https://..."`).

---

## Keyboard Shortcuts

| Key | Action |
|---|---|
| `⌘K` / `Ctrl+K` | Open command palette |
| `/` | Focus instant search |
| `1` / `2` | Switch between **Board** and **Backlog & Sprints** |
| `j` / `k` / `h` / `l` | Navigate tickets vertically and across columns |
| `Shift+H` / `Shift+L` | Move focused card left/right one column |
| `Enter` | Open focused ticket drawer |
| `x` / `Shift+J` / `Shift+K` | Multi-select rows in Backlog & Sprints |
| `c` | Quick-create new issue |
| `m` | Toggle **Assigned to me** filter |
| `o` | Open active/focused ticket in Jira web |
| `r` | Force immediate board sync |
| `[` | Collapse / expand sidebar |
| `Esc` | Close drawer/modal or clear selection |

---

## Configuration

Jolt auto-loads `.env` in the working directory and `~/.config/jolt/.env` (CLI flags override env vars; env/flags override settings saved in the app):

| Env Var | Flag | Default | Description |
|---|---|---|---|
| `ATLASSIAN_CLIENT_ID` | — | — | Atlassian OAuth 2.0 Client ID (direct mode) |
| `ATLASSIAN_CLIENT_SECRET` | — | — | Atlassian OAuth 2.0 Client Secret (direct mode) |
| `JOLT_AUTH_BROKER_URL` | `--auth-broker-url` | — | URL of a deployed `broker/` Worker (local loopback only) |
| `JOLT_LOCK_AUTH_CONFIG` | `--lock-auth-config` | `false` | Disable `POST /api/auth/config` (set `true` on shared servers) |
| `JOLT_ADDR` | `--addr` | `127.0.0.1:8080` | HTTP listen address |
| `JOLT_BASE_URL` | `--base-url` | `http://localhost:8080` | Public base URL (callback URL & `Secure` cookie detection) |
| `JOLT_DB_PATH` | `--db` | `~/.config/jolt/jolt.db` | SQLite database path |
| `JOLT_SYNC_INTERVAL` | `--sync-interval` | `20s` | Background delta sync interval for active boards |
| `JOLT_DEMO` | `--demo` | `false` | Enable in-memory demo mode |

---

## Development

```bash
# Run Go backend (:8080) + Vite HMR frontend (:5173) together
make dev

# Run all tests (Go with race detector, frontend, and broker)
make test
(cd web && bun test)
(cd broker && bun test)

# Build single embedded binary ./jolt
make build

# Optional Docker image
docker build -t jolt .
```

See [CONTRACT.md](CONTRACT.md) for the full JSON API and SSE event specification.

## License

[MIT](LICENSE)
