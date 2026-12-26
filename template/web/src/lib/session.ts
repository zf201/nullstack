import { type QueryClient, queryOptions, useQuery } from "@tanstack/preact-query";
import type { User } from "../api";
import { getProfile } from "../api";
import { afterGoingBack } from "./back";
import { hasUnsaved, whenClosed } from "./leave";
import { isSignedOut } from "./problem";
import { createStore } from "./store";

// Who is signed in. The browser keeps it in a cookie that scripts cannot read, so only
// the API can tell. App.tsx leads to the sign-in and back, as this changes.

const session = queryOptions({
  queryKey: ["session"],
  queryFn: async ({ client, signal }): Promise<User | null> => {
    const user = await getProfile({ signal, throwOnError: true }).then(
      ({ data }) => data,
      (error: unknown) => {
        if (!isSignedOut(error)) throw error;
        if (hasUnsaved()) {
          whenClosed(() => askAgain(client));
          return userIn(client); // as in query.ts
        }
        if (userIn(client)) farewell.set("ended");
        return null;
      },
    );
    forgetOthers(client, user);
    return user;
  },
});

/** The user as data: null if nobody is signed in, and undefined while that is not known. */
export const useSession = () => useQuery(session);

/** Why nobody is signed in any more, for the sign-in to say, if it is not what they asked for. */
type Farewell = "ended" | "deleted" | null;
/** Read by SignIn, and set by setSession and endSession. */
export const farewell = createStore<Farewell>(null);

/** Asks the API again who is signed in. */
export const askAgain = (queryClient: QueryClient) => void queryClient.invalidateQueries({ queryKey: ["session"] });

/** The user whom this page shows. */
export const userIn = (queryClient: QueryClient) => queryClient.getQueryData<User | null>(["session"]) ?? null;

/** Sets who is signed in, after an answer of the API that says so. */
export function setSession(queryClient: QueryClient, user: User | null, why: Farewell = null) {
  void queryClient.cancelQueries({ queryKey: session.queryKey }); // its answer would be older than this one
  farewell.set(why);
  forgetOthers(queryClient, user);
  queryClient.setQueryData(session.queryKey, user);
}

/**
 * Shows the sign-in after somebody signed out. Whoever is next starts at the first page,
 * not at this one, also if the page has just found out that the session has ended, and is
 * at the sign-in already or on the way there.
 */
export function endSession(queryClient: QueryClient, why: Farewell = null) {
  afterGoingBack(() => {
    history.replaceState(null, "", "/sign-in"); // App.tsx tells the router
    setSession(queryClient, null, why);
  });
}

/** Drops what was loaded for somebody else. */
function forgetOthers(queryClient: QueryClient, user: User | null) {
  if (userIn(queryClient)?.id === user?.id) return;
  queryClient.removeQueries({ predicate: ({ queryKey }) => queryKey[0] !== session.queryKey[0] });
}
