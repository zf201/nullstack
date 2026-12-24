import { QueryClient } from "@tanstack/preact-query";
import { client } from "../api/client.gen";
import { isProblem } from "./problem";

// Every answer has to be JSON. Otherwise a page of HTML, such as the sign-in page
// of a hotel network, would pass for data.
client.setConfig({ parseAs: "json" });

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        // What the API refused, it refuses again. Other failures may pass.
        retry: (failures, error) => failures < 2 && !isProblem(error),
        // Fail while offline. The default is to wait in silence.
        networkMode: "always",
      },
      mutations: { networkMode: "always" },
    },
  });
}
