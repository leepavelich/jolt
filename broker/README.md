# Jolt auth broker

A stateless Cloudflare Worker that holds your Atlassian OAuth client secret so that every local `./jolt` can sign in with one click, without a secret on the user's machine.

It keeps no storage (no KV, D1 or Durable Objects) and has no runtime dependencies: state and codes are HMAC-SHA256 signed with Web Crypto, and each sign-in is bound to the Jolt that started it with PKCE (S256).

## Deploy in two minutes

1. **Create the Atlassian app.** In the [Atlassian Developer Console](https://developer.atlassian.com/console/myapps/), create an **OAuth 2.0 integration**, add the Jira API scopes listed in the [main README](../README.md#option-b-with-your-own-atlassian-oauth-app), and note the Client ID and Secret.
2. **Deploy the Worker:**
   ```bash
   cd broker
   bun install
   bunx wrangler login
   bunx wrangler deploy
   ```
   Wrangler prints the Worker URL, for example `https://jolt-auth-broker.<you>.workers.dev`.
3. **Set the secrets:**
   ```bash
   bunx wrangler secret put ATLASSIAN_CLIENT_ID
   bunx wrangler secret put ATLASSIAN_CLIENT_SECRET
   openssl rand -base64 48 | bunx wrangler secret put BROKER_SIGNING_SECRET
   ```
4. **Register the callback.** In the Atlassian app, under **Authorization → OAuth 2.0 (3LO)**, set the callback URL to `https://<worker host>/callback`.
5. **Check it:** `curl https://<worker host>/health` returns `{"ok":true}`.
6. **Point Jolt at it:** paste the Worker URL on Jolt's setup screen, or run `JOLT_AUTH_BROKER_URL=https://<worker host> ./jolt`.

Rotating `BROKER_SIGNING_SECRET` only cancels sign-ins that are in progress. Existing Jolt sessions keep working.

## How a sign-in works

```
Jolt (localhost)                 Broker                         Atlassian
GET /login ─ redirect_uri, code_challenge, state ─►
                                 sign {redirect_uri, challenge, state, exp 10m}
                                 302 ─ /authorize (client_id, scopes) ─►
                                                    ◄─ /callback?code&state
                                 verify signature + expiry, re-check loopback
◄─ 302 redirect_uri?code=<broker code (signed, 2m)>&state
POST /token {code, code_verifier} ─►
                                 verify signature + expiry + SHA-256(verifier)
                                 POST /oauth/token with client secret ─►
◄─ Atlassian's JSON (status preserved) ◄──────────────────────────────
```

| Route | Purpose |
|---|---|
| `GET /health` | `{"ok":true}` |
| `GET /login?redirect_uri&code_challenge&state` | `redirect_uri` must be exactly `http://localhost:<port>/auth/callback` or `http://127.0.0.1:<port>/auth/callback`; `code_challenge` is 43–128 base64url characters; `state` is 1–256 characters. Anything else is a `400`. |
| `GET /callback` | Atlassian's redirect target. An invalid or expired state is a `400` page; an Atlassian `error` is passed back to Jolt with the original state. |
| `POST /token` | JSON `{"grant_type":"authorization_code","code","code_verifier"}` or `{"grant_type":"refresh_token","refresh_token"}`. The broker adds the client credentials and returns Atlassian's response. |

Security properties:

- No Atlassian token ever appears in a URL. Tokens only travel in `POST /token` response bodies.
- The broker only redirects to loopback callbacks, so a stolen login link cannot send a code to another host.
- A broker code is useless without the PKCE verifier, which never leaves the Jolt that started the sign-in.
- Signed states and broker codes carry a type, so one cannot be replayed as the other.

## Develop

```bash
bun test          # unit tests (no network)
bun run typecheck
bunx wrangler dev # local Worker on http://localhost:8787 (use a .dev.vars file for the three secrets)
```

A local broker on `http://localhost:8787` is accepted by Jolt; remote brokers must use `https`.
