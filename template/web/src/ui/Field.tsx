import { type ComponentChildren, createContext } from "preact";
import { useContext, useId } from "preact/hooks";
import { cx } from "../lib/cx";
import { texts } from "../lib/texts";
import { Icon } from "./Icon";

type FieldProps = {
  label: string;
  /** Helps to fill it in. An error takes its place. */
  hint?: string;
  /** The server's message, such as "must not be blank". */
  error?: string;
  /** Fields are required unless they say this. */
  optional?: boolean;
  class?: string;
  children: ComponentChildren;
};

type ControlProps = { id?: string; required?: boolean; "aria-invalid"?: boolean; "aria-describedby"?: string };

const Control = createContext<ControlProps>({});

/** What a control takes from the Field around it, so that label, hint and error belong to it. */
export const useField = (): ControlProps => useContext(Control);

/** The ID of the label, for a control with a part that needs the same name. */
export const labelIdOf = (id: string) => `${id}-label`;

/**
 * A label with one control inside: Input, Textarea, Select or SearchPicker. Shows
 * the hint or the error below and connects all of them for screen readers.
 *
 * @example
 * <Field label="Name" error={form.errors.name}>
 *   <Input {...form.field("name")} maxLength={200} />
 * </Field>
 */
export function Field({ label, hint, error, optional, class: className, children }: FieldProps) {
  const id = useId();
  const noteId = `${id}-note`;
  const control = {
    id,
    required: !optional,
    "aria-invalid": error !== undefined || undefined,
    "aria-describedby": error !== undefined || hint ? noteId : undefined,
  };
  return (
    <div class={cx("grid gap-1.5", className)}>
      <label id={labelIdOf(id)} for={id} class="justify-self-start font-medium">
        {label} {optional && <span class="font-normal text-ink-2">{texts.optional}</span>}
      </label>
      <Control.Provider value={control}>{children}</Control.Provider>
      {error !== undefined ? (
        <FieldError id={noteId} label={label} message={error} />
      ) : (
        hint && (
          <p id={noteId} class="text-xs text-ink-2">
            {hint}
          </p>
        )
      )}
    </div>
  );
}

/** The error below a control. "must not be blank" becomes "Name must not be blank." */
export function FieldError({ id, label, message }: { id: string; label: string; message: string }) {
  const first = message.charAt(0);
  const sentence = first === first.toLowerCase() ? `${label} ${message}` : message;
  return (
    <p id={id} class="flex gap-1.5 text-xs text-danger-ink">
      <Icon name="circle-alert" size={14} class="mt-px" />
      <span class="min-w-0 wrap-anywhere">{/[.!?]$/.test(sentence) ? sentence : `${sentence}.`}</span>
    </p>
  );
}
