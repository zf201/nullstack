import { expect, test } from "vitest";
import { formatDay, formatMoment, formatMomentInFull, today } from "./dates";

// The tests run in New York, see vite.config.ts.
const now = new Date("2026-12-24T20:00:00Z"); // 15:00 there

test.each([
  ["2026-12-24T19:02:00Z", "Today, 14:02"],
  ["2026-12-24T03:30:00Z", "Yesterday, 22:30"],
  ["2026-12-23T03:30:00Z", "22 Dec 2026"],
  ["2027-01-02T12:00:00Z", "2 Jan 2027"],
])("shows the moment %s as %s", (moment, text) => {
  expect(formatMoment(moment, now)).toBe(text);
});

test("shows a moment in full, in the reader's time zone", () => {
  expect(formatMomentInFull("2026-01-01T02:00:00Z")).toBe("Wednesday, 31 December 2025 at 21:00");
});

test("keeps a day the same in every time zone", () => {
  expect(formatDay("2026-01-31")).toBe("31 Jan 2026");
  expect(today(new Date("2026-12-24T03:00:00Z"))).toBe("2026-12-23");
});
