import { EntityIcon } from "@luminyra/console/entity-icon";
import { color } from "@luminyra/console/lib/chart-colors";
import { File, FileArchive, FileSpreadsheet, FileText, Film, Image, type LucideIcon, Music } from "lucide-react";

import { type Family, familyOf, nameKey } from "@/lib/content";

// Each kind of content has one icon and one color everywhere.
const looks: Record<Family, { icon: LucideIcon; slot: number }> = {
  image: { icon: Image, slot: 0 },
  video: { icon: Film, slot: 3 },
  audio: { icon: Music, slot: 2 },
  application: { icon: FileText, slot: 1 },
  text: { icon: FileText, slot: 4 },
};

const icons: Record<string, LucideIcon> = { zip: FileArchive, excel: FileSpreadsheet, csv: FileSpreadsheet };

export function iconOf(type: string): LucideIcon {
  const family = familyOf(type);
  return icons[nameKey(type) ?? ""] ?? (family ? looks[family].icon : File);
}

// FileMark is the small tile before a file's name.
export function FileMark({ type, className }: { type: string; className?: string }) {
  const Icon = iconOf(type);
  const family = familyOf(type);
  return <EntityIcon kind="template" mark={<Icon />} color={color(family ? looks[family].slot : -1)} className={className} />;
}
