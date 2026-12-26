import { useQuery } from "@tanstack/react-query";
import { createContext, type ReactNode, useContext } from "react";

import type { ConsoleConfig, Me } from "@/lib/api";
import { servedQuery } from "@/lib/queries";

// Session is the operator who signed in, at which ward and to which crate.
export interface Session {
  config: ConsoleConfig;
  me: Me;
  signOut: () => void;
}

const SessionContext = createContext<Session | null>(null);

// SessionProvider hands the session on. The apps that came with it are read
// again as anything is changed, here or by somebody else; readAt is when they
// were read.
export function SessionProvider({ session: { config, me, signOut }, readAt, children }: { session: Session; readAt: number; children: ReactNode }) {
  const { apps, buckets, variantsAvailable } = me;
  const { data } = useQuery({ ...servedQuery, initialData: { apps, buckets, variantsAvailable }, initialDataUpdatedAt: readAt });
  return <SessionContext value={{ config, me: { ...me, ...data }, signOut }}>{children}</SessionContext>;
}

export function useSession(): Session {
  const session = useContext(SessionContext);
  if (!session) throw new Error("useSession must be used within a signed-in console");
  return session;
}

// useMayChange says whether the operator may open and delete files, and
// useMaySet whether they may change the settings of apps. The console leaves out
// what they may not do; crate checks every call by itself.
export const useMayChange = () => useSession().me.admin;
export const useMaySet = () => useSession().me.settings;
