import { useState } from "react";

// useTyped holds what is typed in a form over settings that crate keeps. While
// nothing is, the form follows the newest settings, also those that somebody
// else saved. From the first change on it stays with what it began from, base,
// whose revision a save gives back: crate refuses it when they are no longer the
// newest, and what was typed is still there.
export function useTyped<T, D extends object>(newest: T, draftOf: (from: T) => D) {
  const [typed, setTyped] = useState<{ base: T; draft: D } | null>(null);
  return {
    base: typed ? typed.base : newest,
    draft: typed ? typed.draft : draftOf(newest),
    set: (change: Partial<D>) => setTyped((now) => ({ base: now ? now.base : newest, draft: { ...(now ? now.draft : draftOf(newest)), ...change } })),
    clear: () => setTyped(null),
  };
}
