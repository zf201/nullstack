import { act, fireEvent, screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { renderWithQueries } from "../../test/render";
import { json, noConnection, problem, serve } from "../../test/server";
import { CustomerList, searchDelay } from "./CustomerList";

const ana = { id: "1", name: "Ana", email: "ana@example.com", createdAt: "2026-01-01T02:00:00Z" };
const eva = { id: "2", name: "Eva", email: "eva@example.com", createdAt: "2025-06-01T12:00:00Z" };

const show = (search = "") => renderWithQueries(<CustomerList search={search} onSearch={() => {}} />);
const rows = () => screen.queryAllByRole("listitem").map((row) => row.textContent);

test("shows that it loads, then the customers", async () => {
  serve(() => json({ items: [ana, eva] }));
  show();
  expect(screen.getByText("Loading…")).toBeTruthy();
  await screen.findByText("Ana");
  expect(screen.queryByText("Loading…")).toBeNull();
  expect(rows()).toHaveLength(2);
  expect(rows()[1]).toContain("eva@example.com");
  expect(screen.queryByRole("button")).toBeNull();
});

test("shows times in the reader's time zone", async () => {
  serve(() => json({ items: [ana] }));
  show();
  await screen.findByText("Ana");
  expect(rows()[0]).toContain("2025"); // still the old year in New York
});

test("says that there are no customers", async () => {
  serve(() => json({ items: [] }));
  show();
  expect(await screen.findByText("No customers yet.")).toBeTruthy();
});

test("says that nothing matches the search", async () => {
  const requests = serve(() => json({ items: [] }));
  show("a&b");
  expect(await screen.findByText("No customers match “a&b”.")).toBeTruthy();
  expect(new URL(requests[0]?.url ?? "").searchParams.get("search")).toBe("a&b");
});

test("shows an error and tries again", async () => {
  serve(noConnection);
  show();
  expect((await screen.findByRole("alert")).textContent).toContain("Could not reach the server");
  serve(() => json({ items: [ana] }));
  await userEvent.click(screen.getByRole("button", { name: "Try again" }));
  await screen.findByText("Ana");
  expect(screen.queryByRole("alert")).toBeNull();
});

test("does not repeat a request that the API refused", async () => {
  const requests = serve(() => problem(401, "unauthenticated", "Not signed in"));
  show();
  expect((await screen.findByRole("alert")).textContent).toContain("Not signed in");
  expect(requests).toHaveLength(1);
});

test("does not take a page of HTML for a list", async () => {
  serve(() => new Response("<html>Sign in to the network</html>", { headers: { "Content-Type": "text/html" } }));
  show();
  expect((await screen.findByRole("alert")).textContent).toContain("unexpected answer");
});

test("loads more, and keeps the rows when that fails", async () => {
  const requests = serve(() => json({ items: [ana], next: "page/2" }));
  show("a");
  const more = await screen.findByRole("button", { name: "Load more" });
  expect(new URL(requests[0]?.url ?? "").searchParams.has("after")).toBe(false);

  serve(noConnection);
  await userEvent.click(more);
  await screen.findByRole("alert");
  expect(rows()).toHaveLength(1);

  const later = serve(() => json({ items: [eva] }));
  await userEvent.click(screen.getByRole("button", { name: "Try again" }));
  await screen.findByText("Eva");
  expect(rows()).toHaveLength(2);
  expect(later).toHaveLength(1);
  const params = new URL(later[0]?.url ?? "").searchParams;
  expect([params.get("search"), params.get("after")]).toEqual(["a", "page/2"]);
  expect(screen.queryByRole("button")).toBeNull();
});

test.each([
  ["an empty answer without a type", () => new Response("", { status: 200 })],
  ["an answer of length 0", () => new Response(null, { status: 200, headers: { "Content-Type": "application/json", "Content-Length": "0" } })],
  ["an answer that is not marked as JSON", () => new Response("{}", { headers: { "Content-Type": "text/plain" } })],
])("does not take %s for a list", async (_, answer) => {
  serve(answer);
  show();
  expect((await screen.findByRole("alert")).textContent).toContain("unexpected answer");
});

test("says that it loads while the rows of the search before stay", async () => {
  serve(() => json({ items: [ana] }));
  const list = (search: string) => <CustomerList search={search} onSearch={() => {}} />;
  const { rerender } = renderWithQueries(list(""));
  await screen.findByText("Ana");
  expect(screen.getByRole("list").getAttribute("aria-busy")).toBe("false");

  let finish = (_: Response) => {};
  serve(() => new Promise<Response>((resolve) => (finish = resolve)));
  rerender(list("eva"));
  expect((await screen.findByText("Loading…")).getAttribute("role")).toBe("status");
  expect(screen.getByRole("list").getAttribute("aria-busy")).toBe("true");
  expect(rows()).toHaveLength(1);

  finish(json({ items: [eva] }));
  await screen.findByText("Eva");
  expect(screen.queryByText("Loading…")).toBeNull();
  expect(screen.getByRole("list").getAttribute("aria-busy")).toBe("false");
});

test("keeps the focus on the button while it loads more", async () => {
  serve(() => json({ items: [ana], next: "2" }));
  show();
  const more = await screen.findByRole("button", { name: "Load more" });
  let finish = (_: Response) => {};
  const requests = serve(() => new Promise<Response>((resolve) => (finish = resolve)));
  await userEvent.click(more);
  await waitFor(() => expect(more.getAttribute("aria-disabled")).toBe("true"));
  expect(document.activeElement).toBe(more);
  await userEvent.click(more);
  finish(json({ items: [eva], next: "3" }));
  await screen.findByText("Eva");
  expect(requests).toHaveLength(1);
  expect(document.activeElement).toBe(more);
});

describe("search input", () => {
  // Only these two, so that everything else still runs by itself.
  beforeEach(() => void vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] }));
  afterEach(() => void vi.useRealTimers());

  const input = () => screen.getByLabelText<HTMLInputElement>("Search");
  const type = (value: string) => act(() => void fireEvent.input(input(), { target: { value } }));
  const wait = (milliseconds: number) => act(() => void vi.advanceTimersByTime(milliseconds));

  test("searches once typing pauses", async () => {
    serve(() => json({ items: [] }));
    const onSearch = vi.fn();
    renderWithQueries(<CustomerList search="" onSearch={onSearch} />);
    await type("an");
    await wait(searchDelay - 1);
    await type("ana ");
    await wait(searchDelay - 1);
    expect(onSearch).not.toHaveBeenCalled();
    await wait(1);
    expect(onSearch.mock.calls).toEqual([["ana"]]);
  });

  test("follows a search that changes from outside, as with Back", async () => {
    serve(() => json({ items: [] }));
    const onSearch = vi.fn();
    const list = (search: string) => <CustomerList search={search} onSearch={onSearch} />;
    const { rerender } = renderWithQueries(list("ana"));
    expect(input().value).toBe("ana");
    await type("anab");
    rerender(list("eva"));
    expect(input().value).toBe("eva");
    await wait(searchDelay * 2);
    expect(onSearch).not.toHaveBeenCalled(); // what was typed before does not come back
  });
});
