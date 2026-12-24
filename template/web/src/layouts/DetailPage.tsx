import type { ComponentChildren } from "preact";
import { isProblem } from "../lib/problem";
import { texts } from "../lib/texts";
import { EmptyState } from "../ui/EmptyState";
import { Icon } from "../ui/Icon";
import { Skeleton } from "../ui/Skeleton";
import { LoadError } from "./LoadError";
import { PageHead } from "./PageHead";

type DetailPageProps<Item> = {
  /** The list it belongs to. */
  back: { href: string; label: string };
  /** The answer of useQuery for the record. */
  query: { data: Item | undefined; error: unknown; isError: boolean; isFetching: boolean; refetch: () => unknown };
  title: (item: Item) => string;
  /** Something small after the title, such as a Badge. */
  note?: (item: Item) => ComponentChildren;
  actions?: (item: Item) => ComponentChildren;
  children: (item: Item) => ComponentChildren;
};

/**
 * A page about one record: a way back to the list, its name, its actions, and what
 * you put in. It takes care of loading, errors and a record that does not exist.
 *
 * @example
 * const query = useQuery(getOrderOptions({ path: { id } }));
 * return (
 *   <DetailPage back={{ href: "/orders", label: "Orders" }} query={query} title={(order) => order.number}>
 *     {(order) => <Details items={[{ label: "Total", value: order.total }]} />}
 *   </DetailPage>
 * );
 */
export function DetailPage<Item>({ back, query, title, note, actions, children }: DetailPageProps<Item>) {
  const { data, error } = query;
  const isMissing = isProblem(error) && error.status === 404;
  const isLoading = !isMissing && data === undefined && !query.isError;

  const content = () => {
    if (isMissing) return <EmptyState icon="search" title={texts.notFound.text} />;
    if (data !== undefined) return children(data);
    if (query.isError) return <LoadError what={texts.page} error={error} isLoading={query.isFetching} onTryAgain={() => void query.refetch()} />;
    return (
      <div aria-busy="true" class="grid gap-6">
        <Skeleton class="w-2/3" />
        <Skeleton class="w-1/2" />
      </div>
    );
  };

  return (
    <div class="max-w-180">
      <a href={back.href} class="mb-2 inline-flex items-center gap-1.5 rounded-sm text-ink-2 hover:text-ink touch:min-h-11">
        <Icon name="arrow-left" />
        {back.label}
      </a>
      {isMissing || data === undefined ? (
        <PageHead title={isMissing ? error.title : isLoading ? texts.loading : back.label} />
      ) : (
        <PageHead title={title(data)} note={note?.(data)} actions={actions?.(data)} />
      )}
      <div class="mt-4 grid gap-6">{content()}</div>
    </div>
  );
}
