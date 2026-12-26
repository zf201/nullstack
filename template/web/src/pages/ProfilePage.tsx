import { DeleteAccount } from "../features/account/DeleteAccount";
import { ProfileForm } from "../features/account/ProfileForm";
import { SignOut } from "../features/account/SignOut";
import { PageHead } from "../layouts/PageHead";
import { useSession } from "../lib/session";
import { texts } from "../lib/texts";

/** The own account, to which the menu with the name leads. Settings of a user belong here. */
export function ProfilePage() {
  const { data: user } = useSession();
  if (!user) return null;
  return (
    <div class="grid max-w-120 gap-8">
      <PageHead title={texts.account.title} />
      <ProfileForm user={user} />
      <SignOut />
      <DeleteAccount />
    </div>
  );
}
