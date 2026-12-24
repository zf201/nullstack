import { locale, texts } from "./texts";

// A moment, such as createdAt, comes from the API as "2026-12-24T13:02:00Z" and is
// shown in the reader's time zone. A day, such as a due date, is "2026-12-24" and
// is the same day for everybody, so it must never go through a time zone.

const time = new Intl.DateTimeFormat(locale, { hour: "2-digit", minute: "2-digit" });
const day = new Intl.DateTimeFormat(locale, { day: "numeric", month: "short", year: "numeric" });
const full = new Intl.DateTimeFormat(locale, { dateStyle: "full", timeStyle: "short" });

// What is no date is shown as it is, because one wrong value must not break a page.
const isDate = (date: Date) => !Number.isNaN(date.getTime());

/** Shows a moment: "Today, 14:02", "Yesterday, 17:30", then "22 Dec 2026". */
export function formatMoment(moment: string, now = new Date()): string {
  const date = new Date(moment);
  if (!isDate(date)) return moment;
  const yesterday = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
  if (date.toDateString() === now.toDateString()) return texts.days.today(time.format(date));
  if (date.toDateString() === yesterday.toDateString()) return texts.days.yesterday(time.format(date));
  return day.format(date);
}

/** Shows a moment with everything: "Thursday, 24 December 2026 at 14:02". */
export function formatMomentInFull(moment: string): string {
  const date = new Date(moment);
  return isDate(date) ? full.format(date) : moment;
}

/** Shows a day: "2026-12-24" becomes "24 Dec 2026", in every time zone. */
export function formatDay(value: string): string {
  const date = new Date(`${value}T00:00`); // without a zone it is local time
  return isDate(date) ? day.format(date) : value;
}

/** Today for the reader, as <Input type="date"> and the API write a day. */
export function today(now = new Date()): string {
  const two = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${two(now.getMonth() + 1)}-${two(now.getDate())}`;
}
