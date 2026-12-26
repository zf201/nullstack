import { vi } from "vitest";
import type { FieldError } from "../api";

type Answer = (request: Request) => Response | Promise<Response>;

/** Answers every request with answer. Returns the requests that were made. */
export function serve(answer: Answer): Request[] {
  const requests: Request[] = [];
  vi.stubGlobal("fetch", async (request: Request) => {
    requests.push(request.clone());
    return answer(request);
  });
  return requests;
}

/** Who is signed in with serveSignedIn. */
export const user = { id: "u1", name: "Eva Kos", email: "eva@example.com", createdAt: "2026-01-01T02:00:00Z" };

/** The same for tests of the whole app, in which this user is signed in. */
export const serveSignedIn = (answer: Answer): Request[] =>
  serve((request) => (request.method === "GET" && request.url.endsWith("/api/profile") ? json(user) : answer(request)));

/** The API's answer with data. */
export function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

/** The API's answer when it refuses something. The code and the fields are what lib/problem.ts and useForm look at. */
export function problem(status: number, code: string, title: string, errors?: FieldError[]): Response {
  return new Response(JSON.stringify({ status, code, title, ...(errors && { errors }) }), {
    status,
    headers: { "Content-Type": "application/problem+json" },
  });
}

/** What a proxy answers while the app is down. */
export function badGateway(): Response {
  return new Response("<html><h1>502 Bad Gateway</h1></html>", { status: 502, headers: { "Content-Type": "text/html" } });
}

/** What fetch does without a connection. */
export function noConnection(): never {
  throw new TypeError("Failed to fetch");
}
