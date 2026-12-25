import { formatDay, formatMoment, formatMomentInFull } from "../lib/dates";

/**
 * Shows when something happened, short and in the reader's time zone. The full time
 * is its tooltip. A value without a time, such as a due date, is shown as that day,
 * and no value as "–".
 *
 * @example
 * <Time value={customer.createdAt} />
 */
export function Time({ value }: { value: string | null | undefined }) {
  if (!value) return <>–</>;
  const isDay = !value.includes("T");
  return (
    <time dateTime={value} title={isDay ? undefined : formatMomentInFull(value)} class="tabular-nums">
      {isDay ? formatDay(value) : formatMoment(value)}
    </time>
  );
}
