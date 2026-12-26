import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { cx } from "../lib/cx";

/**
 * The keyboard of a text field with a list of options below it, for SearchPicker and
 * GoTo. The focus stays in the field, and the arrows move the highlight.
 */
export function useListbox(id: string, isOpen: boolean, options: readonly unknown[]) {
  // Belongs to these options: with new ones, the highlight starts at the first.
  const [pointed, setPointed] = useState({ options, index: 0 });
  const active = pointed.options === options ? pointed.index : 0;
  const setActive = (index: number) => setPointed({ options, index });

  return {
    active,
    /** For the Input. */
    field: {
      role: "combobox",
      "aria-expanded": isOpen,
      "aria-controls": id,
      "aria-autocomplete": "list",
      "aria-activedescendant": isOpen && active < options.length ? `${id}-${active}` : undefined,
    } as const,
    /** Moves the highlight on an arrow. Reports whether the key was one. */
    move(event: KeyboardEvent): boolean {
      const step = event.key === "ArrowDown" ? 1 : event.key === "ArrowUp" ? -1 : 0;
      if (step === 0) return false;
      event.preventDefault();
      if (isOpen && options.length > 0) setActive((active + step + options.length) % options.length);
      return true;
    },
    /** For each Option. */
    option: (index: number) => ({ id: `${id}-${index}`, isActive: index === active, onPoint: () => setActive(index) }),
  };
}

type OptionProps = { id: string; isActive: boolean; isChosen?: boolean; onPoint: () => void; onChoose: () => void; children: ComponentChildren };

/**
 * One option of the list. It never gets the focus, which stays in the field: useListbox
 * says which one is highlighted, and it scrolls into view then.
 */
export function Option({ id, isActive, isChosen = false, onPoint, onChoose, children }: OptionProps) {
  const element = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (isActive) element.current?.scrollIntoView({ block: "nearest" });
  }, [isActive]);
  return (
    // The field has the focus and the keyboard.
    // eslint-disable-next-line jsx-a11y-x/click-events-have-key-events, jsx-a11y-x/interactive-supports-focus
    <div
      ref={element}
      id={id}
      role="option"
      aria-selected={isChosen}
      onPointerMove={onPoint}
      onClick={onChoose}
      class={cx("flex min-h-(--control-h) items-center gap-2 rounded-sm px-2", isActive && "active-option bg-hover")}
    >
      {children}
    </div>
  );
}
