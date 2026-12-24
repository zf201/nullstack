import type { ComponentChildren } from "preact";
import { Icon } from "./Icon";
import type { IconName } from "./icons";

type EmptyStateProps = {
  icon?: IconName;
  title: string;
  text?: string;
  /** One Button that leads on. */
  action?: ComponentChildren;
};

/**
 * Takes the place of something that is not there, and says what to do about it.
 * ListPage shows it by itself.
 *
 * @example
 * <EmptyState icon="users" title="No customers yet" text="Customers you add show up here." action={newButton} />
 */
export function EmptyState({ icon, title, text, action }: EmptyStateProps) {
  return (
    <div class="grid justify-items-center gap-1 rounded-lg border border-dashed border-line-strong px-4 py-10 text-center">
      {icon && (
        <span class="mb-2 grid size-10 place-items-center rounded-full bg-hover text-ink-2">
          <Icon name={icon} size={20} />
        </span>
      )}
      <h2 class="font-semibold wrap-anywhere">{title}</h2>
      {text && <p class="max-w-[44ch] text-ink-2">{text}</p>}
      {action && <div class="mt-3">{action}</div>}
    </div>
  );
}
