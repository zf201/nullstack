import { screen, waitFor, within } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { App } from "./App";
import { appName } from "./lib/app";
import { renderWithQueries } from "./test/render";
import { json, problem, serve } from "./test/server";

// The customers in the whole app, as people use it.

const ana = { id: "1", name: "Ana", email: "ana@example.com", status: "lead", notes: "", version: 1, createdAt: "2026-01-01T02:00:00Z" };

/** The link in the sidebar: a module may have the same name as a page here. */
const linkTo = (href: string) => {
  const link = document.querySelector(`nav a[href="${href}"]`);
  if (!link) throw new Error(`there is no link to ${href}`);
  return link;
};

function open(url: string) {
  history.replaceState(null, "", url);
  renderWithQueries(<App />);
}

test("shows a customer that was just added, and opens it", async () => {
  const saved: unknown[] = [];
  serve((request) => {
    if (request.url.endsWith("/1")) return json(ana);
    if (request.method === "GET") return json({ items: saved });
    saved.push(ana);
    return json(ana, 201);
  });
  open("/customers");
  await screen.findByRole("heading", { name: "No customers yet" });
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
  await userEvent.type(await screen.findByRole("combobox", { name: "Go to" }), "new customer");
  expect(
    within(screen.getByRole("listbox"))
      .getAllByRole("option")
      .map((option) => option.textContent),
  ).toEqual([expect.stringContaining("New customer")]);
  await userEvent.keyboard("{Enter}");
  await screen.findByRole("dialog", { name: "New customer" });
});

test("says that a customer does not exist, in the title, too", async () => {
  serve(() => problem(404, "not_found", "This customer does not exist"));
  open("/customers/9");
  await screen.findByRole("heading", { level: 1, name: "This customer does not exist" });
  await waitFor(() => expect(document.title).toBe(`This customer does not exist · ${appName}`));
});

test("deletes a customer on its page, and leaves the page once that worked", async () => {
  let finish = () => {};
  const isDone = new Promise<void>((resolve) => (finish = resolve));
  serve(async (request) => {
    if (request.method === "GET") return json(request.url.endsWith("/1") ? ana : { items: [] });
    await isDone;
    return new Response(null, { status: 204 });
  });
  open("/customers/1");
  await userEvent.click(await screen.findByRole("button", { name: "Delete…" }));
  await userEvent.click(await screen.findByRole("button", { name: "Delete customer" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "Delete…" }).getAttribute("aria-busy")).toBe("true"));
  expect(location.pathname).toBe("/customers/1");
  finish();
  await waitFor(() => expect(location.pathname).toBe("/customers"));
  await screen.findByText("Ana was deleted");
});

test("says that nobody is signed in, without another try", async () => {
  serve(() => problem(401, "unauthenticated", "Sign in first"));
  open("/customers");
  await screen.findByRole("heading", { name: "You are not signed in." });
  expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
});

test("keeps the navigation when a page breaks, later or at once", async () => {
  const log = vi.spyOn(console, "error").mockImplementation(() => {});
  serve(() => json({ items: [null] }));
  open("/customers");
  await screen.findByText("This page could not be shown");
  await userEvent.click(linkTo("/dev/ui"));
  await screen.findByRole("heading", { name: "Components" });
  await userEvent.click(linkTo("/customers")); // breaks at once, from the cache
  await screen.findByText("This page could not be shown");
  log.mockRestore();
});

test("asks before a link or a toast drops what was typed", async () => {
  serve((request) => (request.method === "GET" && !request.url.endsWith("/1") ? json({ items: [] }) : json(ana, request.method === "GET" ? 200 : 201)));
  open("/customers");
  await screen.findByRole("heading", { name: "No customers yet" });
  await userEvent.keyboard("n");
  await userEvent.type(await screen.findByLabelText("Name"), "Ana");
  await userEvent.type(screen.getByLabelText("Email"), "ana@example.com");
  await userEvent.click(screen.getByRole("button", { name: "Add customer" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await userEvent.keyboard("n");
  await userEvent.type(await screen.findByLabelText("Name"), "Eva");

  await userEvent.click(linkTo("/dev/ui"));
  await userEvent.click(await screen.findByRole("button", { name: "Keep editing" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect([location.pathname, screen.getByLabelText<HTMLInputElement>("Name").value]).toEqual(["/customers", "Eva"]);

  await userEvent.click(screen.getByRole("button", { name: "Open" }));
  await userEvent.click(await screen.findByRole("button", { name: "Discard" }));
  await screen.findByRole("heading", { name: "Ana" });
  expect(location.pathname).toBe("/customers/1");
});
