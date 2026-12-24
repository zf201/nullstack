import type { TextareaHTMLAttributes } from "preact";
import { cx } from "../lib/cx";
import { useField } from "./Field";
import { controlLook } from "./Input";

type TextareaProps = Pick<TextareaHTMLAttributes<HTMLTextAreaElement>, "disabled" | "maxLength" | "name" | "placeholder" | "rows"> & {
  value: string;
  onValue: (value: string) => void;
  class?: string;
};

/**
 * Text of several lines. The reader can make it higher.
 *
 * @example
 * <Field label="Notes" optional error={form.errors.notes}>
 *   <Textarea {...form.field("notes")} />
 * </Field>
 */
export function Textarea({ rows = 3, onValue, class: className, ...textarea }: TextareaProps) {
  return (
    <textarea
      {...useField()}
      {...textarea}
      rows={rows}
      onInput={(event) => onValue(event.currentTarget.value)}
      class={cx(controlLook, "min-h-(--control-h) resize-y py-1.5", className)}
    />
  );
}
