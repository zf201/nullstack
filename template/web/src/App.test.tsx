import { screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { App } from "./App";
import { renderWithQueries } from "./test/render";
import { json, serve } from "./test/server";

const ana = { id: "1", name: "Ana", email: "ana@example.com", createdAt: "2026-01-01T02:00:00Z" };

function open(url: string) {
  history.replaceState(null, "", url);
  renderWithQueries(<App />);
}

test("leads from / to the customers", async () => {
  serve(() => json({ items: [] }));
  open("/");
  await screen.findByRole("heading", { name: "Customers" });
  expect(location.pathname).toBe("/customers");
  expect(document.title).toBe("Customers");
});

test("says that a page does not exist", async () => {
  open("/nope");
  await screen.findByRole("heading", { name: "Page not found" });
  expect(screen.getByRole("link").getAttribute("href")).toBe("/customers");
  expect(document.title).toBe("Page not found");
});

test("keeps the search in the address", async () => {
  const requests = serve(() => json({ items: [] }));
  open("/customers?search=a%26b");
  const input = await screen.findByLabelText<HTMLInputElement>("Search");
  expect(input.value).toBe("a&b");
  await screen.findByText("No customers match “a&b”.");

  const entries = history.length;
  await userEvent.clear(input);
  await userEvent.type(input, "é+c");
  await screen.findByText("No customers match “é+c”.");
  expect(new URLSearchParams(location.search).get("search")).toBe("é+c");
  expect(new URL(requests.at(-1)?.url ?? "").searchParams.get("search")).toBe("é+c");
  expect(history.length).toBe(entries); // Back leaves the page, not one letter

  await userEvent.clear(input);
  await waitFor(() => expect(location.search).toBe(""));
});

test("lists a customer that was just added", async () => {
  const saved: unknown[] = [];
  serve((request) => {
    if (request.method === "GET") return json({ items: saved });
    saved.push(ana);
    return json(ana, 201);
  });
  open("/customers");
  await screen.findByText("No customers yet.");
  await userEvent.type(screen.getByLabelText("Name"), "Ana");
  await userEvent.type(screen.getByLabelText("Email"), "ana@example.com");
  await userEvent.click(screen.getByRole("button", { name: "Add customer" }));
  expect((await screen.findByRole("listitem")).textContent).toContain("Ana");
});
