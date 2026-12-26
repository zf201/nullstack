import { useMutation } from "@tanstack/preact-query";
import { useLayoutEffect, useState } from "preact/hooks";
import { signInMutation, signUpMutation } from "../../api/@tanstack/preact-query.gen";
import { AuthPage } from "../../layouts/AuthPage";
import { useForm } from "../../lib/form";
import { farewell } from "../../lib/session";
import { rememberedInTab, rememberInTab } from "../../lib/storage";
import { texts } from "../../lib/texts";
import { Button } from "../../ui/Button";
import { Field } from "../../ui/Field";
import { Input } from "../../ui/Input";
import { Notice } from "../../ui/Notice";
import { CodeStep } from "./CodeStep";

type Person = { name: string; email: string };

/** What the second step needs, also after the page was loaded again. */
type Sent = Person & { isNew: boolean; at: number };

const storedAs = "sign-in";
const longest = 30 * 60_000; // milliseconds, after which nobody waits for a code any more

function lastSent(isNew: boolean): Sent | null {
  try {
    const sent = JSON.parse(rememberedInTab(storedAs) ?? "null") as Partial<Sent> | null;
    if (sent?.isNew !== isNew || typeof sent.email !== "string" || typeof sent.at !== "number" || Date.now() - sent.at > longest) return null;
    return { name: String(sent.name ?? ""), email: sent.email, isNew, at: sent.at };
  } catch {
    return null; // somebody else's
  }
}

/** Both steps of signing in, or of signing up if isNew: asking for a code, and typing it. */
export function SignIn({ isNew = false }: { isNew?: boolean }) {
  const signIn = useMutation(signInMutation());
  const signUp = useMutation(signUpMutation());
  const [sent, setSent] = useState(() => lastSent(isNew));
  const [person, setPerson] = useState<Person>({ name: sent?.name ?? "", email: sent?.email ?? "" });

  const remember = (next: Sent | null) => {
    rememberInTab(storedAs, next && JSON.stringify(next));
    setSent(next);
  };
  // Used by the button "Send again" too. The API answers the same whether the address
  // has an account or not, so the page cannot tell, and must not guess.
  const send = async ({ name, email }: Person) => {
    if (isNew) await signUp.mutateAsync({ body: { name, email } });
    else await signIn.mutateAsync({ body: { email } });
    setPerson({ name, email });
    remember({ name, email, isNew, at: Date.now() });
  };

  if (sent) {
    return (
      <CodeStep
        email={sent.email}
        note={isNew ? undefined : texts.signIn.noAccount}
        sentAt={sent.at}
        onSendAgain={() => send(sent)}
        onOtherAddress={() => remember(null)}
        onSignedIn={() => rememberInTab(storedAs, null)}
      />
    );
  }
  return <AskForCode isNew={isNew} initial={person} send={send} />;
}

/** The first step. Why somebody has to sign in again is said above the form, if there is a reason. */
function AskForCode({ isNew, initial, send }: { isNew: boolean; initial: Person; send: (person: Person) => Promise<void> }) {
  const form = useForm({ initial, save: send, onSaved: () => {} });
  const element = form.props.ref;
  useLayoutEffect(() => element.current?.querySelector("input")?.focus(), [element]);
  const why = farewell.use();
  const other = isNew
    ? { text: texts.signIn.isNotNew, page: "/sign-in", label: texts.signIn.title }
    : { text: texts.signIn.isNew, page: "/sign-up", label: texts.signIn.titleNew };
  return (
    <AuthPage
      title={isNew ? texts.signIn.titleNew : texts.signIn.title}
      text={texts.signIn.noPassword}
      footer={
        <>
          {other.text}{" "}
          <a href={other.page + location.search} class="font-medium text-accent underline underline-offset-2">
            {other.label}
          </a>
        </>
      }
    >
      {why && !isNew && <Notice>{texts.signIn[why]}</Notice>}
      <form {...form.props} class="grid gap-4">
        {form.notice && <Notice tone={form.notice.tone}>{form.notice.text}</Notice>}
        {isNew && (
          <Field label={texts.signIn.name} error={form.errors.name}>
            <Input {...form.field("name")} autocomplete="name" maxLength={100} />
          </Field>
        )}
        <Field label={texts.signIn.email} error={form.errors.email}>
          <Input {...form.field("email")} type="email" autocomplete="email" maxLength={254} />
        </Field>
        <Button type="submit" variant="primary" busy={form.isBusy}>
          {texts.signIn.sendCode}
        </Button>
      </form>
      {import.meta.env.DEV && <Notice>Only while developing: null dev prints the mails. dev@example.com has an account.</Notice>}
    </AuthPage>
  );
}
