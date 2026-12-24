import { screen, waitFor, within } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { App } from "./App";
import { appName } from "./lib/app";
import { renderWithQueries } from "./test/render";
import { json, problem, serve } from "./test/server";

const ana = { id: "1", name: "Ana", email: "ana@example.com", status: "lead", notes: "", version: 1, createdAt: "2026-01-01T02:00:00Z" };

function open(url: string) {
  history.replaceState(null, "", url);
  renderWithQueries(<App />);
}

test("leads from / to the customers, and marks them in the navigation", async () => {
  serve(() => json({ items: [ana] }));
  open("/");
  await screen.findByRole("heading", { name: "Customers" });
  expect(location.pathname).toBe("/customers");
  expect(document.title).toBe(`Customers · ${appName}`);
  expect(screen.getByRole("link", { name: "Customers" }).getAttribute("aria-current")).toBe("page");
});

test("says that a page or a customer does not exist", async () => {
  serve(() => problem(404, "not_found", "This customer does not exist"));
  open("/nope");
  await screen.findByRole("heading", { name: "Page not found" });
  await userEvent.click(screen.getByRole("link", { name: "Customers" }));
  await waitFor(() => expect(location.pathname).toBe("/customers"));
});

test("shows a customer that was just added, and opens it", async () => {
  const saved: unknown[] = [];
  serve((request) => {
    if (request.url.endsWith("/1")) return json(ana);
    if (request.method === "GET") return json({ items: saved });
    saved.push(ana);
    return json(ana, 201);
  });
  open("/customers");
  await screen.findByText("No customers yet");
  await userEvent.keyboard("n");
  await userEvent.type(await screen.findByLabelText("Name"), "Ana");
  await userEvent.type(screen.getByLabelText("Email"), "ana@example.com");
  await userEvent.click(screen.getByRole("button", { name: "Add customer" }));
  await screen.findByRole("link", { name: "Ana" });
  await userEvent.click(screen.getByRole("button", { name: "Open" }));
  await screen.findByRole("heading", { name: "Ana" });
  expect(location.pathname).toBe("/customers/1");
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("main")));
});

test("finds pages and actions with ⌘K or Ctrl+K", async () => {
  serve(() => json({ items: [ana] }));
  open("/customers");
  await screen.findByRole("link", { name: "Ana" });
  await userEvent.keyboard("{Control>}k{/Control}");
  await userEvent.type(await screen.findByRole("combobox", { name: "Go to" }), "new");
  expect(
    within(screen.getByRole("listbox"))
      .getAllByRole("option")
      .map((option) => option.textContent),
  ).toEqual([expect.stringContaining("New customer")]);
  await userEvent.keyboard("{Enter}");
  await screen.findByRole("dialog", { name: "New customer" });
});
