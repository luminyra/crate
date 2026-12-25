import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { Bot, Server, User } from "lucide-react";
import { useTranslation } from "react-i18next";

import type { UploaderKind } from "@/lib/api";
import { short } from "@/lib/key";

const icons = { UPLOADER_KIND_USER: User, UPLOADER_KIND_MACHINE: Bot, UPLOADER_KIND_BACKEND: Server };

// UploaderName is who a file belongs to, a user, a machine or the app's own
// backend, and leads to all of their files. crate knows them by their ID.
export function UploaderName({ app, id, kind = "UPLOADER_KIND_USER", whole }: { app: string; id: string; kind?: UploaderKind; whole?: boolean }) {
  const { t } = useTranslation();
  const Icon = icons[kind] ?? User;
  const backend = kind === "UPLOADER_KIND_BACKEND";
  return (
    <Link to="/files" search={{ app, uploader: id }} title={backend ? undefined : id} className="inline-flex max-w-full min-w-0 items-center gap-1.5 rounded-sm outline-ring hover:text-brand-ink focus-visible:outline-2">
      <Icon className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
      <span className="sr-only">{t(`uploaders.${backend ? "backend" : kind === "UPLOADER_KIND_MACHINE" ? "machine" : "user"}`)} </span>
      {!backend && <span className={cn("min-w-0 font-mono text-[13px]", whole ? "[overflow-wrap:anywhere]" : "truncate")}>{whole ? id : short(id)}</span>}
      {backend && <span aria-hidden="true">{t("uploaders.backend")}</span>}
    </Link>
  );
}
