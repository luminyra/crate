type Filter = Record<string, string | number | undefined>;

// qk names every query the console caches; each key starts with its own
// first segment and holds one shape of data.
export const qk = {
  config: () => ["config"] as const,
  wardCallback: () => ["ward-callback"] as const,
  me: (session: string) => ["me", session] as const,
  apps: () => ["apps"] as const,
  appSettings: (app: string) => ["app-settings", app] as const,
  appKeys: (app: string) => ["app-keys", app] as const,
  webhook: (app: string) => ["webhook", app] as const,
  overview: (app: string) => ["overview", app] as const,
  files: (app: string, filter: Filter) => ["files", app, filter] as const,
  latestFiles: (app: string, uploader: string) => ["latest-files", app, uploader] as const,
  file: (app: string, key: string) => ["file", app, key] as const,
  uploader: (app: string, id: string) => ["uploader", app, id] as const,
  audit: (filter: Filter) => ["audit", filter] as const,
  fileAudit: (app: string, key: string) => ["file-audit", app, key] as const,
};
