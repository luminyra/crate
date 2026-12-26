import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { columns } from "@luminyra/console/lib/table";
import { SecretDialog } from "@luminyra/console/secret-dialog";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { OperatorName } from "@/components/operator-name";
import { useMaySet } from "@/context/session";
import { api, type AppKey, appPath, enc } from "@/lib/api";
import { appKeysQuery } from "@/lib/queries";
import { keyName } from "@/lib/schemas";

// How many keys an app may have.
const most = 20;

// Keys are those of an app's backends. A new one is shown once.
export function Keys({ app }: { app: string }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const q = useQuery(appKeysQuery(app));
  const [open, setOpen] = useState(false);
  const [made, setMade] = useState<{ name: string; secret: string } | null>(null);
  const [gone, setGone] = useState<AppKey>();
  const form = useForm({ resolver: zodResolver(z.object({ name: keyName })), defaultValues: { name: "" } });
  const full = (q.data?.length ?? 0) >= most;
  const col = columns<AppKey>();
  const cols = col.columns([
    col.accessor("name", {
      header: t("common.name"),
      cell: ({ row: { original: k } }) => (
        <span className="flex min-w-0 flex-col">
          <span className="font-medium break-all">{k.name}</span>
          <code className="text-xs text-muted-foreground">{k.hint}</code>
        </span>
      ),
    }),
    col.accessor("createTime", {
      header: t("common.created"),
      cell: ({ row: { original: k } }) => (
        <span className="flex flex-col">
          <When value={k.createTime} />
          <span className="text-xs text-muted-foreground">{k.createdBy === "import" ? t("keys.imported") : k.createdBy && <OperatorName id={k.createdBy} />}</span>
        </span>
      ),
    }),
    ...(maySet
      ? [
          col.display({
            id: "actions",
            header: () => <span className="sr-only">{t("common.actions")}</span>,
            meta: { align: "right" },
            cell: ({ row: { original: k } }) => <Button size="sm" variant="quietDanger" aria-label={`${t("keys.revoke")} ${k.name}`} onClick={() => setGone(k)}>{t("keys.revoke")}</Button>,
          }),
        ]
      : []),
  ]);
  return (
    <Section
      flush
      title={t("keys.title")}
      description={full ? `${t("keys.hint")} ${t("keys.full", { max: most })}` : t("keys.hint")}
      action={
        maySet && !full && (
          <FormDialog
            form={form}
            trigger={<Button size="sm" variant="outline"><Plus />{t("keys.new")}</Button>}
            open={open}
            onOpenChange={(next) => { if (next) form.reset(); setOpen(next); }}
            title={t("keys.new")}
            description={t("keys.newHint")}
            submitLabel={t("common.create")}
            done={null}
            onSubmit={async (v) => {
              const got = await api.post<{ secret: string }>(appPath(app, "keys"), v);
              setMade({ name: v.name, secret: got.secret });
            }}
          >
            <FormField control={form.control} name="name" label={t("common.name")} description={t("keys.nameHint")}>
              {(field) => <Input {...field} autoComplete="off" spellCheck={false} placeholder="shop-api" />}
            </FormField>
          </FormDialog>
        )
      }
    >
      <DataTable error={q.error} columns={cols} rowId={(k) => k.keyId} data={q.data ?? []} loading={q.isPending} empty={t("keys.none")} />
      <SecretDialog value={made?.secret ?? null} title={t("keys.made", { name: made?.name ?? "" })} description={t("keys.madeHint")} onClose={() => setMade(null)} />
      {gone && <ConfirmDialog open onOpenChange={(next) => !next && setGone(undefined)} title={t("keys.revokeTitle", { name: gone.name })} description={t("keys.revokeConfirm")} confirmLabel={t("keys.revoke")} done={t("keys.revoked")} onConfirm={() => api.del(appPath(app, `keys/${enc(gone.keyId)}`))} />}
    </Section>
  );
}
