import { texts } from "../../lib/texts";
import { Button } from "../../ui/Button";
import { useSignOut } from "./useSignOut";

/** Signs out here, or in every browser: for whoever has lost a phone. */
export function SignOut() {
  const here = useSignOut();
  const everywhere = useSignOut({ everywhere: true });
  return (
    <section class="grid gap-3 border-t border-line pt-6">
      <h2 class="font-semibold">{texts.account.signOut}</h2>
      <p class="text-ink-2">{texts.account.signOutText}</p>
      <div class="flex flex-wrap gap-2">
        <Button icon="log-out" busy={here.isBusy} onClick={here.signOut}>
          {texts.account.signOut}
        </Button>
        <Button busy={everywhere.isBusy} onClick={everywhere.signOut}>
          {texts.account.everywhere}
        </Button>
      </div>
    </section>
  );
}
