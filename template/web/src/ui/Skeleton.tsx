import { cx } from "../lib/cx";

/**
 * Stands for a text that is still loading. Give it the width of the text. What
 * waits around it has aria-busy and a label, as Table does by itself.
 *
 * @example
 * <Skeleton class="w-40" />
 */
export function Skeleton({ class: className = "w-full" }: { class?: string }) {
  return (
    <span
      aria-hidden="true"
      class={cx("block max-w-full animate-pulse rounded-sm bg-pressed motion-reduce:animate-none", !className.includes("h-") && "h-3", className)}
    />
  );
}
