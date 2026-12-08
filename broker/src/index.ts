export interface Env {
  ATLASSIAN_CLIENT_ID: string;
  ATLASSIAN_CLIENT_SECRET: string;
  BROKER_SIGNING_SECRET: string;
}

export interface Deps {
  fetch: (input: string, init?: RequestInit) => Promise<Response>;
  now: () => number;
}

export const ATLASSIAN_AUTHORIZE_URL = "https://auth.atlassian.com/authorize";
export const ATLASSIAN_TOKEN_URL = "https://auth.atlassian.com/oauth/token";

export const SCOPES = [
  "offline_access",
  "read:jira-work",
  "write:jira-work",
  "read:jira-user",
  "read:project:jira",
  "read:issue-details:jira",
  "read:jql:jira",
  "read:board-scope:jira-software",
  "read:board-scope.admin:jira-software",
  "write:board-scope:jira-software",
  "read:sprint:jira-software",
  "write:sprint:jira-software",
  "read:issue:jira-software",
  "write:issue:jira-software",
];

const STATE_TTL_SECONDS = 600;
const CODE_TTL_SECONDS = 120;
const MAX_BODY_BYTES = 16 * 1024;

const LOOPBACK_CALLBACK = /^http:\/\/(localhost|127\.0\.0\.1):([1-9][0-9]{0,4})\/auth\/callback$/;
const CODE_CHALLENGE = /^[A-Za-z0-9_-]{43,128}$/;
const CODE_VERIFIER = /^[A-Za-z0-9._~-]{43,128}$/;

interface StatePayload {
  typ: "state";
  redirect_uri: string;
  code_challenge: string;
  client_state: string;
  exp: number;
}

interface CodePayload {
  typ: "code";
  atlassian_code: string;
  code_challenge: string;
  exp: number;
}

export function isLoopbackCallback(raw: string): boolean {
  const m = LOOPBACK_CALLBACK.exec(raw);
  if (!m) return false;
  const port = Number(m[2]);
  return port >= 1 && port <= 65535;
}

const encoder = new TextEncoder();
const decoder = new TextDecoder();

export function b64url(bytes: ArrayBuffer | Uint8Array): string {
  const arr = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  let bin = "";
  for (const b of arr) bin += String.fromCharCode(b);
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function fromB64url(s: string): Uint8Array | null {
  if (!/^[A-Za-z0-9_-]*$/.test(s)) return null;
  try {
    const bin = atob(s.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - (s.length % 4)) % 4));
    return Uint8Array.from(bin, (c) => c.charCodeAt(0));
  } catch {
    return null;
  }
}

async function hmacKey(secret: string): Promise<CryptoKey> {
  return crypto.subtle.importKey("raw", encoder.encode(secret), { name: "HMAC", hash: "SHA-256" }, false, ["sign", "verify"]);
}

export async function sign(payload: StatePayload | CodePayload, secret: string): Promise<string> {
  const body = b64url(encoder.encode(JSON.stringify(payload)));
  const sig = await crypto.subtle.sign("HMAC", await hmacKey(secret), encoder.encode(body));
  return `${body}.${b64url(sig)}`;
}

async function verify<T extends StatePayload | CodePayload>(token: string, typ: T["typ"], secret: string, nowSeconds: number): Promise<T | null> {
  if (token.length > 4096) return null;
  const [body, sigText, ...rest] = token.split(".");
  if (!body || !sigText || rest.length > 0) return null;
  const sig = fromB64url(sigText);
  if (!sig) return null;
  const ok = await crypto.subtle.verify("HMAC", await hmacKey(secret), sig, encoder.encode(body));
  if (!ok) return null;
  const raw = fromB64url(body);
  if (!raw) return null;
  let payload: unknown;
  try {
    payload = JSON.parse(decoder.decode(raw));
  } catch {
    return null;
  }
  if (typeof payload !== "object" || payload === null) return null;
  const p = payload as T;
  if (p.typ !== typ || typeof p.exp !== "number" || p.exp <= nowSeconds) return null;
  return p;
}

export async function pkceChallenge(verifier: string): Promise<string> {
  return b64url(await crypto.subtle.digest("SHA-256", encoder.encode(verifier)));
}

function constantTimeEqual(a: string, b: string): boolean {
  const x = encoder.encode(a);
  const y = encoder.encode(b);
  let diff = x.length ^ y.length;
  for (let i = 0; i < Math.max(x.length, y.length); i++) diff |= (x[i] ?? 0) ^ (y[i] ?? 0);
  return diff === 0;
}

const SECURITY_HEADERS = {
  "cache-control": "no-store",
  "referrer-policy": "no-referrer",
  "x-content-type-options": "nosniff",
};

function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { ...SECURITY_HEADERS, "content-type": "application/json; charset=utf-8" } });
}

function oauthError(status: number, error: string, description: string): Response {
  return json(status, { error, error_description: description });
}

function escapeHtml(s: string): string {
  return s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
}

function errorPage(status: number, message: string): Response {
  const html = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Jolt sign-in</title>
<style>body{font:16px/1.5 system-ui,sans-serif;max-width:32rem;margin:15vh auto;padding:0 16px;color:#222}@media(prefers-color-scheme:dark){body{background:#111;color:#eee}}</style></head>
<body><h1>Sign-in could not continue</h1><p>${escapeHtml(message)}</p><p>Return to Jolt and click <strong>Sign in with Atlassian</strong> again.</p></body></html>`;
  return new Response(html, {
    status,
    headers: { ...SECURITY_HEADERS, "content-type": "text/html; charset=utf-8", "content-security-policy": "default-src 'none'; style-src 'unsafe-inline'" },
  });
}

function redirect(location: string): Response {
  return new Response(null, { status: 302, headers: { ...SECURITY_HEADERS, location } });
}

function missingSecrets(env: Env): boolean {
  return !env.ATLASSIAN_CLIENT_ID || !env.ATLASSIAN_CLIENT_SECRET || !env.BROKER_SIGNING_SECRET;
}

function withQuery(base: string, params: Record<string, string>): string {
  return `${base}?${new URLSearchParams(params).toString()}`;
}

async function handleLogin(url: URL, env: Env, deps: Deps): Promise<Response> {
  const redirectUri = url.searchParams.get("redirect_uri") ?? "";
  const codeChallenge = url.searchParams.get("code_challenge") ?? "";
  const state = url.searchParams.get("state") ?? "";
  const method = url.searchParams.get("code_challenge_method");
  if (!isLoopbackCallback(redirectUri)) {
    return errorPage(400, "redirect_uri must be http://localhost:<port>/auth/callback or http://127.0.0.1:<port>/auth/callback.");
  }
  if (!CODE_CHALLENGE.test(codeChallenge) || (method !== null && method !== "S256")) {
    return errorPage(400, "code_challenge must be a base64url S256 PKCE challenge (43-128 characters).");
  }
  if (state.length === 0 || state.length > 256) {
    return errorPage(400, "state is required and must be at most 256 characters.");
  }
  const signedState = await sign(
    { typ: "state", redirect_uri: redirectUri, code_challenge: codeChallenge, client_state: state, exp: Math.floor(deps.now() / 1000) + STATE_TTL_SECONDS },
    env.BROKER_SIGNING_SECRET,
  );
  return redirect(
    withQuery(ATLASSIAN_AUTHORIZE_URL, {
      audience: "api.atlassian.com",
      client_id: env.ATLASSIAN_CLIENT_ID,
      scope: SCOPES.join(" "),
      redirect_uri: `${url.origin}/callback`,
      state: signedState,
      response_type: "code",
      prompt: "consent",
    }),
  );
}

async function handleCallback(url: URL, env: Env, deps: Deps): Promise<Response> {
  const nowSeconds = Math.floor(deps.now() / 1000);
  const state = await verify<StatePayload>(url.searchParams.get("state") ?? "", "state", env.BROKER_SIGNING_SECRET, nowSeconds);
  if (!state || !isLoopbackCallback(state.redirect_uri)) {
    return errorPage(400, "This sign-in link is invalid or has expired.");
  }
  const error = url.searchParams.get("error");
  if (error) {
    const params: Record<string, string> = { error, state: state.client_state };
    const description = url.searchParams.get("error_description");
    if (description) params.error_description = description;
    return redirect(withQuery(state.redirect_uri, params));
  }
  const code = url.searchParams.get("code") ?? "";
  if (code.length === 0 || code.length > 2048) {
    return redirect(withQuery(state.redirect_uri, { error: "invalid_request", error_description: "Atlassian returned no authorization code.", state: state.client_state }));
  }
  const brokerCode = await sign(
    { typ: "code", atlassian_code: code, code_challenge: state.code_challenge, exp: nowSeconds + CODE_TTL_SECONDS },
    env.BROKER_SIGNING_SECRET,
  );
  return redirect(withQuery(state.redirect_uri, { code: brokerCode, state: state.client_state }));
}

async function atlassianToken(body: Record<string, string>, env: Env, deps: Deps): Promise<Response> {
  let upstream: Response;
  try {
    upstream = await deps.fetch(ATLASSIAN_TOKEN_URL, {
      method: "POST",
      headers: { "content-type": "application/json", accept: "application/json" },
      body: JSON.stringify({ ...body, client_id: env.ATLASSIAN_CLIENT_ID, client_secret: env.ATLASSIAN_CLIENT_SECRET }),
    });
  } catch {
    return oauthError(502, "temporarily_unavailable", "Could not reach the Atlassian token endpoint.");
  }
  return new Response(await upstream.text(), {
    status: upstream.status,
    headers: { ...SECURITY_HEADERS, "content-type": "application/json; charset=utf-8" },
  });
}

async function handleToken(request: Request, url: URL, env: Env, deps: Deps): Promise<Response> {
  const text = await request.text();
  if (text.length > MAX_BODY_BYTES) return oauthError(413, "invalid_request", "Request body too large.");
  let body: unknown;
  try {
    body = JSON.parse(text);
  } catch {
    return oauthError(400, "invalid_request", "Body must be JSON.");
  }
  if (typeof body !== "object" || body === null) return oauthError(400, "invalid_request", "Body must be a JSON object.");
  const params = body as Record<string, unknown>;
  const str = (k: string) => (typeof params[k] === "string" ? (params[k] as string) : "");

  switch (str("grant_type")) {
    case "authorization_code": {
      const verifier = str("code_verifier");
      if (!CODE_VERIFIER.test(verifier)) return oauthError(400, "invalid_request", "code_verifier must be 43-128 PKCE characters.");
      const code = await verify<CodePayload>(str("code"), "code", env.BROKER_SIGNING_SECRET, Math.floor(deps.now() / 1000));
      if (!code) return oauthError(400, "invalid_grant", "The authorization code is invalid or has expired.");
      if (!constantTimeEqual(await pkceChallenge(verifier), code.code_challenge)) {
        return oauthError(400, "invalid_grant", "PKCE verification failed.");
      }
      return atlassianToken({ grant_type: "authorization_code", code: code.atlassian_code, redirect_uri: `${url.origin}/callback` }, env, deps);
    }
    case "refresh_token": {
      const refreshToken = str("refresh_token");
      if (refreshToken.length === 0 || refreshToken.length > 8192) return oauthError(400, "invalid_request", "refresh_token is required.");
      return atlassianToken({ grant_type: "refresh_token", refresh_token: refreshToken }, env, deps);
    }
    default:
      return oauthError(400, "unsupported_grant_type", "grant_type must be authorization_code or refresh_token.");
  }
}

const ROUTES: Record<string, string> = { "/health": "GET", "/login": "GET", "/callback": "GET", "/token": "POST" };

export async function handleRequest(request: Request, env: Env, deps: Deps = { fetch: (i, init) => fetch(i, init), now: Date.now }): Promise<Response> {
  const url = new URL(request.url);
  const method = ROUTES[url.pathname];
  if (!method) return json(404, { error: "not_found" });
  if (request.method !== method) return new Response(null, { status: 405, headers: { ...SECURITY_HEADERS, allow: method } });
  if (url.pathname === "/health") return json(200, { ok: true });
  if (missingSecrets(env)) return json(500, { error: "server_error", error_description: "Broker secrets are not configured." });
  switch (url.pathname) {
    case "/login":
      return handleLogin(url, env, deps);
    case "/callback":
      return handleCallback(url, env, deps);
    default:
      return handleToken(request, url, env, deps);
  }
}

export default {
  fetch(request: Request, env: Env): Promise<Response> {
    return handleRequest(request, env);
  },
};
