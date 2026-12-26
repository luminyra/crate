import { UserMenu } from "@luminyra/console/user-menu";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";

// NavUser is the header's user menu: who is signed in, at which ward and as
// what.
export function NavUser() {
  const { t } = useTranslation();
  const { me, config, signOut } = useSession();
  const role = t(`roles.${me.admin ? (me.settings ? "both" : "admin") : me.settings ? "settings" : "viewer"}`);
  return <UserMenu who={{ name: me.name || me.id, line: role, details: [role, new URL(config.issuer).host] }} onSignOut={signOut} />;
}
