/** Joins classes, and skips those that do not apply: cx("p-2", isOpen && "bg-hover"). */
export function cx(...classes: (string | false | null | undefined)[]): string {
  return classes.filter(Boolean).join(" ");
}
