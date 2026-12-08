import { ChevronRight, GripVertical, MoreHorizontal, Plus } from "lucide-react";
import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { store, useActiveBoard, useIsPending, useStore } from "../lib/appStore";
import { openSprints, useIssueFilter } from "../lib/derived";
import { isTypingTarget } from "../lib/keys";
import { hintForDrop, isNoopDrop, sortedIssues } from "../lib/ranking";
import { isTempKey } from "../lib/store";
import { dateRange } from "../lib/time";
import type { Issue, Sprint } from "../lib/types";
import { AssigneePopover, PriorityPopover, RowMenu, StatusPopover } from "./pickers";
import { Avatar, formatCost, formatPoints, IssueTypeIcon, PriorityIcon, statusColor } from "./ui";

interface Section {
  id: string;
  sprint: Sprint | null;
  sprintId: number | null;
  issues: Issue[];
}

interface DragInfo {
  keys: string[];
  fromSection: string;
}

type DropIndex = number | "header";

export function BacklogView() {
  const data = useActiveBoard()!;
  const filter = useIssueFilter();
  const selection = useStore((s) => s.selection);
  const drawerKey = useStore((s) => s.drawerKey);

  const sections = useMemo<Section[]>(() => {
    const { active, future } = openSprints(data.sprints);
    const list: Section[] = [
      ...[...active, ...future].map((s) => ({ id: `s${s.id}`, sprint: s, sprintId: s.id, issues: [] as Issue[] })),
      { id: "backlog", sprint: null, sprintId: null, issues: [] },
    ];
    const byId = new Map<number | null, Section>(list.map((s) => [s.sprintId, s]));
    for (const issue of sortedIssues(data.issues)) {
      if (!filter(issue)) continue;
      byId.get(issue.sprintId)?.issues.push(issue);
    }
    return list;
  }, [data.issues, data.sprints, filter]);

  const [collapsed, setCollapsed] = useState<Set<string>>(() => new Set());
  const [focusedKey, setFocusedKey] = useState<string | null>(null);
  const [drop, setDrop] = useState<{ section: string; index: DropIndex } | null>(null);
  const [dragKeys, setDragKeys] = useState<Set<string> | null>(null);
  const drag = useRef<DragInfo | null>(null);
  const anchorKey = useRef<string | null>(null);

  const flatKeys = useMemo(
    () => sections.flatMap((s) => (collapsed.has(s.id) ? [] : s.issues.map((i) => i.key))),
    [sections, collapsed],
  );
  const live = useRef({ sections, flatKeys, focusedKey, selection });
  live.current = { sections, flatKeys, focusedKey, selection };

  useEffect(() => {
    if (drawerKey) setFocusedKey(drawerKey);
  }, [drawerKey]);

  const toggleCollapsed = useCallback((id: string) => {
    setCollapsed((c) => {
      const n = new Set(c);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });
  }, []);

  const onToggleSelect = useCallback((key: string, shift: boolean) => {
    const { flatKeys: keys, selection: sel } = live.current;
    if (shift && anchorKey.current) {
      const a = keys.indexOf(anchorKey.current);
      const b = keys.indexOf(key);
      if (a >= 0 && b >= 0) {
        const next = new Set(sel);
        const [lo, hi] = a < b ? [a, b] : [b, a];
        for (let i = lo; i <= hi; i++) next.add(keys[i]);
        store.setSelection(next);
        return;
      }
    }
    anchorKey.current = key;
    store.toggleSelected(key);
  }, []);

  const onOpen = useCallback((key: string) => {
    setFocusedKey(key);
    store.toggleDrawer(key);
  }, []);

  const onDragStart = useCallback((key: string, fromSection: string, e: React.DragEvent) => {
    const { selection: sel, flatKeys: keys } = live.current;
    const moving = sel.has(key) ? keys.filter((k) => sel.has(k)) : [key];
    for (const k of sel) if (!moving.includes(k)) moving.push(k);
    drag.current = { keys: moving, fromSection };
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", moving.join(","));
    if (moving.length > 1) {
      const ghost = document.createElement("div");
      ghost.textContent = `${moving.length} issues`;
      ghost.style.cssText =
        "position:fixed;top:-100px;left:-100px;padding:4px 10px;border-radius:6px;background:#5e6ad2;color:#fff;font:600 12px system-ui;";
      document.body.appendChild(ghost);
      e.dataTransfer.setDragImage(ghost, 12, 12);
      setTimeout(() => ghost.remove(), 0);
    }
    requestAnimationFrame(() => setDragKeys(new Set(moving)));
  }, []);

  const onDragEnd = useCallback(() => {
    drag.current = null;
    setDragKeys(null);
    setDrop(null);
  }, []);

  const onDragOverAt = useCallback((section: string, index: DropIndex) => {
    setDrop((d) => (d && d.section === section && d.index === index ? d : { section, index }));
  }, []);

  const onLeave = useCallback((section: string) => setDrop((d) => (d?.section === section ? null : d)), []);

  const onDropAt = useCallback(
    (sectionId: string, index: DropIndex) => {
      const info = drag.current;
      onDragEnd();
      if (!info) return;
      const section = live.current.sections.find((s) => s.id === sectionId);
      if (!section) return;
      if (index === "header") {
        void store.moveToSprint(info.keys, section.sprintId);
        return;
      }
      const hint = hintForDrop(section.issues, index, info.keys);
      if (info.keys.length === 1 && info.fromSection === sectionId) {
        if (isNoopDrop(section.issues, index, info.keys[0])) return;
        void store.rankIssue(info.keys[0], hint);
      } else {
        void store.moveToSprint(info.keys, section.sprintId, hint);
      }
    },
    [onDragEnd],
  );

  useEffect(() => {
    const focus = (key: string) => {
      setFocusedKey(key);
      if (store.getState().drawerKey) store.openDrawer(key);
      requestAnimationFrame(() => document.querySelector(`[data-row="${CSS.escape(key)}"]`)?.scrollIntoView({ block: "nearest" }));
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || isTypingTarget(e.target) || e.metaKey || e.ctrlKey || e.altKey) return;
      const s = store.getState();
      if (s.paletteOpen || s.createDraft || s.view !== "backlog") return;
      const { flatKeys: keys, focusedKey: cur } = live.current;
      const idx = cur ? keys.indexOf(cur) : -1;
      switch (e.key) {
        case "j":
        case "ArrowDown":
        case "J":
        case "k":
        case "ArrowUp":
        case "K": {
          e.preventDefault();
          const down = e.key === "j" || e.key === "J" || e.key === "ArrowDown";
          const next = idx < 0 ? 0 : Math.max(0, Math.min(keys.length - 1, idx + (down ? 1 : -1)));
          if (!keys[next]) return;
          if (e.shiftKey && cur) {
            const sel = new Set(s.selection);
            sel.add(cur);
            sel.add(keys[next]);
            store.setSelection(sel);
          }
          focus(keys[next]);
          break;
        }
        case "x":
          if (cur) {
            e.preventDefault();
            anchorKey.current = cur;
            store.toggleSelected(cur);
          }
          break;
        case "Enter":
          if (cur) {
            e.preventDefault();
            store.openDrawer(cur);
          }
          break;
        case "o": {
          const issue = cur ? store.activeBoard?.issues.get(cur) : undefined;
          if (issue?.url) {
            e.preventDefault();
            window.open(issue.url, "_blank", "noopener");
          }
          break;
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  return (
    <div className="min-h-0 flex-1 overflow-y-auto pb-24">
      {sections.map((section) => (
        <SectionView
          key={section.id}
          section={section}
          collapsed={collapsed.has(section.id)}
          onToggleCollapsed={toggleCollapsed}
          selection={selection}
          focusedKey={focusedKey}
          dragKeys={dragKeys}
          dropIndex={drop?.section === section.id ? drop.index : null}
          dragging={!!dragKeys}
          onToggleSelect={onToggleSelect}
          onOpen={onOpen}
          onDragStart={onDragStart}
          onDragEnd={onDragEnd}
          onDragOverAt={onDragOverAt}
          onLeave={onLeave}
          onDropAt={onDropAt}
          isKanban={data.board.type !== "scrum"}
          costField={!!data.board.costEstimateField}
        />
      ))}
    </div>
  );
}

interface SectionProps {
  section: Section;
  collapsed: boolean;
  onToggleCollapsed: (id: string) => void;
  selection: Set<string>;
  focusedKey: string | null;
  dragKeys: Set<string> | null;
  dropIndex: DropIndex | null;
  dragging: boolean;
  onToggleSelect: (key: string, shift: boolean) => void;
  onOpen: (key: string) => void;
  onDragStart: (key: string, section: string, e: React.DragEvent) => void;
  onDragEnd: () => void;
  onDragOverAt: (section: string, index: DropIndex) => void;
  onLeave: (section: string) => void;
  onDropAt: (section: string, index: DropIndex) => void;
  isKanban: boolean;
  costField: boolean;
}

const SectionView = memo(function SectionView({
  section,
  collapsed,
  onToggleCollapsed,
  selection,
  focusedKey,
  dragKeys,
  dropIndex,
  dragging,
  onToggleSelect,
  onOpen,
  onDragStart,
  onDragEnd,
  onDragOverAt,
  onLeave,
  onDropAt,
  isKanban,
  costField,
}: SectionProps) {
  const listRef = useRef<HTMLDivElement>(null);
  const { sprint, issues } = section;
  const stats = useMemo(() => {
    let points = 0;
    let cost = 0;
    const cat = { new: 0, indeterminate: 0, done: 0 } as Record<string, number>;
    for (const i of issues) {
      const p = i.storyPoints ?? 0;
      points += p;
      cost += i.costEstimate ?? 0;
      const key = i.statusCategory in cat ? i.statusCategory : "new";
      cat[key] += p;
    }
    return { points, cost, cat };
  }, [issues]);

  const indexAt = (clientY: number): number => {
    const rows = listRef.current?.querySelectorAll<HTMLElement>(":scope > [data-row]");
    if (!rows) return issues.length;
    for (let i = 0; i < rows.length; i++) {
      const r = rows[i].getBoundingClientRect();
      if (clientY < r.top + r.height / 2) return i;
    }
    return rows.length;
  };

  const title = sprint ? sprint.name : isKanban ? "Issues" : "Backlog";
  const headerDrop = dropIndex === "header";
  const allSelected = issues.length > 0 && issues.every((i) => selection.has(i.key));

  return (
    <section
      className="border-b border-line"
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) onLeave(section.id);
      }}
    >
      <header
        className={`sticky top-0 z-10 flex h-[38px] items-center gap-2 border-b border-line bg-surface/95 px-3 backdrop-blur transition-colors duration-100 ${
          headerDrop ? "bg-accent-soft! outline outline-1 -outline-offset-1 outline-accent" : ""
        }`}
        onDragOver={(e) => {
          if (!dragging) return;
          e.preventDefault();
          e.dataTransfer.dropEffect = "move";
          onDragOverAt(section.id, "header");
        }}
        onDrop={(e) => {
          e.preventDefault();
          onDropAt(section.id, "header");
        }}
      >
        <button
          className="flex h-6 w-5 items-center justify-center text-faint hover:text-fg"
          onClick={() => onToggleCollapsed(section.id)}
          title={collapsed ? "Expand" : "Collapse"}
        >
          <ChevronRight size={14} strokeWidth={1.75} className={`transition-transform duration-100 ${collapsed ? "" : "rotate-90"}`} />
        </button>
        <input
          type="checkbox"
          aria-label={`Select all in ${title}`}
          checked={allSelected}
          disabled={!issues.length}
          onChange={() => {
            const next = new Set(selection);
            for (const i of issues) {
              if (allSelected) next.delete(i.key);
              else next.add(i.key);
            }
            store.setSelection(next);
          }}
          className="h-3.5 w-3.5 accent-[var(--accent)]"
        />
        <span className="text-[13px] font-semibold">{title}</span>
        {sprint?.state === "active" && (
          <span className="rounded-[4px] bg-ok/15 px-1.5 py-px text-[10.5px] font-semibold text-ok">Active</span>
        )}
        {sprint?.state === "future" && (
          <span className="rounded-[4px] bg-raised px-1.5 py-px text-[10.5px] font-semibold text-muted">Planned</span>
        )}
        {sprint && dateRange(sprint.startDate, sprint.endDate) && (
          <span className="num text-[11.5px] text-faint">{dateRange(sprint.startDate, sprint.endDate)}</span>
        )}
        {sprint?.goal && (
          <span className="hidden min-w-0 truncate text-[11.5px] text-muted md:inline" title={sprint.goal}>
            · {sprint.goal}
          </span>
        )}
        <span className="flex-1" />
        {headerDrop && <span className="text-[11.5px] font-medium text-accent-strong">Move here</span>}
        {sprint?.state === "active" && stats.points > 0 && (
          <span className="flex items-center gap-1" title="Story points by status: To do · In progress · Done">
            {(["new", "indeterminate", "done"] as const).map((c) => (
              <span
                key={c}
                className="num inline-flex h-[18px] min-w-[20px] items-center justify-center rounded-[4px] px-1 text-[11px] font-medium"
                style={{ color: statusColor(c), background: `color-mix(in srgb, ${statusColor(c)} 14%, transparent)` }}
              >
                {formatPoints(stats.cat[c])}
              </span>
            ))}
          </span>
        )}
        <span className="num text-[11.5px] text-muted">
          {issues.length} issue{issues.length === 1 ? "" : "s"}
        </span>
        <span className="num w-[52px] text-right text-[11.5px] text-muted">{formatPoints(stats.points)} pts</span>
        {stats.cost > 0 && (
          <span className="num text-right text-[11.5px] text-ok/80" title="Cost estimate">
            {formatCost(stats.cost)}
          </span>
        )}
      </header>

      {!collapsed && (
        <div
          ref={listRef}
          onDragOver={(e) => {
            if (!dragging) return;
            e.preventDefault();
            e.dataTransfer.dropEffect = "move";
            onDragOverAt(section.id, indexAt(e.clientY));
          }}
          onDrop={(e) => {
            e.preventDefault();
            onDropAt(section.id, indexAt(e.clientY));
          }}
          className="relative"
        >
          {issues.map((issue, i) => (
            <Row
              key={issue.key}
              issue={issue}
              sectionId={section.id}
              selected={selection.has(issue.key)}
              focused={issue.key === focusedKey}
              dragging={!!dragKeys?.has(issue.key)}
              barAbove={dropIndex === i}
              onToggleSelect={onToggleSelect}
              onOpen={onOpen}
              onDragStart={onDragStart}
              onDragEnd={onDragEnd}
              costField={costField}
            />
          ))}
          {dropIndex === issues.length && issues.length > 0 && <div className="drop-bar absolute right-2 bottom-0 left-2" />}
          {!issues.length && (
            <div
              className={`mx-3 my-2 flex h-[38px] items-center justify-center rounded-md border border-dashed text-[12px] text-faint ${
                dropIndex === 0 ? "border-accent text-accent-strong" : "border-line"
              }`}
            >
              {dragging ? "Drop to move here" : sprint ? "Plan this sprint by dragging issues here" : "Backlog is empty"}
            </div>
          )}
          <QuickCreate sectionTitle={title} sprintId={section.sprintId} />
        </div>
      )}
    </section>
  );
});

interface RowProps {
  issue: Issue;
  sectionId: string;
  selected: boolean;
  focused: boolean;
  dragging: boolean;
  barAbove: boolean;
  onToggleSelect: (key: string, shift: boolean) => void;
  onOpen: (key: string) => void;
  onDragStart: (key: string, section: string, e: React.DragEvent) => void;
  onDragEnd: () => void;
  costField: boolean;
}

type Pop = "status" | "assignee" | "priority" | "menu";

const Row = memo(function Row({
  issue,
  sectionId,
  selected,
  focused,
  dragging,
  barAbove,
  onToggleSelect,
  onOpen,
  onDragStart,
  onDragEnd,
  costField,
}: RowProps) {
  const pending = useIsPending(issue.key);
  const temp = isTempKey(issue.key);
  const [pop, setPop] = useState<{ kind: Pop; el: HTMLElement } | null>(null);
  const [editing, setEditing] = useState<EstimateField | null>(null);
  const close = useCallback(() => setPop(null), []);
  const open = (kind: Pop) => (e: React.MouseEvent<HTMLElement>) => {
    e.stopPropagation();
    setPop({ kind, el: e.currentTarget });
  };

  return (
    <div
      data-row={issue.key}
      draggable={!temp && !editing}
      onDragStart={(e) => onDragStart(issue.key, sectionId, e)}
      onDragEnd={onDragEnd}
      onClick={(e) => {
        if (temp) return;
        if (e.metaKey || e.ctrlKey || e.shiftKey) {
          e.preventDefault();
          onToggleSelect(issue.key, e.shiftKey);
        } else onOpen(issue.key);
      }}
      className={`row-cv group relative flex h-[38px] items-center gap-2 border-b border-line/60 pr-3 pl-2 transition-colors duration-75 ${
        selected ? "bg-accent-soft" : focused ? "bg-raised" : "hover:bg-hover/60"
      } ${dragging ? "opacity-35" : ""} ${temp ? "opacity-60" : ""}`}
    >
      {barAbove && <div className="drop-bar absolute -top-px right-2 left-2 z-[1]" />}
      {focused && <span className="absolute top-0 bottom-0 left-0 w-[2px] bg-accent" />}
      <span className="flex w-3.5 justify-center text-faint opacity-0 group-hover:opacity-100" title="Drag to move">
        <GripVertical size={13} strokeWidth={1.5} />
      </span>
      <input
        type="checkbox"
        checked={selected}
        onClick={(e) => {
          e.stopPropagation();
          e.preventDefault();
          onToggleSelect(issue.key, e.shiftKey);
        }}
        onChange={() => {}}
        aria-label={`Select ${issue.key}`}
        className="h-3.5 w-3.5 shrink-0 accent-[var(--accent)]"
      />
      <IssueTypeIcon type={issue.issueType} size={14} />
      <span className="issue-key w-[74px] shrink-0 truncate text-faint">{temp ? "…" : issue.key}</span>
      <span className="min-w-0 flex-1 truncate text-[13px]">{issue.summary}</span>
      {pending && <span className="pending-dot relative! shrink-0" title="Saving to Jira…" />}
      {issue.epicName && (
        <span className="hidden h-[20px] max-w-[140px] shrink-0 items-center gap-1 truncate rounded-[5px] border border-line px-1.5 text-[11px] text-muted lg:inline-flex">
          <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-[#a78bfa]" />
          <span className="truncate">{issue.epicName}</span>
        </span>
      )}
      <button
        onClick={open("status")}
        disabled={temp}
        className="inline-flex h-[22px] max-w-[120px] shrink-0 items-center gap-1.5 truncate rounded-full border border-line px-2 text-[11.5px] hover:border-line-strong hover:bg-hover"
        title="Change status"
      >
        <span className="h-1.5 w-1.5 shrink-0 rounded-full" style={{ background: statusColor(issue.statusCategory) }} />
        <span className="truncate">{issue.statusName}</span>
      </button>
      {editing === "storyPoints" ? (
        <EstimateInput issue={issue} field="storyPoints" onDone={() => setEditing(null)} />
      ) : (
        <button
          onClick={(e) => {
            e.stopPropagation();
            if (!temp) setEditing("storyPoints");
          }}
          className={`num h-[22px] w-[30px] shrink-0 rounded-[5px] border text-center text-[11.5px] ${
            issue.storyPoints == null ? "border-transparent text-faint hover:border-line" : "border-line text-muted hover:border-line-strong"
          }`}
          title="Story points"
        >
          {issue.storyPoints == null ? "–" : formatPoints(issue.storyPoints)}
        </button>
      )}
      {(costField || issue.costEstimate != null) &&
        (editing === "costEstimate" ? (
          <EstimateInput issue={issue} field="costEstimate" onDone={() => setEditing(null)} />
        ) : (
          <button
            onClick={(e) => {
              e.stopPropagation();
              if (!temp) setEditing("costEstimate");
            }}
            className={`num h-[22px] min-w-[44px] shrink-0 rounded-[5px] border px-1 text-center font-mono text-[11px] tabular-nums ${
              issue.costEstimate == null ? "border-transparent text-faint hover:border-line" : "border-ok/30 bg-ok/10 text-ok hover:border-ok/60"
            }`}
            title="Cost estimate"
          >
            {issue.costEstimate == null ? "$–" : formatCost(issue.costEstimate)}
          </button>
        ))}
      <button onClick={open("assignee")} disabled={temp} className="shrink-0 rounded-full hover:ring-2 hover:ring-line-strong" title={issue.assignee?.displayName ?? "Assign"}>
        <Avatar user={issue.assignee} size={20} />
      </button>
      <button onClick={open("priority")} disabled={temp} className="flex h-[22px] w-[22px] shrink-0 items-center justify-center rounded hover:bg-hover" title={issue.priority}>
        <PriorityIcon priority={issue.priority} />
      </button>
      <button
        onClick={open("menu")}
        disabled={temp}
        className="flex h-[22px] w-[22px] shrink-0 items-center justify-center rounded text-faint opacity-0 group-hover:opacity-100 hover:bg-hover hover:text-fg"
        title="Move to sprint…"
      >
        <MoreHorizontal size={14} strokeWidth={1.5} />
      </button>
      {pop?.kind === "status" && <StatusPopover anchor={pop.el} onClose={close} issue={issue} />}
      {pop?.kind === "assignee" && <AssigneePopover anchor={pop.el} onClose={close} issue={issue} />}
      {pop?.kind === "priority" && <PriorityPopover anchor={pop.el} onClose={close} issue={issue} />}
      {pop?.kind === "menu" && <RowMenu anchor={pop.el} onClose={close} issue={issue} />}
    </div>
  );
});

type EstimateField = "storyPoints" | "costEstimate";

function EstimateInput({ issue, field, onDone }: { issue: Issue; field: EstimateField; onDone: () => void }) {
  const current = issue[field];
  const [value, setValue] = useState(current == null ? "" : String(current));
  const done = useRef(false);
  const commit = () => {
    if (done.current) return;
    done.current = true;
    const trimmed = value.trim();
    const next = trimmed === "" ? null : Number(trimmed);
    if (next !== null && (!Number.isFinite(next) || next < 0)) {
      onDone();
      return;
    }
    if (next !== current) void store.updateIssue(issue.key, { [field]: next });
    onDone();
  };
  return (
    <input
      autoFocus
      type="number"
      min={0}
      step="any"
      inputMode="decimal"
      value={value}
      onClick={(e) => e.stopPropagation()}
      onChange={(e) => setValue(e.target.value)}
      onFocus={(e) => e.currentTarget.select()}
      onBlur={commit}
      onKeyDown={(e) => {
        e.stopPropagation();
        if (e.key === "Enter") commit();
        else if (e.key === "Escape") {
          done.current = true;
          onDone();
        }
      }}
      aria-label={field === "costEstimate" ? "Cost estimate" : "Story points"}
      className={`num h-[22px] shrink-0 rounded-[5px] border border-accent bg-bg text-center text-[11.5px] outline-none ${field === "costEstimate" ? "w-[64px]" : "w-[38px]"}`}
    />
  );
}

export function defaultIssueType(types: string[]): string {
  return (
    types.find((t) => t.toLowerCase() === "story") ??
    types.find((t) => t.toLowerCase() === "task") ??
    types.find((t) => !/sub|epic/i.test(t)) ??
    types[0] ??
    "Task"
  );
}

export function defaultPriority(priorities: string[]): string {
  return priorities.find((p) => p.toLowerCase() === "medium") ?? priorities[Math.floor(priorities.length / 2)] ?? "Medium";
}

function QuickCreate({ sectionTitle, sprintId }: { sectionTitle: string; sprintId: number | null }) {
  const [open, setOpen] = useState(false);
  const [value, setValue] = useState("");
  if (!open) {
    return (
      <button
        onClick={() => setOpen(true)}
        className="flex h-[34px] w-full items-center gap-2 pl-[34px] text-[12.5px] text-faint hover:bg-hover/40 hover:text-muted"
      >
        <Plus size={13} strokeWidth={1.75} /> Add issue to {sectionTitle}…
      </button>
    );
  }
  const submit = () => {
    const summary = value.trim();
    if (!summary) return;
    const board = store.activeBoard;
    setValue("");
    void store.createIssue({
      summary,
      descriptionMd: "",
      issueType: defaultIssueType(board?.issueTypes ?? []),
      priority: defaultPriority(board?.priorities ?? []),
      assigneeAccountId: null,
      storyPoints: null,
      sprintId,
      labels: [],
    });
  };
  return (
    <div className="flex h-[38px] items-center gap-2 border-b border-line/60 pr-3 pl-[34px]">
      <Plus size={13} strokeWidth={1.75} className="text-accent" />
      <input
        autoFocus
        value={value}
        onChange={(e) => setValue(e.target.value)}
        onBlur={() => !value.trim() && setOpen(false)}
        onKeyDown={(e) => {
          e.stopPropagation();
          if (e.key === "Enter") submit();
          else if (e.key === "Escape") {
            setValue("");
            setOpen(false);
          }
        }}
        placeholder={`Issue summary — Enter to add to ${sectionTitle}, Esc to close`}
        className="h-full min-w-0 flex-1 bg-transparent text-[13px] outline-none placeholder:text-faint"
      />
    </div>
  );
}
