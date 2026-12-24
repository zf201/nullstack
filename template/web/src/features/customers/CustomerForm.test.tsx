import { onlineManager } from "@tanstack/preact-query";
import { fireEvent, screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test } from "vitest";
import { renderWithQueries } from "../../test/render";
import { badGateway, json, noConnection, problem, serve } from "../../test/server";
import { CustomerForm } from "./CustomerForm";

const nameInput = () => screen.getByLabelText<HTMLInputElement>("Name");
const emailInput = () => screen.getByLabelText<HTMLInputElement>("Email");
const button = () => screen.getByRole<HTMLButtonElement>("button");

async function submit() {
  renderWithQueries(<CustomerForm />);
  await userEvent.type(nameInput(), "Ana");
  await userEvent.type(emailInput(), "ana@example.com");
  await userEvent.click(button());
}

function expectValuesKept() {
  expect(nameInput().value).toBe("Ana");
  expect(emailInput().value).toBe("ana@example.com");
  expect(button().disabled).toBe(false);
}

afterEach(() => onlineManager.setOnline(true));

test("sends the customer and empties the form", async () => {
  const requests = serve(() => json({ id: "1", name: "Ana", email: "ana@example.com", createdAt: "2026-01-01T00:00:00Z" }, 201));
  await submit();
  await waitFor(() => expect(nameInput().value).toBe(""));
  expect(emailInput().value).toBe("");
  expect(button().disabled).toBe(false);
  expect(requests).toHaveLength(1);
  expect(requests[0]?.method).toBe("POST");
  expect(await requests[0]?.json()).toEqual({ name: "Ana", email: "ana@example.com" });
});

test("shows a field's error at the field and keeps the values", async () => {
  serve(() => problem(422, "invalid", "Validation failed", [{ field: "email", message: "is not an email address" }]));
  await submit();
  const message = await screen.findByText("is not an email address");
  expect(emailInput().getAttribute("aria-describedby")).toBe(message.id);
  expect(message.id).not.toBe("");
  expect(emailInput().getAttribute("aria-invalid")).toBe("true");
  expect(nameInput().hasAttribute("aria-describedby")).toBe(false);
  expect(nameInput().getAttribute("aria-invalid")).not.toBe("true");
  expect(screen.queryByRole("alert")).toBeNull();
  expectValuesKept();
});

test("shows errors of fields it does not have as the general message", async () => {
  serve(() =>
    problem(422, "invalid", "Validation failed", [
      { field: "nickname", message: "is taken" },
      { field: "", message: "expected object" },
    ]),
  );
  await submit();
  expect((await screen.findByRole("alert")).textContent).toBe("Validation failed: nickname is taken; expected object");
  expectValuesKept();
});

test("shows a refused email that is already in use", async () => {
  serve(() => problem(409, "email_taken", "A customer with this email already exists"));
  await submit();
  expect((await screen.findByRole("alert")).textContent).toBe("A customer with this email already exists");
  expectValuesKept();
});

test.each([
  ["no connection", noConnection, "Could not reach the server. Check your connection and try again."],
  ["a proxy's error page", badGateway, "The server gave an unexpected answer. Please try again later."],
])("explains %s, keeps the values and works again", async (_, answer, message) => {
  serve(answer);
  await submit();
  expect((await screen.findByRole("alert")).textContent).toBe(message);
  expectValuesKept();

  serve(() => json({}, 201));
  await userEvent.click(button());
  await waitFor(() => expect(nameInput().value).toBe(""));
  expect(screen.queryByRole("alert")).toBeNull();
});

test("fails at once when the browser knows it is offline", async () => {
  onlineManager.setOnline(false);
  serve(noConnection);
  await submit();
  expect((await screen.findByRole("alert")).textContent).toContain("Could not reach the server");
});

test("sends a double submit once", async () => {
  let finish = (_: Response) => {};
  const requests = serve(() => new Promise<Response>((resolve) => (finish = resolve)));
  await submit();
  await waitFor(() => expect(button().disabled).toBe(true));
  const form = button().form;
  if (!form) throw new Error("the button has no form");
  fireEvent.submit(form); // as Enter in a field does
  finish(json({}, 201));
  await waitFor(() => expect(nameInput().value).toBe(""));
  expect(requests).toHaveLength(1);

  // Also before the button had time to change.
  await userEvent.type(nameInput(), "Eva");
  fireEvent.submit(form);
  fireEvent.submit(form);
  await waitFor(() => expect(requests).toHaveLength(2));
  finish(json({}, 201));
  await waitFor(() => expect(nameInput().value).toBe(""));
  expect(requests).toHaveLength(2);
});
