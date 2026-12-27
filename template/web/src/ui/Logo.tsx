import { appName } from "../lib/app";
import { cx } from "../lib/cx";

/**
 * The mark of the app, at the top of the sidebar and of the sign-in. Until a project has
 * its own it is the first letter of the name. Replace what is inside the <svg>, here and
 * in public/icon.svg. A mask or gradient needs an ID from useId, because the mark can be on
 * a page twice.
 *
 * @example
 * <Logo class="size-6 text-accent" />
 */
export function Logo({ class: className }: { class?: string }) {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" fill="currentColor" class={cx("shrink-0", className)}>
      <rect width="24" height="24" rx="6" />
      <text x="12" y="16.5" text-anchor="middle" class="fill-on-accent text-xs font-bold">
        {appName.charAt(0)}
      </text>
    </svg>
  );
}
