import { Check, ChevronDown, Copy, ExternalLink, Pencil, Send, X } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { store, useIsPending, useStore } from "../lib/appStore";
import { isModEnter, modKey } from "../lib/keys";
import type { Comment, Issue, Transition } from "../lib/types";
import { dateTime, relativeTime } from "../lib/time";
import { Markdown } from "./Markdown";
import { AssigneePopover, PriorityPopover, SprintPopover, StatusPopover } from "./pickers";
import { Avatar, formatCost, IssueTypeIcon, Kbd, PriorityIcon, StatusDot } from "./ui";

const transitionsCache = new Map<string, Transition[]>();
const commentsCache = new Map<string, Comment[]>();

export function IssueDrawer() {
  const key = useStore((s) => s.drawerKey);
  const issue = useStore((s) => (key && s.activeBoardId != null ? s.boardCache.get(s.activeBoardId)?.issues.get(key) : undefined));
  if (!key) return null;
  if (!issue) {
    return (
      <aside className="anim-drawer fixed top-0 right-0 bottom-0 z-30 flex w-[min(560px,100vw)] items-center justify-center border-l border-line bg-surface text-muted shadow-pop">
        <div className="text-center">
          <div className="mb-2 text-[13px]">{key} isn't on this board.</div>
          <button className="btn btn-outline mx-auto" onClick={() => store.openDrawer(null)}>
            Close
          </button>
        </div>
      </aside>
    );
  }
  return <DrawerBody key={key} issue={issue} />;
}

function Label({ children }: { children: React.ReactNode }) {
  return <div className="flex h-[30px] items-center text-[12px] text-muted">{children}</div>;
}

function ValueButton({ onClick, children, title }: { onClick?: (e: React.MouseEvent<HTMLElement>) => void; children: React.ReactNode; title?: string }) {
  return (
    <button
      onClick={onClick}
      title={title}
      className="group flex h-[30px] w-full min-w-0 items-center gap-2 rounded-[6px] px-2 text-left text-[12.5px] hover:bg-hover"
    >
      {children}
      <ChevronDown size={12} strokeWidth={1.5} className="ml-auto shrink-0 text-faint opacity-0 group-hover:opacity-100" />
    </button>
  );
}

type Pop = "status" | "sprint" | "assignee" | "priority";

function DrawerBody({ issue }: { issue: Issue }) {
  const pending = useIsPending(issue.key);
  const sprints = useStore((s) => (s.activeBoardId != null ? s.boardCache.get(s.activeBoardId)?.sprints : undefined));
  const costField = useStore((s) => (s.activeBoardId != null ? s.boardCache.get(s.activeBoardId)?.board.costEstimateField : undefined));
  const [pop, setPop] = useState<{ kind: Pop; el: HTMLElement } | null>(null);
  const [transitions, setTransitions] = useState<Transition[] | null>(() => transitionsCache.get(`${issue.key}:${issue.statusId}`) ?? null);
  const [copied, setCopied] = useState(false);
  const close = () => setPop(null);
  const open = (kind: Pop) => (e: React.MouseEvent<HTMLElement>) => setPop({ kind, el: e.currentTarget });

  useEffect(() => {
    const cacheKey = `${issue.key}:${issue.statusId}`;
    if (transitionsCache.has(cacheKey)) {
      setTransitions(transitionsCache.get(cacheKey)!);
      return;
    }
    let alive = true;
    store.api
      .transitions(issue.key)
      .then((r) => {
        transitionsCache.set(cacheKey, r.transitions ?? []);
        if (alive) setTransitions(r.transitions ?? []);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [issue.key, issue.statusId]);

  const sprint = sprints?.find((s) => s.id === issue.sprintId);

  return (
    <aside
      className="anim-drawer fixed top-0 right-0 bottom-0 z-30 flex w-[min(560px,100vw)] flex-col border-l border-line bg-surface shadow-pop"
      aria-label={`Issue ${issue.key}`}
    >
      <header className="flex h-[46px] shrink-0 items-center gap-2 border-b border-line px-3">
        <IssueTypeIcon type={issue.issueType} />
        <button
          className="issue-key flex items-center gap-1 rounded px-1 py-0.5 text-muted hover:bg-hover hover:text-fg"
          title="Copy key"
          onClick={() => {
            void navigator.clipboard?.writeText(issue.key).then(() => {
              setCopied(true);
              setTimeout(() => setCopied(false), 1200);
            });
          }}
        >
          {issue.key}
          {copied ? <Check size={12} className="text-ok" /> : <Copy size={11} strokeWidth={1.5} className="opacity-60" />}
        </button>
        {pending && (
          <span className="flex items-center gap-1.5 text-[11.5px] text-muted">
            <span className="pending-dot relative!" /> Saving to Jira…
          </span>
        )}
        <span className="flex-1" />
        {issue.url && (
          <a href={issue.url} target="_blank" rel="noopener noreferrer" className="btn btn-ghost h-7 px-2 text-[12px]">
            Open in Jira <ExternalLink size={12} strokeWidth={1.5} /> <Kbd>O</Kbd>
          </a>
        )}
        <button className="btn btn-ghost h-7 px-1.5" onClick={() => store.openDrawer(null)} title="Close (Esc)">
          <X size={15} strokeWidth={1.5} />
        </button>
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="px-5 pt-4 pb-2">
          <SummaryEditor issue={issue} />
        </div>

        <div className="grid grid-cols-[110px_1fr] gap-x-2 gap-y-0.5 px-5 py-2">
          <Label>Status</Label>
          <ValueButton onClick={open("status")}>
            <StatusDot category={issue.statusCategory} />
            <span className="truncate">{issue.statusName}</span>
          </ValueButton>

          <Label>Sprint</Label>
          <ValueButton onClick={open("sprint")}>
            {sprint ? (
              <>
                <span className={`h-1.5 w-1.5 rounded-full ${sprint.state === "active" ? "bg-ok" : "bg-faint"}`} />
                <span className="truncate">{sprint.name}</span>
              </>
            ) : (
              <span className="text-muted">Backlog</span>
            )}
          </ValueButton>

          <Label>Assignee</Label>
          <ValueButton onClick={open("assignee")}>
            <Avatar user={issue.assignee} size={18} />
            <span className={`truncate ${issue.assignee ? "" : "text-muted"}`}>{issue.assignee?.displayName ?? "Unassigned"}</span>
          </ValueButton>

          <Label>Story points</Label>
          <PointsField issue={issue} />

          {(costField || issue.costEstimate != null) && (
            <>
              <Label>Cost estimate</Label>
              <CostField issue={issue} />
            </>
          )}

          <Label>Priority</Label>
          <ValueButton onClick={open("priority")}>
            <PriorityIcon priority={issue.priority} />
            <span className="truncate">{issue.priority || "None"}</span>
          </ValueButton>

          <Label>Labels</Label>
          <LabelsField issue={issue} />

          <Label>Epic</Label>
          <div className="flex h-[30px] items-center gap-2 px-2 text-[12.5px]">
            {issue.epicName || issue.epicKey ? (
              <>
                <span className="h-1.5 w-1.5 rounded-full bg-[#a78bfa]" />
                <span className="truncate">{issue.epicName || issue.epicKey}</span>
                {issue.epicKey && issue.epicName && <span className="issue-key text-faint">{issue.epicKey}</span>}
              </>
            ) : (
              <span className="text-faint">None</span>
            )}
          </div>

          <Label>Reporter</Label>
          <div className="flex h-[30px] items-center gap-2 px-2 text-[12.5px]">
            <Avatar user={issue.reporter} size={18} />
            <span className="truncate">{issue.reporter?.displayName ?? "—"}</span>
          </div>

          <Label>Updated</Label>
          <div className="flex h-[30px] items-center px-2 text-[12.5px] text-muted" title={dateTime(issue.updatedAt)}>
            {relativeTime(issue.updatedAt)}
            {issue.createdAt && <span className="ml-2 text-faint">· created {dateTime(issue.createdAt)}</span>}
          </div>
        </div>

        <div className="mx-5 my-3 h-px bg-line" />
        <DescriptionEditor issue={issue} />
        <div className="mx-5 my-3 h-px bg-line" />
        <Comments issueKey={issue.key} />
      </div>

      {pop?.kind === "status" && <StatusPopover anchor={pop.el} onClose={close} issue={issue} transitions={transitions} />}
      {pop?.kind === "sprint" && <SprintPopover anchor={pop.el} onClose={close} keys={[issue.key]} currentId={issue.sprintId} />}
      {pop?.kind === "assignee" && <AssigneePopover anchor={pop.el} onClose={close} issue={issue} />}
      {pop?.kind === "priority" && <PriorityPopover anchor={pop.el} onClose={close} issue={issue} />}
    </aside>
  );
}

function useAutoSize(ref: React.RefObject<HTMLTextAreaElement | null>, value: string) {
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "0px";
    el.style.height = `${el.scrollHeight}px`;
  }, [ref, value]);
}

function SummaryEditor({ issue }: { issue: Issue }) {
  const [value, setValue] = useState(issue.summary);
  const [focused, setFocused] = useState(false);
  const ref = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    if (!focused) setValue(issue.summary);
  }, [issue.summary, focused]);
  useAutoSize(ref, value);
  const save = () => {
    const next = value.replace(/\s+/g, " ").trim();
    if (!next) {
      setValue(issue.summary);
      return;
    }
    if (next !== issue.summary) void store.updateIssue(issue.key, { summary: next });
  };
  return (
    <textarea
      ref={ref}
      rows={1}
      value={value}
      onChange={(e) => setValue(e.target.value)}
      onFocus={() => setFocused(true)}
      onBlur={() => {
        setFocused(false);
        save();
      }}
      onKeyDown={(e) => {
        if (e.key === "Enter" && !e.shiftKey) {
          e.preventDefault();
          e.currentTarget.blur();
        } else if (e.key === "Escape") {
          e.preventDefault();
          e.stopPropagation();
          setValue(issue.summary);
          requestAnimationFrame(() => ref.current?.blur());
        }
      }}
      className="-mx-1.5 w-[calc(100%+12px)] resize-none overflow-hidden rounded-[6px] border border-transparent bg-transparent px-1.5 py-1 text-[17px] leading-[1.35] font-semibold tracking-tight outline-none hover:border-line focus:border-accent focus:bg-bg"
    />
  );
}

function PointsField({ issue }: { issue: Issue }) {
  const [value, setValue] = useState(issue.storyPoints == null ? "" : String(issue.storyPoints));
  const [focused, setFocused] = useState(false);
  useEffect(() => {
    if (!focused) setValue(issue.storyPoints == null ? "" : String(issue.storyPoints));
  }, [issue.storyPoints, focused]);
  const save = () => {
    const t = value.trim();
    const next = t === "" ? null : Number(t);
    if (next !== null && (!Number.isFinite(next) || next < 0)) {
      setValue(issue.storyPoints == null ? "" : String(issue.storyPoints));
      return;
    }
    if (next !== issue.storyPoints) void store.updateIssue(issue.key, { storyPoints: next });
  };
  return (
    <input
      type="number"
      min={0}
      step="any"
      inputMode="decimal"
      placeholder="None"
      value={value}
      onFocus={(e) => {
        setFocused(true);
        e.currentTarget.select();
      }}
      onChange={(e) => setValue(e.target.value)}
      onBlur={() => {
        setFocused(false);
        save();
      }}
      onKeyDown={(e) => {
        if (e.key === "Enter") e.currentTarget.blur();
        else if (e.key === "Escape") {
          e.preventDefault();
          e.stopPropagation();
          setValue(issue.storyPoints == null ? "" : String(issue.storyPoints));
          const el = e.currentTarget;
          requestAnimationFrame(() => el.blur());
        }
      }}
      className="num h-[30px] w-full rounded-[6px] border border-transparent bg-transparent px-2 text-[12.5px] outline-none placeholder:text-faint hover:bg-hover focus:border-accent focus:bg-bg"
    />
  );
}

function parseEstimate(text: string): number | null | undefined {
  const t = text.replace(/[$,\s]/g, "");
  if (t === "") return null;
  const n = Number(t);
  return Number.isFinite(n) && n >= 0 ? n : undefined;
}

function CostField({ issue }: { issue: Issue }) {
  const display = (n: number | null) => (n == null ? "" : formatCost(n).slice(1));
  const [value, setValue] = useState(display(issue.costEstimate));
  const [focused, setFocused] = useState(false);
  useEffect(() => {
    if (!focused) setValue(display(issue.costEstimate));
  }, [issue.costEstimate, focused]);
  const save = () => {
    const next = parseEstimate(value);
    if (next === undefined) {
      setValue(display(issue.costEstimate));
      return;
    }
    if (next !== issue.costEstimate) void store.updateIssue(issue.key, { costEstimate: next });
    else setValue(display(next));
  };
  return (
    <div className="relative">
      <span className={`pointer-events-none absolute top-0 left-2 flex h-[30px] items-center font-mono text-[12.5px] ${issue.costEstimate == null && !focused ? "text-faint" : "text-ok"}`}>
        $
      </span>
      <input
        type="text"
        inputMode="decimal"
        aria-label="Cost estimate"
        placeholder="None"
        value={value}
        onFocus={(e) => {
          setFocused(true);
          setValue(issue.costEstimate == null ? "" : String(issue.costEstimate));
          const el = e.currentTarget;
          requestAnimationFrame(() => el.select());
        }}
        onChange={(e) => setValue(e.target.value)}
        onBlur={() => {
          setFocused(false);
          save();
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter") e.currentTarget.blur();
          else if (e.key === "Escape") {
            e.preventDefault();
            e.stopPropagation();
            setValue(issue.costEstimate == null ? "" : String(issue.costEstimate));
            const el = e.currentTarget;
            requestAnimationFrame(() => el.blur());
          }
        }}
        className="num h-[30px] w-full rounded-[6px] border border-transparent bg-transparent pr-2 pl-[22px] font-mono text-[12.5px] tabular-nums outline-none placeholder:font-sans placeholder:text-faint hover:bg-hover focus:border-accent focus:bg-bg"
      />
    </div>
  );
}

function LabelsField({ issue }: { issue: Issue }) {
  const [adding, setAdding] = useState(false);
  const [value, setValue] = useState("");
  const add = () => {
    const parts = value
      .split(/[\s,]+/)
      .map((p) => p.trim())
      .filter(Boolean);
    setValue("");
    const next = [...new Set([...issue.labels, ...parts])];
    if (next.length !== issue.labels.length) void store.updateIssue(issue.key, { labels: next });
  };
  return (
    <div className="flex min-h-[30px] flex-wrap items-center gap-1 px-2 py-1">
      {issue.labels.map((l) => (
        <span key={l} className="group inline-flex h-[22px] items-center gap-1 rounded-[5px] bg-raised pr-1 pl-1.5 text-[11.5px] text-fg/90">
          {l}
          <button
            className="text-faint hover:text-danger"
            title={`Remove ${l}`}
            onClick={() => void store.updateIssue(issue.key, { labels: issue.labels.filter((x) => x !== l) })}
          >
            <X size={11} />
          </button>
        </span>
      ))}
      {adding ? (
        <input
          autoFocus
          value={value}
          onChange={(e) => setValue(e.target.value)}
          onBlur={() => {
            add();
            setAdding(false);
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              add();
            } else if (e.key === "Escape") {
              e.preventDefault();
              e.stopPropagation();
              setValue("");
              setAdding(false);
            } else if (e.key === "Backspace" && !value && issue.labels.length) {
              void store.updateIssue(issue.key, { labels: issue.labels.slice(0, -1) });
            }
          }}
          placeholder="label"
          className="h-[22px] w-[110px] rounded-[5px] border border-accent bg-bg px-1.5 text-[11.5px] outline-none"
        />
      ) : (
        <button className="h-[22px] rounded-[5px] px-1.5 text-[11.5px] text-faint hover:bg-hover hover:text-fg" onClick={() => setAdding(true)}>
          + Add
        </button>
      )}
    </div>
  );
}

function DescriptionEditor({ issue }: { issue: Issue }) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(issue.descriptionMd);
  const ref = useRef<HTMLTextAreaElement>(null);
  useAutoSize(ref, editing ? draft : "");
  const start = () => {
    setDraft(issue.descriptionMd);
    setEditing(true);
    requestAnimationFrame(() => ref.current?.focus());
  };
  const save = () => {
    if (draft !== issue.descriptionMd) void store.updateIssue(issue.key, { descriptionMd: draft });
    setEditing(false);
  };
  return (
    <div className="px-5">
      <div className="mb-2 flex items-center gap-2">
        <span className="text-[12px] font-medium text-muted">Description</span>
        <span className="flex-1" />
        {editing ? (
          <>
            <button className="btn btn-ghost h-6 px-2 text-[12px]" onClick={() => setEditing(false)}>
              Cancel
            </button>
            <button className="btn btn-primary h-6 px-2 text-[12px]" onClick={save}>
              Save <span className="opacity-70">{modKey}↵</span>
            </button>
          </>
        ) : (
          <button className="btn btn-ghost h-6 px-1.5 text-[12px]" onClick={start} title="Edit description">
            <Pencil size={12} strokeWidth={1.5} /> Edit
          </button>
        )}
      </div>
      {editing ? (
        <textarea
          ref={ref}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (isModEnter(e)) {
              e.preventDefault();
              save();
            } else if (e.key === "Escape") {
              e.preventDefault();
              e.stopPropagation();
              setEditing(false);
            }
          }}
          placeholder="Write in Markdown…"
          className="min-h-[140px] w-full resize-none rounded-[6px] border border-accent bg-bg px-3 py-2 font-mono text-[12.5px] leading-[1.6] outline-none"
        />
      ) : issue.descriptionMd.trim() ? (
        <div onDoubleClick={start}>
          <Markdown source={issue.descriptionMd} />
        </div>
      ) : (
        <button onClick={start} className="w-full rounded-[6px] border border-dashed border-line px-3 py-3 text-left text-[12.5px] text-faint hover:border-line-strong">
          Add a description…
        </button>
      )}
    </div>
  );
}

function Comments({ issueKey }: { issueKey: string }) {
  const [comments, setComments] = useState<Comment[] | null>(() => commentsCache.get(issueKey) ?? null);
  const [error, setError] = useState("");
  const [draft, setDraft] = useState("");
  const me = useStore((s) => s.me?.user ?? null);
  const ref = useRef<HTMLTextAreaElement>(null);
  useAutoSize(ref, draft);

  useEffect(() => {
    let alive = true;
    store.api
      .comments(issueKey)
      .then((r) => {
        const list = r.comments ?? [];
        commentsCache.set(issueKey, list);
        if (alive) {
          setComments(list);
          setError("");
        }
      })
      .catch((e: Error) => alive && setError(e.message));
    return () => {
      alive = false;
    };
  }, [issueKey]);

  const post = async () => {
    const body = draft.trim();
    if (!body) return;
    const tempId = `tmp-${Date.now()}`;
    const now = new Date().toISOString();
    const optimistic: Comment = { id: tempId, author: me, bodyMd: body, createdAt: now, updatedAt: now };
    setDraft("");
    setComments((c) => [...(c ?? []), optimistic]);
    try {
      const { comment } = await store.api.addComment(issueKey, body);
      setComments((c) => {
        const next = (c ?? []).map((x) => (x.id === tempId ? comment : x));
        commentsCache.set(issueKey, next);
        return next;
      });
    } catch (e) {
      setComments((c) => (c ?? []).filter((x) => x.id !== tempId));
      setDraft(body);
      store.toast("error", "Couldn't post comment", (e as Error).message);
    }
  };

  return (
    <div className="px-5 pb-8">
      <div className="mb-3 flex items-center gap-2 text-[12px] font-medium text-muted">
        Comments
        {comments && <span className="num text-faint">{comments.length}</span>}
      </div>
      {comments === null && !error && (
        <div className="space-y-3">
          {[0, 1].map((i) => (
            <div key={i} className="flex gap-2.5">
              <div className="skeleton h-6 w-6 rounded-full!" />
              <div className="flex-1 space-y-1.5">
                <div className="skeleton h-3 w-28" />
                <div className="skeleton h-3 w-4/5" />
              </div>
            </div>
          ))}
        </div>
      )}
      {error && <div className="mb-3 text-[12px] text-danger">Couldn't load comments: {error}</div>}
      <div className="space-y-4">
        {comments?.map((c) => (
          <div key={c.id} className={`flex gap-2.5 ${c.id.startsWith("tmp-") ? "opacity-60" : ""}`}>
            <Avatar user={c.author} size={24} />
            <div className="min-w-0 flex-1">
              <div className="mb-0.5 flex items-baseline gap-2">
                <span className="text-[12.5px] font-medium">{c.author?.displayName ?? "Unknown"}</span>
                <span className="text-[11.5px] text-faint" title={dateTime(c.createdAt)}>
                  {relativeTime(c.createdAt)}
                </span>
              </div>
              <Markdown source={c.bodyMd} />
            </div>
          </div>
        ))}
      </div>
      <div className="mt-4 rounded-[8px] border border-line bg-bg focus-within:border-accent">
        <textarea
          ref={ref}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (isModEnter(e)) {
              e.preventDefault();
              void post();
            } else if (e.key === "Escape") {
              e.stopPropagation();
              e.currentTarget.blur();
            }
          }}
          placeholder="Leave a comment… (Markdown)"
          className="block max-h-[240px] min-h-[64px] w-full resize-none bg-transparent px-3 py-2 text-[12.5px] outline-none placeholder:text-faint"
        />
        <div className="flex items-center justify-end gap-2 px-2 pb-2">
          <span className="text-[11px] text-faint">{modKey}↵ to send</span>
          <button className="btn btn-primary h-6 px-2 text-[12px]" disabled={!draft.trim()} onClick={() => void post()}>
            <Send size={12} strokeWidth={1.75} /> Comment
          </button>
        </div>
      </div>
    </div>
  );
}
