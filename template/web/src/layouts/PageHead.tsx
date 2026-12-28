import type { ComponentChildren } from "preact";
import { useTitle } from "../lib/title";

/**
 * The title of a page, also in the browser tab, with its actions at the right.
 * ListPage and DetailPage have one; use it for a page of another shape.
 *
 * @example
 * <PageHead title="Settings" actions={<Button variant="primary">Save</Button>} />
 */
export function PageHead({ title, note, actions }: { title: string; note?: ComponentChildren; actions?: ComponentChildren }) {
  useTitle(title);
  return (
    <div class="flex min-h-(--control-h) flex-wrap items-center gap-x-3 gap-y-2">
      <h1 class="min-w-0 text-xl font-semibold tracking-[-0.015em] wrap-anywhere">{title}</h1>
      {note && <span class="text-ink-2 tabular-nums">{note}</span>}
      {actions && <div class="ml-auto flex flex-wrap justify-end gap-2 print:hidden">{actions}</div>}
    </div>
  );
}
