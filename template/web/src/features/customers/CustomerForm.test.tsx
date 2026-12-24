import { screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import type { Customer } from "../../api";
import { renderWithQueries } from "../../test/render";
import { json, problem, serve } from "../../test/server";
import { CustomerForm } from "./CustomerForm";

// What every form does is tested in lib/form.test.tsx and ui/Modal.test.tsx.

const ana: Customer = { id: "1", name: "Ana", email: "ana@example.com", status: "active", notes: "", version: 3, createdAt: "2026-01-01T00:00:00Z" };

test("adds a customer", async () => {
  const requests = serve(() => json(ana, 201));
  const onClose = vi.fn();
  renderWithQueries(<CustomerForm onClose={onClose} />);
  await userEvent.type(screen.getByLabelText("Name"), "Ana");
  await userEvent.type(screen.getByLabelText("Email"), "ana@example.com");
  await userEvent.click(screen.getByRole("button", { name: "Add customer" }));
  await waitFor(() => expect(onClose).toHaveBeenCalled());
  expect(requests[0]?.method).toBe("POST");
  expect(await requests[0]?.json()).toEqual({ name: "Ana", email: "ana@example.com", notes: "" });
});

test("changes a customer, and stays open if somebody else was faster", async () => {
  const requests = serve(() => problem(409, "customer_changed", "Somebody else has changed this customer; load it again"));
  const onClose = vi.fn();
  renderWithQueries(<CustomerForm customer={ana} onClose={onClose} />);
  await userEvent.selectOptions(screen.getByLabelText("Status"), "Former");
  await userEvent.click(screen.getByRole("button", { name: "Save changes" }));
  expect((await screen.findByRole("alert")).textContent).toContain("Somebody else has changed this customer");
  expect(onClose).not.toHaveBeenCalled();
  expect([requests[0]?.method, new URL(requests[0]?.url ?? "").pathname]).toEqual(["PUT", "/api/customers/1"]);
  expect(await requests[0]?.json()).toEqual({ name: "Ana", email: "ana@example.com", status: "former", notes: "", version: 3 });
});
