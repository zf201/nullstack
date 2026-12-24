import { act, fireEvent, render, screen } from "@testing-library/preact";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { Modal } from "./Modal";
import { dismissErrors, toast, Toaster } from "./Toast";

beforeEach(() => void vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] }));
afterEach(() => void vi.useRealTimers());

const wait = (seconds: number) => act(() => void vi.advanceTimersByTime(seconds * 1000));
const texts = () => screen.queryAllByRole("button", { name: "Dismiss" }).map((button) => button.parentElement?.querySelector("span")?.textContent);

test("shows three at most, the same text once, and takes them away after a while", async () => {
  render(<Toaster />);
  await act(() => ["one", "two", "three", "four", "two"].forEach((text) => toast(text)));
  expect(texts()).toEqual(["three", "four", "two"]);
  await wait(5);
  expect(texts()).toEqual([]);
});

test("waits while somebody reads it", async () => {
  render(<Toaster />);
  await act(() => toast("Ana was added"));
  const message = screen.getByText("Ana was added").parentElement as HTMLElement;
  await act(() => void fireEvent.pointerEnter(message));
  await wait(60);
  expect(texts()).toHaveLength(1);
  await act(() => void fireEvent.pointerLeave(message));
  await wait(5);
  expect(texts()).toHaveLength(0);
});

test("keeps an error until it is dismissed or the next page opens", async () => {
  render(<Toaster />);
  await act(() => toast("Ana could not be deleted", { tone: "error" }));
  await wait(60);
  expect(screen.getByRole("alert").textContent).toContain("Ana could not be deleted");
  await act(() => dismissErrors());
  expect(texts()).toEqual([]);
});

test("shows in the dialog on top, because the page behind is out of reach", async () => {
  const page = (isOpen: boolean) => (
    <>
      <Toaster />
      {isOpen && (
        <Modal label="Order" onClose={() => {}}>
          {() => null}
        </Modal>
      )}
    </>
  );
  const { rerender } = render(page(true));
  await act(() => toast("Not deleted", { tone: "error" }));
  const isInDialog = () => screen.getByRole("alert").closest("dialog") !== null;
  expect(isInDialog()).toBe(true);
  rerender(page(false));
  await act(() => {});
  expect(isInDialog()).toBe(false);
  await act(() => dismissErrors());
});
