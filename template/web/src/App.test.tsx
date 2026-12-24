import { screen, waitFor } from "@testing-library/preact";
import { expect, test, vi } from "vitest";
import { App } from "./App";
import { appName } from "./lib/app";
import { renderWithQueries } from "./test/render";
import { json, serveSignedIn } from "./test/server";

// Of the pages only what does not depend on which there are: each has tests of its own.

test("shows the next steps at / during development", async () => {
  serveSignedIn(() => json({}));
  history.replaceState(null, "", "/");
  renderWithQueries(<App />);
  await screen.findByRole("heading", { name: `${appName} is running` });
});

test("leads from / to the first page in production, and marks it in the navigation", async () => {
  serveSignedIn(() => json({ items: [] }));
  vi.stubEnv("DEV", false);
  vi.resetModules();
  (await import("./api/client.gen")).client.setConfig({ baseUrl: "http://localhost" }); // as test/setup.ts
  const { App: Production } = await import("./App");
  const first = (await import("./nav")).nav[0];
  history.replaceState(null, "", "/");
  renderWithQueries(<Production />);
  await screen.findByRole("heading", { level: 1, name: first?.label ?? "Page not found" });
  vi.unstubAllEnvs();
  expect(location.pathname).toBe(first?.href ?? "/");
  if (first) await waitFor(() => expect(document.querySelector("nav [aria-current=page]")?.getAttribute("href")).toBe(first.href));
});

test("says that a page does not exist", async () => {
  serveSignedIn(() => json({}));
  history.replaceState(null, "", "/nope");
  renderWithQueries(<App />);
  await screen.findByRole("heading", { name: "Page not found" });
});
