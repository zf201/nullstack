import type { ComponentChildren } from "preact";
import { useRef } from "preact/hooks";
import { cx } from "../lib/cx";
import type { Filters } from "../lib/filters";
import { useKeepFocus } from "../lib/focus";
import type { List } from "../lib/list";
import { texts } from "../lib/texts";
import { Button } from "../ui/Button";
import { EmptyState } from "../ui/EmptyState";
import type { IconName } from "../ui/icons";
import { SearchInput } from "../ui/SearchInput";
import { type Option, Select } from "../ui/Select";
import { Table, type TableProps } from "../ui/Table";
import { LoadError } from "./LoadError";
import { PageHead } from "./PageHead";

type ListPageProps<Row, Name extends string> = Omit<TableProps<Row>, "label" | "rows" | "busy" | "footer"> & {
  title: string;
  /** What the rows are, within a sentence: "customers". */
  noun: string;
  /** The primary Button. */
  action?: ComponentChildren;
  /** From useList. */
  list: List<Row>;
  /** From useFilters. */
  filters: Filters<"search" | Name>;
  /** Filters with a few fixed values. "all" is the text of no choice: "All statuses". */
  choices?: { name: Name; label: string; all: string; options: readonly Option[] }[];
  /** Between the title and the search, such as numbers about the whole list. */
  intro?: ComponentChildren;
  empty: { icon?: IconName; title: string; text?: string };
};

/**
 * A page with a list: title, search, filters and a Table. It decides what is shown
 * while the list loads, when it failed, is empty, or when nothing matches.
 *
 * @example
 * const filters = useFilters("search");
 * const list = useList(listOrdersInfiniteOptions({ query: { search: filters.values.search } }));
 * return (
 *   <ListPage title="Orders" noun="orders" list={list} filters={filters} action={newButton}
 *     empty={{ icon: "package", title: "No orders yet" }}
 *     columns={[{ header: "Number", cell: (order) => order.number }]} />
 * );
 */
export function ListPage<Row extends { id: string }, Name extends string = never>(props: ListPageProps<Row, Name>) {
  const { title, noun, action, list, filters, choices = [], intro, empty, ...table } = props;
  const search = filters.values.search;
  const isEmpty = list.rows?.length === 0;
  const isUnused = isEmpty && !filters.isActive && !list.isOld && !list.hasError; // nothing to search in
  const isWaiting = list.isOld || (list.rows === undefined && !list.hasError);

  const focus = useKeepFocus<HTMLDivElement>();
  const toolbar = useRef<HTMLDivElement>(null);
  const clear = () => {
    filters.clear();
    toolbar.current?.querySelector("input")?.focus(); // the button is about to go
  };

  const noMatch = texts.list.noMatch(noun, search);
  const status = () => {
    if (isWaiting) return texts.loading;
    if (isEmpty) return isUnused ? empty.title : noMatch;
    return list.rows && texts.list.showing(list.rows.length);
  };

  const problem = list.hasError && <LoadError what={title} error={list.error} isLoading={list.isLoading} onTryAgain={list.tryAgain} />;

  const content = () => {
    if (list.rows === undefined && list.hasError) return problem;
    if (isUnused) return <EmptyState {...empty} action={action} />;
    if (isEmpty && !list.isOld) {
      return (
        problem || (
          <EmptyState
            icon="search"
            title={noMatch}
            text={texts.list.noMatchHint}
            action={<Button onClick={clear}>{choices.length > 0 ? texts.list.clearFilters : texts.list.clearSearch}</Button>}
          />
        )
      );
    }
    const count = list.rows && list.rows.length > 0 && (
      <div class="flex min-h-9 items-center gap-3 py-1 pr-2 pl-3 text-xs text-ink-2">
        {texts.list.showing(list.rows.length)}
        {list.hasMore && (
          <Button size="sm" busy={list.isLoading} onClick={list.loadMore} class="ml-auto">
            {texts.list.loadMore}
          </Button>
        )}
      </div>
    );
    return <Table {...table} label={title} rows={list.rows} busy={list.isOld} footer={problem ? <div class="p-2">{problem}</div> : count} />;
  };

  return (
    <>
      <PageHead title={title} actions={!isUnused && action} />
      {!isUnused && intro && <div class="mt-4">{intro}</div>}
      {!isUnused && (
        <div ref={toolbar} class="mt-4 mb-3 flex flex-wrap items-center gap-2">
          <SearchInput
            value={search}
            onSearch={(text) => filters.set("search", text)}
            placeholder={texts.list.search(noun)}
            busy={list.isOld}
            class="w-full sm:w-72"
          />
          {choices.map(({ name, label, all, options }) => (
            <Select
              key={name}
              aria-label={label}
              value={filters.values[name]}
              onValue={(value) => filters.set(name, value)}
              options={[{ value: "", label: all }, ...options]}
              class="max-sm:flex-1"
            />
          ))}
        </div>
      )}
      {/* Always there, because screen readers announce only what changes in it. */}
      <p role="status" class="sr-only">
        {status()}
      </p>
      <div {...focus} class={cx("outline-none", isUnused && "mt-4")}>
        {content()}
      </div>
    </>
  );
}
