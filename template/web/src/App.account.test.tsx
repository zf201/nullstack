import { screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, test } from "vitest";
import { App } from "./App";
import { renderWithQueries } from "./test/render";
import { json, noConnection, problem, serve, user } from "./test/server";

// Signing up, in and out in the whole app, as people do it.

const unauthenticated = () => problem(401, "unauthenticated", "Sign in first");
const done = () => new Response(null, { status: 204 });

let signedIn: boolean;
let answers: Record<string, () => Response>; // by the end of the address, in place of the usual ones
let requests: Request[];

beforeEach(() => {
  signedIn = false;
  answers = {};
  requests = serve((request) => {
    const { pathname } = new URL(request.url);
    const own = answers[pathname];
    if (own) return own();
    if (pathname === "/api/sign-up" || pathname === "/api/sign-in") return done();
    if (pathname === "/api/sign-in/code") {
      signedIn = true;
      return json(user);
    }
    if (!signedIn) return unauthenticated();
    if (pathname.startsWith("/api/sign-out") || request.method === "DELETE") {
      signedIn = false;
      return done();
    }
    if (request.method === "PUT") return json({ ...user, name: "Eva Novak" });
    return json(user);
  });
});

function open(url: string) {
  history.replaceState(null, "", url);
  return renderWithQueries(<App />);
}

const address = () => location.pathname + location.search;
const click = async (name: string) => userEvent.click(await screen.findByRole("button", { name }));
const bodyOf = (path: string) => requests.findLast(({ url }) => url.endsWith(path))?.json();

async function askForCode() {
  await userEvent.type(await screen.findByLabelText("Email"), "eva@example.com");
  await click("Send me a code");
  await screen.findByRole("heading", { name: "Check your mail" });
}

test("signs in with a code, and leads back to the page one wanted", async () => {
  open("/profile?a=b");
  await screen.findByRole("heading", { name: "Sign in" });
  expect(address()).toBe("/sign-in?next=%2Fprofile%3Fa%3Db");
  await askForCode();
  expect(await bodyOf("/api/sign-in")).toEqual({ email: "eva@example.com" });
  const code = screen.getByLabelText("Code");
  expect(document.activeElement).toBe(code);
  await userEvent.keyboard("k7qm4xrp");
  await screen.findByRole("heading", { name: "Profile" });
  expect(await bodyOf("/api/sign-in/code")).toEqual({ code: "K7QM-4XRP" });
  expect(address()).toBe("/profile?a=b");
  screen.getAllByText("eva@example.com");
});

test("signs up with a name, and keeps the page one wanted", async () => {
  open("/profile");
  await userEvent.click(await screen.findByRole("link", { name: "Create an account" }));
  await userEvent.type(await screen.findByLabelText("Name"), "Eva Kos");
  await askForCode();
  expect(await bodyOf("/api/sign-up")).toEqual({ name: "Eva Kos", email: "eva@example.com" });
  await userEvent.keyboard("k7qm4xrp");
  await screen.findByRole("heading", { name: "Profile" });
});

test.each(["https://evil.example.net/", "//evil.example.net", "/\\evil.example.net", "javascript:alert(1)", "/sign-in", "/sign-up/"])(
  "does not lead to %s after signing in",
  async (next) => {
    signedIn = true;
    open(`/sign-in?next=${encodeURIComponent(next)}`);
    await waitFor(() => expect(address()).toBe("/"));
  },
);

test("the code page survives a reload", async () => {
  const { unmount } = open("/sign-in");
  await askForCode();
  unmount();
  open("/sign-in");
  await screen.findByLabelText("Code");
  await screen.findByText(/We sent a code to eva@example.com/);
});

test("says what is wrong with a code, and offers another address", async () => {
  answers["/api/sign-in/code"] = () => problem(422, "invalid", "Validation failed", [{ field: "code", message: "is not right; you have 4 more tries" }]);
  open("/sign-in");
  await askForCode();
  await userEvent.keyboard("k7qm4xrp");
  await waitFor(() => expect(screen.getByRole("alert").textContent).toBe("Code is not right; you have 4 more tries"));
  await waitFor(() => expect(screen.getByLabelText<HTMLInputElement>("Code").selectionStart).toBe(0)); // to type over it

  answers["/api/sign-in/code"] = () => problem(409, "code_expired", "This code no longer works");
  await userEvent.keyboard("aaaabbbb");
  await screen.findByText("This code no longer works");

  await click("Use another address");
  expect((await screen.findByLabelText<HTMLInputElement>("Email")).value).toBe("eva@example.com");
});

test("sends a code again after a while", async () => {
  sessionStorage.setItem("sign-in", JSON.stringify({ name: "", email: "eva@example.com", isNew: false, at: Date.now() - 28_500 }));
  open("/sign-in");
  const button = await screen.findByRole("button", { name: /Send again in [12] s/ });
  await userEvent.click(button);
  expect(requests.filter(({ url }) => url.endsWith("/api/sign-in"))).toHaveLength(0);
  await waitFor(() => expect(button.textContent).toBe("Send again"), { timeout: 4000 });

  answers["/api/sign-in"] = () => problem(429, "too_many_requests", "Too many mails were asked for; try again in 7 minutes");
  await click("Send again");
  await screen.findByText(/try again in 7 minutes/);
  answers = {};
  answers["/api/sign-in/code"] = () => problem(409, "code_expired", "This code no longer works");
  await userEvent.type(screen.getByLabelText("Code"), "aaaabbbb");
  await screen.findByText("This code no longer works");
  await click("Send again");
  await screen.findByText(/A new code is on its way/);
  await screen.findByRole("button", { name: "Send again in 30 s" });
  expect(screen.queryByText("This code no longer works")).toBeNull();
  expect(screen.getByLabelText<HTMLInputElement>("Code").value).toBe("");
  expect(document.activeElement).toBe(screen.getByLabelText("Code"));
});

test("a session that has ended leads to the sign-in at the next request", async () => {
  signedIn = true;
  open("/profile");
  await userEvent.type(await screen.findByLabelText("Name"), "x");
  signedIn = false; // in another tab
  await click("Save");
  await screen.findByRole("heading", { name: "Sign in" });
  expect(address()).toBe("/sign-in?next=%2Fprofile");
});

test("shows neither the app nor the sign-in until it is known who asks", async () => {
  let answer: (response: Response) => void = () => {};
  serve(() => new Promise<Response>((resolve) => (answer = resolve)));
  const { container } = open("/profile");
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(container.textContent).toBe("");
  answer(json(user));
  await screen.findByRole("heading", { name: "Profile" });
});

test("does not take a server that is down for being signed out", async () => {
  serve(noConnection);
  open("/profile");
  await screen.findByText(/Could not reach the server/);
  expect(address()).toBe("/profile");
  signedIn = true;
  serve(() => json(user));
  await click("Try again");
  await screen.findByRole("heading", { name: "Profile" });
});

test("changes the name, also in the menu", async () => {
  signedIn = true;
  open("/profile");
  await userEvent.type(await screen.findByLabelText("Name"), "!");
  await click("Save");
  await screen.findByText("Your profile was saved");
  await screen.findAllByRole("button", { name: "Account: Eva Novak" });
});

test.each(["Sign out", "Sign out everywhere"])("%s leads to the sign-in, and drops what was loaded", async (name) => {
  signedIn = true;
  const { queryClient } = open("/profile");
  await screen.findByRole("heading", { name: "Profile" });
  queryClient.setQueryData(["other"], "secret");
  await click(name);
  await screen.findByRole("heading", { name: "Sign in" });
  expect(address()).toBe("/sign-in"); // whoever is next does not start on this page
  expect(queryClient.getQueryData(["other"])).toBeUndefined();
  expect(document.body.textContent).not.toContain("Eva");
});

test("stays signed in when signing out fails", async () => {
  signedIn = true;
  answers["/api/sign-out"] = () => problem(500, "internal", "Internal Server Error");
  open("/profile");
  await click("Sign out");
  await screen.findByText(/You are still signed in/);
});

test("deletes the account after a question", async () => {
  signedIn = true;
  open("/profile");
  await click("Delete account…");
  await click("Cancel");
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect(requests.some(({ method }) => method === "DELETE")).toBe(false);
  await click("Delete account…");
  await click("Delete account");
  await screen.findByRole("heading", { name: "Sign in" });
  expect(requests.some(({ method, url }) => method === "DELETE" && url.endsWith("/api/profile"))).toBe(true);
  expect(address()).toBe("/sign-in");
});
