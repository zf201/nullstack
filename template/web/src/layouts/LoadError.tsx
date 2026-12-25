import { hasUnsaved } from "../lib/leave";
import { isSignedOut, messageFor } from "../lib/problem";
import { texts } from "../lib/texts";
import { Notice } from "../ui/Notice";

type LoadErrorProps = { what: string; error: unknown; isLoading: boolean; onTryAgain: () => void };

/**
 * Takes the place of what could not be loaded. ListPage and DetailPage have it.
 *
 * @example
 * if (query.isError) return <LoadError what="The report" error={query.error} isLoading={query.isFetching} onTryAgain={() => void query.refetch()} />;
 */
export function LoadError({ what, error, isLoading, onTryAgain }: LoadErrorProps) {
  if (isSignedOut(error) && !hasUnsaved()) return null; // the sign-in is about to take its place
  return (
    <Notice tone="danger" title={texts.couldNotLoad(what)} action={{ label: texts.tryAgain, icon: "rotate-cw", busy: isLoading, onClick: onTryAgain }}>
      {isSignedOut(error) ? texts.problem.signedOutHere : messageFor(error)}
    </Notice>
  );
}
