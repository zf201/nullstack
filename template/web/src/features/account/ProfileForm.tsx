import { useMutation, useQueryClient } from "@tanstack/preact-query";
import { useState } from "preact/hooks";
import type { User } from "../../api";
import { updateProfileMutation } from "../../api/@tanstack/preact-query.gen";
import { PageSection } from "../../layouts/PageSection";
import { useForm } from "../../lib/form";
import { useAskToLeave } from "../../lib/leave";
import { setSession } from "../../lib/session";
import { texts } from "../../lib/texts";
import { Button } from "../../ui/Button";
import { confirmDiscard } from "../../ui/Confirm";
import { Field } from "../../ui/Field";
import { Input } from "../../ui/Input";
import { Notice } from "../../ui/Notice";
import { toast } from "../../ui/Toast";

/** Changes the own name. It is the example of a form on a page. Forms in a dialog use FormDialog. */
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
  useAskToLeave({ isUnsaved: () => form.isChanged, ask: confirmDiscard });

  // Another tab may have changed the name. Saving here must not bring the old one back.
  const [shown, setShown] = useState(user.name);
  if (shown !== user.name) {
    setShown(user.name);
    if (!form.isChanged) form.restart({ name: user.name });
  }

  return (
    <PageSection aside title={texts.account.details} text={texts.account.detailsText}>
      <form {...form.props} class="grid max-w-120 gap-4">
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
    </PageSection>
  );
}
