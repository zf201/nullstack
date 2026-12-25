import { useMutation, useQueryClient } from "@tanstack/preact-query";
import { signOutEverywhereMutation, signOutMutation } from "../../api/@tanstack/preact-query.gen";
import { isSignedOut, messageFor } from "../../lib/problem";
import { endSession } from "../../lib/session";
import { texts } from "../../lib/texts";
import { toast } from "../../ui/Toast";

/** Signs out in this browser, or in every one, and shows the sign-in. */
export function useSignOut({ everywhere = false } = {}): { signOut: () => void; isBusy: boolean } {
  const queryClient = useQueryClient();
  const { mutate, isPending: isBusy } = useMutation({
    ...(everywhere ? signOutEverywhereMutation() : signOutMutation()),
    onSuccess: () => endSession(queryClient),
    onError: (error) => {
      if (isSignedOut(error))
        endSession(queryClient); // in another tab, or too long ago
      else toast(`${texts.account.notSignedOut} ${messageFor(error)}`, { tone: "error" });
    },
  });
  return { signOut: () => !isBusy && mutate({}), isBusy };
}
