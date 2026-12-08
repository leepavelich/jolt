import { ChevronDown, X } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { store, useActiveBoard, useStore } from "../lib/appStore";
import { openSprints } from "../lib/derived";
import { isModEnter, modKey, pushEscape } from "../lib/keys";
import { defaultIssueType, defaultPriority } from "./BacklogView";
import { assigneeItems, sprintItems } from "./pickers";
import { Popover, PickerList, type PickerItem } from "./Popover";
import { Avatar, IssueTypeIcon, PriorityIcon } from "./ui";

type Field = "type" | "sprint" | "priority" | "assignee";

function Chip({ onClick, children }: { onClick: (e: React.MouseEvent<HTMLElement>) => void; children: React.ReactNode }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="inline-flex h-[26px] items-center gap-1.5 rounded-[6px] border border-line px-2 text-[12px] hover:bg-hover"
    >
      {children}
      <ChevronDown size={11} strokeWidth={1.5} className="text-faint" />
    </button>
  );
}

export function CreateIssueModal() {
  const data = useActiveBoard();
  const draft = useStore((s) => s.createDraft);
  const view = useStore((s) => s.view);
  const meId = useStore((s) => s.me?.user?.accountId ?? null);

  const defaultSprint = useMemo(() => {
    if (draft?.sprintId !== undefined) return draft.sprintId;
    if (!data || data.board.type !== "scrum") return null;
    if (view === "backlog") return null;
    return openSprints(data.sprints).active[0]?.id ?? null;
  }, [draft, data, view]);

  const [summary, setSummary] = useState("");
  const [description, setDescription] = useState("");
  const [issueType, setIssueType] = useState(() => defaultIssueType(data?.issueTypes ?? []));
  const [priority, setPriority] = useState(() => defaultPriority(data?.priorities ?? []));
  const [sprintId, setSprintId] = useState<number | null>(defaultSprint);
  const [assigneeId, setAssigneeId] = useState<string | null>(null);
  const [points, setPoints] = useState("");
  const [labels, setLabels] = useState("");
  const [pop, setPop] = useState<{ kind: Field; el: HTMLElement } | null>(null);
  const summaryRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    summaryRef.current?.focus();
    return pushEscape(() => store.closeCreate());
  }, []);

  if (!data) return null;
  const isScrum = data.board.type === "scrum";
  const sprint = data.sprints.find((s) => s.id === sprintId);
  const assignee = assigneeId ? store.findUser(assigneeId) : null;
  const open = (kind: Field) => (e: React.MouseEvent<HTMLElement>) => setPop({ kind, el: e.currentTarget });
  const close = () => setPop(null);

  const submit = () => {
    const s = summary.trim();
    if (!s) {
      summaryRef.current?.focus();
      return;
    }
    const pts = points.trim() === "" ? null : Number(points);
    void store.createIssue({
      summary: s,
      descriptionMd: description,
      issueType,
      priority,
      assigneeAccountId: assigneeId,
      storyPoints: pts !== null && Number.isFinite(pts) && pts >= 0 ? pts : null,
      sprintId: isScrum ? sprintId : null,
      labels: labels
        .split(/[\s,]+/)
        .map((l) => l.trim())
        .filter(Boolean),
    });
    store.closeCreate();
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (isModEnter(e)) {
      e.preventDefault();
      submit();
    }
  };

  const pickerFor = (kind: Field): { items: PickerItem[]; onSelect: (i: PickerItem) => void; searchable?: boolean } => {
    switch (kind) {
      case "type":
        return {
          items: data.issueTypes.map((t) => ({ id: t, label: t, icon: <IssueTypeIcon type={t} />, selected: t === issueType })),
          onSelect: (i) => setIssueType(i.id),
        };
      case "priority":
        return {
          items: data.priorities.map((p) => ({ id: p, label: p, icon: <PriorityIcon priority={p} />, selected: p === priority })),
          onSelect: (i) => setPriority(i.id),
        };
      case "sprint":
        return { items: sprintItems(sprintId), onSelect: (i) => setSprintId(i.id === "backlog" ? null : Number(i.id)) };
      case "assignee":
        return { items: assigneeItems(assigneeId), onSelect: (i) => setAssigneeId(i.id || null), searchable: true };
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-start justify-center bg-[var(--scrim)] px-4 pt-[12vh]" onMouseDown={() => store.closeCreate()}>
      <div className="pop anim-in w-full max-w-[640px]" onMouseDown={(e) => e.stopPropagation()} onKeyDown={onKeyDown} role="dialog" aria-label="New issue">
        <div className="flex items-center gap-2 px-4 pt-3">
          <span className="rounded-[5px] bg-raised px-1.5 py-0.5 font-mono text-[11px] text-muted">{data.board.projectKey}</span>
          <span className="text-[12.5px] text-muted">New issue</span>
          <span className="flex-1" />
          <button className="btn btn-ghost h-6 px-1" onClick={() => store.closeCreate()} title="Close (Esc)">
            <X size={14} strokeWidth={1.5} />
          </button>
        </div>
        <div className="px-4 pt-2">
          <input
            ref={summaryRef}
            value={summary}
            onChange={(e) => setSummary(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.metaKey && !e.ctrlKey && !e.shiftKey) {
                e.preventDefault();
                submit();
              }
            }}
            placeholder="Issue title"
            className="h-9 w-full bg-transparent text-[17px] font-semibold tracking-tight outline-none placeholder:text-faint"
          />
          <textarea
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="Add description… (Markdown)"
            rows={4}
            className="mt-1 w-full resize-none bg-transparent text-[13px] leading-[1.6] outline-none placeholder:text-faint"
          />
        </div>
        <div className="flex flex-wrap items-center gap-1.5 px-4 pb-3">
          <Chip onClick={open("type")}>
            <IssueTypeIcon type={issueType} size={13} /> {issueType}
          </Chip>
          {isScrum && (
            <Chip onClick={open("sprint")}>
              {sprint ? (
                <>
                  <span className={`h-1.5 w-1.5 rounded-full ${sprint.state === "active" ? "bg-ok" : "bg-faint"}`} />
                  {sprint.name}
                </>
              ) : (
                "Backlog"
              )}
            </Chip>
          )}
          <Chip onClick={open("priority")}>
            <PriorityIcon priority={priority} size={13} /> {priority}
          </Chip>
          <Chip onClick={open("assignee")}>
            <Avatar user={assignee} size={16} /> {assignee?.displayName ?? "Assignee"}
          </Chip>
          {meId && assigneeId !== meId && (
            <button type="button" className="h-[26px] rounded-[6px] px-1.5 text-[11.5px] text-faint hover:bg-hover hover:text-fg" onClick={() => setAssigneeId(meId)}>
              Assign to me
            </button>
          )}
          <input
            type="number"
            min={0}
            step="any"
            value={points}
            onChange={(e) => setPoints(e.target.value)}
            placeholder="Points"
            className="num h-[26px] w-[68px] rounded-[6px] border border-line bg-transparent px-2 text-[12px] outline-none placeholder:text-faint focus:border-accent"
          />
          <input
            value={labels}
            onChange={(e) => setLabels(e.target.value)}
            placeholder="Labels"
            className="h-[26px] w-[140px] rounded-[6px] border border-line bg-transparent px-2 text-[12px] outline-none placeholder:text-faint focus:border-accent"
          />
        </div>
        <div className="flex items-center gap-2 border-t border-line px-4 py-2.5">
          <span className="text-[11.5px] text-faint">Markdown supported</span>
          <span className="flex-1" />
          <button className="btn btn-ghost" onClick={() => store.closeCreate()}>
            Cancel
          </button>
          <button className="btn btn-primary" onClick={submit} disabled={!summary.trim()}>
            Create issue <span className="opacity-70">{modKey}↵</span>
          </button>
        </div>
        {pop && (
          <Popover anchor={pop.el} onClose={close} width={230}>
            {(() => {
              const p = pickerFor(pop.kind);
              return (
                <PickerList
                  items={p.items}
                  searchable={p.searchable}
                  onSelect={(i) => {
                    p.onSelect(i);
                    close();
                  }}
                />
              );
            })()}
          </Popover>
        )}
      </div>
    </div>
  );
}
