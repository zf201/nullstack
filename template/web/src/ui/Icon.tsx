import { cx } from "../lib/cx";
import { type IconName, icons } from "./icons";

type IconProps = {
  name: IconName;
  size?: 14 | 16 | 20;
  /** Turns it, for something that is going on. */
  spin?: boolean;
  class?: string;
};

/**
 * A small picture from src/ui/icons.tsx, which says how to add one. Screen readers
 * skip it, so the meaning has to be in a text next to it or in a label.
 *
 * @example
 * <Icon name="users" class="text-ink-2" />
 */
export function Icon({ name, size = 16, spin, class: className }: IconProps) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
      class={cx("shrink-0", spin && "animate-spin motion-reduce:[animation-duration:3s]", className)}
    >
      {icons[name]}
    </svg>
  );
}
