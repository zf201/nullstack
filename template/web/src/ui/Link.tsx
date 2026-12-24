import type { ComponentChildren } from "preact";
import { safeHref } from "../lib/links";

/**
 * A link to an address from data, such as the website of a customer, or to an email
 * address. Without a safe address it is only text. For a page of the app use <a>.
 *
 * @example
 * <Link href={customer.website} />
 * <Link email={customer.email} />
 */
export function Link({ href = "", email, children }: { href?: string; email?: string; children?: ComponentChildren }) {
  const address = safeHref(email ? `mailto:${encodeURIComponent(email).replace("%40", "@")}` : href);
  const text = children ?? email ?? href;
  if (!address) return <>{text}</>;
  return (
    <a
      href={address}
      target={email ? undefined : "_blank"}
      rel="noreferrer"
      class="rounded-sm underline decoration-line-strong underline-offset-2 hover:decoration-current"
    >
      {text}
    </a>
  );
}
