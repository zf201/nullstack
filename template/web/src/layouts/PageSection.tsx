import type { ComponentChildren } from "preact";
import { cx } from "../lib/cx";

type PageSectionProps = {
  title: string;
  text?: ComponentChildren;
  /** At the right of the title, such as a Select. */
  actions?: ComponentChildren;
  /** Puts the title at the left and the rest at the right, for forms and settings. */
  aside?: boolean;
  children: ComponentChildren;
};

/**
 * A part of a page with its own title. With aside, narrow things such as a form fill the
 * width that all pages have.
 *
 * @example
 * <PageSection title="Outages">{table}</PageSection>
 * <PageSection aside title="Your details" text="Others see your name.">{form}</PageSection>
 */
export function PageSection({ title, text, actions, aside, children }: PageSectionProps) {
  return (
    <section class={cx("grid gap-3", aside && "gap-x-8 border-t border-line pt-6 md:grid-cols-[minmax(0,1fr)_minmax(0,2fr)]")}>
      <div class={cx("flex flex-wrap items-center justify-between gap-2", aside && "content-start")}>
        <div class="grid gap-1">
          <h2 class="font-semibold">{title}</h2>
          {text && <p class="text-ink-2">{text}</p>}
        </div>
        {actions}
      </div>
      <div class="min-w-0">{children}</div>
    </section>
  );
}
