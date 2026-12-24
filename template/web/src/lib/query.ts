import { QueryClient } from "@tanstack/preact-query";
import { client } from "../api/client.gen";
import { isProblem, isTimeout } from "./problem";

// Every answer has to be JSON, except for calls that ask for something else with
// parseAs. Otherwise a page of HTML, such as the sign-in page of a hotel network,
// would pass for data, and so would nothing at all: the client makes {} of it.
client.setConfig({ parseAs: "json", fetch: fetchInTime });
client.interceptors.response.use(async (response, _request, options) => {
  if (!response.ok || response.status === 204 || options.parseAs !== "json") return response;
  const isJSON = /[/+]json\b/i.test(response.headers.get("Content-Type") ?? "");
  if (!isJSON || (await response.clone().text()) === "") throw new Error("the answer is not JSON");
  return response;
});

const requestTimeout = 30_000; // milliseconds, after which a form can be used again

/** Gives up when the server does not answer. An upload may take as long as it needs. */
function fetchInTime(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  const request = new Request(input, init);
  if (request.headers.get("Content-Type")?.startsWith("multipart/")) return fetch(request);
  return fetch(new Request(request, { signal: AbortSignal.any([request.signal, AbortSignal.timeout(requestTimeout)]) }));
}

export function createQueryClient(): QueryClient {
  return new QueryClient({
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
}
