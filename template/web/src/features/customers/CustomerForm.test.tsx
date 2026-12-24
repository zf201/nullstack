import { onlineManager } from "@tanstack/preact-query";
import { fireEvent, screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test } from "vitest";
import { renderWithQueries } from "../../test/render";
import { badGateway, json, noConnection, problem, serve } from "../../test/server";
import { CustomerForm } from "./CustomerForm";

const ana = { id: "1", name: "Ana", email: "ana@example.com", createdAt: "2026-01-01T00:00:00Z" };

const nameInput = () => screen.getByLabelText<HTMLInputElement>("Name");
const emailInput = () => screen.getByLabelText<HTMLInputElement>("Email");
const button = () => screen.getByRole<HTMLButtonElement>("button");

/** Without a render in between, which fireEvent and userEvent wait for. */
function fillAtOnce(input: HTMLInputElement, value: string) {
  input.value = value;
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

async function submit() {
  renderWithQueries(<CustomerForm />);
  await userEvent.type(nameInput(), "Ana");
  await userEvent.type(emailInput(), "ana@example.com");
  await userEvent.click(button());
}

function expectValuesKept() {
  expect(nameInput().value).toBe("Ana");
  expect(emailInput().value).toBe("ana@example.com");
  expect(isBusy()).toBe(false);
}

const isBusy = () => button().getAttribute("aria-disabled") === "true";

afterEach(() => onlineManager.setOnline(true));

test("sends the customer and empties the form", async () => {
  const requests = serve(() => json(ana, 201));
  await submit();
  await waitFor(() => expect(nameInput().value).toBe(""));
  expect(emailInput().value).toBe("");
  expect(isBusy()).toBe(false);
  expect(screen.getByRole("status").textContent).toBe("Ana was added.");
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

test("moves the focus to the first field with an error", async () => {
  serve(() =>
    problem(422, "invalid", "Validation failed", [
      { field: "email", message: "is not an email address" },
      { field: "name", message: "must not be blank" },
    ]),
  );
  await submit();
  await screen.findByText("must not be blank");
  await waitFor(() => expect(document.activeElement).toBe(nameInput()));
});

test("shows errors of fields it does not have as the general message", async () => {
  serve(() =>
    problem(422, "invalid", "Validation failed", [
      { field: "nickname", message: "is taken" },
      { field: "", message: "must be an object" },
    ]),
  );
  await submit();
  expect((await screen.findByRole("alert")).textContent).toBe("Validation failed: nickname is taken; must be an object");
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

  serve(() => json(ana, 201));
  await userEvent.click(button());
  await waitFor(() => expect(nameInput().value).toBe(""));
  expect(screen.queryByRole("alert")).toBeNull();
});

test.each([
  ["an empty answer", () => new Response("", { status: 201, headers: { "Content-Type": "application/json" } })],
  ["an answer of length 0", () => new Response(null, { status: 201, headers: { "Content-Length": "0" } })],
  ["a page of HTML", () => new Response("<html></html>", { status: 201, headers: { "Content-Type": "text/html" } })],
])("does not take %s for a saved customer", async (_, answer) => {
  serve(answer);
  await submit();
  expect((await screen.findByRole("alert")).textContent).toContain("unexpected answer");
  expect(screen.getByRole("status").textContent).toBe("");
  expectValuesKept();
});

test("keeps both values when they are filled in at once, as by a password manager", async () => {
  const requests = serve(() => json(ana, 201));
  renderWithQueries(<CustomerForm />);
  fillAtOnce(nameInput(), "Ana");
  fillAtOnce(emailInput(), "ana@example.com");
  await new Promise((resolve) => setTimeout(resolve)); // renders
  expectValuesKept();
  await userEvent.click(button());
  await waitFor(() => expect(requests).toHaveLength(1));
  expect(await requests[0]?.json()).toEqual({ name: "Ana", email: "ana@example.com" });
});

test("sends values that were filled in just before", async () => {
  const requests = serve(() => json(ana, 201));
  renderWithQueries(<CustomerForm />);
  fillAtOnce(nameInput(), "Ana");
  fillAtOnce(emailInput(), "ana@example.com");
  button().click();
  await waitFor(() => expect(requests).toHaveLength(1));
  expect(await requests[0]?.json()).toEqual({ name: "Ana", email: "ana@example.com" });
});

test("keeps what is typed while the customer before is saved", async () => {
  let finish = (_: Response) => {};
  serve(() => new Promise<Response>((resolve) => (finish = resolve)));
  await submit();
  await userEvent.clear(nameInput());
  await userEvent.type(nameInput(), "Eva");
  finish(json(ana, 201));
  await screen.findByText("Ana was added.");
  expect(nameInput().value).toBe("Eva");
  expect(emailInput().value).toBe("ana@example.com");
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
  await waitFor(() => expect(isBusy()).toBe(true));
  expect(document.activeElement).toBe(button()); // which a disabled button would lose
  await userEvent.click(button());
  const form = button().form;
  if (!form) throw new Error("the button has no form");
  fireEvent.submit(form); // as Enter in a field does
  finish(json(ana, 201));
  await waitFor(() => expect(nameInput().value).toBe(""));
  expect(requests).toHaveLength(1);

  // Also before the button had time to change.
  await userEvent.type(nameInput(), "Eva");
  fireEvent.submit(form);
  fireEvent.submit(form);
  await waitFor(() => expect(requests).toHaveLength(2));
  finish(json(ana, 201));
  await waitFor(() => expect(nameInput().value).toBe(""));
  expect(requests).toHaveLength(2);
});
