type EscHandler = () => void;
const escStack: EscHandler[] = [];

export function pushEscape(handler: EscHandler): () => void {
  escStack.push(handler);
  return () => {
    const i = escStack.lastIndexOf(handler);
    if (i >= 0) escStack.splice(i, 1);
  };
}

export function runEscape(): boolean {
  const top = escStack[escStack.length - 1];
  if (!top) return false;
  top();
  return true;
}

export function isTypingTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || target.isContentEditable;
}

export const isMac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);

export const modKey = isMac ? "⌘" : "Ctrl";

export function isModEnter(e: { key: string; metaKey: boolean; ctrlKey: boolean }): boolean {
  return e.key === "Enter" && (e.metaKey || e.ctrlKey);
}

export function noModifiers(e: KeyboardEvent): boolean {
  return !e.metaKey && !e.ctrlKey && !e.altKey;
}
