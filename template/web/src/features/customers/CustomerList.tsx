import { useInfiniteQuery } from "@tanstack/preact-query";
import { useEffect, useId, useRef, useState } from "preact/hooks";
import type { Customer } from "../../api";
import { listCustomersInfiniteOptions } from "../../api/@tanstack/preact-query.gen";
import { messageFor } from "../../lib/problem";

const searchDelay = 300; // milliseconds without typing

type Props = {
  search: string;
  /** Called with the new search once typing pauses. */
  onSearch: (search: string) => void;
};

export function CustomerList({ search, onSearch }: Props) {
  // Taken one by one, because the type of the generated options as a whole does
  // not say what a page is.
  const { queryKey, queryFn } = listCustomersInfiniteOptions({ query: search ? { search } : {} });
  const list = useInfiniteQuery({
    queryKey,
    queryFn,
    initialPageParam: {},
    getNextPageParam: (page) => page.next,
    placeholderData: (previous) => previous,
  });
  const customers = list.data?.pages.flatMap((page) => page.items) ?? [];
  // Until a new search is answered, the rows of the one before stay. But having
  // had none says nothing about the new one.
  const isEmpty = customers.length === 0;
  const isWaiting = list.isPending || list.isPlaceholderData;

  return (
    <section class="space-y-4">
      <SearchInput value={search} onChange={onSearch} />
      {isEmpty && isWaiting && <p role="status">Loading…</p>}
      {isEmpty && list.isSuccess && !isWaiting && <p>{search ? `No customers match “${search}”.` : "No customers yet."}</p>}
      {!isEmpty && (
        <ul class="divide-y divide-gray-200 border-y border-gray-200">
          {customers.map((customer) => (
            <CustomerRow key={customer.id} customer={customer} />
          ))}
        </ul>
      )}
      {list.isError && (
        <div role="alert" class="space-y-2">
          <p class="text-red-700">{messageFor(list.error)}</p>
          <button
            type="button"
            disabled={list.isFetching}
            onClick={() => void (list.isFetchNextPageError ? list.fetchNextPage() : list.refetch())}
            class={buttonClass}
          >
            Try again
          </button>
        </div>
      )}
      {list.hasNextPage && !list.isError && (
        // Not while the list is refreshed, which loading more would cut short.
        <button type="button" disabled={list.isFetching} onClick={() => void list.fetchNextPage()} class={buttonClass}>
          Load more
        </button>
      )}
    </section>
  );
}

const buttonClass = "rounded border border-gray-400 px-4 py-2 disabled:opacity-50";

function CustomerRow({ customer }: { customer: Customer }) {
  return (
    <li class="flex flex-col gap-x-4 py-3 sm:flex-row sm:items-baseline">
      <span class="min-w-0 flex-1 font-medium wrap-anywhere">{customer.name}</span>
      <span class="min-w-0 flex-1 wrap-anywhere">{customer.email}</span>
      <time dateTime={customer.createdAt} class="text-sm text-gray-600">
        {localTime.format(new Date(customer.createdAt))}
      </time>
    </li>
  );
}

const localTime = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

function SearchInput({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  const id = useId();
  const [text, setText] = useState(value);
  // The value that this input knows of. Another one comes from outside, such as
  // from the Back button, and replaces the text.
  const known = useRef(value);

  useEffect(() => {
    if (value === known.current) return;
    known.current = value;
    setText(value);
  }, [value]);

  useEffect(() => {
    const next = text.trim();
    if (next === known.current) return;
    const timer = setTimeout(() => {
      known.current = next;
      onChange(next);
    }, searchDelay);
    return () => clearTimeout(timer);
  }, [text, onChange]);

  return (
    <div>
      <label for={id} class="block text-sm font-medium">
        Search
      </label>
      <input
        id={id}
        type="search"
        value={text}
        onInput={(event) => setText(event.currentTarget.value)}
        class="mt-1 w-full rounded border border-gray-400 px-3 py-2"
      />
    </div>
  );
}
