import { render, screen } from "@testing-library/preact";
import { expect, test, vi } from "vitest";
import * as leave from "../lib/leave";
import { LoadError } from "./LoadError";

test("speaks of saving only where something is saved", () => {
  vi.spyOn(leave, "hasUnsaved").mockReturnValue(true);
  render(<LoadError what="The list" error={{ status: 401, title: "Not signed in" }} isLoading={false} onTryAgain={() => {}} />);
  screen.getByText("You are not signed in any more.");
  expect(screen.queryByText(/save/)).toBeNull();
});
