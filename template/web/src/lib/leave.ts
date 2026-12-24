import { useEffect, useRef } from "preact/hooks";

type Unsaved = {
  /** Reports whether there is something to lose now. */
  isUnsaved: () => boolean;
  /** Asks the reader, and drops it after a yes. */
  ask: () => Promise<boolean>;
};

const open = new Set<Unsaved>();

/** Makes the app ask before it goes to another page. FormDialog does. */
export function useAskToLeave(unsaved: Unsaved) {
  const latest = useRef(unsaved);
  latest.current = unsaved;
  useEffect(() => {
    const own: Unsaved = { isUnsaved: () => latest.current.isUnsaved(), ask: () => latest.current.ask() };
    open.add(own);
    return () => void open.delete(own);
  }, []);
}

/** Reports whether going to this address would lose something. Another search on the same page does not. */
export function losesUnsaved(url: string): boolean {
  const isSamePage = new URL(url, location.href).pathname === location.pathname;
  return !isSamePage && [...open].some(({ isUnsaved }) => isUnsaved());
}

export async function askToLeave(): Promise<boolean> {
  for (const { isUnsaved, ask } of open) if (isUnsaved() && !(await ask())) return false;
  return true;
}
