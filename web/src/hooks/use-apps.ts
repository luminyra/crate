import { useHost } from "@luminyra/console/embed";
import { useAppProfiles } from "@luminyra/console/lib/apps";
import { useSearch } from "@tanstack/react-router";
import { useCallback, useEffect, useMemo } from "react";

import { useSession } from "@/context/session";

// useApps names an app of crate's, and draws it with AppMark: as ward does, or
// while ward does not know it or is out of reach, as crate's configuration
// calls it, which is its ID at worst.
export function useApps() {
  const { config, me } = useSession();
  const ids = useMemo(() => me.apps.map((a) => a.appId), [me.apps]);
  const profiles = useAppProfiles(config.issuer, ids);
  return useCallback((id: string) => ({ id, name: profiles.get(id)?.name || me.apps.find((a) => a.appId === id)?.name || id, icon: profiles.get(id)?.icon_url }), [profiles, me.apps]);
}

const storageKey = "crate.app";

// rememberApp keeps the app that was looked at last, in this browser.
const rememberApp = (id: string) => localStorage.setItem(storageKey, id);

export function useRememberApp(id: string | undefined) {
  useEffect(() => {
    if (id) rememberApp(id);
  }, [id]);
}

// useOneApp is the app of a page that is always of one, such as the files: the
// one in the address, the only one, or the one looked at last. It is undefined
// where the host is at every app: a guess would seem to be its pick.
export function useOneApp(): string | undefined {
  const { app } = useSearch({ strict: false });
  const { me } = useSession();
  const hosted = !!useHost();
  const ids = me.apps.map((a) => a.appId);
  if (app || ids.length < 2) return app ?? ids[0];
  if (hosted) return undefined;
  const last = localStorage.getItem(storageKey);
  return ids.find((id) => id === last) ?? ids[0];
}
