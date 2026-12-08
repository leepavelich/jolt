import { describe, expect, test } from "bun:test";
import worker, { ATLASSIAN_AUTHORIZE_URL, ATLASSIAN_TOKEN_URL, SCOPES, b64url, handleRequest, isLoopbackCallback, pkceChallenge, sign, type Deps, type Env } from "./index";

const ORIGIN = "https://broker.example.workers.dev";
const CALLBACK = "http://localhost:8080/auth/callback";
const env: Env = { ATLASSIAN_CLIENT_ID: "cid", ATLASSIAN_CLIENT_SECRET: "csecret", BROKER_SIGNING_SECRET: "signing-secret-0123456789" };
const VERIFIER = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk";
const CHALLENGE = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM";

interface Call {
  url: string;
  body: Record<string, string>;
}

function deps(opts: { now?: number; status?: number; reply?: unknown; fail?: boolean } = {}): Deps & { calls: Call[] } {
  const calls: Call[] = [];
  return {
    calls,
    now: () => opts.now ?? 1_800_000_000_000,
    fetch: async (url, init) => {
      calls.push({ url, body: JSON.parse(String(init?.body)) });
      if (opts.fail) throw new Error("network down");
      return new Response(JSON.stringify(opts.reply ?? { access_token: "at", refresh_token: "rt", expires_in: 3600 }), { status: opts.status ?? 200 });
    },
  };
}

function get(path: string, d: Deps = deps(), e: Env = env): Promise<Response> {
  return handleRequest(new Request(ORIGIN + path), e, d);
}

function postToken(body: unknown, d: Deps = deps()): Promise<Response> {
  return handleRequest(new Request(`${ORIGIN}/token`, { method: "POST", body: typeof body === "string" ? body : JSON.stringify(body) }), env, d);
}

function loginPath(params: Record<string, string> = {}): string {
  return `/login?${new URLSearchParams({ redirect_uri: CALLBACK, code_challenge: CHALLENGE, state: "client-state", ...params })}`;
}

async function login(d: Deps = deps()): Promise<string> {
  const res = await get(loginPath(), d);
  expect(res.status).toBe(302);
  return new URL(res.headers.get("location")!).searchParams.get("state")!;
}

async function brokerCode(d: Deps = deps(), atlassianCode = "atl-code"): Promise<string> {
  const signed = await login(d);
  const res = await get(`/callback?${new URLSearchParams({ code: atlassianCode, state: signed })}`, d);
  expect(res.status).toBe(302);
  return new URL(res.headers.get("location")!).searchParams.get("code")!;
}

function decodePayload(token: string): Record<string, unknown> {
  const body = token.split(".")[0]!;
  return JSON.parse(atob(body.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - (body.length % 4)) % 4)));
}

describe("health and routing", () => {
  test("GET /health", async () => {
    const res = await get("/health");
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ ok: true });
  });

  test("unknown path is 404 and wrong method is 405", async () => {
    expect((await get("/nope")).status).toBe(404);
    const res = await handleRequest(new Request(`${ORIGIN}/token`), env, deps());
    expect(res.status).toBe(405);
    expect(res.headers.get("allow")).toBe("POST");
  });

  test("missing secrets are a 500, but health still works", async () => {
    const bare = { ...env, ATLASSIAN_CLIENT_SECRET: "" };
    expect((await get(loginPath(), deps(), bare)).status).toBe(500);
    expect((await get("/health", deps(), bare)).status).toBe(200);
  });

  test("default export serves requests", async () => {
    const res = await worker.fetch(new Request(`${ORIGIN}/health`), env);
    expect(res.status).toBe(200);
  });
});

describe("redirect_uri validation", () => {
  const good = ["http://localhost:8080/auth/callback", "http://127.0.0.1:1/auth/callback", "http://localhost:65535/auth/callback"];
  const bad = [
    "https://localhost:8080/auth/callback",
    "http://localhost/auth/callback",
    "http://localhost:0/auth/callback",
    "http://localhost:65536/auth/callback",
    "http://localhost:08080/auth/callback",
    "http://localhost:8080/auth/callback/",
    "http://localhost:8080/auth/callback?x=1",
    "http://localhost:8080/auth/callback#frag",
    "http://user:pw@localhost:8080/auth/callback",
    "http://localhost.evil.com:8080/auth/callback",
    "http://evil.com:8080/auth/callback",
    "http://127.0.0.2:8080/auth/callback",
    "http://[::1]:8080/auth/callback",
    "http://LOCALHOST:8080/auth/callback",
    "http://localhost:8080/AUTH/callback",
    "",
  ];
  for (const uri of good) test(`accepts ${uri}`, () => expect(isLoopbackCallback(uri)).toBe(true));
  for (const uri of bad) {
    test(`rejects ${JSON.stringify(uri)}`, async () => {
      expect(isLoopbackCallback(uri)).toBe(false);
      const res = await get(loginPath({ redirect_uri: uri }));
      expect(res.status).toBe(400);
      expect(res.headers.get("location")).toBeNull();
    });
  }
});

describe("GET /login", () => {
  test("redirects to Atlassian with a signed state", async () => {
    const res = await get(loginPath());
    expect(res.status).toBe(302);
    const loc = new URL(res.headers.get("location")!);
    expect(`${loc.origin}${loc.pathname}`).toBe(ATLASSIAN_AUTHORIZE_URL);
    const q = loc.searchParams;
    expect(q.get("audience")).toBe("api.atlassian.com");
    expect(q.get("client_id")).toBe("cid");
    expect(q.get("scope")).toBe(SCOPES.join(" "));
    expect(q.get("redirect_uri")).toBe(`${ORIGIN}/callback`);
    expect(q.get("response_type")).toBe("code");
    expect(q.get("prompt")).toBe("consent");
    expect(q.get("client_secret")).toBeNull();
    const payload = decodePayload(q.get("state")!);
    expect(payload).toEqual({ typ: "state", redirect_uri: CALLBACK, code_challenge: CHALLENGE, client_state: "client-state", exp: 1_800_000_000 + 600 });
  });

  test("rejects bad PKCE challenges", async () => {
    for (const code_challenge of ["", "short", `${CHALLENGE}+`, "a".repeat(129), "a".repeat(42)]) {
      expect((await get(loginPath({ code_challenge }))).status).toBe(400);
    }
    expect((await get(loginPath({ code_challenge: "a".repeat(128) }))).status).toBe(302);
    expect((await get(loginPath({ code_challenge_method: "plain" }))).status).toBe(400);
    expect((await get(loginPath({ code_challenge_method: "S256" }))).status).toBe(302);
  });

  test("rejects missing or oversized state", async () => {
    expect((await get(loginPath({ state: "" }))).status).toBe(400);
    expect((await get(loginPath({ state: "s".repeat(257) }))).status).toBe(400);
    expect((await get(loginPath({ state: "s".repeat(256) }))).status).toBe(302);
  });

  test("error page does not reflect request input", async () => {
    const res = await get(loginPath({ redirect_uri: "<script>alert(1)</script>" }));
    const html = await res.text();
    expect(html).not.toContain("<script>");
    expect(res.headers.get("content-type")).toContain("text/html");
  });
});

describe("GET /callback", () => {
  test("wraps the Atlassian code in a short-lived signed broker code", async () => {
    const d = deps();
    const signed = await login(d);
    const res = await get(`/callback?${new URLSearchParams({ code: "atl-code", state: signed })}`, d);
    expect(res.status).toBe(302);
    const loc = new URL(res.headers.get("location")!);
    expect(`${loc.origin}${loc.pathname}`).toBe(CALLBACK);
    expect(loc.searchParams.get("state")).toBe("client-state");
    expect([...loc.searchParams.keys()].sort()).toEqual(["code", "state"]);
    const payload = decodePayload(loc.searchParams.get("code")!);
    expect(payload).toEqual({ typ: "code", atlassian_code: "atl-code", code_challenge: CHALLENGE, exp: 1_800_000_000 + 120 });
    expect(d.calls).toHaveLength(0);
  });

  test("passes Atlassian errors back to Jolt with the client state", async () => {
    const signed = await login();
    const res = await get(`/callback?${new URLSearchParams({ error: "access_denied", error_description: "User said no", state: signed })}`);
    expect(res.status).toBe(302);
    const loc = new URL(res.headers.get("location")!);
    expect(loc.searchParams.get("error")).toBe("access_denied");
    expect(loc.searchParams.get("error_description")).toBe("User said no");
    expect(loc.searchParams.get("state")).toBe("client-state");
    expect(loc.searchParams.get("code")).toBeNull();
  });

  test("rejects missing, tampered, forged and expired state", async () => {
    const signed = await login();
    const [body, sig] = signed.split(".");
    const forged = await sign({ typ: "state", redirect_uri: CALLBACK, code_challenge: CHALLENGE, client_state: "x", exp: 9_999_999_999 }, "wrong-secret");
    const evil = await sign(
      { typ: "state", redirect_uri: "https://evil.example/auth/callback", code_challenge: CHALLENGE, client_state: "x", exp: 9_999_999_999 },
      env.BROKER_SIGNING_SECRET,
    );
    const tamperedBody = b64url(new TextEncoder().encode(JSON.stringify({ ...decodePayload(signed), redirect_uri: "http://localhost:9999/auth/callback" })));
    for (const state of ["", "garbage", `${body}.`, `${body}.${sig}x`, `${tamperedBody}.${sig}`, `${body}.${sig}.extra`, forged, evil]) {
      const res = await get(`/callback?${new URLSearchParams({ code: "c", state })}`);
      expect(res.status).toBe(400);
      expect(res.headers.get("location")).toBeNull();
    }
    const later = deps({ now: 1_800_000_000_000 + 601_000 });
    expect((await get(`/callback?${new URLSearchParams({ code: "c", state: signed })}`, later)).status).toBe(400);
    const withError = await get(`/callback?${new URLSearchParams({ error: "access_denied", state: "garbage" })}`);
    expect(withError.status).toBe(400);
  });

  test("a broker code cannot be replayed as a state", async () => {
    const code = await brokerCode();
    expect((await get(`/callback?${new URLSearchParams({ code: "c", state: code })}`)).status).toBe(400);
  });
});

describe("POST /token authorization_code", () => {
  test("verifies PKCE and exchanges the Atlassian code server-side", async () => {
    const d = deps({ reply: { access_token: "at-1", refresh_token: "rt-1", expires_in: 3600 } });
    const code = await brokerCode(d);
    const res = await postToken({ grant_type: "authorization_code", code, code_verifier: VERIFIER }, d);
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ access_token: "at-1", refresh_token: "rt-1", expires_in: 3600 });
    expect(res.headers.get("cache-control")).toBe("no-store");
    expect(d.calls).toEqual([
      {
        url: ATLASSIAN_TOKEN_URL,
        body: { grant_type: "authorization_code", code: "atl-code", redirect_uri: `${ORIGIN}/callback`, client_id: "cid", client_secret: "csecret" },
      },
    ]);
  });

  test("rejects a wrong code_verifier without calling Atlassian", async () => {
    const d = deps();
    const code = await brokerCode(d);
    const res = await postToken({ grant_type: "authorization_code", code, code_verifier: "x".repeat(43) }, d);
    expect(res.status).toBe(400);
    expect(await res.json()).toMatchObject({ error: "invalid_grant" });
    expect(d.calls).toHaveLength(0);
  });

  test("rejects malformed verifiers, missing codes, and state tokens posing as codes", async () => {
    const d = deps();
    const code = await brokerCode(d);
    const state = await login(d);
    expect((await postToken({ grant_type: "authorization_code", code, code_verifier: "short" }, d)).status).toBe(400);
    expect((await postToken({ grant_type: "authorization_code", code_verifier: VERIFIER }, d)).status).toBe(400);
    expect((await postToken({ grant_type: "authorization_code", code: state, code_verifier: VERIFIER }, d)).status).toBe(400);
    expect((await postToken({ grant_type: "authorization_code", code: `${code}x`, code_verifier: VERIFIER }, d)).status).toBe(400);
    expect(d.calls).toHaveLength(0);
  });

  test("rejects an expired broker code", async () => {
    const code = await brokerCode();
    const later = deps({ now: 1_800_000_000_000 + 121_000 });
    const res = await postToken({ grant_type: "authorization_code", code, code_verifier: VERIFIER }, later);
    expect(res.status).toBe(400);
    expect(later.calls).toHaveLength(0);
  });

  test("preserves Atlassian's error status and body", async () => {
    const d = deps({ status: 403, reply: { error: "invalid_grant", error_description: "used" } });
    const code = await brokerCode(d);
    const res = await postToken({ grant_type: "authorization_code", code, code_verifier: VERIFIER }, d);
    expect(res.status).toBe(403);
    expect(await res.json()).toEqual({ error: "invalid_grant", error_description: "used" });
  });

  test("returns 502 when Atlassian is unreachable", async () => {
    const d = deps({ fail: true });
    const code = await brokerCode(d);
    expect((await postToken({ grant_type: "authorization_code", code, code_verifier: VERIFIER }, d)).status).toBe(502);
  });
});

describe("POST /token refresh_token", () => {
  test("adds the client credentials and passes the response through", async () => {
    const d = deps({ reply: { access_token: "at-2", refresh_token: "rt-2", expires_in: 3600 } });
    const res = await postToken({ grant_type: "refresh_token", refresh_token: "rt-1", client_secret: "ignored" }, d);
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ access_token: "at-2", refresh_token: "rt-2", expires_in: 3600 });
    expect(d.calls).toEqual([{ url: ATLASSIAN_TOKEN_URL, body: { grant_type: "refresh_token", refresh_token: "rt-1", client_id: "cid", client_secret: "csecret" } }]);
  });

  test("preserves status for revoked refresh tokens", async () => {
    const d = deps({ status: 403, reply: { error: "invalid_grant" } });
    const res = await postToken({ grant_type: "refresh_token", refresh_token: "revoked" }, d);
    expect(res.status).toBe(403);
    expect(await res.json()).toEqual({ error: "invalid_grant" });
  });

  test("requires a refresh token", async () => {
    const d = deps();
    expect((await postToken({ grant_type: "refresh_token" }, d)).status).toBe(400);
    expect(d.calls).toHaveLength(0);
  });
});

describe("POST /token input handling", () => {
  test("rejects bad bodies and grant types", async () => {
    expect((await postToken("not json")).status).toBe(400);
    expect((await postToken("null")).status).toBe(400);
    const res = await postToken({ grant_type: "client_credentials" });
    expect(res.status).toBe(400);
    expect(await res.json()).toMatchObject({ error: "unsupported_grant_type" });
    expect((await postToken({ grant_type: "refresh_token", refresh_token: "x".repeat(20_000) })).status).toBe(413);
  });
});

test("pkceChallenge matches RFC 7636 appendix B", async () => {
  expect(await pkceChallenge(VERIFIER)).toBe(CHALLENGE);
});
