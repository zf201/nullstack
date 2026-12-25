import { screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { renderWithQueries } from "../../test/render";
import { json, serve } from "../../test/server";
import { type Order, OrderForm } from "./OrderForm";

// src/ui/README.md shows this form as the one to copy.

const order: Order = { id: "1", customerId: "7", customerName: "Ana", dueOn: "2026-02-03", quantity: 4 };
const eva = { id: "8", name: "Eva", email: "eva@example.com", status: "lead", notes: "", version: 1, createdAt: "2026-01-01T00:00:00Z" };

test("adds an order with a customer, a day and a number", async () => {
  const requests = serve(() => json({ items: [eva] }));
  const save = vi.fn(() => Promise.resolve(order));
  renderWithQueries(<OrderForm save={save} onClose={() => {}} />);
  await userEvent.click(screen.getByRole("button", { name: "Add order" }));
  await screen.findByText("Customer is required.");
  await screen.findByText("Quantity is required.");
  expect(save).not.toHaveBeenCalled();

  await userEvent.type(screen.getByRole("combobox", { name: "Customer" }), "ev");
  await waitFor(() => expect(new URL(requests.at(-1)?.url ?? "").search).toBe("?search=ev"));
  await userEvent.click(await screen.findByRole("option", { name: /Eva/ }));
  await userEvent.clear(screen.getByLabelText("Due"));
  await userEvent.type(screen.getByLabelText("Due"), "2026-05-06");
  await userEvent.type(screen.getByLabelText("Quantity"), "1.200");
  await userEvent.click(screen.getByRole("button", { name: "Add order" }));
  await screen.findByText("Quantity must be a whole number, with digits only, such as 1200.");
  await userEvent.clear(screen.getByLabelText("Quantity"));
  await userEvent.type(screen.getByLabelText("Quantity"), "12");
  await userEvent.click(screen.getByRole("button", { name: "Add order" }));
  await waitFor(() => expect(save.mock.calls).toEqual([[{ customerId: "8", dueOn: "2026-05-06", quantity: 12 }]]));
});

test("changes an order, starting from what it has", async () => {
  const save = vi.fn(() => Promise.resolve(order));
  renderWithQueries(<OrderForm order={order} save={save} onClose={() => {}} />);
  expect(screen.getByRole<HTMLInputElement>("combobox", { name: "Customer" }).value).toBe("Ana");
  await userEvent.click(screen.getByRole("button", { name: "Save changes" }));
  await waitFor(() => expect(save.mock.calls).toEqual([[{ customerId: "7", dueOn: "2026-02-03", quantity: 4 }]]));
});
