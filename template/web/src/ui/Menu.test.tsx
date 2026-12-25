import { render, screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, test, vi } from "vitest";
import { Button } from "./Button";
import { Menu } from "./Menu";

const edit = vi.fn();
const onTheme = vi.fn();
const focused = () => document.activeElement?.textContent;
const trigger = () => screen.getByRole("button", { name: "Actions" });

beforeEach(() => {
  edit.mockReset();
  render(
    <Menu
      label="Customer"
      items={[
        { label: "Open", href: "#open" },
        { label: "Edit", onSelect: edit },
        { label: "Export", disabled: true, onSelect: edit },
        { separator: true },
        {
          radio: {
            value: "dark",
            options: [
              { value: "light", label: "Light" },
              { value: "dark", label: "Dark" },
            ],
            onValue: onTheme,
          },
        },
      ]}
    >
      {(props) => <Button {...props} label="Actions" icon="ellipsis" />}
    </Menu>,
  );
  trigger().focus();
});

test("moves with the arrows, Home, End and letters, and skips what is disabled", async () => {
  await userEvent.keyboard("{ArrowDown}");
  await waitFor(() => expect(focused()).toBe("Open"));
  expect(trigger().getAttribute("aria-expanded")).toBe("true");
  for (const [key, label] of [
    ["{ArrowDown}", "Edit"],
    ["{ArrowDown}", "Light"],
    ["{End}", "Dark"],
    ["{ArrowDown}", "Open"],
    ["{ArrowUp}", "Dark"],
    ["{Home}", "Open"],
    ["e", "Edit"],
    ["l", "Light"],
  ] as const) {
    await userEvent.keyboard(key);
    expect(focused()).toBe(label);
  }
  expect(screen.getByRole("menuitemradio", { name: "Dark" }).getAttribute("aria-checked")).toBe("true");
});

test("opens at the end with ArrowUp, and Escape gives the focus back", async () => {
  await userEvent.keyboard("{ArrowUp}");
  await waitFor(() => expect(focused()).toBe("Dark"));
  await userEvent.keyboard("{Escape}");
  expect(document.activeElement).toBe(trigger());
  await waitFor(() => expect(trigger().getAttribute("aria-expanded")).toBe("false"));
});

test("does the action once it has closed", async () => {
  edit.mockImplementation(() => expect(document.activeElement).toBe(trigger()));
  await userEvent.keyboard("{Enter}");
  await waitFor(() => expect(focused()).toBe("Open"));
  await userEvent.keyboard("e{Enter}");
  expect(edit).toHaveBeenCalledTimes(1);
  await userEvent.click(trigger());
  await userEvent.click(await screen.findByRole("menuitemradio", { name: "Light" }));
  expect(onTheme).toHaveBeenCalledWith("light");
});
