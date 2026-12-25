import { keysOf } from "../lib/shortcuts";

/**
 * Shows the keys of a shortcut: "n", "/", "mod+k". Hidden on touch screens.
 *
 * @example
 * <Kbd keys="mod+k" />
 */
export function Kbd({ keys }: { keys: string }) {
  return (
    <span aria-hidden="true" class="flex gap-0.5 touch:hidden">
      {keysOf(keys).map((key) => (
        <kbd key={key} class="grid h-4.5 min-w-4.5 place-items-center rounded-sm border border-line bg-panel px-1 font-sans text-2xs font-medium text-ink-2">
          {key}
        </kbd>
      ))}
    </span>
  );
}
