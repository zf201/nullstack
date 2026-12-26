import type { NavItem } from "./layouts/AppShell";

/**
 * The navigation in the sidebar, from top to bottom, and in "Go to". Each address needs a
 * Route in App.tsx; null make module adds both. The first one is the start page in
 * production, until "/" has a page of its own. The icons are in ui/icons.tsx.
 */
export const nav: NavItem[] = [
  { href: "/customers", label: "Customers", icon: "users" },
  ...(import.meta.env.DEV ? [{ href: "/dev/ui", label: "Components", icon: "blocks", group: "Development" } as const] : []),
];
