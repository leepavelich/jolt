import {
  ChevronsUpDown,
  CircleUser,
  Columns3,
  Flame,
  Inbox,
  LayoutList,
  LogOut,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  RefreshCw,
  Sun,
  UserX,
  Zap,
} from "lucide-react";
import { memo, useEffect, useMemo, useState } from "react";
import { store, useActiveBoard, useStore } from "../lib/appStore";
import { matchesQuick, type QuickView } from "../lib/filters";
import { relativeTime } from "../lib/time";
import { Popover, PickerList } from "./Popover";
import { Avatar, Kbd } from "./ui";

function NavItem({
  icon: Icon,
  label,
  active,
  onClick,
  hint,
  count,
  collapsed,
}: {
  icon: typeof Zap;
  label: string;
  active?: boolean;
  onClick: () => void;
  hint?: string;
  count?: number;
  collapsed: boolean;
}) {
  return (
    <button
      onClick={onClick}
      title={collapsed ? label : undefined}
      className={`group flex h-[28px] w-full items-center gap-2 rounded-[6px] px-2 text-left text-[12.5px] transition-colors duration-100 ${
        active ? "bg-raised text-fg" : "text-muted hover:bg-hover hover:text-fg"
      } ${collapsed ? "justify-center px-0" : ""}`}
    >
      <Icon size={15} strokeWidth={1.5} className="shrink-0" />
      {!collapsed && (
        <>
          <span className="min-w-0 flex-1 truncate">{label}</span>
          {count != null && <span className="num text-[11px] text-faint">{count}</span>}
          {hint && <Kbd>{hint}</Kbd>}
        </>
      )}
    </button>
  );
}

function SectionLabel({ children, collapsed }: { children: React.ReactNode; collapsed: boolean }) {
  if (collapsed) return <div className="mx-2 my-2 h-px bg-line" />;
  return <div className="mt-4 mb-1 px-2 text-[11px] font-medium text-faint">{children}</div>;
}

const QUICK: { id: QuickView; label: string; icon: typeof Zap; hint?: string }[] = [
  { id: "all", label: "All issues", icon: Inbox },
  { id: "mine", label: "Assigned to me", icon: CircleUser, hint: "M" },
  { id: "high", label: "High priority", icon: Flame },
  { id: "unassigned", label: "Unassigned", icon: UserX },
];

export function Sidebar() {
  const collapsed = useStore((s) => s.sidebarCollapsed);
  const me = useStore((s) => s.me);
  const boards = useStore((s) => s.boards);
  const activeBoardId = useStore((s) => s.activeBoardId);
  const view = useStore((s) => s.view);
  const quick = useStore((s) => s.filters.quick);
  const theme = useStore((s) => s.theme);
  const data = useActiveBoard();
  const [siteAnchor, setSiteAnchor] = useState<HTMLElement | null>(null);

  const meId = me?.user?.accountId;
  const counts = useMemo(() => {
    const c: Record<QuickView, number> = { all: 0, mine: 0, high: 0, unassigned: 0 };
    if (!data) return c;
    for (const i of data.issues.values()) for (const q of QUICK) if (matchesQuick(i, q.id, meId)) c[q.id]++;
    return c;
  }, [data?.issues, meId]);

  const sites = me?.sites ?? [];
  const activeSite = sites.find((s) => s.id === me?.activeSiteId) ?? sites[0];

  return (
    <aside
      className={`flex h-full min-h-0 shrink-0 flex-col border-r border-line bg-surface transition-[width] duration-150 ${collapsed ? "w-[52px]" : "w-[220px]"}`}
    >
      <div className={`flex h-[46px] items-center gap-2 border-b border-line px-3 ${collapsed ? "justify-center px-0" : ""}`}>
        <div className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md bg-accent">
          <Zap size={14} strokeWidth={2} className="text-white" fill="currentColor" />
        </div>
        {!collapsed && <span className="flex-1 text-[14px] font-semibold tracking-tight">Jolt</span>}
        {!collapsed && (
          <button className="btn btn-ghost h-6 px-1" title="Collapse sidebar ([)" onClick={() => store.toggleSidebar()}>
            <PanelLeftClose size={15} strokeWidth={1.5} />
          </button>
        )}
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto px-2 py-2">
        {collapsed && (
          <NavItem icon={PanelLeftOpen} label="Expand sidebar" onClick={() => store.toggleSidebar()} collapsed />
        )}
        {sites.length > 1 && !collapsed && (
          <>
            <button
              onClick={(e) => setSiteAnchor(e.currentTarget)}
              className="mb-1 flex h-[30px] w-full items-center gap-2 rounded-[6px] border border-line px-2 text-left text-[12.5px] hover:bg-hover"
            >
              {activeSite?.avatarUrl ? (
                <img src={activeSite.avatarUrl} alt="" className="h-4 w-4 rounded" />
              ) : (
                <span className="h-4 w-4 rounded bg-raised" />
              )}
              <span className="min-w-0 flex-1 truncate">{activeSite?.name ?? "Select site"}</span>
              <ChevronsUpDown size={13} strokeWidth={1.5} className="text-faint" />
            </button>
            <Popover anchor={siteAnchor} onClose={() => setSiteAnchor(null)} width={220}>
              <PickerList
                items={sites.map((s) => ({ id: s.id, label: s.name, hint: new URL(s.url).host.split(".")[0], selected: s.id === me?.activeSiteId }))}
                onSelect={(item) => {
                  setSiteAnchor(null);
                  void store.selectSite(item.id);
                }}
              />
            </Popover>
          </>
        )}

        <SectionLabel collapsed={collapsed}>Views</SectionLabel>
        <NavItem icon={Columns3} label="Board" hint="1" active={view === "board"} onClick={() => store.setView("board")} collapsed={collapsed} />
        <NavItem
          icon={LayoutList}
          label="Backlog & Sprints"
          hint="2"
          active={view === "backlog"}
          onClick={() => store.setView("backlog")}
          collapsed={collapsed}
        />

        <SectionLabel collapsed={collapsed}>Filters</SectionLabel>
        {QUICK.map((q) => (
          <NavItem
            key={q.id}
            icon={q.icon}
            label={q.label}
            count={data ? counts[q.id] : undefined}
            active={quick === q.id}
            onClick={() => store.setFilters({ quick: q.id })}
            collapsed={collapsed}
          />
        ))}

        <SectionLabel collapsed={collapsed}>Boards</SectionLabel>
        {boards === null &&
          !collapsed &&
          [0, 1, 2].map((i) => <div key={i} className="skeleton mx-2 my-2 h-3.5" style={{ width: `${70 - i * 12}%` }} />)}
        {boards?.map((b) => (
          <button
            key={b.id}
            onClick={() => store.selectBoard(b.id)}
            title={collapsed ? b.name : `${b.projectName} · ${b.type}`}
            className={`flex h-[28px] w-full items-center gap-2 rounded-[6px] px-2 text-left text-[12.5px] transition-colors duration-100 ${
              b.id === activeBoardId ? "bg-raised text-fg" : "text-muted hover:bg-hover hover:text-fg"
            } ${collapsed ? "justify-center px-0" : ""}`}
          >
            <span
              className="flex h-4 w-4 shrink-0 items-center justify-center rounded-[4px] text-[9px] font-bold text-white"
              style={{ background: `hsl(${(b.id * 47) % 360} 40% 45%)` }}
            >
              {b.projectKey.slice(0, 1) || b.name.slice(0, 1)}
            </span>
            {!collapsed && (
              <>
                <span className="min-w-0 flex-1 truncate">{b.name}</span>
                <span className="text-[10px] uppercase tracking-wide text-faint">{b.type === "scrum" ? "" : b.type}</span>
              </>
            )}
          </button>
        ))}
      </div>

      <div className={`border-t border-line p-2 ${collapsed ? "flex flex-col items-center gap-1" : ""}`}>
        <SyncPill collapsed={collapsed} />
        <div className={`mt-1 flex items-center gap-1 ${collapsed ? "flex-col" : ""}`}>
          <div className={`flex min-w-0 flex-1 items-center gap-2 px-1 ${collapsed ? "justify-center" : ""}`}>
            <Avatar user={me?.user} size={20} />
            {!collapsed && <span className="min-w-0 truncate text-[12px] text-muted">{me?.user?.displayName}</span>}
          </div>
          <button className="btn btn-ghost h-7 px-1.5" title="Toggle theme" onClick={() => store.toggleTheme()}>
            {theme === "dark" ? <Sun size={14} strokeWidth={1.5} /> : <Moon size={14} strokeWidth={1.5} />}
          </button>
          <button className="btn btn-ghost h-7 px-1.5" title="Sign out" onClick={() => void store.logout()}>
            <LogOut size={14} strokeWidth={1.5} />
          </button>
        </div>
      </div>
    </aside>
  );
}

const SyncPill = memo(function SyncPill({ collapsed }: { collapsed: boolean }) {
  const data = useActiveBoard();
  const localPending = useStore((s) => s.pending.size);
  const connected = useStore((s) => s.sseConnected);
  const [, tick] = useState(0);
  useEffect(() => {
    const id = setInterval(() => tick((n) => n + 1), 10_000);
    return () => clearInterval(id);
  }, []);
  const sync = data?.sync;
  const pending = Math.max(sync?.pendingMutations ?? 0, localPending);
  const error = sync?.status === "error";
  const busy = sync?.status === "syncing" || pending > 0;
  const color = error ? "var(--danger)" : busy ? "var(--st-progress)" : connected ? "var(--ok)" : "var(--faint)";
  const label = error
    ? "Sync error"
    : pending > 0
      ? `Saving ${pending} change${pending === 1 ? "" : "s"}`
      : sync?.status === "syncing"
        ? "Syncing…"
        : sync?.lastSyncedAt
          ? `Synced ${relativeTime(sync.lastSyncedAt)}`
          : "Not synced yet";
  const title = [error ? sync?.lastError : "", connected ? "Live updates on" : "Live updates reconnecting…", "Press R to sync now"]
    .filter(Boolean)
    .join("\n");
  return (
    <button
      onClick={() => void store.refresh()}
      title={title}
      className={`group flex h-[26px] w-full items-center gap-2 rounded-[6px] px-2 text-[11.5px] text-muted hover:bg-hover ${collapsed ? "justify-center px-0" : ""}`}
    >
      <span
        className="h-[7px] w-[7px] shrink-0 rounded-full"
        style={{ background: color, animation: busy ? "jolt-pulse 1s ease-in-out infinite" : undefined }}
      />
      {!collapsed && <span className={`min-w-0 flex-1 truncate text-left ${error ? "text-danger" : ""}`}>{label}</span>}
      {!collapsed && (
        <span className={`flex items-center gap-1 transition-opacity duration-100 group-hover:opacity-100 ${error ? "text-danger opacity-100" : "opacity-0"}`}>
          <RefreshCw size={12} strokeWidth={1.5} />
          <Kbd>R</Kbd>
        </span>
      )}
    </button>
  );
});
