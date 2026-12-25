import { ErrorAlert } from "@luminyra/console/error-alert";
import { useAction } from "@luminyra/console/lib/use-action";
import { Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { Spinner } from "@luminyra/console/ui/spinner";
import { Download, ExternalLink, Eye, ImageOff, Lock, X } from "lucide-react";
import { useEffect, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { useMayChange } from "@/context/session";
import { api, type FileInfo, filePath, type Opened } from "@/lib/api";
import { shownAs } from "@/lib/content";
import { qk } from "@/lib/query-keys";

// Content is what is in a file. Nothing of it is read until an admin asks,
// which crate records; the address it then gives works for a few minutes, and
// leaves the page with them.
export function Content({ file: f }: { file: FileInfo }) {
  const { t } = useTranslation();
  const mayOpen = useMayChange();
  const why = useId();
  const [reason, setReason] = useState("");
  const [opened, setOpened] = useState<Opened | null>(null);
  const how = shownAs(f.contentType);
  const open = useAction({
    mutationFn: (attachment: boolean) => api.post<Opened>(filePath(f.appId, f.key, ":open"), { attachment, reason: reason.trim() }),
    meta: { inline: true, invalidates: [["audit"], qk.fileAudit(f.appId, f.key)] },
    onSuccess: (r, attachment) => {
      if (!attachment) return setOpened(r);
      save(r.url);
      toast.success(t("content.saving"));
    },
  });
  useEffect(() => {
    if (!opened) return;
    const timer = setTimeout(() => setOpened(null), Math.max(0, Date.parse(opened.expireTime) - Date.now()));
    return () => clearTimeout(timer);
  }, [opened]);
  const pending = (attachment: boolean) => open.isPending && open.variables === attachment;
  return (
    <Section
      title={t("content.title")}
      action={
        opened && (
          <Button size="sm" variant="ghost" onClick={() => setOpened(null)}>
            <X />
            {t("common.close")}
          </Button>
        )
      }
    >
      {!mayOpen ? (
        <p className="flex items-start gap-2.5 text-sm text-pretty text-muted-foreground">
          <Lock className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          {t("content.adminsOnly")}
        </p>
      ) : opened ? (
        <Shown opened={opened} file={f} />
      ) : (
        <>
          <p className="max-w-2xl text-sm text-pretty">{t(how === "none" ? "content.recordedSave" : "content.recorded")}</p>
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex min-w-0 flex-1 basis-64 flex-col gap-1.5">
              <label htmlFor={why} className="text-sm font-medium">
                {t("content.reason")}
              </label>
              <Input id={why} value={reason} maxLength={500} autoComplete="off" placeholder={t("content.reasonExample")} onChange={(e) => setReason(e.target.value)} />
            </div>
            <div className="flex flex-wrap gap-2">
              {how !== "none" && (
                <Button size="lg" disabled={open.isPending} onClick={() => open.mutate(false)}>
                  {pending(false) ? <Spinner /> : <Eye />}
                  {t("content.open")}
                </Button>
              )}
              <Button size="lg" variant="outline" disabled={open.isPending} onClick={() => open.mutate(true)}>
                {pending(true) ? <Spinner /> : <Download />}
                {t("content.save")}
              </Button>
            </div>
          </div>
          <ErrorAlert error={open.error} />
        </>
      )}
    </Section>
  );
}

// save has the browser download an address: the storage answers it as an
// attachment, so the page stays.
function save(url: string) {
  const a = document.createElement("a");
  a.href = url;
  a.rel = "noreferrer";
  a.click();
}

// Shown is an opened file: an image here, as the original or a smaller version,
// and anything else in a tab of its own. An image from an address that this
// page's Content-Security-Policy does not name does not show either.
function Shown({ opened, file: f }: { opened: Opened; file: FileInfo }) {
  const { t } = useTranslation();
  const [version, setVersion] = useState("");
  const [failed, setFailed] = useState<string[]>([]);
  const versions = Object.keys(opened.variantUrls ?? {}).sort();
  const url = opened.variantUrls?.[version] ?? opened.url;
  const image = shownAs(f.contentType) === "image";
  return (
    <>
      {image && versions.length > 0 && <Segmented size="sm" className="max-w-full overflow-x-auto" label={t("content.version")} value={version || original} onChange={(v) => setVersion(v === original ? "" : v)} items={[{ value: original, label: t("content.original") }, ...versions.map((v) => ({ value: v, label: v }))]} />}
      {image &&
        (failed.includes(url) ? (
          <div className="flex flex-col items-center gap-3 rounded-lg border border-dashed px-4 py-10 text-center text-sm text-pretty text-muted-foreground">
            <ImageOff className="size-6 stroke-[1.5]" aria-hidden="true" />
            <p className="max-w-md">{t("content.failed")}</p>
          </div>
        ) : (
          <div className="grid min-h-48 place-items-center overflow-hidden rounded-lg bg-muted p-3">
            <img key={url} src={url} alt={t("content.alt", { name: f.name || t("files.unnamed") })} referrerPolicy="no-referrer" onError={() => setFailed((was) => [...was, url])} className="max-h-128 max-w-full rounded-sm object-contain" />
          </div>
        ))}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
        <Button variant={image ? "outline" : "default"} nativeButton={false} render={<a href={url} target="_blank" rel="noreferrer" />}>
          <ExternalLink />
          {t("content.newTab")}
        </Button>
        <p className="min-w-0 flex-1 basis-56 text-xs text-pretty text-muted-foreground">{t("content.address")}</p>
      </div>
    </>
  );
}

const original = " ";
