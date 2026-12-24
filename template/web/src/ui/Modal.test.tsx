import { fireEvent, render, screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { useState } from "preact/hooks";
import { expect, test } from "vitest";
import { Button } from "./Button";
import { confirm, Confirmer } from "./Confirm";
import { Dialog } from "./Dialog";
import { Input } from "./Input";

// The browser's own part, such as keeping the focus inside, is not in jsdom.

function Example({ canClose, closeOnOutside }: { canClose?: () => boolean; closeOnOutside?: boolean }) {
  const [isOpen, setIsOpen] = useState(false);
  return (
    <>
      <Button onClick={() => setIsOpen(true)}>Open</Button>
      {isOpen && (
        <Dialog title="Share" description="With a link" onClose={() => setIsOpen(false)} canClose={canClose} closeOnOutside={closeOnOutside}>
          <Input aria-label="Name" value="" onValue={() => {}} />
        </Dialog>
      )}
    </>
  );
}

const open = async () => {
  const opener = screen.getByRole("button", { name: "Open" });
  await userEvent.click(opener);
  return { opener, dialog: await screen.findByRole("dialog", { name: "Share" }) };
};
const gone = () => waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
const clickOutside = (dialog: HTMLElement) => {
  fireEvent.pointerDown(dialog);
  fireEvent.click(dialog);
};

test("starts in its first field, closes on Escape and gives the focus back", async () => {
  render(<Example />);
  const { opener } = await open();
  expect(document.activeElement).toBe(screen.getByLabelText("Name"));
  await userEvent.keyboard("{Escape}");
  await gone();
  expect(document.activeElement).toBe(opener);
});

test("closes on a click outside, but not when a selection of text ends there", async () => {
  render(<Example />);
  const { dialog } = await open();
  fireEvent.pointerDown(screen.getByLabelText("Name"));
  fireEvent.click(dialog);
  await new Promise((resolve) => setTimeout(resolve, 10));
  expect(screen.queryByRole("dialog")).not.toBeNull();
  clickOutside(dialog);
  await gone();
});

test("stays open while it must not close", async () => {
  render(<Example canClose={() => false} closeOnOutside={false} />);
  const { dialog } = await open();
  await userEvent.keyboard("{Escape}");
  clickOutside(dialog);
  await userEvent.click(screen.getByRole("button", { name: "Close" }));
  await new Promise((resolve) => setTimeout(resolve, 10));
  expect(screen.queryByRole("dialog")).not.toBeNull();
});

test("confirm starts on Cancel, and says yes only for its button", async () => {
  render(<Confirmer />);
  const ask = () => confirm({ title: "Delete Ana?", text: "This cannot be undone.", confirmLabel: "Delete", danger: true });

  let answer = ask();
  await screen.findByRole("alertdialog", { name: "Delete Ana?" });
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Cancel" }));
  await userEvent.keyboard("{Escape}");
  expect(await answer).toBe(false);
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());

  answer = ask();
  await userEvent.click(await screen.findByRole("button", { name: "Delete" }));
  expect(await answer).toBe(true);

  answer = ask(); // at once, as after "Delete all?" comes "Really?"
  await userEvent.click(await screen.findByRole("button", { name: "Delete" }));
  expect(await answer).toBe(true);
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
});
