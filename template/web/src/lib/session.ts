import { type QueryClient, queryOptions, useQuery } from "@tanstack/preact-query";
import type { User } from "../api";
import { getProfile } from "../api";
import { afterGoingBack } from "./back";
import { isSignedOut } from "./problem";

// Who is signed in. The browser keeps it in a cookie that scripts cannot read, so only
// the API can tell. App.tsx leads to the sign-in and back, as this changes.

const session = queryOptions({
  queryKey: ["session"],
  queryFn: async ({ client, signal }): Promise<User | null> => {
    const user = await getProfile({ signal, throwOnError: true }).then(
      ({ data }) => data,
      (error: unknown) => {
        if (isSignedOut(error)) return null;
        throw error;
      },
    );
    forgetOthers(client, user);
    return user;
  },
});

/** The user as data: null if nobody is signed in, and undefined while that is not known. */
export const useSession = () => useQuery(session);

/** Sets who is signed in, after an answer of the API that says so. */
export function setSession(queryClient: QueryClient, user: User | null) {
  forgetOthers(queryClient, user);
  queryClient.setQueryData(session.queryKey, user);
}

/** Shows the sign-in after somebody signed out. Whoever is next starts at the first page, not at this one. */
export function endSession(queryClient: QueryClient) {
  afterGoingBack(() => {
    history.replaceState(null, "", "/");
    setSession(queryClient, null);
  });
}

/** Drops what was loaded for somebody else. */
function forgetOthers(queryClient: QueryClient, user: User | null) {
  if (queryClient.getQueryData(session.queryKey)?.id === user?.id) return;
  queryClient.removeQueries({ predicate: ({ queryKey }) => queryKey[0] !== session.queryKey[0] });
}
