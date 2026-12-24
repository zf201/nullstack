import { act, fireEvent, screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { LocationProvider } from "preact-iso";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { useFilters } from "../lib/filters";
import { useList } from "../lib/list";
import { renderWithQueries } from "../test/render";
import { Button } from "../ui/Button";
import { searchDelay } from "../ui/SearchInput";
import { ListPage } from "./ListPage";

type Page = { items: { id: string; name: string }[]; next?: string };

/** What the API was asked for, and how it answers. */
const load = vi.fn<(search: string, after: unknown) => Promise<Page>>();
const answer = (page: Page) => load.mockReset().mockResolvedValue(page);
const fail = () => load.mockReset().mockRejectedValue(new TypeError("Failed to fetch"));

const ana = { id: "1", name: "Ana" };
const eva = { id: "2", name: "Eva" };

function People() {
  const filters = useFilters("search");
  const { search } = filters.values;
  const list = useList({ queryKey: ["people", search], queryFn: ({ pageParam }: { pageParam: unknown }) => load(search, pageParam) });
  return (
    <ListPage
      title="People"
      noun="people"
      list={list}
      filters={filters}
      action={<Button>New person</Button>}
      empty={{ title: "No people yet" }}
      columns={[{ header: "Name", cell: (person) => person.name }]}
      rowHref={(person) => `/people/${person.id}`}
    />
  );
}

function open(address = "/people") {
  history.replaceState(null, "", address);
  return renderWithQueries(
    <LocationProvider>
      <People />
    </LocationProvider>,
  );
}

/** Answers once the test says so. */
function answerLater() {
  let finish = (_: Page) => {};
  load.mockReset().mockImplementation(() => new Promise((resolve) => (finish = resolve)));
  return (page: Page) => finish(page);
}

const names = () => screen.queryAllByRole("link").map((link) => link.textContent);
const isBusy = () => screen.getByRole("table").parentElement?.getAttribute("aria-busy") === "true";
const input = () => screen.getByRole<HTMLInputElement>("searchbox");

test("shows the shape of the table and says that it loads, then the rows", async () => {
  const finish = answerLater();
  open();
  expect(screen.getByRole("status").textContent).toBe("Loading…");
  expect(isBusy()).toBe(true);
  await act(() => finish({ items: [ana, eva] }));
  await screen.findByText("Ana");
  expect(names()).toEqual(["Ana", "Eva"]);
  expect(isBusy()).toBe(false);
  expect(screen.getByRole("status").textContent).toBe("Showing 2");
});

test("invites to add the first one, with nothing to search in", async () => {
  answer({ items: [] });
  open();
  await screen.findByRole("heading", { name: "No people yet" });
  expect(screen.queryByRole("searchbox")).toBeNull();
  expect(screen.getAllByRole("button", { name: "New person" })).toHaveLength(1);
});

test("says that nothing matches, and clears the search", async () => {
  answer({ items: [] });
  open("/people?search=a%26b");
  await screen.findByRole("heading", { name: "No people match “a&b”" });
  expect(load.mock.calls[0]?.[0]).toBe("a&b");
  answer({ items: [ana] });
  await userEvent.click(screen.getByRole("button", { name: "Clear search" }));
  await screen.findByText("Ana");
  expect(location.search).toBe("");
});

test("shows an error and tries again", async () => {
  fail();
  open();
  expect((await screen.findByRole("alert")).textContent).toContain("Could not reach the server");
  answer({ items: [ana] });
  await userEvent.click(screen.getByRole("button", { name: "Try again" }));
  await screen.findByText("Ana");
  expect(screen.queryByRole("alert")).toBeNull();
});

test("loads more, and keeps the rows when that fails", async () => {
  answer({ items: [ana], next: "page/2" });
  open("/people?search=a");
  const more = await screen.findByRole("button", { name: "Load more" });
  fail();
  await userEvent.click(more);
  await screen.findByRole("alert");
  expect(names()).toEqual(["Ana"]);

  answer({ items: [eva] });
  await userEvent.click(screen.getByRole("button", { name: "Try again" }));
  await screen.findByText("Eva");
  expect(names()).toEqual(["Ana", "Eva"]);
  expect(load.mock.calls).toEqual([["a", "page/2"]]);
  expect(screen.queryByRole("button", { name: "Load more" })).toBeNull();
});

test("loads more once however often it is clicked, and keeps the focus", async () => {
  answer({ items: [ana], next: "2" });
  open();
  const more = await screen.findByRole("button", { name: "Load more" });
  const finish = answerLater();
  await userEvent.click(more);
  await waitFor(() => expect(more.getAttribute("aria-busy")).toBe("true"));
  await userEvent.click(more);
  finish({ items: [eva], next: "3" });
  await screen.findByText("Eva");
  expect(load).toHaveBeenCalledTimes(1);
  expect(document.activeElement).toBe(more);
});

test("keeps the rows while it searches, and one entry in the history", async () => {
  answer({ items: [ana] });
  open();
  await screen.findByText("Ana");
  const entries = history.length;
  const finish = answerLater();
  await userEvent.type(input(), "ev");
  await waitFor(() => expect(load).toHaveBeenCalled());
  expect(isBusy()).toBe(true);
  expect(names()).toEqual(["Ana"]);
  expect(screen.getByRole("status").textContent).toBe("Loading…");
  finish({ items: [eva] });
  await waitFor(() => expect(names()).toEqual(["Eva"]));
  expect(isBusy()).toBe(false);
  expect(location.search).toBe("?search=ev");
  expect(history.length).toBe(entries); // Back leaves the page, not one letter
  expect(load).toHaveBeenCalledTimes(1);
});

test("does not load more while the list is refreshed, which would cut that short", async () => {
  answer({ items: [ana], next: "2" });
  const { queryClient } = open();
  const more = await screen.findByRole("button", { name: "Load more" });
  const finish = answerLater();
  void queryClient.invalidateQueries();
  await waitFor(() => expect(load).toHaveBeenCalledTimes(1));
  await userEvent.click(more);
  await act(() => finish({ items: [ana, eva], next: "3" }));
  await screen.findByText("Eva");
  expect(load.mock.calls).toEqual([["", {}]]);
});

test("Escape clears the search", async () => {
  answer({ items: [ana] });
  open("/people?search=a");
  await userEvent.type(input(), "b{Escape}");
  expect(input().value).toBe("");
  await waitFor(() => expect(location.search).toBe(""));
});

describe("the search field", () => {
  // Only these two, so that everything else still runs by itself.
  beforeEach(() => void vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] }));
  afterEach(() => void vi.useRealTimers());

  const type = (value: string) => act(() => void fireEvent.input(input(), { target: { value } }));
  const wait = (milliseconds: number) => act(() => void vi.advanceTimersByTime(milliseconds));

  test("searches once typing pauses, and follows the address, as with Back", async () => {
    answer({ items: [ana] });
    open("/people?search=old");
    expect(input().value).toBe("old");
    await type("an");
    await wait(searchDelay - 1);
    await type("ana ");
    await wait(searchDelay - 1);
    expect(location.search).toBe("?search=old");
    await wait(1);
    expect(location.search).toBe("?search=ana");

    await type("anab");
    await act(() => {
      history.replaceState(null, "", "/people?search=eva");
      dispatchEvent(new PopStateEvent("popstate"));
    });
    expect(input().value).toBe("eva");
    await wait(searchDelay * 2);
    expect(location.search).toBe("?search=eva"); // what was typed before does not come back
  });
});
