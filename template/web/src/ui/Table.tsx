import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef } from "preact/hooks";
import { cx } from "../lib/cx";
import { texts } from "../lib/texts";
import { Button } from "./Button";
import { Menu, type MenuItem } from "./Menu";
import { Skeleton } from "./Skeleton";

export type Column<Row> = {
  header: string;
  cell: (row: Row) => ComponentChildren;
  /** Classes for the width from tablets on, such as "sm:w-37". Without one it takes what is left. */
  width?: string;
  /** Leaves on narrow screens: sm for phones, md also for small tablets. */
  hideBelow?: "sm" | "md";
  /** For numbers, so that their digits are below each other. */
  align?: "end";
  /** Less important than the others. */
  muted?: boolean;
};

export type TableProps<Row> = {
  label: string;
  /** undefined while they load: the table then shows its own shape. */
  rows: Row[] | undefined;
  /** The first column is the name of the row, and the link if there is rowHref. */
  columns: Column<Row>[];
  /** What the hidden columns said, as a second line on phones. */
  secondary?: (row: Row) => ComponentChildren;
  rowHref?: (row: Row) => string;
  /** The name of a row, for the label of its menu. */
  rowName?: (row: Row) => string;
  rowActions?: (row: Row) => MenuItem[];
  /** Newer rows are on their way. */
  busy?: boolean;
  footer?: ComponentChildren;
};

const hidden = { sm: "max-sm:hidden", md: "max-md:hidden" };
const placeholders = ["w-2/5", "w-1/4", "w-3/5", "w-1/3", "w-1/2", "w-1/4", "w-2/5", "w-3/5"];

/**
 * Records in rows. A click anywhere in a row opens it, "⋯" holds its actions, and on
 * a phone the first column and secondary remain. For a page with a list use
 * ListPage, which has a Table.
 *
 * @example
 * <Table
 *   label="Orders"
 *   rows={orders}
 *   rowHref={(order) => `/orders/${order.id}`}
 *   columns={[
 *     { header: "Number", cell: (order) => order.number },
 *     { header: "Total", cell: (order) => order.total, align: "end", width: "sm:w-30" },
 *   ]}
 * />
 */
export function Table<Row extends { id: string }>({ label, rows, columns, secondary, rowHref, rowName, rowActions, busy, footer }: TableProps<Row>) {
  const box = useRef<HTMLDivElement>(null);
  const hasFocus = useRef(false);

  // When the row with the focus is deleted, the focus stays in the table.
  useLayoutEffect(() => {
    if (hasFocus.current && document.activeElement === document.body) box.current?.focus({ preventScroll: true });
  }, [rows]);

  const cellClass = (column: Column<Row>) => cx(column.hideBelow && hidden[column.hideBelow], column.align && "text-end tabular-nums");

  return (
    <div
      ref={box}
      tabIndex={-1}
      aria-busy={busy || rows === undefined}
      onFocusIn={() => (hasFocus.current = true)}
      onFocusOut={(event) => (hasFocus.current = event.relatedTarget === null)}
      class="overflow-hidden rounded-lg border border-line"
    >
      <table aria-label={label} class="w-full table-fixed border-collapse">
        <colgroup>
          {columns.map((column) => (
            <col key={column.header} class={cx(column.width, column.hideBelow && hidden[column.hideBelow])} />
          ))}
          {rowActions && <col class="w-12 touch:w-15" />}
        </colgroup>
        <thead class="border-b border-line bg-panel text-left text-xs text-ink-2 max-sm:sr-only">
          <tr>
            {columns.map((column) => (
              <th key={column.header} scope="col" class={cx("h-9 px-3 font-medium whitespace-nowrap", cellClass(column))}>
                {column.header}
              </th>
            ))}
            {rowActions && (
              <th scope="col">
                <span class="sr-only">{texts.actions}</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody class={cx("divide-y divide-line transition-opacity", busy && "opacity-55")}>
          {rows === undefined &&
            placeholders.map((width, i) => (
              <tr key={i}>
                {columns.map((column, j) => (
                  <td key={column.header} class={cx("h-(--row-h) px-3", cellClass(column))}>
                    <Skeleton class={cx(placeholders[(i + j * 3) % placeholders.length] ?? width, column.align && "ml-auto")} />
                  </td>
                ))}
                {rowActions && <td />}
              </tr>
            ))}
          {rows?.map((row) => (
            // The link in the row does the same for the keyboard and screen readers.
            <tr
              key={row.id}
              onClick={rowHref && openRow}
              class={cx("transition-colors has-[[aria-expanded=true]]:bg-hover has-[a:focus-visible]:bg-hover", rowHref && "cursor-pointer hover:bg-hover")}
            >
              {columns.map((column, i) => {
                const content = column.cell(row);
                const isLink = i === 0 && rowHref !== undefined;
                return (
                  <td
                    key={column.header}
                    title={typeof content === "string" ? content : undefined}
                    class={cx("h-(--row-h) truncate px-3 max-sm:py-2", i === 0 && "font-medium", column.muted && "text-ink-2", cellClass(column))}
                  >
                    {isLink ? (
                      <a href={rowHref(row)} class="rounded-sm max-sm:block max-sm:truncate">
                        {content}
                      </a>
                    ) : (
                      content
                    )}
                    {i === 0 && secondary && <span class="block truncate text-xs font-normal text-ink-2 sm:hidden">{secondary(row)}</span>}
                  </td>
                );
              })}
              {rowActions && (
                <td class="pr-2 text-end">
                  <Menu label={texts.actions} items={rowActions(row)}>
                    {(trigger) => (
                      <Button {...trigger} variant="ghost" size="sm" icon="ellipsis" label={rowName ? texts.actionsFor(rowName(row)) : texts.actions} />
                    )}
                  </Menu>
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
      {footer && <div class="border-t border-line">{footer}</div>}
    </div>
  );
}

/** Follows the link of the row, unless the click was for something else in it. */
function openRow(event: MouseEvent) {
  const { target, currentTarget } = event;
  if (!(target instanceof Element) || !(currentTarget instanceof Element) || target.closest("a, button, input, [popover]")) return;
  if (getSelection()?.toString()) return; // somebody selects text to copy it
  // With the same keys, so that ⌘ or Ctrl opens it in a new tab.
  currentTarget.querySelector("a")?.dispatchEvent(new MouseEvent("click", event));
}
