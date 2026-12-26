import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { useWords } from "@/hooks/use-words";
import type { Purpose } from "@/lib/api";

export function Term({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <dt className="text-xs leading-5 text-muted-foreground">{label}</dt>
      <dd className="min-w-0 text-pretty">{children}</dd>
    </div>
  );
}

// Rules is a purpose in words: whom it takes what from, for whom, and how long.
export function Rules({ purpose: p }: { purpose: Purpose }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const words = useWords();
  return (
    <dl className="grid gap-x-8 gap-y-3 text-sm sm:grid-cols-2 xl:grid-cols-3">
      <Term label={t("rules.whoUploads")}>{p.closed ? t("purpose.closedNobody") : words.uploaders(p)}</Term>
      <Term label={t("rules.whoDownloads")}>{words.downloads(p.downloads)}</Term>
      <Term label={t("rules.takes")}>
        {words.types(p).map((x) => <span key={x} className="block">{x}</span>)}
      </Term>
      <Term label={t("rules.kept")}>{words.retention(p)}</Term>
      {!!p.uploaders?.length && <Term label={t("rules.afterwards")}>{t(p.keepDeleted ? "rules.keeps" : "rules.deletes")}</Term>}
      {!!p.variants?.length && (
        <Term label={t("files.variants")}>
          {p.variants.map((v) => (
            <span key={v.name} className="block">
              {v.name} <span className="text-muted-foreground">· {words.variant(v)}</span>
            </span>
          ))}
        </Term>
      )}
      {!!p.bucket && p.bucket !== me.buckets[0] && <Term label={t("purpose.bucket")}><span className="[overflow-wrap:anywhere]">{p.bucket}</span></Term>}
    </dl>
  );
}
