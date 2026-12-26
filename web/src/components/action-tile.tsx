import { EntityIcon } from "@luminyra/console/entity-icon";
import { AppWindow, Eye, History, KeyRound, Trash2, Webhook } from "lucide-react";

import type { Action } from "@/lib/audit";

const icons: Record<Action, typeof Eye> = {
  "file.open": Eye,
  "file.delete": Trash2,
  "app.create": AppWindow,
  "app.update": AppWindow,
  "app.ward_key": KeyRound,
  "app.delete": Trash2,
  "key.create": KeyRound,
  "key.revoke": KeyRound,
  "webhook.save": Webhook,
  "webhook.delete": Trash2,
};

export function ActionTile({ action }: { action: string }) {
  const Icon = icons[action as Action] ?? History;
  return <EntityIcon kind="event" mark={<Icon />} className={/\.(delete|revoke)$/.test(action) ? "bg-destructive/10 text-destructive" : undefined} />;
}
