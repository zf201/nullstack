import { screen, waitFor, within } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { LocationProvider } from "preact-iso";
import { expect, test } from "vitest";
import type { Customer } from "../../api";
import { renderWithQueries } from "../../test/render";
import { json, problem, serve } from "../../test/server";
import { Confirmer } from "../../ui/Confirm";
import { Toaster } from "../../ui/Toast";
import { CustomerList } from "./CustomerList";

// What every list does is tested in layouts/ListPage.test.tsx.

const ana: Customer = { id: "1", name: "Ana", email: "ana@example.com", status: "active", notes: "", version: 1, createdAt: "2026-01-01T02:00:00Z" };
const eva: Customer = { ...ana, id: "2", name: "Eva", email: "eva@example.com", status: "lead" };

function open(url: string) {
  history.replaceState(null, "", url);
  renderWithQueries(
    <LocationProvider>
      <CustomerList />
      <Confirmer />
      <Toaster />
    </LocationProvider>,
  );
}

const names = () =>
  within(screen.getByRole("table"))
    .queryAllByRole("link")
    .map((link) => link.textContent);

async function deleteAna() {
  await userEvent.click(await screen.findByRole("button", { name: "Actions for Ana" }));
  await userEvent.click(await screen.findByRole("menuitem", { name: "Delete…" }));
  await userEvent.click(await screen.findByRole("button", { name: "Delete customer" }));
}

test("filters by status, and keeps the filter in the address", async () => {
  const requests = serve(() => json({ items: [ana] }));
  open("/customers?search=a");
  await screen.findByRole("link", { name: "Ana" });
  await userEvent.selectOptions(screen.getByLabelText("Status"), "Active");
  await waitFor(() => expect(location.search).toBe("?search=a&status=active"));
  await waitFor(() => expect(new URL(requests.at(-1)?.url ?? "").search).toBe("?search=a&status=active"));
});

test("deletes a customer after a question", async () => {
  let saved = [ana, eva];
  const requests = serve((request) => {
    if (request.method === "GET") return json({ items: saved });
    saved = [eva];
    return new Response(null, { status: 204 });
  });
  open("/customers");
  await deleteAna();
  expect(await screen.findByText("Ana was deleted")).toBeTruthy();
  await waitFor(() => expect(names()).toEqual(["Eva"]));
  expect(requests.filter(({ method }) => method === "DELETE").map(({ url }) => new URL(url).pathname)).toEqual(["/api/customers/1"]);
});

test("puts a customer back that the server does not delete", async () => {
  serve((request) => (request.method === "GET" ? json({ items: [ana, eva] }) : problem(409, "customer_in_use", "Other data still belongs to this customer")));
  open("/customers");
  await deleteAna();
  expect((await screen.findByRole("alert")).textContent).toContain("Ana could not be deleted. Other data still belongs to this customer");
  await waitFor(() => expect(names()).toEqual(["Ana", "Eva"]));
});

test("deletes nothing after Cancel", async () => {
  const requests = serve(() => json({ items: [ana] }));
  open("/customers");
  await userEvent.click(await screen.findByRole("button", { name: "Actions for Ana" }));
  await userEvent.click(await screen.findByRole("menuitem", { name: "Delete…" }));
  await userEvent.click(await screen.findByRole("button", { name: "Cancel" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect(names()).toEqual(["Ana"]);
  expect(requests.map(({ method }) => method)).toEqual(["GET"]);
});

test("keeps the focus at the list when its last row is deleted", async () => {
  let saved = [ana];
  serve((request) => {
    if (request.method === "GET") return json({ items: saved });
    saved = [];
    return new Response(null, { status: 204 });
  });
  open("/customers");
  await deleteAna();
  await screen.findByRole("heading", { name: "No customers yet" });
  await waitFor(() => expect(document.activeElement?.contains(screen.getByRole("heading", { name: "No customers yet" }))).toBe(true));
  expect(document.activeElement).not.toBe(document.body);
});

test("edits again from what was just saved, before the list is loaded again", async () => {
  const versions: number[] = [];
  let lists = 0;
  serve(async (request) => {
    if (request.method === "GET") return lists++ === 0 ? json({ items: [ana] }) : new Promise<Response>(() => {});
    const body = (await request.json()) as Customer;
    versions.push(body.version);
    return json({ ...ana, ...body, version: body.version + 1 });
  });
  open("/customers");
  for (const name of ["Ana", "Ana"]) {
    await userEvent.click(await screen.findByRole("button", { name: `Actions for ${name}` }));
    await userEvent.click(await screen.findByRole("menuitem", { name: "Edit" }));
    await userEvent.click(await screen.findByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  }
  expect(versions).toEqual([1, 2]);
});
