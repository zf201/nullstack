import type { Problem } from "../api";
import { texts } from "./texts";

/** Returns the message of each wrong field by the field's name. */
export function fieldErrors(error: unknown): Record<string, string> {
  const messages: Record<string, string> = {};
  for (const { field, message } of wrongFields(error)) {
    if (field) messages[field] ??= message;
  }
  return messages;
}

/**
 * Says what went wrong, for people. Pass the fields that show their own errors:
 * those are left out, and the message is empty if there was nothing else.
 */
export function messageFor(error: unknown, shownFields: readonly string[] = []): string {
  // This is how fetch fails without an answer.
  if (error instanceof TypeError) return texts.problem.noConnection;
  if (isTimeout(error)) return texts.problem.timeout;
  // Such as the error page of a proxy, or an answer cut in half.
  if (!isProblem(error)) return texts.problem.unexpected;
  if (isSignedOut(error)) return texts.problem.signedOut;
  if (isOtherUser(error)) return texts.problem.otherUser;
  if (error.status >= 500) return texts.problem.server;

  const all = wrongFields(error);
  const others = all.filter(({ field }) => !shownFields.includes(field));
  if (others.length > 0) {
    return `${error.title}: ${others.map(({ field, message }) => `${field} ${message}`.trim()).join("; ")}`;
  }
  return all.length > 0 ? "" : error.title;
}

/** Reports whether error is the API's own answer. */
export function isProblem(error: unknown): error is Problem {
  return (
    typeof error === "object" && error !== null && "status" in error && typeof error.status === "number" && "title" in error && typeof error.title === "string"
  );
}

/** Reports whether the API does not know who asks. query.ts then leads to the sign-in. */
export const isSignedOut = (error: unknown): boolean => isProblem(error) && error.status === 401;

/** Reports whether somebody else has signed in in another window of this browser. */
export const isOtherUser = (error: unknown): boolean => isProblem(error) && error.code === "other_user";

/** Reports whether the server took longer than query.ts allows. */
export const isTimeout = (error: unknown): boolean => error !== null && typeof error === "object" && "name" in error && error.name === "TimeoutError";

/** Makes the same error as the API's answer for wrong fields. */
export const invalid = (errors: { field: string; message: string }[]): Error & Problem =>
  Object.assign(new Error(), { status: 422, code: "invalid", title: texts.problem.invalid, errors });

function wrongFields(error: unknown) {
  return isProblem(error) && Array.isArray(error.errors) ? error.errors : [];
}
