import { afterEach, describe, expect, test, vi } from "vitest";
import { client } from "../api/client.gen";
import { problem, serve } from "../test/server";
import { messageFor } from "./problem";
import { createQueryClient } from "./query";

// As the generated queries do it.
const load = () =>
  createQueryClient().fetchQuery({
    queryKey: ["thing"],
    queryFn: async ({ signal }) => (await client.get({ url: "/api/things/1", signal, throwOnError: true })).data,
    retryDelay: 0,
  });

test("does not repeat a request that the API refused", async () => {
  const requests = serve(() => problem(401, "unauthenticated", "Not signed in"));
  await expect(load()).rejects.toMatchObject({ status: 401 });
  expect(requests).toHaveLength(1);
});

test.each([
  ["a page of HTML", () => new Response("<html>Sign in to the network</html>", { headers: { "Content-Type": "text/html" } })],
  ["an empty answer without a type", () => new Response("", { status: 200 })],
  ["an answer of length 0", () => new Response(null, { status: 200, headers: { "Content-Type": "application/json", "Content-Length": "0" } })],
  ["an answer that is not marked as JSON", () => new Response("{}", { headers: { "Content-Type": "text/plain" } })],
])("does not take %s for data", async (_, answer) => {
  serve(answer);
  const error = await load().then(
    () => undefined,
    (reason: unknown) => reason,
  );
  expect(messageFor(error)).toContain("unexpected answer");
});

describe("a server that does not answer", () => {
  const limits = () => {
    const own = AbortSignal.timeout.bind(AbortSignal);
    return vi.spyOn(AbortSignal, "timeout").mockImplementation(() => own(1));
  };
  const never = () =>
    serve(
      (request) =>
        new Promise((_, reject) => {
          request.signal.addEventListener("abort", () => reject(request.signal.reason as Error));
        }),
    );
  afterEach(() => void vi.restoreAllMocks());

  test("is given up after 30 seconds, and not asked again", async () => {
    const timeout = limits();
    const requests = never();
    const error = await load().catch((reason: unknown) => reason);
    expect(messageFor(error)).toContain("did not answer in time");
    expect(timeout.mock.calls).toEqual([[30_000]]);
    expect(requests).toHaveLength(1);
  });

  test("has longer if the call says so, and any time for an upload", async () => {
    const timeout = limits();
    serve(() => new Response(null, { status: 204 }));
    const slow = { url: "/api/things/1", meta: { timeout: 120_000 } }; // the types of the client leave meta out
    await client.delete(slow);
    expect(timeout.mock.calls).toEqual([[120_000]]);
    const headers = { "Content-Type": "application/pdf" };
    await client.post({ url: "/files", body: new Uint8Array([1]), bodySerializer: null, headers });
    expect(timeout).toHaveBeenCalledTimes(1);
  });
});
