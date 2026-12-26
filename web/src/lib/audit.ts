import type { AuditEvent } from "./api.ts";

// What operators do, as crate's audit log calls it.
export const actions = ["file.open", "file.delete", "app.create", "app.update", "app.ward_key", "app.delete", "key.create", "key.revoke", "webhook.save", "webhook.delete"] as const;
export type Action = (typeof actions)[number];

const keys = { "file.open": "open", "file.delete": "delete", "app.create": "appCreate", "app.update": "appUpdate", "app.ward_key": "wardKey", "app.delete": "appDelete", "key.create": "keyCreate", "key.revoke": "keyRevoke", "webhook.save": "webhookSave", "webhook.delete": "webhookDelete" } as const satisfies Record<Action, string>;

// actionKey is where the locales name an action.
export const actionKey = (action: string) => `audit.actions.${Object.hasOwn(keys, action) ? keys[action as Action] : "other"}` as const;

const settings = { limits: "limits", enabled: "enabled", purposes: "order", url: "url", secret: "secret", previous_secret: "previousSecret", events: "events" } as const;

// Part is something that a change of settings was about: a purpose by its name,
// or where the locales name it.
export type Part = { purpose: string } | { key: (typeof settings)[keyof typeof settings] };

// partsOf reads what a change was about. The log has names and no values.
export function partsOf(e: Pick<AuditEvent, "attributes">): Part[] {
  return (e.attributes?.fields ?? "").split(",").map((x) => x.trim()).flatMap((x): Part[] => {
    if (x.startsWith("purposes.")) return [{ purpose: x.slice("purposes.".length) }];
    return Object.hasOwn(settings, x) ? [{ key: settings[x as keyof typeof settings] }] : [];
  });
}
