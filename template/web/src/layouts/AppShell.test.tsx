import { fireEvent, render, screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { LocationProvider, Route, Router, useLocation } from "preact-iso";
import { useState } from "preact/hooks";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { useForm } from "../lib/form";
import { Button } from "../ui/Button";
import { Field } from "../ui/Field";
import { Input } from "../ui/Input";
import { AppShell } from "./AppShell";
import { FormDialog } from "./FormDialog";

let isBroken = false;
let openNext: (route: (url: string) => void) => void;

function People() {
  const { route } = useLocation();
  const [isOpen, setIsOpen] = useState(false);
  return (
    <>
      <h1>People</h1>
      <Button onClick={() => setIsOpen(true)}>New person</Button>
      {isOpen && <PersonForm onClose={() => setIsOpen(false)} onSaved={() => openNext(route)} />}
    </>
  );
}

function PersonForm({ onClose, onSaved }: { onClose: () => void; onSaved: () => void }) {
  const form = useForm({
    initial: { name: "" },
    save: () => Promise.resolve(),
    onSaved: () => {
      onClose();
      onSaved();
    },
  });
  return (
    <FormDialog title="Person" submitLabel="Save" form={form} onClose={onClose}>
      <Field label="Name">
        <Input {...form.field("name")} />
      </Field>
      <a href="/other?a=b#part">All others</a>
    </FormDialog>
  );
}

function Other() {
  if (isBroken) throw new Error("broken");
  return <h1>Other</h1>;
}

const signOut = vi.fn();
const scrollTo = vi.spyOn(window, "scrollTo");
const address = () => location.pathname + location.search + location.hash;
let entries: number;

beforeEach(async () => {
  isBroken = false;
  openNext = (route) => route("/other");
  history.pushState(null, "", "/people");
  render(
    <LocationProvider>
      <AppShell nav={[{ href: "/other", label: "Others", icon: "users" }]} user={{ name: "Ana Novak", email: "ana@example.com" }} onSignOut={signOut}>
        <Router>
          <Route path="/people" component={People} />
          <Route path="/other" component={Other} />
        </Router>
      </AppShell>
    </LocationProvider>,
  );
  await screen.findByRole("heading", { name: "People" });
  entries = history.length;
  scrollTo.mockClear();
});
afterEach(() => new Promise((resolve) => setTimeout(resolve, 20))); // a step back of the last test

async function openForm() {
  await userEvent.click(screen.getByRole("button", { name: "New person" }));
  await screen.findByLabelText("Name");
  await waitFor(() => expect(history.state).toEqual({ isBackEntry: true }));
}

test("a page that opens after saving takes the entry of the form, and starts at its top", async () => {
  await openForm();
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await screen.findByRole("heading", { name: "Other" });
  expect(history.length).toBe(entries + 1); // one Back leads to the people
  expect(history.state).toBeNull();
  expect(scrollTo).toHaveBeenCalledWith(0, 0);
});

test("another search on the same page stays where it is", async () => {
  openNext = (route) => route("/people?search=a");
  await openForm();
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(address()).toBe("/people?search=a"));
  expect(scrollTo).not.toHaveBeenCalled();
});

test("a page that opens just after the form has closed waits for its step back", async () => {
  const back = vi.spyOn(history, "back");
  openNext = (route) => {
    const timer = setInterval(() => {
      if (back.mock.calls.length === 0) return;
      clearInterval(timer);
      route("/other");
    });
  };
  back.mockImplementationOnce(() => setTimeout(() => history.go(-1), 20)); // as slow as a browser
  await openForm();
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await screen.findByRole("heading", { name: "Other" });
  await new Promise((resolve) => setTimeout(resolve, 60));
  expect(address()).toBe("/other");
  back.mockRestore();
});

test("a link in a form takes its entry, and keeps its #part, with a question or without", async () => {
  await openForm();
  await userEvent.click(screen.getByRole("link", { name: "All others" }));
  await screen.findByRole("heading", { name: "Other" });
  expect([address(), history.length]).toEqual(["/other?a=b#part", entries + 1]);

  history.back();
  await screen.findByRole("heading", { name: "People" });
  await openForm();
  await userEvent.type(screen.getByLabelText("Name"), "Ana");
  await userEvent.click(screen.getByRole("link", { name: "All others" }));
  await userEvent.click(await screen.findByRole("button", { name: "Discard" }));
  await screen.findByRole("heading", { name: "Other" });
  expect([address(), history.length]).toEqual(["/other?a=b#part", entries + 1]);
});

test("a link that opens in a new tab needs no question", async () => {
  await openForm();
  await userEvent.type(screen.getByLabelText("Name"), "Ana");
  const stop = (event: Event) => event.preventDefault(); // jsdom has no tabs
  window.addEventListener("click", stop);
  fireEvent.click(screen.getByRole("link", { name: "All others" }), { metaKey: true });
  window.removeEventListener("click", stop);
  await new Promise((resolve) => setTimeout(resolve, 20));
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(address()).toBe("/people");
});

test("a page that was broken is tried again on the next visit", async () => {
  const log = vi.spyOn(console, "error").mockImplementation(() => {});
  isBroken = true;
  await userEvent.click(screen.getByRole("link", { name: "Others" }));
  await screen.findByText("This page could not be shown");
  history.back();
  await screen.findByRole("heading", { name: "People" });
  isBroken = false;
  await userEvent.click(screen.getByRole("link", { name: "Others" }));
  await screen.findByRole("heading", { name: "Other" });
  log.mockRestore();
});

test("the account menu says who is signed in, and signs out", async () => {
  await userEvent.click(screen.getAllByRole("button", { name: "Account: Ana Novak" })[0]!);
  screen.getAllByText("ana@example.com");
  await userEvent.click(screen.getAllByRole("menuitem", { name: "Sign out" })[0]!);
  expect(signOut).toHaveBeenCalledOnce();
});
