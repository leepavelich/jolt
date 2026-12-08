import { AlertCircle, Check, Copy, ExternalLink, Play, X, Zap } from "lucide-react";
import { useEffect, useState } from "react";
import { store } from "../lib/appStore";
import type { Me } from "../lib/types";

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

export function SetupScreen({ me }: { me: Me }) {
  const [starting, setStarting] = useState(false);
  const [authError, setAuthError] = useState<string | null>(() => {
    const params = new URLSearchParams(window.location.search);
    return params.get("error");
  });
  useEffect(() => {
    if (window.location.search.includes("error=")) {
      window.history.replaceState({}, "", window.location.pathname);
    }
  }, []);
  const env = "ATLASSIAN_CLIENT_ID=your-client-id\nATLASSIAN_CLIENT_SECRET=your-client-secret";
  const scopes = me.requiredScopes.join(" ");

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
          {me.oauthConfigured ? (
            <>
              <div className="mb-1 text-[15px] font-semibold">Sign in</div>
              <p className="mb-5 text-[12.5px] text-muted">Connect your Atlassian account to load your Jira boards.</p>
              <button className="btn btn-primary h-9 w-full justify-center text-[13px]" onClick={() => (window.location.href = "/auth/login")}>
                <svg width="15" height="15" viewBox="0 0 24 24" aria-hidden fill="currentColor">
                  <path d="M7.1 11.3c-.3-.4-.9-.4-1.1.1L1.1 21.1c-.2.5.1 1 .6 1h6.8c.3 0 .5-.1.6-.4 1.5-3 .6-7.6-2-10.4ZM11.6 2.4c-2.7 4.3-2.6 9.1-.8 12.7l3.3 6.6c.1.3.4.4.6.4h6.8c.5 0 .9-.5.6-1L12.7 2.4c-.2-.5-.9-.5-1.1 0Z" />
                </svg>
                Sign in with Atlassian
              </button>
            </>
          ) : (
            <>
              <div className="mb-1 text-[15px] font-semibold">Connect Atlassian</div>
              <p className="mb-5 text-[12.5px] text-muted">
                Jolt talks to Jira Cloud through your own OAuth 2.0 (3LO) app. Takes about two minutes.
              </p>
              <div className="space-y-5">
                <Step n={1} title="Create an OAuth 2.0 integration">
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
                <Step n={2} title="Add these scopes (Permissions → Jira API, classic + granular)">
                  <div className="mb-2 flex flex-wrap gap-1">
                    {me.requiredScopes.map((s) => (
                      <span key={s} className="rounded border border-line bg-bg px-1.5 py-px font-mono text-[11px] text-muted">
                        {s}
                      </span>
                    ))}
                  </div>
                  <CopyButton text={scopes} label="Copy all scopes" />
                </Step>
                <Step n={3} title="Add credentials to .env and restart Jolt">
                  <CodeLine value={env} />
                </Step>
              </div>
            </>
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
