import { describe, expect, test } from "vitest";
import { fieldErrors, messageFor } from "./problem";

const invalid = {
  status: 422,
  title: "Validation failed",
  code: "invalid",
  errors: [
    { field: "email", message: "is not an email address" },
    { field: "email", message: "is too long" },
    { field: "nickname", message: "is taken" },
    { field: "", message: "must be an object" },
  ],
};

describe("fieldErrors", () => {
  test("gives the first message of each named field", () => {
    expect(fieldErrors(invalid)).toEqual({ email: "is not an email address", nickname: "is taken" });
  });

  test.each([undefined, null, "<html>", {}, new TypeError("Failed to fetch"), { ...invalid, errors: undefined }, { ...invalid, errors: "x" }])(
    "is empty for %o",
    (error) => {
      expect(fieldErrors(error)).toEqual({});
    },
  );
});

describe("messageFor", () => {
  test("is the title of a problem", () => {
    expect(messageFor({ status: 404, title: "Customer not found", code: "not_found" })).toBe("Customer not found");
  });

  test("includes the errors of fields that are not shown elsewhere", () => {
    expect(messageFor(invalid, ["email"])).toBe("Validation failed: nickname is taken; must be an object");
    expect(messageFor({ ...invalid, errors: [invalid.errors[0]] })).toBe("Validation failed: email is not an email address");
  });

  test("leaves out errors that are shown at their field, and is then empty if there is no other", () => {
    expect(messageFor(invalid, ["email", "nickname"])).toBe("Validation failed: must be an object");
    expect(messageFor({ ...invalid, errors: invalid.errors.slice(0, 3) }, ["email", "nickname"])).toBe("");
  });

  test("says that the server failed", () => {
    expect(messageFor({ status: 500, title: "Internal Server Error", code: "internal" })).toBe("Something went wrong on the server. Please try again later.");
  });

  test("says that there is no connection", () => {
    expect(messageFor(new TypeError("Failed to fetch"))).toBe("Could not reach the server. Check your connection and try again.");
  });

  test.each(["<html>502</html>", "", {}, null, undefined, { error: "x" }, { status: 502 }, new SyntaxError("Unexpected token")])(
    "does not show the odd answer %o",
    (error) => {
      expect(messageFor(error)).toBe("The server gave an unexpected answer. Please try again later.");
    },
  );
});
