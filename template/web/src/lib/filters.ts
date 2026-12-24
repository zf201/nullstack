import { useLocation } from "preact-iso";

export type Filters<Name extends string> = {
  /** The text of each filter, "" when it is not set. */
  values: Record<Name, string>;
  set: (name: Name, value: string) => void;
  clear: () => void;
  isActive: boolean;
};

/**
 * Keeps the search and the filters of a list in the address, so that reload, Back
 * and a copied link show the same list.
 *
 * @example
 * const filters = useFilters("search", "status");
 * const list = useList(listOrdersInfiniteOptions({ query: { search: filters.values.search } }));
 */
export function useFilters<Name extends string>(...names: Name[]): Filters<Name> {
  const { path, query, route } = useLocation();

  const change = (edit: (params: URLSearchParams) => void) => {
    const params = new URLSearchParams(location.search); // newer than query, if two change at once
    edit(params);
    // Replaces the address, so that Back does not go through every search.
    route(params.size > 0 ? `${path}?${params}` : path, true);
  };

  const values = Object.fromEntries(names.map((name) => [name, query[name] ?? ""])) as Record<Name, string>;
  return {
    values,
    set: (name, value) => change((params) => (value ? params.set(name, value) : params.delete(name))),
    clear: () => change((params) => names.forEach((name) => params.delete(name))),
    isActive: names.some((name) => values[name] !== ""),
  };
}
