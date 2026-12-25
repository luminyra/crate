import { EntityIcon } from "@luminyra/console/entity-icon";
import { Eye, History, Trash2 } from "lucide-react";

const icons = { "file.open": Eye, "file.delete": Trash2 };
export const actions = Object.keys(icons) as (keyof typeof icons)[];

// actionKey is where the locales name an action.
export const actionKey = (action: string) => `audit.actions.${action === "file.open" ? "open" : action === "file.delete" ? "delete" : "other"}` as const;

export function ActionTile({ action }: { action: string }) {
  const Icon = icons[action as "file.open"] ?? History;
  return <EntityIcon kind="event" mark={<Icon />} className={action === "file.delete" ? "bg-destructive/10 text-destructive" : undefined} />;
}
