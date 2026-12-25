import { QueryClientProvider } from "@tanstack/preact-query";
import { render } from "@testing-library/preact";
import type { ComponentChildren } from "preact";
import { createQueryClient } from "../lib/query";

/** Renders with the app's own query settings, but without waits between retries. */
export function renderWithQueries(children: ComponentChildren) {
  const queryClient = createQueryClient();
  const { queries, ...others } = queryClient.getDefaultOptions();
  queryClient.setDefaultOptions({ ...others, queries: { ...queries, retryDelay: 0 } });
  const view = render(<>{children}</>, {
    wrapper: ({ children }: { children?: ComponentChildren }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>,
  });
  return { ...view, queryClient };
}
