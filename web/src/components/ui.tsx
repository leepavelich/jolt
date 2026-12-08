import { Bookmark, Bug, CheckSquare, CircleDot, CornerDownRight, Zap } from "lucide-react";
import { memo, type ReactNode } from "react";
import type { User } from "../lib/types";

const HUES = [250, 200, 160, 30, 340, 280, 120, 10, 190, 300];

function hashHue(s: string): number {
  let h = 0;
  for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) | 0;
  return HUES[Math.abs(h) % HUES.length];
}

function initials(name: string): string {
  const parts = name.trim().split(/\s+/);
  return ((parts[0]?.[0] ?? "?") + (parts.length > 1 ? parts[parts.length - 1][0] : "")).toUpperCase();
}

export const Avatar = memo(function Avatar({ user, size = 20, title }: { user: User | null | undefined; size?: number; title?: string }) {
  const style = { width: size, height: size, fontSize: Math.max(8, Math.round(size * 0.42)) };
  if (!user) {
    return (
      <span
        title={title ?? "Unassigned"}
        style={style}
        className="inline-flex shrink-0 items-center justify-center rounded-full border border-dashed border-line-strong text-faint"
      />
    );
  }
  if (user.avatarUrl) {
    return (
      <img
        src={user.avatarUrl}
        alt=""
        title={title ?? user.displayName}
        style={style}
        loading="lazy"
        decoding="async"
        referrerPolicy="no-referrer"
        className="inline-block shrink-0 rounded-full bg-raised object-cover"
      />
    );
  }
  const hue = hashHue(user.accountId || user.displayName);
  return (
    <span
      title={title ?? user.displayName}
      style={{ ...style, background: `hsl(${hue} 45% 42%)` }}
      className="inline-flex shrink-0 select-none items-center justify-center rounded-full font-semibold text-white"
    >
      {initials(user.displayName)}
    </span>
  );
});

export function issueTypeMeta(type: string): { icon: typeof Bug; color: string } {
  const t = type.toLowerCase();
  if (t.includes("bug")) return { icon: Bug, color: "#eb5757" };
  if (t.includes("story")) return { icon: Bookmark, color: "#4cb782" };
  if (t.includes("epic")) return { icon: Zap, color: "#a78bfa" };
  if (t.includes("sub")) return { icon: CornerDownRight, color: "#5e9bf2" };
  if (t.includes("task")) return { icon: CheckSquare, color: "#5e9bf2" };
  return { icon: CircleDot, color: "#8b8fa3" };
}

export const IssueTypeIcon = memo(function IssueTypeIcon({ type, size = 14 }: { type: string; size?: number }) {
  const { icon: Icon, color } = issueTypeMeta(type);
  return (
    <span title={type} className="inline-flex shrink-0">
      <Icon size={size} strokeWidth={1.75} color={color} />
    </span>
  );
});

export function priorityLevel(p: string): number {
  switch (p.toLowerCase()) {
    case "highest":
    case "blocker":
    case "critical":
    case "urgent":
      return 4;
    case "high":
    case "major":
      return 3;
    case "medium":
      return 2;
    case "low":
    case "minor":
      return 1;
    case "lowest":
    case "trivial":
      return 0;
    default:
      return -1;
  }
}

export const PriorityIcon = memo(function PriorityIcon({ priority, size = 14 }: { priority: string; size?: number }) {
  const level = priorityLevel(priority);
  if (level === 4) {
    return (
      <svg width={size} height={size} viewBox="0 0 16 16" aria-label={priority} role="img" className="shrink-0">
        <title>{priority}</title>
        <rect x="1" y="1" width="14" height="14" rx="3" fill="var(--danger)" />
        <rect x="7.1" y="3.5" width="1.8" height="6" rx="0.9" fill="#fff" />
        <circle cx="8" cy="12" r="1.05" fill="#fff" />
      </svg>
    );
  }
  if (level < 0) {
    return (
      <svg width={size} height={size} viewBox="0 0 16 16" role="img" aria-label="No priority" className="shrink-0">
        <title>{priority || "No priority"}</title>
        <rect x="2" y="7.25" width="3" height="1.5" rx="0.75" fill="var(--faint)" />
        <rect x="6.5" y="7.25" width="3" height="1.5" rx="0.75" fill="var(--faint)" />
        <rect x="11" y="7.25" width="3" height="1.5" rx="0.75" fill="var(--faint)" />
      </svg>
    );
  }
  const filled = level === 0 ? 0 : level;
  const color = level === 3 ? "var(--warn)" : "var(--muted)";
  return (
    <svg width={size} height={size} viewBox="0 0 16 16" role="img" aria-label={priority} className="shrink-0">
      <title>{priority}</title>
      {[0, 1, 2].map((i) => (
        <rect
          key={i}
          x={2 + i * 4.5}
          y={10 - i * 3.5}
          width="3"
          height={4 + i * 3.5}
          rx="1"
          fill={i < filled ? color : "var(--line-strong)"}
        />
      ))}
    </svg>
  );
});

export function statusColor(category: string): string {
  if (category === "done") return "var(--st-done)";
  if (category === "indeterminate") return "var(--st-progress)";
  return "var(--st-new)";
}

export function StatusDot({ category, size = 8 }: { category: string; size?: number }) {
  const color = statusColor(category);
  if (category === "done") {
    return (
      <svg width={size + 4} height={size + 4} viewBox="0 0 12 12" className="shrink-0" aria-hidden>
        <circle cx="6" cy="6" r="5.25" fill={color} />
        <path d="M3.6 6.1 5.2 7.7 8.4 4.5" stroke="var(--bg)" strokeWidth="1.4" fill="none" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    );
  }
  if (category === "indeterminate") {
    return (
      <svg width={size + 4} height={size + 4} viewBox="0 0 12 12" className="shrink-0" aria-hidden>
        <circle cx="6" cy="6" r="4.75" stroke={color} strokeWidth="1.5" fill="none" />
        <path d="M6 3.25A2.75 2.75 0 0 1 6 8.75Z" fill={color} />
      </svg>
    );
  }
  return (
    <svg width={size + 4} height={size + 4} viewBox="0 0 12 12" className="shrink-0" aria-hidden>
      <circle cx="6" cy="6" r="4.75" stroke={color} strokeWidth="1.5" fill="none" strokeDasharray="2.2 1.6" />
    </svg>
  );
}

export function Kbd({ children }: { children: ReactNode }) {
  return <kbd className="kbd">{children}</kbd>;
}

export function PointsBadge({ points, className = "" }: { points: number | null; className?: string }) {
  if (points == null) return null;
  return (
    <span
      title={`${points} story points`}
      className={`num inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-[5px] border border-line px-1 text-[11px] font-medium text-muted ${className}`}
    >
      {points}
    </span>
  );
}

export function formatPoints(n: number): string {
  return Number.isInteger(n) ? String(n) : n.toFixed(1);
}

export function formatCost(n: number): string {
  const fraction = Number.isInteger(n) ? 0 : 2;
  return `$${n.toLocaleString("en-US", { minimumFractionDigits: fraction, maximumFractionDigits: fraction })}`;
}

export function CostBadge({ cost, className = "" }: { cost: number | null; className?: string }) {
  if (cost == null) return null;
  const label = formatCost(cost);
  return (
    <span
      title={`Cost estimate ${label}`}
      className={`num inline-flex h-[18px] items-center justify-center rounded-[5px] border border-ok/30 bg-ok/10 px-1 font-mono text-[10.5px] font-medium tabular-nums text-ok ${className}`}
    >
      {label}
    </span>
  );
}
