import type { AriaAttributes, ComponentChildren, InputHTMLAttributes, RefObject } from "preact";
import { useRef } from "preact/hooks";
import { cx } from "../lib/cx";
import { isComposing } from "../lib/shortcuts";
import { texts } from "../lib/texts";
import { Button } from "./Button";
import { useField } from "./Field";
import { Icon } from "./Icon";
import type { IconName } from "./icons";

type Native =
  | "autocomplete"
  | "disabled"
  | "id"
  | "inputMode"
  | "max"
  | "maxLength"
  | "min"
  | "name"
  | "onBlur"
  | "onClick"
  | "onKeyDown"
  | "placeholder"
  | "readOnly"
  | "required"
  | "step";

type InputProps = AriaAttributes &
  Pick<InputHTMLAttributes<HTMLInputElement>, Native> & {
    type?: "text" | "date" | "datetime-local" | "email" | "number" | "password" | "search" | "tel" | "time" | "url";
    role?: "combobox";
    value: string;
    onValue: (value: string) => void;
    inputRef?: RefObject<HTMLInputElement | null>;
    /** Inside, at the left. */
    icon?: IconName;
    /** Turns the icon into a spinner, while something is searched. */
    busy?: boolean;
    /** Inside, at the right: a Kbd or a unit. */
    end?: ComponentChildren;
    class?: string;
  };

/** The look of everything that takes text, so that Input, Textarea and Select agree. */
export const controlLook =
  "w-full rounded-md border border-line-strong bg-field px-2.5 transition-colors placeholder:text-ink-3 placeholder:opacity-100 hover:border-ink-2 focus-visible:border-accent focus-visible:-outline-offset-1 aria-invalid:border-danger-ink aria-invalid:focus-visible:outline-danger-ink disabled:border-line disabled:bg-hover disabled:text-ink-2 touch:text-base";

/**
 * One line of text, and with type also a date, a number, an email address or a
 * search, which gets a button that clears it. Give it a Field, or an aria-label.
 *
 * @example
 * <Input type="email" value={email} onValue={setEmail} />
 * <Input type="date" min={today()} value={dueOn} onValue={setDueOn} />
 */
export function Input({ icon, busy, end, onValue, inputRef, class: className, ...input }: InputProps) {
  const own = useRef<HTMLInputElement>(null);
  const element = inputRef ?? own;
  const isFilledSearch = input.type === "search" && input.value !== "";
  const hasEnd = isFilledSearch || end !== undefined;
  const clear = () => {
    onValue("");
    element.current?.focus();
  };
  return (
    <div class={cx("relative flex items-center", className)}>
      {icon && <Icon name={busy ? "loader-circle" : icon} spin={busy} class="pointer-events-none absolute left-2.5 text-ink-2" />}
      <input
        autocomplete="off"
        {...useField()}
        {...(input as object)} // the types of Preact allow a role only with some types
        ref={element}
        onInput={(event) => onValue(event.currentTarget.value)}
        onKeyDown={(event) => {
          input.onKeyDown?.(event);
          if (event.key !== "Escape" || !isFilledSearch || event.defaultPrevented || isComposing(event)) return;
          event.preventDefault(); // the dialog around it stays open
          clear();
        }}
        class={cx(controlLook, "h-(--control-h) [&::-webkit-search-cancel-button]:hidden", icon && "pl-8", hasEnd && "pr-9")}
      />
      {hasEnd && (
        <span class="absolute right-2 flex items-center text-ink-2">
          {isFilledSearch ? (
            <Button variant="plain" label={texts.clear} onClick={clear} class="-mr-1 grid size-6 place-items-center hover:bg-hover hover:text-ink touch:size-9">
              <Icon name="x" />
            </Button>
          ) : (
            end
          )}
        </span>
      )}
    </div>
  );
}
