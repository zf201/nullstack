import { expect, test } from "vitest";
import { getCustomerOptions } from "../api/@tanstack/preact-query.gen";
import { problem, serve } from "../test/server";
import { messageFor } from "./problem";
import { createQueryClient } from "./query";

const load = () => createQueryClient().fetchQuery({ ...getCustomerOptions({ path: { id: "1" } }), retryDelay: 0 });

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
