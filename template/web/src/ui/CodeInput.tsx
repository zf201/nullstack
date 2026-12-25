import type { ClipboardEventHandler } from "preact";
import { useEffect, useLayoutEffect, useRef } from "preact/hooks";
import { cx } from "../lib/cx";
import { useField } from "./Field";
import { controlLook } from "./Input";

// Of 8 letters and digits. As in internal/modules/users/signin.go, there is no 0, O, 1 or I.
const codeLength = 8;
const codeInText = /(?<![a-z0-9])[a-hj-np-z2-9]{4}-[a-hj-np-z2-9]{4}(?![a-z0-9])/gi;

/** The code alone: spaces, dashes and case do not matter. */
export const lettersOf = (text: string) => text.replace(/[\s\p{Pd}]/gu, "").toUpperCase();

/** Writes a code as the mail does: K7QM-4XRP. */
function format(text: string): string {
  const letters = lettersOf(text);
  return letters.length > codeLength / 2 ? `${letters.slice(0, codeLength / 2)}-${letters.slice(codeLength / 2)}` : letters;
}

/** Finds the code in a mail: it has a line of its own there, or else comes after everything that only looks like one. */
function findCode(mail: string): string | undefined {
  const found = mail.match(codeInText) ?? [];
  const lines = mail.split("\n").map((line) => line.trim());
  return found.find((code) => lines.includes(code)) ?? found.at(-1);
}

type CodeInputProps = { name: string; value: string; onValue: (value: string) => void };

/**
 * The code from a mail, in one field that takes it in any form, also the whole mail.
 * It sends its form by itself once the code is complete.
 *
 * @example
 * <Field label="Code" error={form.errors.code}>
 *   <CodeInput {...form.field("code")} />
 * </Field>
 */
export function CodeInput({ name, value, onValue }: CodeInputProps) {
  const element = useRef<HTMLInputElement>(null);
  const control = useField();
  const isWrong = control["aria-invalid"];
  useLayoutEffect(() => {
    element.current?.setAttribute("autocorrect", "off"); // as a property, which Preact would set, "off" means true
    element.current?.focus();
  }, []);
  useEffect(() => {
    if (isWrong) element.current?.select(); // the next code takes its place
  }, [isWrong]);

  const change = (text: string) => {
    onValue(text);
    if (lettersOf(text).length === codeLength && lettersOf(text) !== lettersOf(value)) element.current?.form?.requestSubmit();
  };
  const onPaste: ClipboardEventHandler<HTMLInputElement> = (event) => {
    const code = findCode(event.clipboardData?.getData("text") ?? "");
    if (!code) return; // the field takes it as if it was typed
    event.preventDefault();
    event.currentTarget.value = format(code); // or the browser would refuse to send an empty field
    change(format(code));
  };
  return (
    <input
      {...control}
      ref={element}
      name={name}
      value={value}
      autocomplete="one-time-code"
      autocapitalize="characters"
      spellcheck={false}
      enterKeyHint="done"
      onPaste={onPaste}
      onInput={({ currentTarget: { value: text, selectionStart }, isComposing }) => {
        // In the middle of the text, the dash would move the cursor. And the keyboards of
        // phones compose words: they would write what they have so far once more.
        change(!isComposing && selectionStart === text.length ? format(text) : text);
      }}
      onCompositionEnd={({ currentTarget }) => onValue(format(currentTarget.value))}
      class={cx(controlLook, "h-14 text-center font-mono text-code tracking-[0.12em] uppercase touch:text-code")}
    />
  );
}
