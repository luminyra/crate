import { CheckList } from "@luminyra/console/check-list";
import { ComboboxDropdown } from "@luminyra/console/combobox-dropdown";
import { Row, Settings } from "@luminyra/console/section";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button } from "@luminyra/console/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Plus, Trash2 } from "lucide-react";
import { type ComponentProps, type ReactNode, useId, useState } from "react";
import { useTranslation } from "react-i18next";

import { AmountInput } from "@/components/amount-input";
import { useSession } from "@/context/session";
import { useWords } from "@/hooks/use-words";
import type { Downloads, Purpose } from "@/lib/api";
import { knownTypes } from "@/lib/content";
import { count } from "@/lib/format";
import { type Draft, formats, type Mistake, mostVariants, typeMistake, type VariantDraft } from "@/lib/purpose-form";
import type { Amount } from "@/lib/units";

type Set = (change: Partial<Draft>) => void;

// PurposeFields is the form of a purpose, a row for each rule. wrong is what is
// wrong by the name of the field; holds is how many files the purpose has, and
// known says whether that is known yet.
export function PurposeFields({ draft: d, set, wrong, was, holds, known }: { draft: Draft; set: Set; wrong: Record<string, Mistake>; was?: Purpose; holds: number; known: boolean }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const id = useId();
  const named = !!was && (!known || holds > 0);
  // Files that only the backend gave out are not opened to the app.
  const locked = !!was && was.downloads !== "DOWNLOADS_APP" && (!known || holds > 0);
  const buckets = [...new Set([...me.buckets, ...(d.bucket ? [d.bucket] : [])])];
  return (
    <Settings className="overflow-visible">
      <Row title={t("common.name")} description={t("purpose.nameHint")}>
        {named ? (
          <div className="flex flex-col gap-1 text-sm">
            <code className="font-mono [overflow-wrap:anywhere]">{was.name}</code>
            {known && <p className="text-pretty text-muted-foreground">{t("purpose.nameKept", { count: holds, files: count(holds) })}</p>}
          </div>
        ) : (
          <Checked id={`${id}-name`} wrong={wrong.name}>
            {(a) => <Input {...a} aria-label={t("common.name")} autoComplete="off" spellCheck={false} className="font-mono" placeholder="avatar" value={d.name} onChange={(e) => set({ name: e.target.value })} />}
          </Checked>
        )}
      </Row>
      <Row title={t("rules.whoUploads")} description={t("purpose.uploadsHint")}>
        <Checked id={`${id}-uploaders`} wrong={wrong.uploaders}>
          {() => <CheckList value={d.uploaders} onChange={(uploaders) => set({ uploaders })} items={[{ value: "users", label: t("purpose.users"), hint: t("purpose.usersHint") }, { value: "machines", label: t("purpose.machines"), hint: t("purpose.machinesHint") }]} />}
        </Checked>
      </Row>
      <Row title={t("rules.whoDownloads")} description={t("purpose.downloadsHint")}>
        {locked ? (
          <div className="flex flex-col gap-1 text-sm">
            <p>{t("purpose.downloads.backend")}</p>
            {known && <p className="text-pretty text-muted-foreground">{t("purpose.downloadsKept")}</p>}
          </div>
        ) : (
          <Checked id={`${id}-downloads`} wrong={wrong.downloads} hint={d.downloads ? t(d.downloads === "DOWNLOADS_APP" ? "purpose.downloads.appHint" : "purpose.downloads.backendHint") : undefined}>
            {(a) => <SelectDropdown {...a} aria-label={t("rules.whoDownloads")} placeholder={t("restore.choose")} value={d.downloads} onChange={(v) => set({ downloads: v as Downloads })} items={[{ value: "DOWNLOADS_APP", label: t("purpose.downloads.app") }, { value: "DOWNLOADS_BACKEND", label: t("purpose.downloads.backend") }]} />}
          </Checked>
        )}
      </Row>
      <Row title={t("rules.takes")} description={t("purpose.typesHint")}>
        <Types draft={d} set={set} wrong={wrong} />
      </Row>
      <Row title={t("purpose.retention")} description={t("purpose.retentionHint")}>
        <div className="flex flex-col gap-3">
          <SelectDropdown aria-label={t("purpose.retention")} value={d.expires ? "for" : "good"} onChange={(v) => set({ expires: v === "for" })} items={[{ value: "good", label: t("purpose.never") }, { value: "for", label: t("purpose.after") }]} />
          {d.expires && (
            <Checked id={`${id}-time`} wrong={wrong.time}>
              {(a) => <AmountInput {...a} kind="span" label={t("purpose.time")} value={d.time} onChange={(time) => set({ time })} />}
            </Checked>
          )}
        </div>
      </Row>
      <Row title={t("rules.afterwards")} description={t("purpose.afterwardsHint")}>
        <SelectDropdown aria-label={t("rules.afterwards")} value={d.keepDeleted ? "keep" : "delete"} onChange={(v) => set({ keepDeleted: v === "keep" })} items={[{ value: "delete", label: t("rules.deletes") }, { value: "keep", label: t("rules.keeps") }]} />
      </Row>
      {(me.variantsAvailable || d.variants.length > 0) && (
        <Row title={t("files.variants")} description={t("purpose.variantsHint")}>
          <Variants draft={d} set={set} wrong={wrong} />
        </Row>
      )}
      {(buckets.length > 1 || d.bucket) && (
        <Row title={t("purpose.bucket")} description={t("purpose.bucketHint")}>
          <Checked id={`${id}-bucket`} wrong={wrong.bucket}>
            {(a) => <SelectDropdown {...a} aria-label={t("purpose.bucket")} value={d.bucket || me.buckets[0]} onChange={(v) => set({ bucket: v === me.buckets[0] ? "" : v })} items={buckets.map((b) => ({ value: b, label: b, detail: b === me.buckets[0] ? t("purpose.bucketUsual") : undefined }))} />}
          </Checked>
        </Row>
      )}
    </Settings>
  );
}

// Checked is a control of a row with what is wrong with it, or what it means.
function Checked({ id, wrong, hint, children }: { id: string; wrong?: Mistake; hint?: string; children: (a: { id: string; "aria-invalid": boolean; "aria-describedby"?: string }) => ReactNode }) {
  const { t } = useTranslation();
  return (
    <Field data-invalid={!!wrong}>
      {children({ id, "aria-invalid": !!wrong, "aria-describedby": [wrong && `${id}-error`, hint && `${id}-hint`].filter(Boolean).join(" ") || undefined })}
      {wrong && <FieldError id={`${id}-error`}>{t(`mistake.${wrong}`)}</FieldError>}
      {hint && <FieldDescription id={`${id}-hint`}>{hint}</FieldDescription>}
    </Field>
  );
}

const other = "other";
const firstSize: Amount = { n: "10", unit: "MB" };

// Types are the kinds of files taken, each with its largest size. A new one gets
// the size of the one before it.
function Types({ draft: d, set, wrong }: { draft: Draft; set: Set; wrong: Record<string, Mistake> }) {
  const { t } = useTranslation();
  const words = useWords();
  const id = useId();
  const [turn, setTurn] = useState(0);
  const [typing, setTyping] = useState(false);
  const [typed, setTyped] = useState("");
  const [bad, setBad] = useState<ReturnType<typeof typeMistake>>(null);
  const change = (i: number, max: Amount) => set({ types: d.types.map((x, k) => (k === i ? { ...x, max } : x)) });
  const add = (type: string) => {
    const mistake = typeMistake(type, d.types);
    setBad(mistake);
    if (mistake) return;
    set({ types: [...d.types, { type, max: d.types.at(-1)?.max ?? firstSize }] });
    setTyped("");
    setTyping(false);
  };
  const left = knownTypes.filter((type) => !d.types.some((x) => x.type === type));
  return (
    <div className="flex flex-col gap-3">
      <ul className="divide-y rounded-xl border empty:hidden">
        {d.types.map((x, i) => {
          const name = words.type(x.type);
          const mistake = wrong[`types.${i}`];
          return (
            <li key={x.type} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2.5 text-sm">
              <span className="flex min-w-40 flex-1 flex-col leading-snug">
                <span className="[overflow-wrap:anywhere]">{name}</span>
                {name !== x.type && <span className="font-mono text-xs text-muted-foreground [overflow-wrap:anywhere]">{x.type}</span>}
              </span>
              <span className="flex min-w-0 items-center gap-1 max-sm:w-full">
                <AmountInput kind="size" label={t("purpose.sizeOf", { name })} value={x.max} onChange={(max) => change(i, max)} aria-invalid={!!mistake} aria-describedby={mistake && `${id}-${i}`} />
                <Button type="button" size="icon-sm" variant="quietDanger" className="ml-auto" aria-label={t("purpose.removeType", { name })} onClick={() => set({ types: d.types.filter((_, k) => k !== i) })}>
                  <Trash2 />
                </Button>
              </span>
              {mistake && <FieldError id={`${id}-${i}`} className="w-full">{t(`mistake.${mistake}`)}</FieldError>}
            </li>
          );
        })}
      </ul>
      <Field data-invalid={!!wrong.types}>
        <ComboboxDropdown
          key={turn}
          aria-label={t("purpose.addType")}
          aria-invalid={!!wrong.types}
          aria-describedby={wrong.types && `${id}-types`}
          placeholder={t("purpose.addType")}
          value=""
          onChange={(v) => {
            if (v === other) setTyping(true);
            else if (v) add(v);
            if (v) setTurn(turn + 1);
          }}
          items={[...left.map((type) => ({ value: type, label: words.type(type), detail: extensions[type] })), { value: other, label: t("purpose.otherType") }]}
        />
        {wrong.types && <FieldError id={`${id}-types`}>{t(`mistake.${wrong.types}`)}</FieldError>}
      </Field>
      {typing && (
        <Field data-invalid={!!bad}>
          <FieldLabel htmlFor={`${id}-other`}>{t("purpose.typeName")}</FieldLabel>
          <div className="flex gap-2">
            <Input id={`${id}-other`} autoFocus autoComplete="off" spellCheck={false} className="font-mono" placeholder="application/epub+zip" value={typed} aria-invalid={!!bad} aria-describedby={bad ? `${id}-bad` : `${id}-otherHint`} onChange={(e) => { setTyped(e.target.value); setBad(null); }} onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); add(typed.trim().toLowerCase()); } }} />
            <Button type="button" variant="outline" onClick={() => add(typed.trim().toLowerCase())}><Plus />{t("common.add")}</Button>
          </div>
          {bad && <FieldError id={`${id}-bad`}>{t(`mistake.${bad}`)}</FieldError>}
          <FieldDescription id={`${id}-otherHint`}>{t("purpose.typeNameHint")}</FieldDescription>
        </Field>
      )}
    </div>
  );
}

// How files of the types are called mostly, which tells apart those of one name.
const extensions: Record<string, string> = {
  "image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "image/gif": ".gif", "image/avif": ".avif", "image/heic": ".heic",
  "video/mp4": ".mp4", "video/quicktime": ".mov", "video/webm": ".webm", "audio/mpeg": ".mp3", "audio/mp4": ".m4a", "audio/wav": ".wav", "audio/ogg": ".ogg",
  "application/pdf": ".pdf", "application/zip": ".zip", "application/msword": ".doc", "application/vnd.openxmlformats-officedocument.wordprocessingml.document": ".docx",
  "application/vnd.ms-excel": ".xls", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": ".xlsx",
  "application/vnd.ms-powerpoint": ".ppt", "application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
  "text/csv": ".csv", "text/plain": ".txt",
};

const firstVariant: VariantDraft = { name: "", resize: "fit", width: "1600", height: "1600", format: "webp", quality: "" };

// Variants are the smaller versions of images that apps can ask for.
function Variants({ draft: d, set, wrong }: { draft: Draft; set: Set; wrong: Record<string, Mistake> }) {
  const { t } = useTranslation();
  const change = (i: number, next: Partial<VariantDraft>) => set({ variants: d.variants.map((v, k) => (k === i ? { ...v, ...next } : v)) });
  return (
    <div className="flex flex-col gap-3">
      {d.variants.map((v, i) => (
        <Variant key={i} n={i} variant={v} wrong={wrong} onChange={(next) => change(i, next)} onRemove={() => set({ variants: d.variants.filter((_, k) => k !== i) })} />
      ))}
      {d.variants.length < mostVariants && (
        <Button type="button" size="sm" variant="outline" className="self-start" onClick={() => set({ variants: [...d.variants, firstVariant] })}>
          <Plus />
          {t("purpose.addVariant")}
        </Button>
      )}
      {wrong.variants && <FieldError data-wrong="" tabIndex={-1}>{t(`mistake.${wrong.variants}`)}</FieldError>}
    </div>
  );
}

function Variant({ n, variant: v, wrong, onChange, onRemove }: { n: number; variant: VariantDraft; wrong: Record<string, Mistake>; onChange: (v: Partial<VariantDraft>) => void; onRemove: () => void }) {
  const { t } = useTranslation();
  const id = useId();
  const title = v.name.trim() || t("purpose.variantN", { n: n + 1 });
  const at = (field: string) => wrong[`variants.${n}.${field}`];
  const input = (field: "name" | "width" | "height" | "quality", label: string, props: ComponentProps<typeof Input> = {}) => (
    <Labelled id={`${id}-${field}`} label={label} wrong={at(field)}>
      <Input id={`${id}-${field}`} autoComplete="off" spellCheck={false} aria-invalid={!!at(field)} aria-describedby={at(field) && `${id}-${field}-error`} value={v[field]} onChange={(e) => onChange({ [field]: e.target.value })} {...props} />
    </Labelled>
  );
  return (
    <section aria-label={title} className="flex flex-col gap-3 rounded-xl border p-3">
      <div className="flex items-end gap-2">
        <div className="min-w-0 flex-1">{input("name", t("common.name"), { className: "font-mono", placeholder: "thumb" })}</div>
        <Button type="button" size="icon" variant="quietDanger" aria-label={t("purpose.removeVariant", { name: title })} onClick={onRemove}><Trash2 /></Button>
      </div>
      <Labelled id={`${id}-resize`} label={t("purpose.resize")}>
        <SelectDropdown id={`${id}-resize`} value={v.resize} onChange={(resize) => onChange({ resize })} items={[{ value: "fit", label: t("purpose.fit") }, { value: "fill", label: t("purpose.fill") }]} />
      </Labelled>
      <div className="grid grid-cols-2 items-start gap-3 sm:grid-cols-4">
        {input("width", t("purpose.width"), { inputMode: "numeric" })}
        {input("height", t("purpose.height"), { inputMode: "numeric" })}
        <Labelled id={`${id}-format`} label={t("purpose.format")}>
          <SelectDropdown id={`${id}-format`} value={v.format} onChange={(format) => onChange({ format })} items={formats.map((f) => ({ value: f, label: f === "webp" ? "WebP" : f.toUpperCase() }))} />
        </Labelled>
        {input("quality", t("purpose.quality"), { inputMode: "numeric", placeholder: t("purpose.qualityUsual") })}
      </div>
    </section>
  );
}

function Labelled({ id, label, wrong, children }: { id: string; label: string; wrong?: Mistake; children: ReactNode }) {
  const { t } = useTranslation();
  return (
    <Field data-invalid={!!wrong}>
      <FieldLabel htmlFor={id} className="text-xs font-normal text-muted-foreground">{label}</FieldLabel>
      {children}
      {wrong && <FieldError id={`${id}-error`}>{t(`mistake.${wrong}`)}</FieldError>}
    </Field>
  );
}
