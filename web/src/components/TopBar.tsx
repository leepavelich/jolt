import { ChevronDown, Command, Plus, Search, X } from "lucide-react";
import { useMemo, useState } from "react";
import { store, useActiveBoard, useStore } from "../lib/appStore";
import { boardUsers, openSprints, resolveBoardSprint } from "../lib/derived";
import { hasActiveFilters, UNASSIGNED } from "../lib/filters";
import { modKey } from "../lib/keys";
import { dateRange } from "../lib/time";
import { Popover, PickerList } from "./Popover";
import { Avatar, IssueTypeIcon, Kbd, PriorityIcon } from "./ui";

function FilterButton({
  label,
  count,
  onClick,
}: {
  label: string;
  count: number;
  onClick: (el: HTMLElement) => void;
}) {
  return (
    <button
      onClick={(e) => onClick(e.currentTarget)}
      className={`btn h-[26px] gap-1 border px-2 text-[12px] ${
        count ? "border-accent/50 bg-accent-soft text-fg" : "border-line text-muted hover:bg-hover hover:text-fg"
      }`}
    >
      {label}
      {count > 0 && <span className="num text-[11px] text-accent-strong">{count}</span>}
      <ChevronDown size={12} strokeWidth={1.5} />
    </button>
  );
}

export function TopBar() {
  const data = useActiveBoard();
  const view = useStore((s) => s.view);
  const filters = useStore((s) => s.filters);
  const boardSprintId = useStore((s) => s.boardSprintId);
  const meId = useStore((s) => s.me?.user?.accountId);
  const [anchor, setAnchor] = useState<{ el: HTMLElement; kind: "sprint" | "type" | "priority" | "assignee" } | null>(null);
  const close = () => setAnchor(null);

  const users = data ? boardUsers(data) : [];
  const topAssignees = useMemo(() => {
    if (!data) return [];
    const counts = new Map<string, number>();
    for (const i of data.issues.values()) if (i.assignee) counts.set(i.assignee.accountId, (counts.get(i.assignee.accountId) ?? 0) + 1);
    return users
      .filter((u) => counts.has(u.accountId))
      .sort((a, b) => (a.accountId === meId ? -1 : b.accountId === meId ? 1 : (counts.get(b.accountId) ?? 0) - (counts.get(a.accountId) ?? 0)))
      .slice(0, 6);
  }, [data?.issues, users, meId]);

  const isScrum = data?.board.type === "scrum";
  const sprintId = data ? resolveBoardSprint(data, boardSprintId) : null;
  const sprint = data?.sprints.find((s) => s.id === sprintId);
  const { active, future } = data ? openSprints(data.sprints) : { active: [], future: [] };
  const filtersActive = hasActiveFilters(filters);

  return (
    <header className="flex h-[46px] shrink-0 items-center gap-2 border-b border-line bg-bg px-3">
      <div className="flex min-w-0 items-center gap-1.5">
        <span className="truncate text-[13.5px] font-semibold">{view === "board" ? "Board" : "Backlog & Sprints"}</span>
        {data && <span className="hidden truncate text-[12.5px] text-faint md:inline">· {data.board.name}</span>}
      </div>

      {view === "board" && isScrum && data && (
        <>
          <button
            onClick={(e) => setAnchor({ el: e.currentTarget, kind: "sprint" })}
            className="btn h-[26px] gap-1.5 border border-line px-2 text-[12px] text-fg hover:bg-hover"
          >
            {sprint ? (
              <>
                <span className={`h-1.5 w-1.5 rounded-full ${sprint.state === "active" ? "bg-ok" : "bg-faint"}`} />
                {sprint.name}
              </>
            ) : (
              "No open sprint"
            )}
            <ChevronDown size={12} strokeWidth={1.5} className="text-faint" />
          </button>
          {anchor?.kind === "sprint" && (
            <Popover anchor={anchor.el} onClose={close} width={260}>
              <PickerList
                items={[...active, ...future].map((s) => ({
                  id: String(s.id),
                  label: s.name,
                  hint: s.state === "active" ? "Active" : dateRange(s.startDate, s.endDate) || "Planned",
                  selected: s.id === sprintId,
                  icon: <span className={`h-1.5 w-1.5 rounded-full ${s.state === "active" ? "bg-ok" : "bg-faint"}`} />,
                }))}
                onSelect={(item) => {
                  store.setBoardSprint(Number(item.id));
                  close();
                }}
              />
            </Popover>
          )}
        </>
      )}

      <div className="flex-1" />

      <div className="relative flex items-center">
        <Search size={13} strokeWidth={1.5} className="pointer-events-none absolute left-2 text-faint" />
        <input
          id="jolt-search"
          value={filters.search}
          onChange={(e) => store.setFilters({ search: e.target.value })}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              if (filters.search) store.setFilters({ search: "" });
              else e.currentTarget.blur();
              e.preventDefault();
              e.stopPropagation();
            } else if (e.key === "Enter" || e.key === "ArrowDown") {
              e.currentTarget.blur();
            }
          }}
          placeholder="Search issues"
          className="h-[26px] w-[150px] rounded-[6px] border border-line bg-surface pr-7 pl-7 text-[12.5px] outline-none transition-[width,border-color] duration-150 placeholder:text-faint focus:w-[220px] focus:border-accent"
        />
        <span className="pointer-events-none absolute right-1.5">{filters.search ? null : <Kbd>/</Kbd>}</span>
        {filters.search && (
          <button className="absolute right-1 text-faint hover:text-fg" onClick={() => store.setFilters({ search: "" })} title="Clear search">
            <X size={13} />
          </button>
        )}
      </div>

      <div className="hidden items-center -space-x-1 lg:flex">
        {topAssignees.map((u) => {
          const on = filters.assignees.includes(u.accountId);
          return (
            <button
              key={u.accountId}
              onClick={() => store.toggleFilterValue("assignees", u.accountId)}
              title={`Filter: ${u.displayName}`}
              className={`rounded-full ring-2 transition-transform duration-100 hover:z-10 hover:-translate-y-px ${on ? "z-10 ring-accent" : "ring-bg"} ${
                filters.assignees.length && !on ? "opacity-40" : ""
              }`}
            >
              <Avatar user={u} size={22} />
            </button>
          );
        })}
      </div>
      {data && (
        <>
          <FilterButton
            label="Assignee"
            count={filters.assignees.length}
            onClick={(el) => setAnchor({ el, kind: "assignee" })}
          />
          <FilterButton label="Type" count={filters.types.length} onClick={(el) => setAnchor({ el, kind: "type" })} />
          <FilterButton label="Priority" count={filters.priorities.length} onClick={(el) => setAnchor({ el, kind: "priority" })} />
        </>
      )}
      {anchor?.kind === "assignee" && data && (
        <Popover anchor={anchor.el} onClose={close} width={240}>
          <PickerList
            searchable
            items={[
              { id: UNASSIGNED, label: "Unassigned", icon: <Avatar user={null} size={16} />, selected: filters.assignees.includes(UNASSIGNED) },
              ...users.map((u) => ({
                id: u.accountId,
                label: u.displayName,
                icon: <Avatar user={u} size={16} />,
                selected: filters.assignees.includes(u.accountId),
              })),
            ]}
            onSelect={(item) => store.toggleFilterValue("assignees", item.id)}
          />
        </Popover>
      )}
      {anchor?.kind === "type" && data && (
        <Popover anchor={anchor.el} onClose={close} width={200}>
          <PickerList
            items={data.issueTypes.map((t) => ({ id: t, label: t, icon: <IssueTypeIcon type={t} />, selected: filters.types.includes(t) }))}
            onSelect={(item) => store.toggleFilterValue("types", item.id)}
          />
        </Popover>
      )}
      {anchor?.kind === "priority" && data && (
        <Popover anchor={anchor.el} onClose={close} width={200}>
          <PickerList
            items={data.priorities.map((p) => ({ id: p, label: p, icon: <PriorityIcon priority={p} />, selected: filters.priorities.includes(p) }))}
            onSelect={(item) => store.toggleFilterValue("priorities", item.id)}
          />
        </Popover>
      )}
      {filtersActive && (
        <button className="btn btn-ghost h-[26px] px-2 text-[12px]" onClick={() => store.clearFilters()} title="Clear filters">
          <X size={13} strokeWidth={1.5} /> Clear
        </button>
      )}

      <button className="btn btn-primary h-[26px] px-2.5 text-[12px]" onClick={() => store.openCreate()} title="New issue (C)">
        <Plus size={14} strokeWidth={2} /> New issue
      </button>
      <button
        className="btn btn-outline h-[26px] gap-1 px-2 text-[12px] text-muted"
        onClick={() => store.setPalette(true)}
        title="Command palette"
      >
        {modKey === "⌘" ? <Command size={12} strokeWidth={1.5} /> : <span>Ctrl</span>}K
      </button>
    </header>
  );
}
