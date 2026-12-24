import { fireEvent, render } from "@testing-library/preact";
import { expect, test, vi } from "vitest";
import { useShortcut } from "./shortcuts";

function Example({ run }: { run: (keys: string) => void }) {
  useShortcut("n", () => run("n"));
  useShortcut("mod+k", () => run("mod+k"));
  return <input aria-label="Name" />; // eslint-disable-line no-restricted-syntax -- lib does not know ui
}

test("runs on its key, but not while typing, behind a dialog, or with a key of the browser", () => {
  const run = vi.fn();
  const { getByLabelText } = render(<Example run={run} />);
  fireEvent.keyDown(document.body, { key: "n" });
  expect(run.mock.calls).toEqual([["n"]]);
  run.mockClear();

  fireEvent.keyDown(getByLabelText("Name"), { key: "n" });
  fireEvent.keyDown(document.body, { key: "K", ctrlKey: true, metaKey: true, shiftKey: true });
  const dialog = document.body.appendChild(document.createElement("dialog"));
  dialog.open = true;
  fireEvent.keyDown(document.body, { key: "n" });
  dialog.remove();
  expect(run).not.toHaveBeenCalled();
});
