import { type InfiniteData, type QueryClient, type QueryFunction, type QueryKey, useInfiniteQuery } from "@tanstack/preact-query";

/** What the API answers for a list: one part of it, and where the next one starts. */
type Page<Row> = { items: Row[]; next?: string };

export type List<Row> = {
  /** The rows so far, or undefined until the first answer. */
  rows: Row[] | undefined;
  /** What went wrong. Rows that were loaded before stay. */
  error: unknown;
  hasError: boolean;
  /** Reports whether the rows are those of the search before. */
  isOld: boolean;
  isLoading: boolean;
  hasMore: boolean;
  loadMore: () => void;
  tryAgain: () => void;
};

/**
 * Loads a list of the API page by page, for ListPage.
 *
 * @example
 * const list = useList(listCustomersInfiniteOptions({ query: { search } }));
 * const list = useList(listOrdersInfiniteOptions(), { refreshEvery: 30_000 }); // what changes by itself
 */
export function useList<Row, Key extends QueryKey, After>(
  options: { queryKey: Key; queryFn?: QueryFunction<Page<Row>, Key, After> | symbol },
  { refreshEvery = false }: { /** Milliseconds, while the tab is in front. */ refreshEvery?: number | false } = {},
): List<Row> {
  const query = useInfiniteQuery({
    queryKey: options.queryKey,
    queryFn: options.queryFn as QueryFunction<Page<Row>, Key, After>,
    initialPageParam: {} as After, // the first page starts after nothing
    refetchInterval: refreshEvery,
    getNextPageParam: (page) => page.next as After | undefined,
    placeholderData: (previous: InfiniteData<Page<Row>, After> | undefined) => previous,
  });

  return {
    rows: query.data?.pages.flatMap((page) => page.items),
    error: query.error,
    hasError: query.isError,
    isOld: query.isPlaceholderData,
    isLoading: query.isFetching,
    hasMore: query.hasNextPage,
    // Not while the list is refreshed, which loading more would cut short.
    loadMore: () => {
      if (!query.isFetching) void query.fetchNextPage();
    },
    tryAgain: () => {
      if (!query.isFetching) void (query.isFetchNextPageError ? query.fetchNextPage() : query.refetch());
    },
  };
}

/**
 * Puts a record that was just saved into every loaded list, so that the next edit
 * starts from it, and loads the lists again. If a row of the list has more than the
 * API answers after saving, such as a count, that is missing until the list is loaded.
 */
export function saveRow<Row extends { id: string }>(queryClient: QueryClient, queryKey: QueryKey, saved: Row) {
  queryClient.setQueriesData<InfiniteData<Page<Row>>>(
    { queryKey },
    (data) => data && { ...data, pages: data.pages.map((page) => ({ ...page, items: page.items.map((row) => (row.id === saved.id ? saved : row)) })) },
  );
  void queryClient.invalidateQueries({ queryKey });
}

/**
 * Takes a row out of every loaded list at once, before the server has answered.
 * Returns what puts it back.
 */
export async function removeRow(queryClient: QueryClient, queryKey: QueryKey, id: string): Promise<() => void> {
  await queryClient.cancelQueries({ queryKey }); // an answer on its way still has the row
  const before = queryClient.getQueriesData<InfiniteData<Page<{ id: string }>>>({ queryKey });
  queryClient.setQueriesData<InfiniteData<Page<{ id: string }>>>(
    { queryKey },
    (data) => data && { ...data, pages: data.pages.map((page) => ({ ...page, items: page.items.filter((row) => row.id !== id) })) },
  );
  return () => before.forEach(([key, data]) => queryClient.setQueryData(key, data));
}
