import { expect, test } from "vitest";
import { formatMoney, moneyText, parseMoney } from "./money";

test("shows an amount in the currency, and none as –", () => {
  expect(formatMoney(123450)).toBe("€1,234.50");
  expect(formatMoney(0)).toBe("€0.00");
  expect(formatMoney(null)).toBe("–");
});

test("reads and shows the same amount in a form", () => {
  for (const text of ["0.00", "0.29", "19.99", "1234.50", "9999999999.99"]) expect(moneyText(parseMoney(text))).toBe(text);
  expect(parseMoney("5")).toBe(500);
});
