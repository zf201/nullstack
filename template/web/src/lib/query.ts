import { MutationCache, QueryCache, QueryClient } from "@tanstack/preact-query";
import { client } from "../api/client.gen";
import { hasUnsaved, whenClosed } from "./leave";
import { isOtherUser, isProblem, isSignedOut, isTimeout } from "./problem";
import { askAgain, setSession, userIn } from "./session";

// Every answer has to be JSON, except for calls that ask for something else with
// parseAs. Otherwise a page of HTML, such as the sign-in page of a hotel network,
// would pass for data, and so would nothing at all: the client makes {} of it.
client.setConfig({ parseAs: "json" });
client.interceptors.response.use(async (response, _request, options) => {
  if (!response.ok || response.status === 204 || options.parseAs !== "json") return response;
  const isJSON = /[/+]json\b/i.test(response.headers.get("Content-Type") ?? "");
  if (!isJSON || (await response.clone().text()) === "") throw new Error("the answer is not JSON");
  return response;
});

const requestTimeout = 30_000; // milliseconds, after which a form can be used again

// Gives up when the server does not answer. A call that takes longer says so itself:
// makeReportMutation({ meta: { timeout: 120_000 } }). An upload may take as long as it needs.
client.interceptors.request.use((request, options) => {
  const { timeout } = (options as { meta?: { timeout?: number } }).meta ?? {}; // the types of the client leave it out
  const type = request.headers.get("Content-Type");
  const isUpload = type !== null && !type.includes("json");
  if (isUpload && timeout === undefined) return request;
  return new Request(request, { signal: AbortSignal.any([request.signal, AbortSignal.timeout(timeout ?? requestTimeout)]) });
});

let queryClient: QueryClient | undefined;

// Says whom this page shows. If somebody else has signed in in another window, the API
// then refuses the change, which would be made in their name.
client.interceptors.request.use((request) => {
  const user = queryClient && userIn(queryClient);
  if (user && request.method !== "GET") request.headers.set("X-User-Id", user.id);
  return request;
});

/**
 * Makes the client of the whole app. A page that asks for data gets it from here first,
 * and it is loaded again whenever a component shows it anew.
 */
export function createQueryClient(): QueryClient {
  // The session may end at any time, also in another tab. Every request notices it here.
  // But a form with something unsaved stays, and says what to do.
  const onError = (error: unknown) => {
    if (!isSignedOut(error) && !isOtherUser(error)) return;
    if (hasUnsaved()) whenClosed(() => askAgain(created));
    else if (isSignedOut(error)) setSession(created, null, "ended");
    else askAgain(created);
  };
  const created = new QueryClient({
    queryCache: new QueryCache({ onError }),
    mutationCache: new MutationCache({ onError }),
    defaultOptions: {
      queries: {
        // What the API refused, it refuses again. Other failures may pass.
        retry: (failures, error) => failures < 2 && !isProblem(error) && !isTimeout(error),
        // Fail while offline. The default is to wait in silence.
        networkMode: "always",
      },
      mutations: { networkMode: "always" },
    },
  });
  queryClient = created;
  return created;
}
