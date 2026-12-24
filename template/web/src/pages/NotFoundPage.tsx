import { PageHead } from "../layouts/PageHead";
import { texts } from "../lib/texts";
import { Button } from "../ui/Button";
import { EmptyState } from "../ui/EmptyState";

export function NotFoundPage() {
  return (
    <div class="grid gap-4">
      <PageHead title={texts.notFound.title} />
      <EmptyState icon="search" title={texts.notFound.text} action={<Button href="/">{texts.notFound.home}</Button>} />
    </div>
  );
}
