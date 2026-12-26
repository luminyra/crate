import { useQueryClient } from "@tanstack/react-query";

import { api, appPath, type AppSettings } from "@/lib/api";
import { type Update, updateOf } from "@/lib/purpose-form";
import { qk } from "@/lib/query-keys";

// useSaveApp saves a change of an app's settings as they were read: crate takes
// all of them at once.
export function useSaveApp() {
  const queries = useQueryClient();
  return async (base: AppSettings, change: Partial<Omit<Update, "revision">>) => {
    const id = base.app.appId;
    const next = await api.put<AppSettings>(appPath(id), updateOf(base, change));
    queries.setQueryData(qk.appSettings(id), next);
    return next;
  };
}
