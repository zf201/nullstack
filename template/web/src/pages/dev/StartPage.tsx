import { PageHead } from "../../layouts/PageHead";
import { appName } from "../../lib/app";
import { Details } from "../../ui/Details";

const Code = ({ children }: { children: string }) => <code class="font-mono text-xs wrap-anywhere">{children}</code>;

/** What "/" shows during development, until the app has a page of its own there. The build leaves it out. */
export function StartPage() {
  return (
    <div class="grid max-w-180 gap-5">
      <PageHead title={`${appName} is running`} note="Only you see this page. In production, this address leads to the first page of the app." />
      <Details
        items={[
          {
            label: "This page",
            value: (
              <>
                Replace <Code>web/src/pages/dev/StartPage.tsx</Code> with a page of yours, in <Code>web/src/App.tsx</Code>.
              </>
            ),
          },
          {
            label: "Components",
            value: (
              <a href="/dev/ui" class="underline decoration-line-strong underline-offset-2 hover:decoration-current">
                See everything that pages are made of
              </a>
            ),
          },
          {
            label: "New feature",
            value: (
              <>
                <Code>null make module</Code> writes a whole one, from the table to the page. <Code>AGENTS.md</Code> has the steps to change it.
              </>
            ),
          },
        ]}
      />
    </div>
  );
}
