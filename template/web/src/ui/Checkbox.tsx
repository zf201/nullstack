import { useId } from "preact/hooks";
import { cx } from "../lib/cx";
import { FieldError } from "./Field";

type CheckboxProps = {
  label: string;
  hint?: string;
  error?: string;
  value: boolean;
  onValue: (value: boolean) => void;
  name?: string;
  disabled?: boolean;
  class?: string;
};

/**
 * Yes or no. It has its own label and error, so it needs no Field.
 *
 * @example
 * <Checkbox label="Send a copy to me" error={form.errors.copy} {...form.field("copy")} />
 */
export function Checkbox({ label, hint, error, value, onValue, name, disabled, class: className }: CheckboxProps) {
  const id = useId();
  const noteId = `${id}-note`;
  return (
    <div class={cx("grid justify-items-start gap-1", className)}>
      <label for={id} class="inline-flex items-center gap-2 touch:min-h-11">
        <span class="relative grid size-4 shrink-0 place-items-center">
          <input
            id={id}
            type="checkbox"
            name={name}
            checked={value}
            disabled={disabled}
            aria-invalid={error !== undefined || undefined}
            aria-describedby={error !== undefined || hint ? noteId : undefined}
            onChange={(event) => onValue(event.currentTarget.checked)}
            class="peer size-4 appearance-none rounded-sm border border-line-strong bg-field transition-colors checked:border-accent checked:bg-accent disabled:opacity-50 forced-colors:appearance-auto aria-invalid:border-danger-ink"
          />
          <svg
            viewBox="0 0 16 16"
            aria-hidden="true"
            class="pointer-events-none absolute hidden size-4 fill-none stroke-on-accent stroke-2 peer-checked:block forced-colors:hidden!"
          >
            <path d="m4 8 3 3 5-6" />
          </svg>
        </span>
        {label}
      </label>
      {error !== undefined ? (
        <FieldError id={noteId} label={label} message={error} />
      ) : (
        hint && (
          <p id={noteId} class="pl-6 text-xs text-ink-2">
            {hint}
          </p>
        )
      )}
    </div>
  );
}
