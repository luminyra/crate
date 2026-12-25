import { CommandPalette, PaletteGroup, PaletteRow } from "@luminyra/console/command-palette";
import { useHost } from "@luminyra/console/embed";
import type { CommandMenuProps } from "@luminyra/console/shell";
import { useNavigate } from "@tanstack/react-router";
import { FileSearch, UserSearch } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { nav } from "@/components/layout/nav";
import { useSession } from "@/context/session";
import { useHostSearch } from "@/hooks/use-app-of-page";
import { useApps } from "@/hooks/use-apps";
import { isUploader, partsOf } from "@/lib/key";

// How many apps are offered to look something up in.
const most = 5;

// CommandMenu jumps to any page, opens a file by its key or the files of a
// user by theirs, in the picked app or each, and changes the console's
// preferences, from the keyboard.
export default function CommandMenu({ open, onOpenChange }: CommandMenuProps) {
  const { t } = useTranslation();
  const { me, signOut } = useSession();
  const navigate = useNavigate();
  const search = useHostSearch();
  const known = useApps();
  const picked = useHost()?.app;
  const [query, setQuery] = useState("");
  const typed = query.trim();
  const key = partsOf(typed);
  // A word in letters alone is one of a page's name, not an ID.
  const uploader = !key && isUploader(typed) && (typed === "backend" || (typed.length >= 6 && /\d/.test(typed)));
  const apps = me.apps.map((a) => known(a.appId)).filter((a) => !picked || a.id === picked).slice(0, most);
  return (
    <CommandPalette open={open} onOpenChange={onOpenChange} query={query} onQueryChange={setQuery} onSignOut={signOut}>
      <PaletteGroup heading={t("finder.pages")}>
        {nav.flatMap((g) => g.items.map((item) => (
          <PaletteRow key={item.to} value={`page ${item.to}`} keywords={[t(`nav.pages.${item.label}`), item.label]} icon={item.icon} title={t(`nav.pages.${item.label}`)} opens={{ path: item.to, search: search(item.to) }} />
        )))}
      </PaletteGroup>

      {(key || uploader) && (
        <PaletteGroup heading={t("finder.lookUp")}>
          {apps.map(({ id: app, name }) =>
            key ? (
              <PaletteRow key={app} value={`file ${app} ${typed}`} keywords={[typed]} icon={FileSearch} title={t("finder.file", { app: name })} sub={typed} runs={() => navigate({ to: "/files/$app/$uploader/$name", params: { app, ...key } })} />
            ) : (
              <PaletteRow key={app} value={`uploader ${app} ${typed}`} keywords={[typed]} icon={UserSearch} title={t("finder.uploader", { app: name })} sub={typed} runs={() => navigate({ to: "/files", search: { app, uploader: typed } })} />
            ),
          )}
        </PaletteGroup>
      )}
    </CommandPalette>
  );
}
