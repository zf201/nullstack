/**
 * Returns a page of this app from an address that anybody may have written, such as
 * the one to go to after signing in: never another site, and never the sign-in again.
 */
export function pageInApp(address: string | null): string {
  if (!address?.startsWith("/")) return "/"; // "blob:https://this.app/…" has the origin of this app
  try {
    const { origin, pathname, search, hash } = new URL(address, location.origin);
    // "//example.com" would be another site.
    if (origin === location.origin && !/^\/(\/|sign-(in|up)(\/|$))/.test(pathname)) return pathname + search + hash;
  } catch {
    // no address at all
  }
  return "/";
}

/**
 * Returns an address from data for a link, or undefined if it is none that a link may
 * have: "javascript:…" would run as part of this page.
 */
export function safeHref(address: string): string | undefined {
  try {
    const { protocol, href } = new URL(address);
    return ["http:", "https:", "mailto:"].includes(protocol) ? href : undefined;
  } catch {
    return undefined; // not a complete address
  }
}
