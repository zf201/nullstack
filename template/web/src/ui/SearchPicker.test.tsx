import { act, fireEvent, render, screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { useState } from "preact/hooks";
import { beforeEach, expect, test, vi } from "vitest";
import { Field } from "./Field";
import { SearchPicker } from "./SearchPicker";

type Person = { id: string; name: string };
const ana = { id: "1", name: "Ana" };
const eva = { id: "2", name: "Eva" };
const people = [ana, eva, { id: "3", name: "Hana" }];

const search = vi.fn<(text: string, signal: AbortSignal) => Promise<Person[]>>();
const field = () => screen.getByRole<HTMLInputElement>("combobox", { name: "Customer" });
const options = () => screen.queryAllByRole("option").map((option) => option.textContent);
const highlighted = () => document.getElementById(field().getAttribute("aria-activedescendant") ?? "")?.textContent;
const isOpen = () => field().getAttribute("aria-expanded") === "true";
const announced = () => screen.getByRole("status").textContent;

function Example({ initial = null }: { initial?: Person | null }) {
  const [person, setPerson] = useState<Person | null>(initial);
  return (
    <>
      <Field label="Customer">
        <SearchPicker value={person} onValue={setPerson} search={search} itemLabel={(item) => item.name} />
      </Field>
      <p data-testid="value">{person?.name ?? "nobody"}</p>
    </>
  );
}

const value = () => screen.getByTestId("value").textContent;

beforeEach(() => {
  search.mockReset();
  search.mockImplementation((text) => Promise.resolve(people.filter(({ name }) => name.toLowerCase().includes(text.toLowerCase()))));
});

test("shows the first ones on ArrowDown, moves around, and Enter chooses", async () => {
  render(<Example />);
  field().focus();
  await userEvent.keyboard("{ArrowDown}");
  await waitFor(() => expect(options()).toEqual(["Ana", "Eva", "Hana"]));
  expect(announced()).toBe("3 results");
  expect(highlighted()).toBe("Ana");
  await userEvent.keyboard("{ArrowUp}");
  expect(highlighted()).toBe("Hana");
  await userEvent.keyboard("{ArrowDown}{ArrowDown}{Enter}");
  expect([value(), field().value, isOpen()]).toEqual(["Eva", "Eva", false]);
  expect(document.activeElement).toBe(field());
});

test("searches once typing pauses, and stops the search before", async () => {
  render(<Example />);
  await userEvent.type(field(), "an");
  await waitFor(() => expect(options()).toEqual(["Ana", "Hana"]));
  expect(search.mock.calls.map(([text]) => text)).toEqual(["", "an"]);
  let finish = (_: Person[]) => {};
  search.mockImplementationOnce(() => new Promise((resolve) => (finish = resolve)));
  await userEvent.type(field(), "x");
  await waitFor(() => expect(search).toHaveBeenCalledTimes(3));
  expect(announced()).toBe("Searching…");
  await userEvent.clear(field());
  await userEvent.type(field(), "ev");
  expect(search.mock.calls[2]?.[1].aborted).toBe(true);
  await waitFor(() => expect(options()).toEqual(["Eva"]));
  await act(async () => {
    finish([ana]); // too late
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
  expect(options()).toEqual(["Eva"]);
});

test("closes on Escape, and a second Escape brings the value back", async () => {
  render(<Example initial={ana} />);
  await userEvent.click(field());
  await userEvent.keyboard("ev");
  expect(isOpen()).toBe(true);
  await userEvent.keyboard("{Escape}");
  expect([isOpen(), field().value]).toEqual([false, "ev"]);
  await userEvent.keyboard("{Escape}");
  expect([field().value, value()]).toEqual(["Ana", "Ana"]);
});

test("keeps the value when it is left with Tab, and clears it with its button", async () => {
  render(<Example initial={ana} />);
  await userEvent.click(field());
  await userEvent.keyboard("ev");
  await userEvent.tab();
  expect([isOpen(), field().value, value()]).toEqual([false, "Ana", "Ana"]);
  await userEvent.click(screen.getByRole("button", { name: "Clear the choice" }));
  expect([field().value, value()]).toEqual(["", "nobody"]);
  expect(document.activeElement).toBe(field());
});

test("a click chooses, and what is chosen is marked", async () => {
  render(<Example initial={ana} />);
  await userEvent.click(field());
  await waitFor(() => expect(screen.getByRole("option", { name: "Ana" }).getAttribute("aria-selected")).toBe("true"));
  await userEvent.click(screen.getByRole("option", { name: "Eva" }));
  expect(value()).toBe("Eva");
});

test("says that nothing matches, and that the search failed, and tries again on Enter", async () => {
  render(<Example />);
  await userEvent.type(field(), "zzz");
  await waitFor(() => expect(announced()).toBe("No results for “zzz”."));
  search.mockRejectedValueOnce(new TypeError("Failed to fetch"));
  await userEvent.clear(field());
  await waitFor(() => expect(announced()).toContain("Press Enter to try again"));
  await userEvent.keyboard("{Enter}");
  await waitFor(() => expect(options()).toHaveLength(3));
});

test("has no value once its text is gone, and its list has the name of the field", async () => {
  render(<Example initial={ana} />);
  await userEvent.clear(field());
  expect(value()).toBe("nobody");
  expect(screen.getByRole("listbox", { name: "Customer" })).toBeTruthy();
});

test("leaves Enter to an input method", async () => {
  render(<Example />);
  field().focus();
  await userEvent.keyboard("{ArrowDown}");
  await waitFor(() => expect(options()).toHaveLength(3));
  fireEvent.keyDown(field(), { key: "Enter", isComposing: true });
  expect([value(), isOpen()]).toEqual(["nobody", true]);
});
