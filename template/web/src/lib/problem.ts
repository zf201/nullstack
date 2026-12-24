import type { Problem } from "../api";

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
  if (error instanceof TypeError) return "Could not reach the server. Check your connection and try again.";
  // Such as the error page of a proxy, or an answer cut in half.
  if (!isProblem(error)) return "The server gave an unexpected answer. Please try again later.";
  if (error.status >= 500) return "Something went wrong on the server. Please try again later.";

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
    typeof error === "object" &&
    error !== null &&
    "status" in error &&
    typeof error.status === "number" &&
    "title" in error &&
    typeof error.title === "string"
  );
}

function wrongFields(error: unknown) {
  return isProblem(error) && Array.isArray(error.errors) ? error.errors : [];
}
