import { cleanup } from "@testing-library/preact";
import { afterEach, vi } from "vitest";
import { client } from "../api/client.gen";

// Outside a browser there is no page that relative addresses could start from.
client.setConfig({ baseUrl: "http://localhost" });

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
