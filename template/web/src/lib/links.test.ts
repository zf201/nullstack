import { expect, test } from "vitest";
import { safeHref } from "./links";

test("lets only addresses through that a link may have", () => {
  expect(safeHref("https://example.com/a?b=c")).toBe("https://example.com/a?b=c");
  expect(safeHref("mailto:ana@example.com")).toBe("mailto:ana@example.com");
  for (const address of ["javascript:alert(1)", " JavaScript:alert(1)", "java\nscript:alert(1)", "data:text/html,x", "example.com", ""]) {
    expect(safeHref(address), address).toBeUndefined();
  }
});
