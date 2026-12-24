import { useLayoutEffect, useRef } from "preact/hooks";

type Shortcut = { keys: string; label: string; run: () => void };

const active = new Set<Shortcut>();

/** The shortcuts of what is on the page now. The "Go to" dialog lists those with a label. */
export const activeShortcuts = (): Shortcut[] => [...active];

const isMac = /Mac|iPhone|iPad/.test(navigator.userAgent);

/** The keys as they are printed on the keyboard: "mod+k" is ["⌘", "K"] or ["Ctrl", "K"]. */
export function keysOf(shortcut: string): string[] {
  return shortcut.split("+").map((key) => (key === "mod" ? (isMac ? "⌘" : "Ctrl") : key.toUpperCase()));
}

/** The same for aria-keyshortcuts. */
export function ariaKeys(shortcut: string): string {
  return shortcut
    .split("+")
    .map((key) => (key === "mod" ? (isMac ? "Meta" : "Control") : key.toUpperCase()))
    .join("+");
}

/**
 * Runs something on a key while the component is on the page: "n", "/" or "mod+k",
 * where mod is ⌘ on a Mac and Ctrl elsewhere. Single keys do nothing while somebody
 * types, and no shortcut works behind an open dialog.
 */
export function useShortcut(keys: string | undefined, run: () => void, label = "") {
  const latest = useRef(run);
  latest.current = run;

  useLayoutEffect(() => {
    if (!keys) return;
    const shortcut = { keys, label, run: () => latest.current() };
    active.add(shortcut);
    const onKeyDown = (event: KeyboardEvent) => {
      if (!matches(keys, event) || event.defaultPrevented || document.querySelector("dialog[open]")) return;
      event.preventDefault();
      shortcut.run();
    };
    document.addEventListener("keydown", onKeyDown);
    return () => {
      active.delete(shortcut);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [keys, label]);
}

function matches(keys: string, event: KeyboardEvent): boolean {
  const [key, needsMod] = keys.startsWith("mod+") ? [keys.slice(4), true] : [keys, false];
  if (event.key.toLowerCase() !== key || event.altKey) return false;
  if (needsMod) return isMac ? event.metaKey : event.ctrlKey;
  const isTyping = event.target instanceof Element && event.target.closest("input, textarea, select, [contenteditable]") !== null;
  return !isTyping && !event.metaKey && !event.ctrlKey;
}
