import { render, screen } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { useState } from "preact/hooks";
import { beforeEach, expect, test, vi } from "vitest";
import { CodeInput } from "./CodeInput";
import { Field } from "./Field";

const sent = vi.fn<(code: string) => void>();
const field = () => screen.getByLabelText<HTMLInputElement>("Code");

function Form() {
  const [code, setCode] = useState("");
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        sent(field().value);
      }}
    >
      <Field label="Code" error={sent.mock.calls.length > 0 ? "is wrong" : undefined}>
        <CodeInput name="code" value={code} onValue={setCode} />
      </Field>
    </form>
  );
}

beforeEach(() => {
  sent.mockClear();
  render(<Form />);
});

test("writes the code as the mail does, and sends it once when it is complete", async () => {
  expect(document.activeElement).toBe(field());
  await userEvent.keyboard("k7qm4xr");
  expect(field().value).toBe("K7QM-4XR");
  expect(sent).not.toHaveBeenCalled();
  await userEvent.keyboard("p");
  expect(field().value).toBe("K7QM-4XRP");
  expect(sent).toHaveBeenCalledOnce();
});

test("lets the dash be deleted", async () => {
  await userEvent.keyboard("K7QM4{Backspace}{Backspace}");
  expect(field().value).toBe("K7Q");
});

test.each([
  ["K7QM-4XRP", "K7QM-4XRP"],
  [" k7qm 4xrp ", "K7QM-4XRP"],
  ["k7qm4xrp", "K7QM-4XRP"],
  ["K7QM–4XRP", "K7QM-4XRP"],
  ["Your code for Shop is\n\nK7QM-4XRP\n\nIt works for 10 minutes", "K7QM-4XRP"],
])("takes the paste %j", async (text, code) => {
  await userEvent.paste(text);
  expect(field().value).toBe(code);
  expect(sent).toHaveBeenCalledOnce();
});
