import { TitleCell } from "@luminyra/console/cells";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { FileMark } from "@/components/file-mark";
import { useWords } from "@/hooks/use-words";
import type { FileInfo } from "@/lib/api";
import { short } from "@/lib/key";

// paramsOf are a file's page's, whose address has the two parts of its key.
export function paramsOf(app: string, key: string) {
  const [uploader = "", name = ""] = key.split("/");
  return { app, uploader, name };
}

// FileLink is a file in a list: its mark, its name and what kind it is. One
// that its uploader gave no name is told apart by the end of its key.
export function FileLink({ file: f }: { file: FileInfo }) {
  const { t } = useTranslation();
  const words = useWords();
  const { name } = paramsOf(f.appId, f.key);
  return (
    <Link to="/files/$app/$uploader/$name" params={paramsOf(f.appId, f.key)} title={f.name || f.key} className="group block w-fit max-w-full rounded-sm outline-ring focus-visible:outline-2">
      <TitleCell mark={<FileMark type={f.contentType} />} title={<span className="group-hover:text-brand-ink">{f.name || t("files.unnamed")}</span>} sub={f.name ? words.type(f.contentType) : `${words.type(f.contentType)} · ${short(name)}`} />
    </Link>
  );
}
