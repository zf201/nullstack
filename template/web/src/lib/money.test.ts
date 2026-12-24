import { expect, test } from "vitest";
import { formatMoney, moneyText, parseMoney } from "./money";
import { fieldErrors } from "./problem";

test("shows an amount in the currency, and none as –", () => {
  expect(formatMoney(123450)).toBe("€1,234.50");
  expect(formatMoney(0)).toBe("€0.00");
  expect(formatMoney(null)).toBe("–");
});

test("reads and shows the same amount in a form", () => {
  for (const text of ["0.00", "0.29", "19.99", "1234.50", "9999999999.99"]) expect(moneyText(parseMoney("total", text))).toBe(text);
  expect(parseMoney("total", formatMoney(123450))).toBe(123450);
});

test.each([
  ["12,50", 1250],
  ["12.50", 1250],
  ["12,5", 1250],
  ["5", 500],
  [" 12,50 € ", 1250],
  ["€12.50", 1250],
  ["1.234,50", 123450],
  ["1,234.50", 123450],
  ["1 234,50", 123450],
  ["1\u00a0234", 123400],
  ["1.234.567,89", 123456789],
  ["-1", -100], // whether that is allowed is for the server to say
])("reads %j", (text, amount) => expect(parseMoney("total", text)).toBe(amount));

test.each(["1.234", "1,234", "12.505", "12,505", "1.234.567", "12 50", "1.234.50", "1,23,456.00", "12.", "€", "1e3", "12,50 $", "-", "abc", "", " "])(
  "refuses %j at the field",
  (text) => {
    let error: unknown;
    try {
      parseMoney("total", text);
    } catch (reason) {
      error = reason;
    }
    const isEmpty = text.replace("€", "").trim() === "";
    expect(fieldErrors(error)).toEqual({ total: isEmpty ? "is required" : "must be an amount such as 1234.50, without separators between thousands" });
  },
);
