import { useEffect, useRef } from "preact/hooks";

let users = 0;
const isOwnEntry = () => (history.state as { isBackGuard?: boolean } | null)?.isBackGuard === true;

/**
 * Runs something instead of leaving the page when somebody goes back, as people close
 * a sheet on a phone. It adds an entry to the history, and takes it away again.
 */
export function useBack(onBack: () => void) {
  const latest = useRef(onBack);
  latest.current = onBack;

  useEffect(() => {
    const addEntry = () => {
      if (!isOwnEntry()) history.pushState({ isBackGuard: true }, "");
    };
    const onPopState = () => {
      addEntry(); // for the next time
      latest.current();
    };
    users++;
    addEntry();
    addEventListener("popstate", onPopState);
    return () => {
      users--;
      removeEventListener("popstate", onPopState);
      // Later, because the next dialog can use the entry, and the next page has its own.
      setTimeout(() => {
        if (users === 0 && isOwnEntry()) history.back();
      });
    };
  }, []);
}
