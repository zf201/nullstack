import { fireEvent, render, screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { useForm } from "../lib/form";
import { goToSite, losesUnsaved } from "../lib/leave";
import { invalid } from "../lib/problem";
import { Confirmer } from "../ui/Confirm";
import { Field } from "../ui/Field";
import { Input } from "../ui/Input";
import { FormDialog } from "./FormDialog";

type Values = { name: string; email: string };

function Example({
  save,
  onSaved = () => {},
  onClose = () => {},
}: {
  save: (values: Values) => Promise<string>;
  onSaved?: (saved: string) => void;
  onClose?: () => void;
}) {
  const form = useForm({ initial: { name: "", email: "" }, save, onSaved });
  return (
    <>
      <FormDialog title="New person" submitLabel="Save" form={form} onClose={onClose}>
        <Field label="Name" error={form.errors.name}>
          <Input {...form.field("name")} />
        </Field>
        <Field label="Email" error={form.errors.email}>
          <Input {...form.field("email")} />
        </Field>
      </FormDialog>
      <Confirmer />
    </>
  );
}

const input = (label: string) => screen.getByLabelText<HTMLInputElement>(new RegExp(`^${label}`));
const button = () => screen.getByRole<HTMLButtonElement>("button", { name: "Save" });

test("puts the server's errors at their fields, keeps the values and focuses the first wrong field", async () => {
  render(
    <Example
      save={() =>
        Promise.reject(
          invalid([
            { field: "email", message: "is taken" },
            { field: "name", message: "must not be blank" },
          ]),
        )
      }
    />,
  );
  await userEvent.type(input("Email"), "ana@example.com");
  await userEvent.click(button());
  const message = await screen.findByText("Name must not be blank.");
  expect(message.closest("p")?.id).toBe(input("Name").getAttribute("aria-describedby"));
  expect(screen.getByText("Email is taken.")).toBeTruthy();
  expect(input("Name").getAttribute("aria-invalid")).toBe("true");
  await waitFor(() => expect(document.activeElement).toBe(input("Name")));
  expect(input("Email").value).toBe("ana@example.com");
  expect(screen.queryByRole("alert")).toBeNull();
});

test("shows everything else as a message, until the next try", async () => {
  const save = vi.fn((_: Values) => Promise.reject<string>(invalid([{ field: "nickname", message: "is taken" }])));
  render(<Example save={save} />);
  await userEvent.click(button());
  expect((await screen.findByRole("alert")).textContent).toBe("Validation failed: nickname is taken");
  save.mockRejectedValueOnce(new TypeError("Failed to fetch"));
  await userEvent.click(button());
  await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("Could not reach the server"));
  save.mockResolvedValueOnce("Ana");
  await userEvent.click(button());
  await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
});

test("sends once, however often it is asked, and keeps the focus on the button", async () => {
  let finish = (_: string) => {};
  const save = vi.fn(() => new Promise<string>((resolve) => (finish = resolve)));
  const onSaved = vi.fn();
  render(<Example save={save} onSaved={onSaved} />);
  const form = button().form;
  if (!form) throw new Error("the button has no form");
  fireEvent.submit(form); // both before the button had time to change
  fireEvent.submit(form);
  await userEvent.click(button());
  expect(button().getAttribute("aria-busy")).toBe("true");
  expect(document.activeElement).toBe(button());
  finish("Ana");
  await waitFor(() => expect(onSaved.mock.calls).toEqual([["Ana"]]));
  expect(save).toHaveBeenCalledTimes(1);
});

test("sends what was filled in at once and just before, as by a password manager", async () => {
  const save = vi.fn((_: Values) => Promise.resolve("Ana"));
  render(<Example save={save} />);
  for (const [label, value] of [
    ["Name", "Ana"],
    ["Email", "ana@example.com"],
  ] as const) {
    input(label).value = value;
    input(label).dispatchEvent(new Event("input", { bubbles: true })); // does not wait for a render
  }
  button().click();
  await waitFor(() => expect(save).toHaveBeenCalledWith({ name: "Ana", email: "ana@example.com" }));
});

test("knows of unsaved text, and warns before the page is left", async () => {
  render(<Example save={() => Promise.resolve("Ana")} />);
  const leave = () => {
    const event = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(event);
    return event.defaultPrevented;
  };
  expect(leave()).toBe(false);
  await userEvent.type(input("Name"), "A");
  expect(leave()).toBe(true);
  await userEvent.clear(input("Name"));
  await waitFor(() => expect(leave()).toBe(false));
});

test("asks before it drops what was typed", async () => {
  const onClose = vi.fn();
  render(<Example save={() => Promise.resolve("Ana")} onClose={onClose} />);
  await userEvent.type(input("Name"), "Ana");
  await userEvent.keyboard("{Escape}");
  await userEvent.click(await screen.findByRole("button", { name: "Keep editing" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect(input("Name").value).toBe("Ana");
  expect(onClose).not.toHaveBeenCalled();

  await userEvent.keyboard("{Escape}");
  await userEvent.click(await screen.findByRole("button", { name: "Discard" }));
  await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
});

test("does not close while it saves", async () => {
  const onClose = vi.fn();
  render(<Example save={() => new Promise(() => {})} onClose={onClose} />);
  await userEvent.click(button());
  await userEvent.keyboard("{Escape}");
  await new Promise((resolve) => setTimeout(resolve, 10));
  expect(onClose).not.toHaveBeenCalled();
});

/** Shows an amount, a day, and a status that has no field. */
function Numbers({ save, reload }: { save: (values: object) => Promise<string>; reload?: () => Promise<{ amount: string; day: string; status: string }> }) {
  const form = useForm({ initial: { amount: "1", day: "", status: "new" }, save, reload, onSaved: () => {} });
  return (
    <FormDialog title="Sizes" submitLabel="Save" form={form} onClose={() => {}}>
      <Field label="Amount" error={form.errors.amount}>
        <Input {...form.field("amount")} type="number" />
      </Field>
      <Field label="Day" optional error={form.errors.day}>
        <Input {...form.field("day")} type="date" />
      </Field>
    </FormDialog>
  );
}

test("says at the top what is wrong with a value that has no field", async () => {
  render(<Numbers save={() => Promise.reject(invalid([{ field: "status", message: "must be one of: old" }]))} />);
  await userEvent.click(button());
  expect((await screen.findByRole("alert")).textContent).toBe("Validation failed: status must be one of: old");
});

test("does not send an empty number as 0, nor half a date as none", async () => {
  const save = vi.fn(() => Promise.resolve(""));
  render(<Numbers save={save} />);
  await userEvent.clear(input("Amount"));
  Object.defineProperty(input("Day"), "validity", { value: { badInput: true } }); // jsdom has no half dates
  await userEvent.click(button());
  await screen.findByText("Amount is required.");
  await screen.findByText("Day is not complete.");
  expect(save).not.toHaveBeenCalled();
});

test("takes an error away once the field is corrected", async () => {
  render(<Example save={() => Promise.reject(invalid(["name", "email"].map((field) => ({ field, message: "is taken" }))))} />);
  await userEvent.click(button());
  await screen.findByText("Name is taken.");
  await userEvent.type(input("Name"), "A");
  expect(screen.queryByText("Name is taken.")).toBeNull();
  expect(input("Name").getAttribute("aria-invalid")).toBeNull();
  expect(screen.getByText("Email is taken.")).toBeTruthy();
});

test("loads what somebody else has changed, and keeps what was typed", async () => {
  const save = vi.fn((_: object) => Promise.reject<string>(Object.assign(new Error(), { status: 409, code: "order_changed", title: "Somebody was faster" })));
  render(<Numbers save={save} reload={() => Promise.resolve({ amount: "5", day: "2026-01-02", status: "old" })} />);
  await userEvent.clear(input("Amount"));
  await userEvent.type(input("Amount"), "3");
  await userEvent.click(button());
  await userEvent.click(await screen.findByRole("button", { name: "Load the newer version" }));
  await screen.findByText("Somebody else changed this to “5”. Saving replaces it.");
  expect([input("Amount").value, input("Day").value]).toEqual(["3", "2026-01-02"]);
  await userEvent.click(button());
  await waitFor(() => expect(save.mock.lastCall).toEqual([{ amount: "3", day: "2026-01-02", status: "old" }]));
});

test("asks on Back, too, and leaves the history as it was", async () => {
  history.replaceState(null, "", "/people");
  const onClose = vi.fn();
  const { unmount } = render(<Example save={() => Promise.resolve("Ana")} onClose={onClose} />);
  await userEvent.type(input("Name"), "Ana");
  history.back();
  await userEvent.click(await screen.findByRole("button", { name: "Keep editing" }));
  expect(input("Name").value).toBe("Ana");
  expect(history.state).toEqual({ isBackEntry: true }); // for the next Back
  history.back();
  await userEvent.click(await screen.findByRole("button", { name: "Discard" }));
  await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
  unmount();
  await waitFor(() => expect(history.state).toBeNull());
});

test("two forms that close together take one step back", async () => {
  history.replaceState({ page: 1 }, "", "/people");
  history.pushState({ page: 2 }, "", "/people");
  const back = vi.spyOn(history, "back");
  const form = <Example save={() => Promise.resolve("")} />;
  const { unmount } = render(
    <>
      {form}
      {form}
    </>,
  );
  await waitFor(() => expect(history.state).toEqual({ isBackEntry: true }));
  unmount();
  await waitFor(() => expect(history.state).toEqual({ page: 2 }));
  await new Promise((resolve) => setTimeout(resolve, 20));
  expect(back).toHaveBeenCalledTimes(1);
  expect(history.state).toEqual({ page: 2 });
  back.mockRestore();
});

test("a page or another site may be opened after saving, without a question", async () => {
  const asks: boolean[] = [];
  const onSaved = () => {
    const leave = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(leave);
    asks.push(losesUnsaved("/elsewhere"), leave.defaultPrevented);
  };
  render(<Example save={() => Promise.resolve("Ana")} onSaved={onSaved} />);
  await userEvent.type(input("Name"), "Ana");
  expect(losesUnsaved("/elsewhere")).toBe(true);
  await userEvent.click(button());
  await waitFor(() => expect(asks).toEqual([false, false]));
});

test("has something to lose while it saves, even if nothing was typed", async () => {
  render(<Example save={() => new Promise(() => {})} />);
  expect(losesUnsaved("/elsewhere")).toBe(false);
  await userEvent.click(button());
  expect(losesUnsaved("/elsewhere")).toBe(true);
});

test("goToSite takes only addresses of the web", () => {
  for (const address of ["javascript:alert(1)", "mailto:ana@example.com", "/orders"]) expect(() => goToSite(address), address).toThrow("http");
});
