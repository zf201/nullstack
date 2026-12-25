import type { ComponentChildren } from "preact";

const isEmpty = (value: ComponentChildren) => value === undefined || value === null || value === "" || value === false;

/**
 * The values of one record, each with its name. An empty value is shown as "–".
 *
 * @example
 * <Details items={[{ label: "Email", value: customer.email }, { label: "Added", value: <Time value={customer.createdAt} /> }]} />
 */
export function Details({ items }: { items: { label: string; value: ComponentChildren }[] }) {
  return (
    <dl class="@container divide-y divide-line rounded-lg border border-line">
      {items.map(({ label, value }) => (
        <div key={label} class="grid gap-x-4 gap-y-0.5 px-3 py-2.5 @md:grid-cols-[160px_1fr]">
          <dt class="text-ink-2">{label}</dt>
          <dd class="min-w-0 wrap-anywhere whitespace-pre-line">{isEmpty(value) ? "–" : value}</dd>
        </div>
      ))}
    </dl>
  );
}
