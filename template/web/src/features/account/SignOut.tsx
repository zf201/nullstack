import { texts } from "../../lib/texts";
import { Button } from "../../ui/Button";
import { useSignOut } from "./useSignOut";

export function SignOut() {
  const signOut = useSignOut();
  const signOutEverywhere = useSignOut({ everywhere: true });
  return (
    <section class="grid gap-3 border-t border-line pt-6">
      <h2 class="font-semibold">{texts.account.signOut}</h2>
      <p class="text-ink-2">{texts.account.signOutText}</p>
      <div class="flex flex-wrap gap-2">
        <Button icon="log-out" onClick={signOut}>
          {texts.account.signOut}
        </Button>
        <Button onClick={signOutEverywhere}>{texts.account.everywhere}</Button>
      </div>
    </section>
  );
}
