import { useLocation } from "preact-iso";
import { useCallback } from "preact/hooks";
import { CustomerForm } from "../features/customers/CustomerForm";
import { CustomerList } from "../features/customers/CustomerList";
import { useTitle } from "../lib/title";

export function CustomersPage() {
  useTitle("Customers");
  const { path, query, route } = useLocation();
  const search = useCallback(
    // Replaces the address, so that Back does not go through every search.
    (text: string) => route(text ? `${path}?${new URLSearchParams({ search: text })}` : path, true),
    [path, route],
  );

  return (
    <main class="mx-auto max-w-3xl space-y-6 p-4 sm:p-8">
      <h1 class="text-2xl font-semibold">Customers</h1>
      <CustomerForm />
      <CustomerList search={query.search ?? ""} onSearch={search} />
    </main>
  );
}
