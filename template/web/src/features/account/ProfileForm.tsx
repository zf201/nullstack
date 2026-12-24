import { useMutation, useQueryClient } from "@tanstack/preact-query";
import type { User } from "../../api";
import { updateProfileMutation } from "../../api/@tanstack/preact-query.gen";
import { useForm } from "../../lib/form";
import { setSession } from "../../lib/session";
import { texts } from "../../lib/texts";
import { Button } from "../../ui/Button";
import { Field } from "../../ui/Field";
import { Input } from "../../ui/Input";
import { Notice } from "../../ui/Notice";
import { toast } from "../../ui/Toast";

export function ProfileForm({ user }: { user: User }) {
  const queryClient = useQueryClient();
  const update = useMutation(updateProfileMutation());
  const form = useForm({
    initial: { name: user.name },
    save: (body) => update.mutateAsync({ body }),
    onSaved: (saved) => {
      setSession(queryClient, saved);
      toast(texts.account.saved);
    },
  });
  return (
    <form {...form.props} class="grid gap-4">
      {form.notice && <Notice tone={form.notice.tone}>{form.notice.text}</Notice>}
      <Field label={texts.account.name} error={form.errors.name}>
        <Input {...form.field("name")} autocomplete="name" maxLength={100} />
      </Field>
      <Field label={texts.account.email} hint={texts.account.emailHint}>
        <Input value={user.email} onValue={() => {}} disabled />
      </Field>
      <Button type="submit" variant="primary" busy={form.isBusy} class="justify-self-start">
        {texts.account.save}
      </Button>
    </form>
  );
}
