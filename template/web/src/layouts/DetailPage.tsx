import type { ComponentChildren } from "preact";
import { isProblem, messageFor } from "../lib/problem";
import { texts } from "../lib/texts";
import { EmptyState } from "../ui/EmptyState";
import { Icon } from "../ui/Icon";
import { Notice } from "../ui/Notice";
import { Skeleton } from "../ui/Skeleton";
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
  return (
    <>
      <a href={back.href} class="mb-2 inline-flex items-center gap-1.5 rounded-sm text-ink-2 hover:text-ink touch:min-h-11">
        <Icon name="arrow-left" />
        {back.label}
      </a>
      {isMissing ? (
        <EmptyState icon="search" title={error.title} text={texts.notFound.text} />
      ) : data !== undefined ? (
        <>
          <PageHead title={title(data)} note={note?.(data)} actions={actions?.(data)} />
          <div class="mt-4 grid gap-6">{children(data)}</div>
        </>
      ) : query.isError ? (
        <Notice
          tone="danger"
          title={texts.couldNotLoad(texts.page)}
          action={{ label: texts.tryAgain, icon: "rotate-cw", busy: query.isFetching, onClick: () => void query.refetch() }}
        >
          {messageFor(error)}
        </Notice>
      ) : (
        <div aria-busy="true" role="status" class="grid gap-6">
          <span class="sr-only">{texts.loading}</span>
          <Skeleton class="mt-2 h-5 w-56" />
          <Skeleton class="w-2/3" />
          <Skeleton class="w-1/2" />
        </div>
      )}
    </>
  );
}
