import { expect, test } from "vitest";
import { pageInApp, safeHref } from "./links";

test("lets only addresses through that a link may have", () => {
  expect(safeHref("https://example.com/a?b=c")).toBe("https://example.com/a?b=c");
  expect(safeHref("mailto:ana@example.com")).toBe("mailto:ana@example.com");
  for (const address of ["javascript:alert(1)", " JavaScript:alert(1)", "java\nscript:alert(1)", "data:text/html,x", "example.com", ""]) {
    expect(safeHref(address), address).toBeUndefined();
  }
});

test("leads only to pages of this app, and not to the sign-in", () => {
  expect(pageInApp("/orders/7?a=b#c")).toBe("/orders/7?a=b#c");
  expect(pageInApp("/sign-installers")).toBe("/sign-installers");
  const refused = [
    "https://evil.example.net/",
    "//evil.example.net",
    "/\\evil.example.net",
    "/.//evil.example.net",
    "\t//evil.example.net",
    "javascript:alert(1)",
    `blob:${location.origin}/orders`,
    "orders",
  ];
  for (const address of [...refused, "http://", "", null, "/sign-in", "/sign-up?a=b", "/sign-in/"]) expect(pageInApp(address), String(address)).toBe("/");
});
