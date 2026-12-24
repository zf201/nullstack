import { useEffect, useId, useRef, useState } from "preact/hooks";
import { cx } from "../lib/cx";
import { isComposing } from "../lib/shortcuts";
import { texts } from "../lib/texts";
import { anchor } from "./anchor";
import { Button } from "./Button";
import { labelIdOf, useField } from "./Field";
import { Icon } from "./Icon";
import { Input } from "./Input";
import { Option, useListbox } from "./listbox";

const pickerDelay = 200; // milliseconds without typing

type SearchPickerProps<Item extends Value, Value> = {
  /** May have less than what search finds: the ID and the name are enough. */
  value: Value | null;
  onValue: (value: Item | null) => void;
  /** Asks the API. An empty text gives the first ones. */
  search: (text: string, signal: AbortSignal) => Promise<Item[]>;
  itemLabel: (item: Value) => string;
  /** Tells two items with the same label apart, such as an email address. */
  itemHint?: (item: Item) => string;
  placeholder?: string;
  name?: string;
  disabled?: boolean;
  /** Its name when no Field is around it. */
  "aria-label"?: string;
  class?: string;
};

type Answer<Item> = { items: Item[]; state: "searching" | "done" | "failed" };

/**
 * Chooses one record among many, such as the customer of an order. It searches in
 * the API while somebody types.
 *
 * @example
 * <Field label="Customer" error={form.errors.customer}>
 *   <SearchPicker {...form.field("customer")} search={searchCustomers} itemLabel={(c) => c.name} itemHint={(c) => c.email} />
 * </Field>
 */
export function SearchPicker<Item extends Value, Value extends { id: string }>(props: SearchPickerProps<Item, Value>) {
  const { value, onValue, search, itemLabel, itemHint, placeholder, name, disabled, class: className } = props;
  const listId = useId();
  const fieldId = useField().id;
  const field = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const [typed, setTyped] = useState<string | null>(null); // null shows the value
  const [isOpen, setIsOpen] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [{ items, state }, setAnswer] = useState<Answer<Item>>({ items: [], state: "searching" });
  const listbox = useListbox(listId, isOpen, items);
  const text = typed?.trim() ?? "";

  const latestSearch = useRef(search);
  latestSearch.current = search;

  useEffect(() => {
    if (!isOpen) return;
    const abort = new AbortController();
    setAnswer((before) => ({ ...before, state: "searching" }));
    const timer = setTimeout(
      () => {
        latestSearch.current(text, abort.signal).then(
          (found) => !abort.signal.aborted && setAnswer({ items: found, state: "done" }),
          () => !abort.signal.aborted && setAnswer({ items: [], state: "failed" }),
        );
      },
      text ? pickerDelay : 0,
    );
    return () => {
      clearTimeout(timer);
      abort.abort(); // a newer search makes this one useless
    };
  }, [isOpen, text, attempt]);

  useEffect(() => {
    if (!isOpen) return;
    const popup = list.current;
    if (!popup || !field.current) return;
    anchor(popup, field.current);
    popup.showPopover({ source: field.current });
    // The keyboard of a phone covers the lower half of the screen.
    if (matchMedia("(pointer: coarse)").matches) popup.parentElement?.scrollIntoView({ block: "start", behavior: "smooth" });
    return () => popup.hidePopover();
  }, [isOpen]);

  const open = () => !disabled && setIsOpen(true);
  const choose = (item: Item | null) => {
    onValue(item);
    setTyped(null);
    setIsOpen(false);
  };

  const onKeyDown = (event: KeyboardEvent) => {
    if (isComposing(event)) return;
    if (listbox.move(event)) return open();
    if (event.key === "Enter" && isOpen) {
      event.preventDefault(); // does not send the form
      const item = items[listbox.active];
      if (state === "failed") setAttempt(attempt + 1);
      else if (item && state === "done") choose(item);
    } else if (event.key === "Escape" && (isOpen || typed !== null)) {
      event.preventDefault(); // the dialog around it stays open
      if (isOpen) setIsOpen(false);
      else setTyped(null);
    }
  };

  const status =
    state === "searching" ? texts.picker.searching : state === "failed" ? texts.picker.failed : items.length === 0 ? texts.picker.noMatch(text) : "";

  return (
    <div class={cx("relative scroll-mt-32", className)}>
      <Input
        {...listbox.field}
        aria-label={props["aria-label"]}
        inputRef={field}
        name={name}
        disabled={disabled}
        placeholder={placeholder}
        icon="search"
        value={typed ?? (value ? itemLabel(value) : "")}
        onValue={(next) => {
          setTyped(next);
          if (next === "" && value) onValue(null);
          open();
        }}
        onKeyDown={onKeyDown}
        onClick={() => {
          if (!isOpen && typed === null) field.current?.select(); // typing replaces the value
          open();
        }}
        onBlur={() => {
          setIsOpen(false);
          setTyped(null);
        }}
        end={
          value && !disabled ? (
            <Button
              variant="plain"
              label={texts.picker.clear}
              onClick={() => {
                choose(null);
                field.current?.focus();
              }}
              class="-mr-1 grid size-6 place-items-center hover:bg-hover hover:text-ink touch:size-9"
            >
              <Icon name="x" />
            </Button>
          ) : (
            <Icon name="chevrons-up-down" class="pointer-events-none" />
          )
        }
      />
      {/* A press on the list must not take the focus from the field. */}
      {/* eslint-disable-next-line jsx-a11y-x/no-static-element-interactions */}
      <div
        ref={list}
        id={`${listId}-popup`}
        popover="manual"
        data-align="fill"
        onMouseDown={(event) => event.preventDefault()}
        class="popup max-h-60 overflow-y-auto rounded-lg border border-line bg-raised p-1 text-ink shadow-pop"
      >
        {status && (
          <p aria-hidden="true" class="p-2 text-ink-2">
            {status}
          </p>
        )}
        <div
          id={listId}
          role="listbox"
          aria-label={props["aria-label"]}
          aria-labelledby={props["aria-label"] === undefined && fieldId ? labelIdOf(fieldId) : undefined}
          class={cx(state === "searching" && "opacity-55")}
        >
          {items.map((item, i) => (
            <Option key={item.id} {...listbox.option(i)} isChosen={item.id === value?.id} onChoose={() => choose(item)}>
              <Icon name="check" class={cx(item.id !== value?.id && "invisible")} />
              <span class="flex min-w-0 flex-1 flex-wrap items-baseline justify-between gap-x-3 py-0.5">
                <span class="max-w-full truncate">
                  <Match text={itemLabel(item)} part={text} />
                </span>
                {itemHint && <span class="max-w-full truncate text-xs text-ink-2">{itemHint(item)}</span>}
              </span>
            </Option>
          ))}
        </div>
      </div>
      <p role="status" class="sr-only">
        {isOpen && (status || texts.picker.results(items.length))}
      </p>
    </div>
  );
}

/** Shows where the text matches the search. */
function Match({ text, part }: { text: string; part: string }) {
  const at = part ? text.toLowerCase().indexOf(part.toLowerCase()) : -1;
  if (at < 0) return <>{text}</>;
  return (
    <>
      {text.slice(0, at)}
      <mark class="bg-transparent font-semibold text-inherit">{text.slice(at, at + part.length)}</mark>
      {text.slice(at + part.length)}
    </>
  );
}
