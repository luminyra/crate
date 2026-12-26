import { useTranslation } from "react-i18next";

import type { Limits, Purpose, Variant } from "@/lib/api";
import { nameKey } from "@/lib/content";
import { bytes, count, duration, int } from "@/lib/format";

// useWords says what crate knows by a code, or by numbers, in plain words.
export function useWords() {
  const { t, i18n } = useTranslation();
  const list = (items: string[]) => new Intl.ListFormat(i18n.language, { type: "conjunction" }).format(items).replace(/和(?=[A-Za-z])/g, "和 ");
  // type names a content type, such as "PDF document"; one that the console
  // does not know, by itself.
  const type = (contentType: string) => {
    const key = nameKey(contentType);
    return key ? t(`types.${key as "pdf"}`) : contentType;
  };
  return {
    type,
    uploaders: (p: Purpose) => {
      const [users, machines] = ["users", "machines"].map((x) => !!p.uploaders?.includes(x));
      return t(users && machines ? "rules.uploaders.both" : users ? "rules.uploaders.users" : machines ? "rules.uploaders.machines" : "rules.uploaders.nobody");
    },
    downloads: (d: Purpose["downloads"]) => t(d === "DOWNLOADS_APP" ? "rules.downloads.app" : "rules.downloads.backend"),
    // Without one of the limits, nobody but the backend uploads anything.
    limits: (l?: Limits) => (int(l?.dailyUploads) && int(l?.dailyBytes) ? t("purposes.dailyOf", { uploads: count(int(l?.dailyUploads)), bytes: bytes(int(l?.dailyBytes)) }) : t("purposes.dailyNone")),
    retention: (p: Purpose) => (int(p.retentionSeconds) ? t("rules.retention.for", { time: duration(int(p.retentionSeconds)) }) : t("rules.retention.good")),
    // types are the content types taken, those of one largest size together.
    types: (p: Purpose) => {
      const by = new Map<number, string[]>();
      for (const x of p.types ?? []) by.set(int(x.maxSize), [...(by.get(int(x.maxSize)) ?? []), type(x.contentType)]);
      return [...by].sort((a, b) => a[0] - b[0]).map(([max, names]) => t("rules.types", { names: list([...new Set(names)]), max: bytes(max) }));
    },
    variant: (v: Variant) => {
      const { width = 0, height = 0 } = v;
      if (v.resize === "fill") return t("rules.variant.fill", { width, height });
      return width && height ? t("rules.variant.fit", { width, height }) : width ? t("rules.variant.wide", { width }) : t("rules.variant.high", { height });
    },
  };
}
