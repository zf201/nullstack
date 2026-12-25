import { cleanup, configure } from "@testing-library/preact";
import { afterAll, afterEach, vi } from "vitest";
import { client } from "../api/client.gen";

if ("document" in globalThis) await import("./browser"); // the test of the linter runs without

// Outside a browser there is no page that relative addresses could start from.
client.setConfig({ baseUrl: "http://localhost" });

configure({ asyncUtilTimeout: 5000 }); // milliseconds: the computer is busy while null check runs

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  if ("document" in globalThis) {
    localStorage.clear();
    sessionStorage.clear();
  }
});

// Preact runs effects after the next frame, which must not come when the page is gone.
afterAll(async () => {
  if ("document" in globalThis) await new Promise((resolve) => requestAnimationFrame(() => setTimeout(resolve)));
});
