import { cx } from "../lib/cx";

/**
 * Stands for a text that is still loading. Give it the width of the text. What
 * waits around it has aria-busy and a label, as Table does by itself.
 *
 * @example
 * <Skeleton class="w-40" />
 */
export function Skeleton({ class: className = "w-full" }: { class?: string }) {
  return <span aria-hidden="true" class={cx("skeleton block max-w-full rounded-sm bg-pressed", !className.includes("h-") && "h-3", className)} />;
}
