import { Archive, Copy, ExternalLink, MoveRight } from "lucide-react";
import { store } from "../lib/appStore";
import { allStatuses } from "../lib/columns";
import { boardUsers, openSprints } from "../lib/derived";
import type { BoardStatus, Issue, Transition } from "../lib/types";
import { Popover, PickerList, type PickerItem } from "./Popover";
import { Avatar, PriorityIcon, StatusDot } from "./ui";

interface AnchoredProps {
  anchor: HTMLElement | null;
  onClose: () => void;
  issue: Issue;
}

export function statusOptions(issue: Issue, transitions?: Transition[] | null): BoardStatus[] {
  const board = store.activeBoard;
  const statuses = board ? allStatuses(board.board) : [];
  const seen = new Set(statuses.map((s) => s.id));
  for (const t of transitions ?? []) {
    if (!seen.has(t.toStatusId)) {
      seen.add(t.toStatusId);
      statuses.push({ id: t.toStatusId, name: t.toStatusName, category: t.toStatusCategory });
    }
  }
  if (!seen.has(issue.statusId)) statuses.unshift({ id: issue.statusId, name: issue.statusName, category: issue.statusCategory });
  return statuses;
}

export function StatusPopover({ anchor, onClose, issue, transitions }: AnchoredProps & { transitions?: Transition[] | null }) {
  if (!anchor) return null;
  const statuses = statusOptions(issue, transitions);
  const reachable = transitions ? new Set(transitions.map((t) => t.toStatusId)) : null;
  return (
    <Popover anchor={anchor} onClose={onClose} width={220}>
      <PickerList
        placeholder="Change status…"
        items={statuses.map((s) => ({
          id: s.id,
          label: s.name,
          icon: <StatusDot category={s.category} />,
          selected: s.id === issue.statusId,
          hint: reachable && s.id !== issue.statusId && !reachable.has(s.id) ? "no direct transition" : undefined,
        }))}
        onSelect={(item) => {
          onClose();
          const status = statuses.find((s) => s.id === item.id);
          if (status && status.id !== issue.statusId) void store.transitionIssue(issue.key, status);
        }}
      />
    </Popover>
  );
}

export function assigneeItems(currentId: string | null | undefined): PickerItem[] {
  const board = store.activeBoard;
  const meId = store.getState().me?.user?.accountId;
  const users = board ? [...boardUsers(board)] : [];
  users.sort((a, b) => (a.accountId === meId ? -1 : b.accountId === meId ? 1 : 0));
  return [
    { id: "", label: "Unassigned", icon: <Avatar user={null} size={16} />, selected: !currentId },
    ...users.map((u) => ({
      id: u.accountId,
      label: u.displayName,
      keywords: u.email,
      hint: u.accountId === meId ? "you" : undefined,
      icon: <Avatar user={u} size={16} />,
      selected: u.accountId === currentId,
    })),
  ];
}

export function AssigneePopover({ anchor, onClose, issue }: AnchoredProps) {
  if (!anchor) return null;
  return (
    <Popover anchor={anchor} onClose={onClose} width={240}>
      <PickerList
        searchable
        placeholder="Assign to…"
        items={assigneeItems(issue.assignee?.accountId)}
        onSelect={(item) => {
          onClose();
          const next = item.id || null;
          if (next !== (issue.assignee?.accountId ?? null)) void store.updateIssue(issue.key, { assigneeAccountId: next });
        }}
      />
    </Popover>
  );
}

export function PriorityPopover({ anchor, onClose, issue }: AnchoredProps) {
  if (!anchor) return null;
  const priorities = store.activeBoard?.priorities ?? [];
  return (
    <Popover anchor={anchor} onClose={onClose} width={180}>
      <PickerList
        items={priorities.map((p) => ({ id: p, label: p, icon: <PriorityIcon priority={p} />, selected: p === issue.priority }))}
        onSelect={(item) => {
          onClose();
          if (item.id !== issue.priority) void store.updateIssue(issue.key, { priority: item.id });
        }}
      />
    </Popover>
  );
}

export function sprintItems(currentId: number | null): PickerItem[] {
  const board = store.activeBoard;
  const { active, future } = board ? openSprints(board.sprints) : { active: [], future: [] };
  return [
    ...[...active, ...future].map((s) => ({
      id: String(s.id),
      label: s.name,
      hint: s.state === "active" ? "Active" : "Planned",
      icon: <span className={`h-1.5 w-1.5 rounded-full ${s.state === "active" ? "bg-ok" : "bg-faint"}`} />,
      selected: s.id === currentId,
    })),
    { id: "backlog", label: "Backlog", icon: <Archive size={13} strokeWidth={1.5} className="text-faint" />, selected: currentId == null },
  ];
}

export function SprintPopover({ anchor, onClose, keys, currentId }: { anchor: HTMLElement | null; onClose: () => void; keys: string[]; currentId: number | null }) {
  if (!anchor) return null;
  return (
    <Popover anchor={anchor} onClose={onClose} width={220}>
      <PickerList
        items={sprintItems(currentId)}
        onSelect={(item) => {
          onClose();
          const sprintId = item.id === "backlog" ? null : Number(item.id);
          if (sprintId !== currentId) void store.moveToSprint(keys, sprintId);
        }}
      />
    </Popover>
  );
}

export function RowMenu({ anchor, onClose, issue }: AnchoredProps) {
  if (!anchor) return null;
  const items: PickerItem[] = [
    ...sprintItems(issue.sprintId)
      .filter((i) => !i.selected)
      .map((i) => ({ ...i, label: i.id === "backlog" ? "Move to Backlog" : `Move to ${i.label}`, icon: <MoveRight size={13} strokeWidth={1.5} /> })),
    { id: "__open", label: "Open in Jira", icon: <ExternalLink size={13} strokeWidth={1.5} />, hint: "O" },
    { id: "__copy", label: "Copy key", icon: <Copy size={13} strokeWidth={1.5} /> },
  ];
  return (
    <Popover anchor={anchor} onClose={onClose} width={220} align="end">
      <PickerList
        items={items}
        onSelect={(item) => {
          onClose();
          if (item.id === "__open") {
            if (issue.url) window.open(issue.url, "_blank", "noopener");
          } else if (item.id === "__copy") {
            void navigator.clipboard?.writeText(issue.key).then(() => store.toast("info", `Copied ${issue.key}`));
          } else {
            void store.moveToSprint([issue.key], item.id === "backlog" ? null : Number(item.id));
          }
        }}
      />
    </Popover>
  );
}
