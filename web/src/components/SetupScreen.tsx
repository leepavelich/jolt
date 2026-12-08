import { AlertCircle, Check, Copy, ExternalLink, Eye, EyeOff, Play, Settings2, X, Zap } from "lucide-react";
import { useEffect, useState } from "react";
import { store } from "../lib/appStore";
import type { Me } from "../lib/types";

type Tab = "broker" | "direct";

function CopyButton({ text, label = "Copy" }: { text: string; label?: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <button
      className="btn btn-outline h-7 shrink-0 px-2 text-[12px]"
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          setCopied(true);
          setTimeout(() => setCopied(false), 1400);
        } catch {
          store.toast("error", "Clipboard unavailable");
        }
      }}
    >
      {copied ? <Check size={13} strokeWidth={2} className="text-ok" /> : <Copy size={13} strokeWidth={1.5} />}
      {copied ? "Copied" : label}
    </button>
  );
}

function Step({ n, title, children }: { n: number; title: string; children: React.ReactNode }) {
  return (
    <div className="flex gap-3">
      <div className="num mt-px flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-accent-soft text-[11px] font-semibold text-accent-strong">
        {n}
      </div>
      <div className="min-w-0 flex-1">
        <div className="mb-1.5 text-[13px] font-medium">{title}</div>
        {children}
      </div>
    </div>
  );
}

function CodeLine({ value }: { value: string }) {
  return (
    <div className="flex items-start gap-2">
      <pre className="min-w-0 flex-1 overflow-x-auto whitespace-pre-wrap break-all rounded-md border border-line bg-bg px-2.5 py-1.5 font-mono text-[11.5px] text-fg/90">
        {value}
      </pre>
      <CopyButton text={value} />
    </div>
  );
}

function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

function brokerUrlError(url: string): string | null {
  try {
    const u = new URL(url);
    if (u.protocol === "https:" || (u.protocol === "http:" && ["localhost", "127.0.0.1"].includes(u.hostname))) return null;
  } catch {
    /* fall through */
  }
  return "Enter a full https:// URL";
}

function AtlassianMark() {
  return (
    <svg width="15" height="15" viewBox="0 0 24 24" aria-hidden fill="currentColor">
      <path d="M7.1 11.3c-.3-.4-.9-.4-1.1.1L1.1 21.1c-.2.5.1 1 .6 1h6.8c.3 0 .5-.1.6-.4 1.5-3 .6-7.6-2-10.4ZM11.6 2.4c-2.7 4.3-2.6 9.1-.8 12.7l3.3 6.6c.1.3.4.4.6.4h6.8c.5 0 .9-.5.6-1L12.7 2.4c-.2-.5-.9-.5-1.1 0Z" />
    </svg>
  );
}

function FieldLabel({ htmlFor, children }: { htmlFor: string; children: React.ReactNode }) {
  return (
    <label htmlFor={htmlFor} className="mb-1 block text-[12px] font-medium text-muted">
      {children}
    </label>
  );
}

function SignInPanel({ me, onConfigure }: { me: Me; onConfigure: () => void }) {
  const viaBroker = me.authMode === "broker";
  return (
    <>
      <div className="mb-1 text-[15px] font-semibold">Sign in</div>
      <p className="mb-5 text-[12.5px] text-muted">Connect your Atlassian account to load your Jira boards.</p>
      <button className="btn btn-primary h-9 w-full justify-center text-[13px]" onClick={() => (window.location.href = "/auth/login")}>
        <AtlassianMark />
        Sign in with Atlassian
      </button>
      <p className="mt-2.5 text-center text-[11.5px] text-muted">
        Uses your Atlassian account — company SSO (Google, Okta, Microsoft) works automatically.
      </p>
      <div className="mt-5 flex items-center gap-2 border-t border-line pt-3.5 text-[11.5px] text-muted">
        <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-ok" aria-hidden />
        <span className="min-w-0 flex-1 truncate">
          {viaBroker ? (
            <>
              Connected via SSO Broker · <span className="font-mono text-fg/80">{hostOf(me.authBrokerUrl)}</span>
            </>
          ) : (
            "Connected via Direct Atlassian OAuth"
          )}
        </span>
        {me.canConfigureAuth && (
          <button className="btn btn-ghost -mr-1.5 h-6 shrink-0 px-1.5 text-[11.5px]" onClick={onConfigure}>
            <Settings2 size={12} strokeWidth={1.75} />
            Change settings
          </button>
        )}
      </div>
    </>
  );
}

function ConfigPanel({ me, onSaved, onCancel }: { me: Me; onSaved: () => void; onCancel: (() => void) | null }) {
  const [tab, setTab] = useState<Tab>(me.authMode === "direct" ? "direct" : "broker");
  const [brokerUrl, setBrokerUrl] = useState(me.authBrokerUrl);
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [showSecret, setShowSecret] = useState(false);
  const [busy, setBusy] = useState<"save" | "clear" | null>(null);
  const [touched, setTouched] = useState(false);
  const locked = !me.canConfigureAuth;
  const trimmedBroker = brokerUrl.trim();
  const brokerError = touched && trimmedBroker ? brokerUrlError(trimmedBroker) : null;
  const canSave =
    !locked && busy === null && (tab === "broker" ? !!trimmedBroker && !brokerUrlError(trimmedBroker) : !!clientId.trim() && !!clientSecret.trim());

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (!canSave) return;
    setBusy("save");
    const ok = await store.saveAuthConfig(
      tab === "broker" ? { mode: "broker", brokerUrl: trimmedBroker } : { mode: "direct", clientId: clientId.trim(), clientSecret: clientSecret.trim() },
    );
    setBusy(null);
    if (ok) onSaved();
  };

  const reset = async () => {
    setBusy("clear");
    const ok = await store.saveAuthConfig({ mode: "clear" });
    setBusy(null);
    if (ok) onSaved();
  };

  const tabClass = (t: Tab) =>
    `h-6 flex-1 rounded-[5px] text-[12px] font-medium transition-colors ${
      tab === t ? "bg-surface text-fg shadow-[0_0_0_1px_var(--line)]" : "text-muted hover:text-fg"
    }`;

  return (
    <form onSubmit={save}>
      <div className="mb-1 text-[15px] font-semibold">{onCancel ? "Connection settings" : "Connect Atlassian"}</div>
      <p className="mb-4 text-[12.5px] text-muted">Choose how Jolt signs people in. Saved instantly — no restart.</p>

      <div role="tablist" aria-label="Connection mode" className="mb-4 flex gap-0.5 rounded-md border border-line bg-bg p-0.5">
        <button type="button" role="tab" aria-selected={tab === "broker"} className={tabClass("broker")} onClick={() => setTab("broker")}>
          SSO Broker
        </button>
        <button type="button" role="tab" aria-selected={tab === "direct"} className={tabClass("direct")} onClick={() => setTab("direct")}>
          Direct OAuth
        </button>
      </div>

      {tab === "broker" ? (
        <div className="space-y-3.5">
          <p className="text-[12.5px] text-muted">
            Point Jolt at a shared Cloudflare Worker broker so anyone on your team gets 1-click Atlassian SSO without holding a client
            secret locally.
          </p>
          <div>
            <FieldLabel htmlFor="broker-url">Broker URL</FieldLabel>
            <input
              id="broker-url"
              type="url"
              inputMode="url"
              autoComplete="off"
              spellCheck={false}
              className="field font-mono text-[12px]"
              placeholder="https://jolt-auth.your-subdomain.workers.dev"
              value={brokerUrl}
              onChange={(e) => setBrokerUrl(e.target.value)}
              onBlur={() => setTouched(true)}
              disabled={locked}
              autoFocus={!locked}
            />
            {brokerError && <div className="mt-1 text-[11.5px] text-danger">{brokerError}</div>}
          </div>
          <details className="group rounded-md border border-line bg-bg px-3 py-2 text-[12px]">
            <summary className="cursor-pointer select-none text-muted marker:text-faint hover:text-fg">How to deploy your own free broker (2 min)</summary>
            <div className="mt-2.5 space-y-2">
              <CodeLine value="cd broker && bun install && bunx wrangler deploy" />
              <CodeLine value={"bunx wrangler secret put ATLASSIAN_CLIENT_ID\nbunx wrangler secret put ATLASSIAN_CLIENT_SECRET\nopenssl rand -base64 48 | bunx wrangler secret put BROKER_SIGNING_SECRET"} />
              <p className="text-[11.5px] text-muted">
                Set your Atlassian app's callback URL to <span className="font-mono text-fg">https://&lt;worker-host&gt;/callback</span> and enable{" "}
                <span className="font-medium text-fg">Distribution → Sharing</span> so teammates can sign in too.
              </p>
            </div>
          </details>
        </div>
      ) : (
        <div className="space-y-4">
          <Step n={1} title="Create an OAuth 2.0 (3LO) app">
            <a
              href="https://developer.atlassian.com/console/myapps/"
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1 text-[12.5px] text-accent-strong hover:underline"
            >
              developer.atlassian.com/console/myapps <ExternalLink size={12} strokeWidth={1.5} />
            </a>
            <div className="mt-2 mb-1 text-[12px] text-muted">Authorization → OAuth 2.0 (3LO) → Callback URL</div>
            <CodeLine value={me.callbackUrl} />
          </Step>
          <Step n={2} title="Add scopes (Permissions → Jira API)">
            <div className="mb-2 flex flex-wrap gap-1">
              {me.requiredScopes.map((s) => (
                <span key={s} className="rounded border border-line bg-bg px-1.5 py-px font-mono text-[11px] text-muted">
                  {s}
                </span>
              ))}
            </div>
            <CopyButton text={me.requiredScopes.join(" ")} label="Copy all scopes" />
          </Step>
          <Step n={3} title="Paste the app's credentials (Settings)">
            <div className="space-y-2.5">
              <div>
                <FieldLabel htmlFor="client-id">Client ID</FieldLabel>
                <input
                  id="client-id"
                  autoComplete="off"
                  spellCheck={false}
                  className="field font-mono text-[12px]"
                  value={clientId}
                  onChange={(e) => setClientId(e.target.value)}
                  disabled={locked}
                />
              </div>
              <div>
                <FieldLabel htmlFor="client-secret">Client secret</FieldLabel>
                <div className="relative">
                  <input
                    id="client-secret"
                    type={showSecret ? "text" : "password"}
                    autoComplete="new-password"
                    spellCheck={false}
                    className="field pr-8 font-mono text-[12px]"
                    value={clientSecret}
                    onChange={(e) => setClientSecret(e.target.value)}
                    disabled={locked}
                  />
                  <button
                    type="button"
                    className="absolute top-1/2 right-1 flex h-6 w-6 -translate-y-1/2 items-center justify-center rounded text-muted hover:bg-hover hover:text-fg"
                    onClick={() => setShowSecret((v) => !v)}
                    aria-label={showSecret ? "Hide client secret" : "Show client secret"}
                    aria-pressed={showSecret}
                  >
                    {showSecret ? <EyeOff size={13} strokeWidth={1.75} /> : <Eye size={13} strokeWidth={1.75} />}
                  </button>
                </div>
              </div>
            </div>
          </Step>
        </div>
      )}

      {locked && (
        <div className="mt-4 rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-[12px] text-warn">
          Sign-in settings are managed by whoever runs this Jolt server.
        </div>
      )}

      <div className="mt-5 flex items-center gap-2">
        {onCancel && me.canConfigureAuth && (
          <button type="button" className="btn btn-ghost h-8 text-danger hover:text-danger disabled:opacity-50" disabled={busy !== null} onClick={reset}>
            {busy === "clear" ? "Resetting…" : "Reset"}
          </button>
        )}
        <div className="flex-1" />
        {onCancel && (
          <button type="button" className="btn btn-outline h-8 disabled:opacity-50" disabled={busy !== null} onClick={onCancel}>
            Cancel
          </button>
        )}
        <button type="submit" className="btn btn-primary h-8 disabled:opacity-50" disabled={!canSave}>
          {busy === "save" ? "Saving…" : "Save & Continue"}
        </button>
      </div>
    </form>
  );
}

export function SetupScreen({ me }: { me: Me }) {
  const [starting, setStarting] = useState(false);
  const [editing, setEditing] = useState(false);
  const [authError, setAuthError] = useState<string | null>(() => {
    const params = new URLSearchParams(window.location.search);
    return params.get("error");
  });
  useEffect(() => {
    if (window.location.search.includes("error=")) {
      window.history.replaceState({}, "", window.location.pathname);
    }
  }, []);
  const showConfig = !me.oauthConfigured || editing;

  return (
    <div className="flex h-full items-start justify-center overflow-y-auto bg-bg px-4 py-[8vh]">
      <div className="w-full max-w-[520px]">
        <div className="mb-6 flex items-center gap-2.5">
          <div className="flex h-8 w-8 items-center justify-center rounded-lg bg-accent">
            <Zap size={17} strokeWidth={2} className="text-white" fill="currentColor" />
          </div>
          <div>
            <div className="text-[16px] font-semibold tracking-tight">Jolt</div>
            <div className="text-[12px] text-muted">Jira at the speed of thought</div>
          </div>
        </div>

        {authError && (
          <div className="mb-3 flex items-start gap-2.5 rounded-lg border border-danger/40 bg-danger/10 px-3.5 py-2.5 text-[12.5px] text-danger">
            <AlertCircle size={15} strokeWidth={1.75} className="mt-0.5 shrink-0" />
            <div className="min-w-0 flex-1">{authError}</div>
            <button className="btn-icon h-5 w-5 shrink-0 text-danger/80 hover:text-danger" onClick={() => setAuthError(null)} aria-label="Dismiss error">
              <X size={13} />
            </button>
          </div>
        )}

        <div className="pop p-6">
          {showConfig ? (
            <ConfigPanel
              key={me.authMode}
              me={me}
              onSaved={() => setEditing(false)}
              onCancel={me.oauthConfigured ? () => setEditing(false) : null}
            />
          ) : (
            <SignInPanel me={me} onConfigure={() => setEditing(true)} />
          )}
        </div>

        {me.demoMode && (
          <div className="pop mt-3 flex items-center gap-3 p-4">
            <div className="min-w-0 flex-1">
              <div className="text-[13px] font-medium">Just looking?</div>
              <div className="text-[12px] text-muted">Try every feature against a realistic in-memory Jira.</div>
            </div>
            <button
              className="btn btn-primary h-8"
              disabled={starting}
              onClick={async () => {
                setStarting(true);
                await store.startDemo();
                setStarting(false);
              }}
            >
              <Play size={13} strokeWidth={2} fill="currentColor" />
              {starting ? "Launching…" : "Launch Interactive Demo"}
            </button>
          </div>
        )}
      </div>
    </div>
  );
}
