import { fireEvent, render, screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { useForm } from "../lib/form";
import { Confirmer } from "../ui/Confirm";
import { Field } from "../ui/Field";
import { Input } from "../ui/Input";
import { FormDialog } from "./FormDialog";

type Values = { name: string; email: string };
const invalid = (...errors: { field: string; message: string }[]) =>
  Object.assign(new Error(), { status: 422, code: "invalid", title: "Validation failed", errors });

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

const input = (label: string) => screen.getByLabelText<HTMLInputElement>(label);
const button = () => screen.getByRole<HTMLButtonElement>("button", { name: "Save" });

test("puts the server's errors at their fields, keeps the values and focuses the first wrong field", async () => {
  render(<Example save={() => Promise.reject(invalid({ field: "email", message: "is taken" }, { field: "name", message: "must not be blank" }))} />);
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
  const save = vi.fn((_: Values) => Promise.reject<string>(invalid({ field: "nickname", message: "is taken" })));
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
