import { Crumbs } from "@luminyra/console/crumbs";
import { useLocation, useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { nav, within } from "@/components/layout/nav";

// PageCrumbs names the page's group, the page and, under it, the purpose, or
// that the page is of a file. A page outside any group is named by its title alone.
export function PageCrumbs() {
  const { t } = useTranslation();
  const pathname = useLocation({ select: (l) => l.pathname });
  const { purpose } = useParams({ strict: false });
  const group = nav.find((g) => g.items.some((i) => within(pathname, i.to)));
  const item = group?.items.find((i) => within(pathname, i.to));
  if (!group?.title || !item) return null;
  const outer = { label: t(`nav.groups.${group.title}`), wide: true };
  const list = { label: t(`nav.pages.${item.label}`), to: item.to };
  if (pathname.length <= item.to.length + 1) return <Crumbs items={[outer, list]} />;
  const name = purpose ?? t(item.to === "/purposes" ? "purposes.new" : "files.detail");
  return <Crumbs items={[outer, list, { label: name }]} back={list} />;
}
