import { expect, test } from "vitest";
import { parseWhole } from "./number";
import { fieldErrors } from "./problem";

test("reads a whole number", () => {
  expect(["12", " 1000 ", "-5", "0"].map((text) => parseWhole("quantity", text))).toEqual([12, 1000, -5, 0]);
});

test.each(["1.000", "1,000", "1 000", "1.5", "1e3", "12a", "", " "])("refuses %j at the field", (text) => {
  let error: unknown;
  try {
    parseWhole("quantity", text);
  } catch (reason) {
    error = reason;
  }
  expect(fieldErrors(error)).toEqual({ quantity: text.trim() === "" ? "is required" : "must be a whole number, with digits only, such as 1200" });
});
