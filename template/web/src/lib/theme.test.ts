import { readFileSync } from "node:fs";
import { expect, test } from "vitest";
import { setTheme } from "./theme";

const root = document.documentElement;

test("remembers the theme for the next visit, which public/theme.js starts with", () => {
  const visit = () => {
    delete root.dataset.theme;
    // eslint-disable-next-line @typescript-eslint/no-implied-eval, @typescript-eslint/no-unsafe-call -- the page loads it as a file
    new Function(readFileSync(`${import.meta.dirname}/../../public/theme.js`, "utf8"))();
    return root.dataset.theme;
  };
  setTheme("dark");
  expect(root.dataset.theme).toBe("dark");
  expect(visit()).toBe("dark");
  setTheme("system");
  expect(visit()).toBeUndefined();
});
