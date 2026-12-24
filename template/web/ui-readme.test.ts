import { readFileSync } from "node:fs";
import { expect, test } from "vitest";
import { readme } from "./ui-readme";

test("src/ui/README.md says what the comments in the code say", () => {
  const written = readFileSync(`${import.meta.dirname}/src/ui/README.md`, "utf8");
  expect(written === readme(), "it is old: run npm run gen:ui").toBe(true);
});
