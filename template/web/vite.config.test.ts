// @vitest-environment node
import { build } from "vite";
import { expect, test, vi } from "vitest";

test("the build leaves out what is only for development", async () => {
  vi.stubEnv("NODE_ENV", "production"); // or it would be a build for tests
  const built = await build({ root: import.meta.dirname, logLevel: "silent", build: { write: false } });
  vi.unstubAllEnvs();
  if (!("output" in built)) throw new Error("vite built something else");
  const names = built.output.map(({ fileName }) => fileName);
  const code = built.output.map((file) => ("code" in file ? file.code : "")).join("");
  expect(names.filter((name) => name.endsWith(".js"))).toHaveLength(1);
  expect(code).toContain("Page not found");
  for (const text of ["every state", "is running", "dev@example.com"]) expect(code, text).not.toContain(text);
}, 60_000); // milliseconds: it builds the app
