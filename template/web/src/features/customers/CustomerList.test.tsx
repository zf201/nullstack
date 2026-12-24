import { fireEvent, screen, waitFor, waitForElementToBeRemoved } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { renderWithQueries } from "../../test/render";
import { json, noConnection, problem, serve } from "../../test/server";
import { CustomerList } from "./CustomerList";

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

test("searches once typing pauses", async () => {
  serve(() => json({ items: [ana] }));
  const onSearch = vi.fn();
  renderWithQueries(<CustomerList search="" onSearch={onSearch} />);
  await waitForElementToBeRemoved(() => screen.queryByText("Loading…"));
  await userEvent.type(screen.getByLabelText("Search"), "ana ");
  expect(onSearch).not.toHaveBeenCalled();
  await waitFor(() => expect(onSearch).toHaveBeenCalled());
  expect(onSearch.mock.calls).toEqual([["ana"]]);
});

test("follows a search that changes from outside, as with Back", async () => {
  serve(() => json({ items: [] }));
  const onSearch = vi.fn();
  const list = (search: string) => <CustomerList search={search} onSearch={onSearch} />;
  const input = () => screen.getByLabelText<HTMLInputElement>("Search");
  const { rerender } = renderWithQueries(list("ana"));
  expect(input().value).toBe("ana");
  fireEvent.input(input(), { target: { value: "anab" } });
  rerender(list("eva"));
  await waitFor(() => expect(input().value).toBe("eva"));
  await new Promise((resolve) => setTimeout(resolve, 400));
  expect(onSearch).not.toHaveBeenCalled(); // what was typed before does not come back
});
