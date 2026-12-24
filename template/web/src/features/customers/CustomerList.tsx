import { useInfiniteQuery } from "@tanstack/preact-query";
import { useEffect, useId, useRef, useState } from "preact/hooks";
import type { Customer } from "../../api";
import { listCustomersInfiniteOptions } from "../../api/@tanstack/preact-query.gen";
import { messageFor } from "../../lib/problem";

export const searchDelay = 300; // milliseconds without typing

type Props = {
  search: string;
  /** Called with the new search once typing pauses. */
  onSearch: (search: string) => void;
};

export function CustomerList({ search, onSearch }: Props) {
  // One by one: with preact-query 5.108.9, spreading the options loses the type of a page.
  const { queryKey, queryFn } = listCustomersInfiniteOptions({ query: search ? { search } : {} });
  const list = useInfiniteQuery({
    queryKey,
    queryFn,
    initialPageParam: {},
    getNextPageParam: (page) => page.next,
    placeholderData: (previous) => previous,
  });
  const customers = list.data?.pages.flatMap((page) => page.items) ?? [];
  // Until a new search is answered, the rows of the one before stay.
  const isEmpty = customers.length === 0;
  const isWaiting = list.isPending || list.isPlaceholderData;

  return (
    <section class="space-y-4">
      <SearchInput value={search} onChange={onSearch} isLoading={isWaiting} />
      {isEmpty && list.isSuccess && !isWaiting && <p>{search ? `No customers match “${search}”.` : "No customers yet."}</p>}
      {!isEmpty && (
        <ul aria-busy={isWaiting} class="divide-y divide-gray-200 border-y border-gray-200">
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
            aria-disabled={list.isFetching}
            onClick={() => {
              if (!list.isFetching) void (list.isFetchNextPageError ? list.fetchNextPage() : list.refetch());
            }}
            class={buttonClass}
          >
            Try again
          </button>
        </div>
      )}
      {list.hasNextPage && !list.isError && (
        // Not while the list is refreshed, which loading more would cut short.
        <button
          type="button"
          aria-disabled={list.isFetching}
          onClick={() => {
            if (!list.isFetching) void list.fetchNextPage();
          }}
          class={buttonClass}
        >
          Load more
        </button>
      )}
    </section>
  );
}

// With aria-disabled, because disabled would drop the keyboard focus.
const buttonClass = "rounded border border-gray-400 px-4 py-2 aria-disabled:opacity-50";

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

type SearchInputProps = { value: string; onChange: (value: string) => void; isLoading: boolean };

function SearchInput({ value, onChange, isLoading }: SearchInputProps) {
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
      <div class="flex justify-between text-sm">
        <label for={id} class="font-medium">
          Search
        </label>
        <p role="status">{isLoading && "Loading…"}</p>
      </div>
      <input
        id={id}
        type="search"
        value={text}
        maxLength={254}
        onInput={(event) => setText(event.currentTarget.value)}
        class="mt-1 w-full rounded border border-gray-400 px-3 py-2"
      />
    </div>
  );
}
