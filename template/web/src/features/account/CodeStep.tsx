import { useMutation, useQueryClient } from "@tanstack/preact-query";
import { useEffect, useRef, useState } from "preact/hooks";
import { enterCodeMutation } from "../../api/@tanstack/preact-query.gen";
import { AuthPage } from "../../layouts/AuthPage";
import { useBack } from "../../lib/back";
import { useForm } from "../../lib/form";
import { isProblem, messageFor } from "../../lib/problem";
import { setSession } from "../../lib/session";
import { texts } from "../../lib/texts";
import { Button } from "../../ui/Button";
import { CodeInput, lettersOf } from "../../ui/CodeInput";
import { Field } from "../../ui/Field";
import { Notice } from "../../ui/Notice";

// The API has limits of its own: SignInMails… in internal/settings/settings.go.
const pause = 30; // seconds until a code can be sent again

type CodeStepProps = {
  email: string;
  note: string | undefined;
  /** When the newest code was sent, in milliseconds. */
  sentAt: number;
  onSendAgain: () => Promise<void>;
  onOtherAddress: () => void;
  onSignedIn: () => void;
};

/** The second step: the code from the mail. */
export function CodeStep({ email, note, sentAt, onSendAgain, onOtherAddress, onSignedIn }: CodeStepProps) {
  const sendAgain = useMutation({ mutationFn: onSendAgain });
  const [usedUp, setUsedUp] = useState(0); // when that code was sent
  const isUsedUp = usedUp === sentAt;
  const toWait = useSecondsUntil(sentAt + pause * 1000);
  const seconds = isUsedUp ? 0 : toWait;
  useBack(onOtherAddress);

  return (
    <AuthPage title={texts.signIn.codeTitle} text={[texts.signIn.sentTo(email), note].filter(Boolean).join(" ")}>
      {/* A new code gets a new form, without the last code and its error. */}
      <CodeForm key={sentAt} hint={isUsedUp ? undefined : texts.signIn.codeHint} onUsedUp={() => setUsedUp(sentAt)} onSignedIn={onSignedIn} />
      <div class="grid justify-items-start gap-2">
        <p class="text-ink-2">{texts.signIn.noMail}</p>
        <div class="flex flex-wrap gap-2">
          <Button disabled={seconds > 0} busy={sendAgain.isPending} onClick={() => sendAgain.mutate()}>
            {seconds > 0 ? texts.signIn.sendAgainIn(seconds) : texts.signIn.sendAgain}
          </Button>
          <Button variant="ghost" onClick={onOtherAddress}>
            {texts.signIn.otherAddress}
          </Button>
        </div>
        {/* Always there, because screen readers announce only what changes in it. */}
        <p role="status" class="text-ink-2">
          {sendAgain.isSuccess && texts.signIn.sentAgain}
        </p>
        {sendAgain.isError && <Notice tone="danger">{messageFor(sendAgain.error)}</Notice>}
      </div>
    </AuthPage>
  );
}

type CodeFormProps = { hint: string | undefined; onUsedUp: () => void; onSignedIn: () => void };

function CodeForm({ hint, onUsedUp, onSignedIn }: CodeFormProps) {
  const queryClient = useQueryClient();
  const enterCode = useMutation(enterCodeMutation());
  const wrong = useRef<{ code: string; error: unknown }>(undefined);
  const form = useForm({
    initial: { code: "" },
    save: async ({ code }) => {
      if (wrong.current?.code === lettersOf(code)) throw wrong.current.error; // sending it again would only use up a try
      try {
        return await enterCode.mutateAsync({ body: { code } });
      } catch (error) {
        if (isProblem(error) && error.status === 422) wrong.current = { code: lettersOf(code), error };
        if (isProblem(error) && error.code === "code_expired") onUsedUp();
        throw error;
      }
    },
    onSaved: (user) => {
      onSignedIn();
      setSession(queryClient, user);
    },
  });

  return (
    <form {...form.props} class="grid gap-4">
      {form.notice && <Notice tone={form.notice.tone}>{form.notice.text}</Notice>}
      <Field label={texts.signIn.code} hint={hint} error={form.errors.code}>
        <CodeInput {...form.field("code")} />
      </Field>
      {/* The focus is in the field already, so screen readers would not read its new error. */}
      <p role="alert" class="sr-only">
        {form.errors.code && `${texts.signIn.code} ${form.errors.code}`}
      </p>
      <Button type="submit" variant="primary" busy={form.isBusy}>
        {texts.signIn.submit}
      </Button>
    </form>
  );
}

/** Counts down to a moment, and draws the component again each second. */
function useSecondsUntil(time: number): number {
  const [now, setNow] = useState(Date.now);
  const seconds = Math.max(0, Math.min(pause, Math.ceil((time - now) / 1000)));
  useEffect(() => {
    setNow(Date.now());
    const timer = setInterval(() => {
      setNow(Date.now());
      if (Date.now() >= time) clearInterval(timer);
    }, 1000);
    return () => clearInterval(timer);
  }, [time]);
  return seconds;
}
