import { useEffect, useRef } from "preact/hooks";

const open: { onBack: () => void }[] = []; // the topmost last
let isTakingAway = false; // history.back() works later, and says so with a popstate

/** Reports whether the current entry of the history is the one that useBack added. */
export const isBackEntry = () => (history.state as { isBackEntry?: boolean } | null)?.isBackEntry === true;

function addEntry() {
  if (!isBackEntry()) history.pushState({ isBackEntry: true }, "");
}

function takeEntryAway() {
  if (open.length > 0 || isTakingAway || !isBackEntry()) return;
  isTakingAway = true;
  history.back();
}

addEventListener("popstate", () => {
  const wasOurs = isTakingAway;
  isTakingAway = false;
  const top = open.at(-1);
  if (!top) return;
  addEntry(); // for the next time
  if (!wasOurs) top.onBack();
});

/**
 * Runs something instead of leaving the page when somebody goes back, as people close
 * a sheet on a phone. It adds an entry to the history, and takes it away again.
 */
export function useBack(onBack: () => void) {
  const latest = useRef({ onBack });
  latest.current.onBack = onBack;

  useEffect(() => {
    const own = latest.current;
    open.push(own);
    addEntry();
    return () => {
      open.splice(open.indexOf(own), 1);
      // Later, because the next dialog can use the entry, and the next page has its own.
      setTimeout(takeEntryAway);
    };
  }, []);
}
