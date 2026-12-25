import { useLayoutEffect, useRef } from "preact/hooks";
import { cx } from "../lib/cx";
import { useField } from "./Field";
import { controlLook } from "./Input";

type FileInputProps = {
  value: File | null;
  onValue: (value: File | null) => void;
  /** What the browser offers first: ".pdf,image/*". The server has to check it, too. */
  accept?: string;
  name?: string;
  disabled?: boolean;
  class?: string;
};

/**
 * Chooses one file.
 *
 * @example
 * <Field label="Contract" error={form.errors.contract}>
 *   <FileInput {...form.field("contract")} accept=".pdf" />
 * </Field>
 */
export function FileInput({ value, onValue, class: className, ...input }: FileInputProps) {
  const element = useRef<HTMLInputElement>(null);
  useLayoutEffect(() => {
    if (!value && element.current) element.current.value = ""; // all that a page may set here
  }, [value]);
  return (
    <input
      {...useField()}
      {...input}
      ref={element}
      type="file"
      onChange={(event) => onValue(event.currentTarget.files?.[0] ?? null)}
      class={cx(
        controlLook,
        "h-(--control-h) pl-0 file:mr-2.5 file:h-full file:border-r file:border-line file:bg-control file:px-2.5 file:font-medium file:text-ink",
        className,
      )}
    />
  );
}
