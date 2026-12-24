import { useTitle } from "../lib/title";

export function NotFoundPage() {
  useTitle("Page not found");
  return (
    <main class="mx-auto max-w-3xl space-y-4 p-4 sm:p-8">
      <h1 class="text-2xl font-semibold">Page not found</h1>
      <a href="/customers" class="text-blue-700 underline">
        Go to customers
      </a>
    </main>
  );
}
