import type { AriaAttributes, ButtonHTMLAttributes, ComponentChildren } from "preact";
import { useRef } from "preact/hooks";
import { cx } from "../lib/cx";
import { ariaKeys, keysOf, useShortcut } from "../lib/shortcuts";
import { Icon } from "./Icon";
import type { IconName } from "./icons";

type ButtonProps = AriaAttributes &
  Pick<ButtonHTMLAttributes<HTMLButtonElement>, "autofocus" | "popovertarget"> & {
    /** primary: the one main action of a page or dialog. danger: deletes something. plain: no look of its own, for layouts. */
    variant?: "primary" | "secondary" | "ghost" | "danger" | "plain";
    size?: "md" | "sm";
    icon?: IconName;
    /** The name of a button that shows only an icon. */
    label?: string;
    /** Shows that it works, and ignores clicks meanwhile. */
    busy?: boolean;
    disabled?: boolean;
    /** Makes it a link that looks like a button. */
    href?: string;
    type?: "button" | "submit";
    /** A key such as "n" that does the same while the button is on the page. */
    shortcut?: string;
    onClick?: () => void;
    onKeyDown?: (event: KeyboardEvent) => void;
    /** For its place and width; the look comes from variant and size. */
    class?: string;
    children?: ComponentChildren;
  };

const variants = {
  primary: "bg-accent text-on-accent hover:bg-accent-hover active:bg-accent-active",
  secondary: "border border-line bg-control shadow-xs hover:bg-control-hover active:bg-control-active",
  ghost: "text-ink-2 hover:bg-hover hover:text-ink active:bg-pressed aria-expanded:bg-hover aria-expanded:text-ink",
  danger: "bg-danger text-on-danger hover:bg-danger-hover active:bg-danger-active",
};

/**
 * Everything that is clicked: actions, and links that should look like one. With
 * busy or disabled it keeps the keyboard focus, which the attribute disabled loses.
 *
 * @example
 * <Button variant="primary" icon="plus" shortcut="n" onClick={add}>New customer</Button>
 * <Button variant="ghost" icon="x" label="Close" onClick={close} />
 */
export function Button({
  variant = "secondary",
  size = "md",
  icon,
  label,
  busy = false,
  disabled = false,
  href,
  type = "button",
  shortcut,
  onClick,
  class: className,
  children,
  ...rest
}: ButtonProps) {
  const isOff = busy || disabled;
  const element = useRef<HTMLElement>(null);
  const name = label ?? (typeof children === "string" ? children : "");
  useShortcut(shortcut, () => element.current?.click(), name);

  const isPlain = variant === "plain";
  const isIconOnly = icon !== undefined && children === undefined;
  const common = {
    "aria-label": label,
    ...rest,
    "aria-disabled": isOff || undefined,
    "aria-busy": busy || undefined,
    "aria-keyshortcuts": shortcut && ariaKeys(shortcut),
    title: shortcut ? `${name} (${keysOf(shortcut).join(" ")})` : label,
    class: cx(
      "rounded-md transition-colors",
      !isPlain &&
        "inline-flex items-center justify-center gap-1.5 font-medium whitespace-nowrap select-none active:translate-y-[0.5px] aria-disabled:opacity-50 forced-colors:border",
      !isPlain && (size === "md" ? "h-(--control-h)" : "h-(--control-h-sm)"),
      !isPlain && (isIconOnly ? (size === "md" ? "w-(--control-h)" : "w-(--control-h-sm)") : size === "md" ? "px-3" : "px-2.5"),
      !isPlain && variants[variant],
      className,
    ),
  };
  const content = (
    <>
      {busy ? <Icon name="loader-circle" spin /> : icon && <Icon name={icon} />}
      {children}
    </>
  );

  if (href !== undefined) {
    return (
      <a {...common} ref={(a) => void (element.current = a)} href={isOff ? undefined : href} onClick={isOff ? undefined : onClick}>
        {content}
      </a>
    );
  }
  return (
    <button
      {...common}
      ref={(button) => void (element.current = button)}
      type={type}
      onClick={(event) => {
        if (isOff)
          event.preventDefault(); // also keeps Enter in a field from sending the form
        else onClick?.();
      }}
    >
      {content}
    </button>
  );
}
