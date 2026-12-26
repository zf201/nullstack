import { cx } from "../lib/cx";
import { useField } from "./Field";
import { Icon } from "./Icon";
import { controlLook } from "./Input";

/** One choice: what the API calls it, and what people read. */
export type Option<Value extends string = string> = { value: Value; label: string };

type SelectProps<Value extends string> = {
  name?: string;
  /** Its name when no Field is around it. */
  "aria-label"?: string;
  disabled?: boolean;
  value: Value;
  onValue: (value: Value) => void;
  options: readonly Option<Value>[];
  class?: string;
};

/**
 * A choice of a few fixed values, with the list of the browser. For records from the
 * API use SearchPicker.
 *
 * @example
 * <Select value={status} onValue={setStatus} options={[{ value: "open", label: "Open" }, { value: "done", label: "Done" }]} />
 */
export function Select<Value extends string>({ value, onValue, options, class: className, ...select }: SelectProps<Value>) {
  return (
    <div class={cx("relative", className)}>
      <select
        {...useField()}
        {...select}
        value={value}
        onChange={(event) => {
          const chosen = options[event.currentTarget.selectedIndex];
          if (chosen) onValue(chosen.value);
        }}
        class={cx(controlLook, "h-(--control-h) appearance-none pr-8")}
      >
        {options.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </select>
      <Icon name="chevron-down" class="pointer-events-none absolute top-1/2 right-2.5 -translate-y-1/2 text-ink-2" />
    </div>
  );
}
