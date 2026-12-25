import type { ComponentChildren } from "preact";
import { appName } from "../lib/app";
import { useTitle } from "../lib/title";

type AuthPageProps = {
  title: string;
  text?: string;
  /** Below everything, such as a link to the page for those who have no account. */
  footer?: ComponentChildren;
  children: ComponentChildren;
};

/**
 * A page for people who are not signed in: one narrow column with the name of the app,
 * and without its navigation.
 *
 * @example
 * <AuthPage title="Sign in" footer={<a href="/sign-up">Create an account</a>}>
 *   <form {...form.props}>…</form>
 * </AuthPage>
 */
export function AuthPage({ title, text, footer, children }: AuthPageProps) {
  useTitle(title);
  return (
    <main class="mx-auto grid min-h-dvh max-w-90 content-start gap-6 px-4 pt-[max(48px,16dvh)] pb-12">
      <div class="grid gap-1.5">
        <span aria-hidden="true" class="mb-3 grid size-9 place-items-center rounded-lg bg-accent text-base font-bold text-on-accent">
          {appName.charAt(0)}
        </span>
        <h1 class="text-xl font-semibold tracking-[-0.015em] wrap-anywhere">{title}</h1>
        {text && <p class="text-ink-2 wrap-anywhere">{text}</p>}
      </div>
      {children}
      {footer && <div class="border-t border-line pt-4 text-ink-2">{footer}</div>}
    </main>
  );
}
