import type { NavItem } from "./layouts/AppShell";

/** The navigation in the sidebar, from top to bottom. The routes are in App.tsx. */
export const nav: NavItem[] = [
  { href: "/customers", label: "Customers", icon: "users" },
  ...(import.meta.env.DEV ? [{ href: "/dev/ui", label: "Components", icon: "blocks", group: "Development" } as const] : []),
];
