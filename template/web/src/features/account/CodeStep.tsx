import { useMutation, useQueryClient } from "@tanstack/preact-query";
import { useEffect, useState } from "preact/hooks";
import { enterCodeMutation } from "../../api/@tanstack/preact-query.gen";
import { AuthPage } from "../../layouts/AuthPage";
import { useForm } from "../../lib/form";
import { messageFor } from "../../lib/problem";
import { setSession } from "../../lib/session";
import { texts } from "../../lib/texts";
import { Button } from "../../ui/Button";
import { CodeInput } from "../../ui/CodeInput";
import { Field } from "../../ui/Field";
import { Notice } from "../../ui/Notice";

const pause = 30; // seconds until a code can be sent again

type CodeStepProps = {
  email: string;
  note: string | undefined;
  sentAt: number;
  onSendAgain: () => Promise<void>;
  onOtherAddress: () => void;
  onSignedIn: () => void;
};

/** The second step: the code from the mail. */
export function CodeStep({ email, note, sentAt, onSendAgain, onOtherAddress, onSignedIn }: CodeStepProps) {
  const sendAgain = useMutation({ mutationFn: onSendAgain });
  const seconds = useSecondsUntil(sentAt + pause * 1000);

  return (
    <AuthPage title={texts.signIn.codeTitle}>
      {/* A new code gets a new form, without the last code and its error. */}
      <CodeForm key={sentAt} hint={[texts.signIn.sentTo(email), note].filter(Boolean).join(" ")} onSignedIn={onSignedIn} />
      <div class="grid justify-items-start gap-2">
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

function CodeForm({ hint, onSignedIn }: { hint: string; onSignedIn: () => void }) {
  const queryClient = useQueryClient();
  const enterCode = useMutation(enterCodeMutation());
  const form = useForm({
    initial: { code: "" },
    save: ({ code }) => enterCode.mutateAsync({ body: { code } }),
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
