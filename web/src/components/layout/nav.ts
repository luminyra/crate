import type { LinkProps } from "@tanstack/react-router";
import { Files, LayoutDashboard, type LucideIcon, ScrollText, Settings2, SlidersHorizontal } from "lucide-react";

export interface NavItem {
  to: NonNullable<LinkProps["to"]>;
  label: "overview" | "files" | "purposes" | "settings" | "audit";
  icon: LucideIcon;
}

export interface NavGroup {
  title?: "storage" | "records";
  items: NavItem[];
}

// nav lists the console's pages; every role sees them all, and what a
// role cannot do is left off the pages themselves.
export const nav: NavGroup[] = [
  { items: [{ to: "/", label: "overview", icon: LayoutDashboard }] },
  {
    title: "storage",
    items: [
      { to: "/files", label: "files", icon: Files },
      { to: "/purposes", label: "purposes", icon: SlidersHorizontal },
      { to: "/settings", label: "settings", icon: Settings2 },
    ],
  },
  { title: "records", items: [{ to: "/audit", label: "audit", icon: ScrollText }] },
];

// within says whether the page at pathname is the one at path, or under it.
export function within(pathname: string, path: string): boolean {
  return pathname === path || (path !== "/" && pathname.startsWith(`${path}/`));
}
