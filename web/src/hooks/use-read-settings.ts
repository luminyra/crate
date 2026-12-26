import { useAction } from "@luminyra/console/lib/use-action";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import type { AppSettings } from "@/lib/api";
import { appSettingsQuery } from "@/lib/queries";

// useReadSettings reads the newest settings of an app as a dialog over them
// opens. The dialog keeps those, whose revision its save gives back.
export function useReadSettings(app: string) {
  const queries = useQueryClient();
  const [base, setBase] = useState<AppSettings | null>(null);
  const read = useAction({ mutationFn: () => queries.fetchQuery({ ...appSettingsQuery(app), staleTime: 0 }), meta: { invalidates: false }, onSuccess: setBase });
  return { base, pending: read.isPending, open: () => read.mutate(), close: () => setBase(null) };
}
