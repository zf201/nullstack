import type { ComponentChildren } from "preact";
import { useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { cx } from "../lib/cx";
import { Icon } from "./Icon";
import type { IconName } from "./icons";
import { Kbd } from "./Kbd";
import { keepPlaced } from "./place";

/** An action or a link, a line between groups, a title above some, or a choice of which one is on. */
export type MenuItem =
  | { label: string; icon?: IconName; onSelect?: () => void; href?: string; danger?: boolean; disabled?: boolean; shortcut?: string }
  | { separator: true }
  | { heading: string }
  | { radio: { value: string; options: readonly { value: string; label: string; icon?: IconName }[]; onValue: (value: string) => void } };

/** What the button that opens the menu needs: <Button {...trigger} label="More" /> */
type Trigger = {
  popovertarget: string;
  "aria-haspopup": "menu";
  "aria-expanded": boolean;
  "aria-controls": string;
  onKeyDown: (event: KeyboardEvent) => void;
};

type MenuProps = {
  label: string;
  items: MenuItem[];
  side?: "bottom" | "top";
  /** The edge of the button where the menu starts. */
  align?: "start" | "end";
  children: (trigger: Trigger) => ComponentChildren;
};

/**
 * Actions behind a button. End the label of an action with "…" if a question or a
 * form follows, and put a dangerous one last.
 *
 * @example
 * <Menu label="Order" items={[{ label: "Edit", icon: "pencil", onSelect: edit }, { separator: true }, { label: "Delete…", icon: "trash-2", danger: true, onSelect: remove }]}>
 *   {(trigger) => <Button {...trigger} variant="ghost" icon="ellipsis" label="Actions" />}
 * </Menu>
 */
export function Menu({ label, items, side = "bottom", align = "end", children }: MenuProps) {
  const id = useId();
  const list = useRef<HTMLDivElement>(null);
  const [isOpen, setIsOpen] = useState(false);
  const [wasOpen, setWasOpen] = useState(false); // a table has many menus, and few are opened
  const startAtEnd = useRef(false);

  useLayoutEffect(() => {
    const button = document.querySelector<HTMLElement>(`[popovertarget="${id}"]`);
    if (isOpen && list.current && button) return keepPlaced(list.current, button, { side, align });
  }, [isOpen, id, side, align]);

  const all = () => [...(list.current?.querySelectorAll<HTMLElement>("[role^=menuitem]:not([aria-disabled=true])") ?? [])];
  const close = () => list.current?.hidePopover(); // gives the focus back to the button

  const onKeyDown = (event: KeyboardEvent) => {
    const entries = all();
    const at = entries.findIndex((entry) => entry === document.activeElement);
    const letter = event.key.length === 1 && !event.metaKey && !event.ctrlKey && !event.altKey ? event.key.toLowerCase() : "";
    let next: number | undefined;
    if (event.key === "ArrowDown") next = (at + 1) % entries.length;
    else if (event.key === "ArrowUp") next = (Math.max(at, 0) - 1 + entries.length) % entries.length;
    else if (event.key === "Home") next = 0;
    else if (event.key === "End") next = entries.length - 1;
    else if (event.key === "Escape") close();
    else if (event.key === "Tab")
      return close(); // and the browser goes on from the button
    else if (event.key === " ") entries[at]?.click();
    else if (letter) {
      const starts = (entry: HTMLElement) => entry.textContent.trim().toLowerCase().startsWith(letter);
      next = [...entries.keys()].map((i) => (at + 1 + i) % entries.length).find((i) => starts(entries[i] as HTMLElement));
    } else return;
    // Keeps the page from scrolling, and a dialog around the menu open.
    event.preventDefault();
    event.stopPropagation();
    if (next !== undefined) entries[next]?.focus();
  };

  const entry = (
    {
      label,
      icon,
      shortcut,
      danger,
      disabled,
      href,
    }: { label: string; icon?: IconName; shortcut?: string; danger?: boolean; disabled?: boolean; href?: string },
    select: (() => void) | undefined,
    checked?: boolean,
  ) => {
    const props = {
      role: checked === undefined ? "menuitem" : "menuitemradio",
      "aria-checked": checked,
      "aria-disabled": disabled || undefined,
      tabIndex: -1,
      onClick: () => {
        if (disabled) return;
        close();
        select?.();
      },
      class: cx(
        "flex min-h-(--control-h) w-full items-center gap-2 rounded-sm px-2 text-left focus-visible:-outline-offset-2 aria-disabled:opacity-50",
        danger ? "text-danger-ink hover:bg-danger-soft focus:bg-danger-soft" : "hover:bg-hover focus:bg-hover",
      ),
    } as const;
    const content = (
      <>
        {icon && <Icon name={icon} class={danger ? undefined : "text-ink-2"} />}
        <span class="min-w-0 flex-1 truncate">{label}</span>
        {shortcut && <Kbd keys={shortcut} />}
        {checked && <Icon name="check" />}
      </>
    );
    return href === undefined ? (
      <button key={label} type="button" {...props}>
        {content}
      </button>
    ) : (
      <a key={label} href={href} {...props}>
        {content}
      </a>
    );
  };

  return (
    <>
      {children({
        popovertarget: id,
        "aria-haspopup": "menu",
        "aria-expanded": isOpen,
        "aria-controls": id,
        onKeyDown: (event) => {
          if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
          event.preventDefault();
          startAtEnd.current = event.key === "ArrowUp";
          list.current?.showPopover();
        },
      })}
      <div
        ref={list}
        id={id}
        popover="auto"
        role="menu"
        tabIndex={-1}
        aria-label={label}
        onKeyDown={onKeyDown}
        onBeforeToggle={(event) => {
          setIsOpen(event.newState === "open");
          if (event.newState === "open") setWasOpen(true);
        }}
        onToggle={(event) => {
          if (event.newState === "open")
            all()
              .at(startAtEnd.current ? -1 : 0)
              ?.focus();
          startAtEnd.current = false;
        }}
        class="popup max-w-[min(20rem,calc(100vw-16px))] min-w-46 rounded-lg border border-line bg-raised p-1 text-left text-ink shadow-pop"
      >
        {wasOpen &&
          items.map((item, i) => {
            if ("separator" in item) return <hr key={i} class="-mx-1 my-1 border-line" />;
            if ("heading" in item)
              return (
                <p key={i} class="truncate px-2 pt-1.5 pb-1 text-xs text-ink-2">
                  {item.heading}
                </p>
              );
            if ("radio" in item) {
              const { value, options, onValue } = item.radio;
              return options.map((option) => entry(option, () => onValue(option.value), option.value === value));
            }
            return entry(item, item.onSelect);
          })}
      </div>
    </>
  );
}
