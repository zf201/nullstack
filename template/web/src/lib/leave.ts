import { useEffect, useRef } from "preact/hooks";
import { leaveApp } from "./back";
import { safeHref } from "./links";

type Unsaved = {
  /** Reports whether there is something to lose now. */
  isUnsaved: () => boolean;
  /** Asks the reader, and drops it after a yes. */
  ask: () => Promise<boolean>;
};

const open = new Set<Unsaved>();
let afterwards: (() => void) | undefined;

/** Makes the app ask before it goes to another page. FormDialog does. */
export function useAskToLeave(unsaved: Unsaved) {
  const latest = useRef(unsaved);
  latest.current = unsaved;
  useEffect(() => {
    const own: Unsaved = { isUnsaved: () => latest.current.isUnsaved(), ask: () => latest.current.ask() };
    open.add(own);
    return () => {
      open.delete(own);
      if (hasUnsaved()) return;
      afterwards?.();
      afterwards = undefined;
    };
  }, []);
}

/** Reports whether the address is another page, and not only another search on this one. */
export const isOtherPage = (url: string): boolean => new URL(url, location.href).pathname !== location.pathname;

/** Reports whether something on this page is not saved. */
export const hasUnsaved = (): boolean => [...open].some(({ isUnsaved }) => isUnsaved());

/** Runs something once, when the form with something unsaved has closed. */
export function whenClosed(run: () => void) {
  afterwards = run;
}

/** Reports whether going to this address would lose something. */
export function losesUnsaved(url: string): boolean {
  return isOtherPage(url) && hasUnsaved();
}

/** Asks for everything unsaved, one after the other, and stops at the first no. Returns whether the page may be left. */
export async function askToLeave(): Promise<boolean> {
  for (const { isUnsaved, ask } of open) if (isUnsaved() && !(await ask())) return false;
  return true;
}

/**
 * Goes to another site, such as a payment or a sign-in, also right after a form was
 * saved, where location.href can fail. Takes only complete http and https addresses.
 *
 * @example
 * onSaved: (order) => goToSite(order.paymentUrl),
 */
export function goToSite(address: string) {
  const href = safeHref(address);
  if (!href || href.startsWith("mailto:")) throw new Error("goToSite needs a complete http or https address");
  leaveApp(href);
}
