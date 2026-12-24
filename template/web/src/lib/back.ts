import { useEffect, useRef } from "preact/hooks";

const open: { onBack: () => void }[] = []; // the topmost last
let isTakingAway = false; // history.back() works later, and says so with a popstate
let isLeavingApp = false;
const waiting: (() => void)[] = [];

/** Reports whether the current entry of the history is the one that useBack added. */
export const isBackEntry = () => (history.state as { isBackEntry?: boolean } | null)?.isBackEntry === true;

function addEntry() {
  if (!isBackEntry()) history.pushState({ isBackEntry: true }, "");
}

/** Reports whether a step back is on its way. It would undo what changes the address now. */
export const isGoingBack = () => isTakingAway;

/** Runs something that changes the address: at once, or after the step back. */
export function afterGoingBack(run: () => void) {
  if (isTakingAway) waiting.push(run);
  else run();
}

/** Leaves the app, for goToSite. */
export function leaveApp(address: string) {
  isLeavingApp = true; // a step back would cancel it
  afterGoingBack(() => (isBackEntry() ? location.replace(address) : location.assign(address)));
}
addEventListener("pageshow", () => (isLeavingApp = false)); // somebody came back

function takeEntryAway() {
  if (open.length > 0 || isTakingAway || isLeavingApp || !isBackEntry()) return;
  isTakingAway = true;
  history.back();
}

addEventListener("popstate", () => {
  const wasOurs = isTakingAway;
  isTakingAway = false;
  setTimeout(() => waiting.splice(0).forEach((run) => run())); // the router reads the address first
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
