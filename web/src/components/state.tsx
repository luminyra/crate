import { StatusPill, type Tone } from "@luminyra/console/cells";
import { useTranslation } from "react-i18next";

import type { FileState } from "@/lib/api";

export const states = { pending: "FILE_STATE_PENDING", ready: "FILE_STATE_READY", deleted: "FILE_STATE_DELETED" } as const satisfies Record<string, FileState>;
export type StateName = keyof typeof states;
export const stateNames = Object.keys(states) as StateName[];

const tones: Record<StateName, Tone> = { pending: "warn", ready: "ok", deleted: "off" };

// State is the pill of a file's state.
export function State({ state }: { state: FileState }) {
  const { t } = useTranslation();
  const name = stateNames.find((n) => states[n] === state);
  return <StatusPill tone={name ? tones[name] : "off"}>{name ? t(`states.${name}`) : state}</StatusPill>;
}
