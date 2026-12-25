import { Facts } from "@luminyra/console/facts";
import { useTranslation } from "react-i18next";

import { Meter } from "@/components/meter";
import type { Uploader } from "@/lib/api";
import { bytes, count, int } from "@/lib/format";

// UploaderHolds is what the files of a user, a machine or the backend hold.
export function UploaderHolds({ uploader: u }: { uploader: Uploader }) {
  const { t } = useTranslation();
  return (
    <Facts
      align="end"
      items={[
        [t("usage.files"), <span key="files" className="font-medium tabular-nums">{count(int(u.files))}</span>],
        [t("usage.bytes"), <span key="bytes" className="font-medium tabular-nums">{bytes(int(u.bytes))}</span>],
      ]}
    />
  );
}

// UploaderToday is what they uploaded today against the limits of the app. The
// backend has none, and its uploads are not counted.
export function UploaderToday({ uploader: u }: { uploader: Uploader }) {
  const { t } = useTranslation();
  if (!u.limits) return <p className="text-sm text-pretty text-muted-foreground">{t("usage.unlimited")}</p>;
  return (
    <div className="flex flex-col gap-4">
      <Meter label={t("usage.todayUploads")} used={int(u.todayUploads)} limit={int(u.limits.dailyUploads)} format={count} />
      <Meter label={t("usage.todayBytes")} used={int(u.todayBytes)} limit={int(u.limits.dailyBytes)} format={bytes} />
      <p className="text-xs text-pretty text-muted-foreground">{t("usage.resets")}</p>
    </div>
  );
}
