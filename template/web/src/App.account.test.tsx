import { fireEvent, screen, waitFor } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, onTestFinished, test, vi } from "vitest";
import { App } from "./App";
import { nav } from "./nav";
import { renderWithQueries } from "./test/render";
import { json, noConnection, problem, serve, user } from "./test/server";

// Signing up, in and out in the whole app, as people do it. These tests need no page but
// those of the account, and some first page in the navigation.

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
    return json(pathname === "/api/profile" ? user : { items: [] });
  });
});

const firstPage = nav[0]!;
const firstLink = () => screen.getAllByRole("link", { name: firstPage.label })[0]!;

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

test.each(["{", "7", "[]", '{"isNew":false}', '{"isNew":false,"at":"x","email":7}'])("a stored %s does not break the page", async (stored) => {
  sessionStorage.setItem("sign-in", stored);
  open("/sign-in");
  await screen.findByRole("heading", { name: "Sign in" });
});

test("the code page belongs to its own page, and is forgotten after signing in", async () => {
  const { unmount } = open("/sign-in");
  await askForCode();
  unmount();
  const other = open("/sign-up");
  await screen.findByRole("heading", { name: "Create an account" });
  other.unmount();
  open("/sign-in?next=%2Fprofile");
  await userEvent.type(await screen.findByLabelText("Code"), "k7qm4xrp");
  await screen.findByRole("heading", { name: "Profile" });
  expect(sessionStorage.getItem("sign-in")).toBeNull();
  signedIn = false;
});

test("Back on the code page returns to the address, and signing in leaves no entry behind", async () => {
  history.replaceState({ isBefore: true }, "", "/profile?before");
  history.pushState(null, "", "/sign-in");
  open("/sign-in?next=%2Fprofile");
  await askForCode();
  await waitFor(() => expect(history.state).toMatchObject({ isBackEntry: true }));
  history.back();
  expect((await screen.findByLabelText<HTMLInputElement>("Email")).value).toBe("eva@example.com");
  await waitFor(() => expect(history.state).not.toMatchObject({ isBackEntry: true }));
  await click("Send me a code");
  await userEvent.type(await screen.findByLabelText("Code"), "k7qm4xrp");
  await screen.findByRole("heading", { name: "Profile" });
  expect(address()).toBe("/profile");
  history.back();
  await waitFor(() => expect(history.state).toEqual({ isBefore: true }));
});

test("says what is wrong with a code, and offers another address", async () => {
  answers["/api/sign-in/code"] = () => problem(422, "invalid", "Validation failed", [{ field: "code", message: "is not right; you have 4 more tries" }]);
  open("/sign-in");
  await askForCode();
  await userEvent.keyboard("k7qm4xrp");
  await waitFor(() => expect(screen.getByRole("alert").textContent).toBe("Code is not right; you have 4 more tries"));
  await waitFor(() => expect(screen.getByLabelText<HTMLInputElement>("Code").selectionStart).toBe(0)); // to type over it

  screen.getByText(/We sent a code to eva@example.com/); // to compare it once more

  // The same again would only use up a try.
  await click("Continue");
  await screen.findByText("Code is not right; you have 4 more tries.");
  expect(requests.filter(({ url }) => url.endsWith("/api/sign-in/code"))).toHaveLength(1);

  // Nor would the same letters, written in another way.
  fireEvent.input(screen.getByLabelText("Code"), { target: { value: "k7qm4xrp" }, isComposing: true });
  await click("Continue");
  await screen.findByText("Code is not right; you have 4 more tries.");
  expect(requests.filter(({ url }) => url.endsWith("/api/sign-in/code"))).toHaveLength(1);

  // Without a connection it was no try.
  answers["/api/sign-in/code"] = noConnection;
  await userEvent.clear(screen.getByLabelText("Code"));
  await userEvent.type(screen.getByLabelText("Code"), "aaaabbbb");
  await screen.findByText(/Could not reach the server/);
  screen.getByText(/It works for 10 minutes/);
  expect(screen.getByRole("button", { name: /Send again in/ })).toBeDefined();

  answers["/api/sign-in/code"] = () => problem(409, "code_expired", "This code no longer works");
  await click("Continue");
  await screen.findByText("This code no longer works");
  expect(screen.queryByText(/10 minutes/)).toBeNull();
  await screen.findByRole("button", { name: "Send again" }); // nobody has to wait for a code that is used up

  await click("Use another address");
  expect((await screen.findByLabelText<HTMLInputElement>("Email")).value).toBe("eva@example.com");
});

test("sends a code again after a while", async () => {
  onTestFinished(() => void vi.useRealTimers());
  vi.setSystemTime(Date.now()); // only this test moves the clock, so that a slow computer sees the same
  sessionStorage.setItem("sign-in", JSON.stringify({ name: "", email: "eva@example.com", isNew: false, at: Date.now() - 28_000 }));
  open("/sign-in");
  const button = await screen.findByRole("button", { name: "Send again in 2 s" });
  await userEvent.click(button);
  expect(requests.filter(({ url }) => url.endsWith("/api/sign-in"))).toHaveLength(0);
  vi.setSystemTime(Date.now() + 2000);
  await waitFor(() => expect(button.textContent).toBe("Send again"));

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

test("a session that has ended leads to the sign-in at the next request, which says so", async () => {
  signedIn = true;
  const { queryClient } = open("/profile?a=b");
  // The page does not ask for the session itself, so only this query can notice.
  queryClient.setQueryDefaults(["session"], { refetchOnMount: false });
  await screen.findByRole("heading", { name: "Profile" });
  signedIn = false; // signed out in another tab
  const signedOut = Object.assign(new Error(), { status: 401, title: "Sign in first" });
  await expect(queryClient.fetchQuery({ queryKey: ["any"], queryFn: () => Promise.reject(signedOut) })).rejects.toBe(signedOut);
  await screen.findByRole("heading", { name: "Sign in" });
  expect(address()).toBe("/sign-in?next=%2Fprofile%3Fa%3Db");
  screen.getByText(/Your session has ended/);

  await askForCode();
  await userEvent.keyboard("k7qm4xrp");
  await userEvent.click((await screen.findAllByRole("button", { name: "Account: Eva Kos" }))[0]!);
  await userEvent.click(await screen.findByRole("menuitem", { name: "Sign out" }));
  await screen.findByRole("heading", { name: "Sign in" });
  expect(screen.queryByText(/Your session has ended/)).toBeNull();
});

test("a session that ends does not take a form with it", async () => {
  signedIn = true;
  const { queryClient } = open("/profile");
  await userEvent.type(await screen.findByLabelText("Name"), "x");
  signedIn = false;
  await queryClient.refetchQueries({ queryKey: ["session"] }); // as when somebody returns to the window
  await click("Save");
  await screen.findByText(/You are not signed in any more. Sign in in another tab, then save again/);
  expect(screen.getByLabelText<HTMLInputElement>("Name").value).toBe("Eva Kosx");

  signedIn = true;
  await click("Save");
  await screen.findByText("Your profile was saved");
  signedIn = false;
  await queryClient.refetchQueries({ queryKey: ["session"] }); // now there is nothing to lose
  await screen.findByRole("heading", { name: "Sign in" });
});

test("a form of the user before changes nothing for somebody else", async () => {
  signedIn = true;
  const { queryClient } = open("/profile");
  await userEvent.type(await screen.findByLabelText("Name"), "x");
  await waitFor(() => expect(queryClient.isFetching()).toBe(0));
  // Bor signs in in another window. This one has asked nothing since.
  const bor = { ...user, id: "u2", name: "Bor" };
  const sentBy: (string | null)[] = [];
  serve((request) => {
    if (request.method === "GET") return json(request.url.endsWith("/api/profile") ? bor : { items: [] });
    sentBy.push(request.headers.get("X-User-Id"));
    return problem(409, "other_user", "Somebody else is signed in now");
  });
  await click("Save");
  await screen.findByText(/Somebody else is signed in now in this browser, so nothing was changed/);
  expect(sentBy).toEqual([user.id]);
  expect(screen.getByLabelText<HTMLInputElement>("Name").value).toBe("Eva Kosx");

  // Without the form, nothing of Eva is left.
  await userEvent.click(firstLink());
  await click("Discard");
  await screen.findAllByRole("button", { name: "Account: Bor" });
  expect(document.body.textContent).not.toContain("Eva");
});

test("a form that is dropped after the session has ended leads to the sign-in", async () => {
  signedIn = true;
  open("/profile");
  await userEvent.type(await screen.findByLabelText("Name"), "x");
  signedIn = false;
  await click("Save");
  await screen.findByText(/then save again/);
  await userEvent.click(firstLink());
  await click("Discard");
  await screen.findByRole("heading", { name: "Sign in" });
  screen.getByText(/Your session has ended/);
});

test("somebody else who signs in in another tab gets nothing of the user before", async () => {
  signedIn = true;
  const { queryClient } = open("/profile");
  await userEvent.type(await screen.findByLabelText("Name"), "typed by Eva");
  queryClient.setQueryData(["other"], "secret");
  answers["/api/profile"] = () => json({ id: "u2", name: "Bor", email: "bor@example.com", createdAt: user.createdAt });
  await queryClient.refetchQueries({ queryKey: ["session"] });
  await screen.findAllByRole("button", { name: "Account: Bor" });
  expect(queryClient.getQueryData(["other"])).toBeUndefined();
  expect(screen.getByLabelText<HTMLInputElement>("Name").value).toBe("Bor");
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

test("shows that it is loading when that takes long", async () => {
  serve(() => new Promise<Response>(() => {}));
  open("/profile");
  await screen.findByText("Loading…", undefined, { timeout: 3000 });
});

test("does not take a server that is down for being signed out", async () => {
  serve(noConnection);
  open("/profile");
  await screen.findByText(/Could not reach the server/);
  expect(address()).toBe("/profile");
  // The message stays while it tries, and the button keeps the focus.
  let answer: (response: Response) => void = () => {};
  serve(() => new Promise<Response>((resolve) => (answer = resolve)));
  await click("Try again");
  const button = await screen.findByRole("button", { name: "Try again" });
  await waitFor(() => expect(button.getAttribute("aria-busy")).toBe("true"));
  expect(document.activeElement).toBe(button);
  serve(() => json(user));
  answer(json(user));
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

test("takes over a name that was changed in another tab, but not over what is typed", async () => {
  signedIn = true;
  const { queryClient } = open("/profile");
  const name = await screen.findByLabelText<HTMLInputElement>("Name");
  const changeElsewhere = (to: string) => {
    answers["/api/profile"] = () => json({ ...user, name: to });
    return queryClient.refetchQueries({ queryKey: ["session"] });
  };
  await changeElsewhere("Eva Zupan");
  await waitFor(() => expect(name.value).toBe("Eva Zupan"));
  await userEvent.type(name, "!");
  await changeElsewhere("Eva Horvat");
  await screen.findAllByRole("button", { name: "Account: Eva Horvat" });
  expect(name.value).toBe("Eva Zupan!");
});

test("asks before a changed profile is left", async () => {
  signedIn = true;
  open("/profile");
  await userEvent.type(await screen.findByLabelText("Name"), "x");
  await userEvent.click(firstLink());
  await screen.findByRole("alertdialog", { name: "Discard your changes?" });
  await click("Keep editing");
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect(address()).toBe("/profile");
  await userEvent.click(firstLink());
  await click("Discard");
  await waitFor(() => expect(address()).toBe(firstPage.href));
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

test("an answer from before signing in does not sign out again", async () => {
  open("/sign-in?next=%2Fprofile");
  await askForCode();
  // Coming back from the mail, the page asks who is signed in, and hears of it too late.
  let answer: (response: Response) => void = () => {};
  serve(({ url }) => (url.endsWith("/code") ? json(user) : new Promise<Response>((resolve) => (answer = resolve))));
  document.dispatchEvent(new Event("visibilitychange", { bubbles: true }));
  await userEvent.keyboard("k7qm4xrp");
  answer(unauthenticated());
  await new Promise((resolve) => setTimeout(resolve, 50));
  await screen.findByRole("heading", { name: "Profile" });
});

test("signs out only once, and shows that it works on it", async () => {
  signedIn = true;
  let answer: (response: Response) => void = () => {};
  const { container } = open("/profile");
  const button = await screen.findByRole("button", { name: "Sign out" });
  requests = serve(({ method }) => (method === "GET" ? json(user) : new Promise<Response>((resolve) => (answer = resolve))));
  fireEvent.click(button);
  await waitFor(() => expect(button.getAttribute("aria-busy")).toBe("true"));
  fireEvent.click(button);
  expect(requests.filter(({ method }) => method === "POST")).toHaveLength(1);
  answer(done());
  await waitFor(() => expect(container.textContent).toContain("We send a code"));
});

test("signing out leads to the sign-in also when the session has ended before", async () => {
  signedIn = true;
  open("/profile");
  await screen.findByRole("heading", { name: "Profile" });
  signedIn = false;
  await click("Sign out");
  await screen.findByRole("heading", { name: "Sign in" });
  expect(address()).toBe("/sign-in");
  expect(screen.queryByText(/Your session has ended/)).toBeNull(); // which is what they wanted
});

test.each(["before", "after"])("signing out wins over a page that finds out %s the sign-in shows that the session has ended", async (moment) => {
  signedIn = true;
  const { container, queryClient } = open("/profile");
  const button = await screen.findByRole("button", { name: "Sign out" });
  await waitFor(() => expect(queryClient.isFetching()).toBe(0));
  const answer: Record<string, (response: Response) => void> = {};
  serve(({ method }) => new Promise<Response>((resolve) => (answer[method] = resolve)));
  document.dispatchEvent(new Event("visibilitychange", { bubbles: true })); // back from another tab, where they signed out
  fireEvent.click(button);
  await waitFor(() => expect(Object.keys(answer).sort()).toEqual(["GET", "POST"]));

  answer.GET!(unauthenticated());
  await waitFor(() => expect(container.textContent).toBe("")); // on the way to the sign-in, with this page as the next one
  if (moment === "after") await screen.findByText(/Your session has ended/);
  answer.POST!(unauthenticated());
  await screen.findByRole("heading", { name: "Sign in" });
  await waitFor(() => expect(address()).toBe("/sign-in"));
  await waitFor(() => expect(screen.queryByText(/Your session has ended/)).toBeNull());
});

test("says that the account was not deleted", async () => {
  signedIn = true;
  open("/profile");
  await click("Delete account…");
  answers["/api/profile"] = () => problem(409, "account_in_use", "Other data still belongs to your account");
  await click("Delete account");
  await screen.findByText("Your account was not deleted. Other data still belongs to your account");
  screen.getByRole("heading", { name: "Profile" });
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
  screen.getByText("Your account was deleted.");
  expect(address()).toBe("/sign-in");
});
