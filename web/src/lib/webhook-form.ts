import type { WebhookSettings } from "./api.ts";

// How a webhook is filled in, as purpose-form.ts for a purpose. Its secrets are
// written and never read: of those that are saved there are only hints, and they
// stay unless they are replaced or removed.

export const eventTypes = ["file.completed", "file.deleted"] as const;
export const secretNames = ["url", "secret", "previous_secret"] as const;
export type SecretName = (typeof secretNames)[number];

export interface Draft {
  events: string[];
  // secrets are the new ones, and kept the names of those that stay.
  secrets: Partial<Record<SecretName, string>>;
  kept: string[];
}

// eventsOf reads the types that a webhook takes: all without any, and a prefix
// such as file.* stands for all that it begins.
function eventsOf(w?: WebhookSettings): string[] {
  const given = (w?.settings?.events ?? "").split(",").map((x) => x.trim()).filter(Boolean);
  if (!given.length) return [...eventTypes];
  return eventTypes.filter((t) => given.some((g) => g === t || (g.endsWith("*") && t.startsWith(g.slice(0, -1)))));
}

export const draftOf = (w?: WebhookSettings): Draft => ({ events: eventsOf(w), secrets: {}, kept: Object.keys(w?.secretHints ?? {}) });

export type Mistake = "required" | "url" | "secret" | "pick";

const secretPrefix = "whsec_";

// isSecret says whether text is what crate signs with: 16 bytes or more in
// Base64, as Standard Webhooks writes them.
export function isSecret(text: string): boolean {
  const code = text.startsWith(secretPrefix) ? text.slice(secretPrefix.length) : text;
  if (!/^[A-Za-z0-9+/]+={0,2}$/.test(code) || code.length % 4) return false;
  return atob(code).length >= 16;
}

function isURL(text: string): boolean {
  return /^https?:\/\/[^\s/]+/i.test(text) && URL.canParse(text);
}

export function mistakes(d: Draft): Record<string, Mistake> {
  const out: Record<string, Mistake> = {};
  const typed = (name: SecretName) => (d.secrets[name] ?? "").trim();
  const there = (name: SecretName) => !!typed(name) || d.kept.includes(name);
  if (!there("url")) out.url = "required";
  else if (typed("url") && !isURL(typed("url"))) out.url = "url";
  if (!there("secret")) out.secret = "required";
  for (const name of ["secret", "previous_secret"] as const) if (typed(name) && !isSecret(typed(name))) out[name] = "secret";
  if (!d.events.length) out.events = "pick";
  return out;
}

// saveOf is what crate takes. Events that are not touched stay as they are
// written, and every type means those that crate may add too.
export function saveOf(d: Draft, was?: WebhookSettings): { settings: Record<string, string>; secrets: Record<string, string>; keepSecrets: string[] } {
  const { events: written, ...settings } = was?.settings ?? {};
  const events = String(eventsOf(was)) === String(d.events) ? written : d.events.length === eventTypes.length ? undefined : d.events.join(", ");
  const secrets = Object.fromEntries(Object.entries(d.secrets).map(([k, v]) => [k, v.trim()]).filter(([, v]) => v));
  return { settings: { ...settings, ...(events ? { events } : {}) }, secrets, keepSecrets: d.kept.filter((k) => !(k in secrets)) };
}

export function changed(d: Draft, was?: WebhookSettings): boolean {
  const before = draftOf(was);
  return Object.values(d.secrets).some((v) => v.trim()) || String(d.events) !== String(before.events) || d.kept.length !== before.kept.length;
}

// signingSecret makes a secret that signs webhooks.
export const signingSecret = () => secretPrefix + btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(32))));
