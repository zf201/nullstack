import { useMutation, useQueryClient } from "@tanstack/preact-query";
import { deleteAccountMutation } from "../../api/@tanstack/preact-query.gen";
import { PageSection } from "../../layouts/PageSection";
import { isSignedOut, messageFor } from "../../lib/problem";
import { endSession, setSession } from "../../lib/session";
import { texts } from "../../lib/texts";
import { Button } from "../../ui/Button";
import { confirm } from "../../ui/Confirm";
import { toast } from "../../ui/Toast";

/**
 * The end of the profile page: deletes the account of whoever is signed in, after a
 * question, and leads to the sign-in. What the texts promise is what the foreign keys
 * of the tables do: change both together.
 */
export function DeleteAccount() {
  const queryClient = useQueryClient();
  const { mutate, isPending } = useMutation({
    ...deleteAccountMutation(),
    onSuccess: () => endSession(queryClient, "deleted"),
    onError: (error) => {
      if (isSignedOut(error)) setSession(queryClient, null, "ended");
      else toast(`${texts.account.notDeleted} ${messageFor(error)}`, { tone: "error" });
    },
  });
  const ask = async () => {
    const { deleteQuestion: title, deleteWarning: text, delete: confirmLabel } = texts.account;
    if (await confirm({ title, text, confirmLabel, danger: true })) mutate({});
  };
  return (
    <PageSection aside title={texts.account.delete} text={texts.account.deleteText}>
      <Button icon="trash-2" busy={isPending} onClick={() => void ask()}>
        {`${texts.account.delete}…`}
      </Button>
    </PageSection>
  );
}
