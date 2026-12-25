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
