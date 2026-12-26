import { type ComponentChildren, Fragment } from "preact";
import { LocationProvider, useLocation } from "preact-iso";
import { useEffect, useErrorBoundary, useMemo, useRef, useState } from "preact/hooks";
import { appName } from "../lib/app";
import { afterGoingBack, isBackEntry, isGoingBack } from "../lib/back";
import { cx } from "../lib/cx";
import { askToLeave, isOtherPage, losesUnsaved } from "../lib/leave";
import { useShortcut } from "../lib/shortcuts";
import { remember, remembered } from "../lib/storage";
import { texts } from "../lib/texts";
import { setTheme, type Theme, useTheme } from "../lib/theme";
import { Button } from "../ui/Button";
import { Confirmer } from "../ui/Confirm";
import { Icon } from "../ui/Icon";
import type { IconName } from "../ui/icons";
import { Kbd } from "../ui/Kbd";
import { Menu } from "../ui/Menu";
import { Modal } from "../ui/Modal";
import { Notice } from "../ui/Notice";
import { dismissErrors, Toaster } from "../ui/Toast";
import { GoTo } from "./GoTo";

/** A line of src/nav.ts. It is marked as the current one also on the pages below its address. */
export type NavItem = {
  href: string;
  label: string;
  icon: IconName;
  /** A title above it and those that follow with the same one. */
  group?: string;
};

export type User = { name: string; email: string };

type AppShellProps = { nav: readonly NavItem[]; user: User; onSignOut: () => void; children: ComponentChildren };

/**
 * The frame of every page: the sidebar with the navigation of src/nav.ts, which on a
 * phone comes in from the left, the theme, "Go to", toasts and confirm. App.tsx has
 * it already, so a page only returns its content.
 *
 * @example
 * <AppShell nav={nav} user={user} onSignOut={signOut}><Router>…</Router></AppShell>
 */
export function AppShell({ nav, user, onSignOut, children }: AppShellProps) {
  const location = useSafeLocation();
  const { path } = location;
  const [isRail, toggleRail] = useRail();
  const [open, setOpen] = useState<"drawer" | "goTo" | null>(null);
  const main = useRef<HTMLElement>(null);
  useShortcut("mod+k", () => setOpen("goTo"));
  useShortcut("mod+b", toggleRail);

  // The next page starts at its top, also for the keyboard and screen readers.
  const shownPath = useRef(path);
  useEffect(() => {
    if (shownPath.current === path) return;
    shownPath.current = path;
    main.current?.focus({ preventScroll: true });
    dismissErrors();
  }, [path]);

  const goTo = () => setOpen("goTo");
  const account = { user, onSignOut };
  return (
    <LocationProvider.ctx.Provider value={location}>
      <a
        href="#content"
        class="fixed top-2 left-2 z-50 -translate-y-20 rounded-md border border-line bg-raised px-3 py-1.5 font-medium shadow-pop focus:translate-y-0"
      >
        {texts.shell.skip}
      </a>
      <div
        class={cx(
          "min-h-dvh transition-[grid-template-columns] duration-(--slow) ease-out md:grid",
          isRail ? "md:grid-cols-[var(--rail-w)_minmax(0,1fr)]" : "md:grid-cols-[var(--sidebar-w)_minmax(0,1fr)]",
        )}
      >
        <aside class="sticky top-0 h-dvh overflow-hidden border-r border-line bg-panel max-md:hidden">
          <Sidebar nav={nav} account={account} path={path} isRail={isRail} onToggle={toggleRail} onGoTo={goTo} />
        </aside>
        <div class="min-w-0">
          <header class="sticky top-0 z-20 flex h-[calc(48px+env(safe-area-inset-top))] items-center gap-1 border-b border-line bg-[color-mix(in_oklab,var(--color-page)_88%,transparent)] px-1 pt-[env(safe-area-inset-top)] backdrop-blur-md md:hidden">
            <Button variant="ghost" icon="menu" label={texts.shell.openNavigation} onClick={() => setOpen("drawer")} />
            <Brand />
            <Button variant="ghost" icon="search" label={texts.goTo.title} onClick={goTo} class="ml-auto" />
            <AccountMenu {...account} look="avatar" side="bottom" />
          </header>
          <main ref={main} id="content" tabIndex={-1} class="mx-auto max-w-280 px-8 pt-6 pb-24 outline-none max-md:px-4 max-md:pt-4">
            <Boundary path={path}>{children}</Boundary>
          </main>
        </div>
      </div>
      {open === "drawer" && (
        <Modal
          label={texts.shell.navigation}
          onClose={() => setOpen((now) => (now === "drawer" ? null : now))}
          class="drawer h-dvh max-h-none w-[min(288px,86vw)] max-w-none border-r border-line bg-panel"
        >
          {(close) => <Sidebar nav={nav} account={account} path={path} onFollow={close} onGoTo={goTo} />}
        </Modal>
      )}
      {open === "goTo" && <GoTo nav={nav} onClose={() => setOpen(null)} />}
      <Toaster />
      <Confirmer />
    </LocationProvider.ctx.Provider>
  );
}

/** Keeps the navigation when a page breaks, until the next page or another try. */
function Boundary({ path, children }: { path: string; children: ComponentChildren }) {
  const [brokenPath, setBrokenPath] = useState<string>();
  useErrorBoundary((reason: unknown) => {
    console.error(reason);
    setBrokenPath(path);
  });
  if (brokenPath !== undefined && brokenPath !== path) setBrokenPath(undefined); // the page may work next time
  if (brokenPath !== path) return <>{children}</>;
  return (
    <Notice tone="danger" title={texts.pageBroke} action={{ label: texts.tryAgain, icon: "rotate-cw", onClick: () => setBrokenPath(undefined) }}>
      {texts.problem.again}
    </Notice>
  );
}

/** The way to other pages, which asks first if a form has text that is not saved. */
function useSafeLocation() {
  const location = useLocation();
  const safe = useMemo(() => {
    const route = (url: string, replace?: boolean) => {
      const go = () =>
        afterGoingBack(() => {
          // The entry that useBack added for a form gives way to the next page, which
          // starts at its top. The router sees to that only for a new entry.
          const isInstead = !replace && isBackEntry();
          const startsAtTop = isInstead && isOtherPage(url);
          location.route(url, replace || isInstead);
          if (startsAtTop) window.scrollTo(0, 0);
        });
      if (!losesUnsaved(url)) return go();
      void askToLeave().then((yes) => yes && go());
    };
    return { ...location, route };
  }, [location]);

  useEffect(() => {
    const onClick = (event: MouseEvent) => {
      const link = event.target instanceof Element && event.target.closest<HTMLAnchorElement>("a[href]");
      const isElsewhere = event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey; // such as a new tab
      if (!link || isElsewhere || link.target || link.download || link.origin !== window.location.origin) return;
      if (link.getAttribute("href")?.startsWith("#")) return; // a place on this page
      // Everything else is for the router, which knows nothing of forms and their entries.
      if (!losesUnsaved(link.href) && !isGoingBack() && !(isBackEntry() && isOtherPage(link.href))) return;
      event.preventDefault();
      event.stopPropagation(); // the router listens on the window
      safe.route(link.pathname + link.search + link.hash);
    };
    document.addEventListener("click", onClick);
    return () => document.removeEventListener("click", onClick);
  }, [safe]);
  return safe;
}

/** Whether the sidebar shows only icons: by choice, or else because the window is narrow. */
function useRail(): [boolean, () => void] {
  const [isNarrow, setIsNarrow] = useState(() => matchMedia("(width < 64rem)").matches);
  const [chosen, setChosen] = useState(() => remembered("sidebar"));
  useEffect(() => {
    const narrow = matchMedia("(width < 64rem)");
    const update = () => setIsNarrow(narrow.matches);
    narrow.addEventListener("change", update);
    return () => narrow.removeEventListener("change", update);
  }, []);
  const isRail = chosen === null ? isNarrow : chosen === "rail";
  const toggle = () => {
    const next = isRail ? "open" : "rail";
    remember("sidebar", next);
    setChosen(next);
  };
  return [isRail, toggle];
}

type Account = Pick<AppShellProps, "user" | "onSignOut">;

type SidebarProps = {
  nav: readonly NavItem[];
  account: Account;
  path: string;
  isRail?: boolean;
  /** Missing in the drawer, which has no rail. */
  onToggle?: () => void;
  onFollow?: () => void;
  onGoTo: () => void;
};

function Sidebar({ nav, account, path, isRail = false, onToggle, onFollow, onGoTo }: SidebarProps) {
  const toggleLabel = isRail ? texts.shell.expand : texts.shell.collapse;
  return (
    <div class={cx("flex h-full flex-col gap-3 pt-3", isRail && "items-center")}>
      <div class={cx("flex items-center gap-2 px-3", isRail ? "flex-col" : "h-8 justify-between")}>
        <Brand isRail={isRail} onFollow={onFollow} />
        {onToggle && <Button variant="ghost" size="sm" icon="panel-left" label={toggleLabel} aria-keyshortcuts="Meta+B Control+B" onClick={onToggle} />}
      </div>
      <div class="px-3">
        <Button
          variant="plain"
          aria-label={texts.goTo.title}
          aria-keyshortcuts="Meta+K Control+K"
          onClick={onGoTo}
          class={cx(
            "flex h-(--control-h) items-center gap-2 border border-line bg-field text-ink-2 hover:border-line-strong hover:text-ink",
            isRail ? "w-8 justify-center" : "w-full pr-2 pl-2.5",
          )}
        >
          <Icon name="search" />
          {!isRail && <span class="flex-1 text-left">{texts.goTo.button}</span>}
          {!isRail && <Kbd keys="mod+k" />}
        </Button>
      </div>
      <nav aria-label={texts.shell.navigation} class="grid min-h-0 flex-1 content-start gap-0.5 self-stretch overflow-y-auto px-3">
        {nav.map(({ href, label, icon, group }, i) => {
          const isCurrent = path === href || path.startsWith(`${href}/`);
          return (
            <Fragment key={href}>
              {group && group !== nav[i - 1]?.group && !isRail && (
                <p class="px-2.5 pt-3 pb-1 text-2xs font-medium tracking-[0.04em] text-ink-2 uppercase">{group}</p>
              )}
              <a
                href={href}
                onClick={onFollow}
                aria-current={isCurrent ? "page" : undefined}
                aria-label={label}
                title={isRail ? label : undefined}
                class={cx(
                  "flex h-(--control-h) items-center gap-2.5 rounded-md whitespace-nowrap transition-colors",
                  isRail ? "w-8 justify-center" : "px-2.5",
                  isCurrent ? "bg-pressed font-medium text-ink" : "text-ink-2 hover:bg-hover hover:text-ink",
                )}
              >
                <Icon name={icon} />
                {!isRail && <span class="truncate">{label}</span>}
              </a>
            </Fragment>
          );
        })}
      </nav>
      <div class="self-stretch border-t border-line px-3 py-2">
        <AccountMenu {...account} onFollow={onFollow} look={isRail ? "avatar" : "full"} side="top" />
      </div>
    </div>
  );
}

function Brand({ isRail = false, onFollow }: { isRail?: boolean; onFollow?: () => void }) {
  return (
    <a href="/" onClick={onFollow} aria-label={appName} class="flex min-w-0 items-center gap-2 rounded-md p-0.5 font-semibold tracking-[-0.01em]">
      <span aria-hidden="true" class="grid size-6 shrink-0 place-items-center rounded-md bg-accent text-xs font-bold text-on-accent">
        {appName.charAt(0)}
      </span>
      {!isRail && <span class="truncate">{appName}</span>}
    </a>
  );
}

const themes = [
  { value: "light", label: texts.shell.themes.light, icon: "sun" },
  { value: "dark", label: texts.shell.themes.dark, icon: "moon" },
  { value: "system", label: texts.shell.themes.system, icon: "monitor" },
] as const;

/** full is the line at the end of the sidebar, and avatar only the initials, where there is no room. */
type AccountMenuProps = Account & { look: "full" | "avatar"; side: "top" | "bottom"; onFollow?: (() => void) | undefined };

function AccountMenu({ user: { name, email }, onSignOut, onFollow, look, side }: AccountMenuProps) {
  const { route } = useLocation();
  const theme = useTheme();
  const initials = name
    .split(/\s+/)
    .slice(0, 2)
    .map((word) => word.charAt(0).toUpperCase())
    .join("");
  return (
    <Menu
      label={texts.shell.account}
      side={side}
      align={side === "top" ? "start" : "end"}
      items={[
        { heading: email },
        {
          label: texts.shell.profile,
          icon: "user",
          onSelect: () => {
            onFollow?.();
            route("/profile");
          },
        },
        { separator: true },
        { heading: texts.shell.theme },
        { radio: { value: theme, options: themes, onValue: (value) => setTheme(value as Theme) } },
        { separator: true },
        { label: texts.shell.signOut, icon: "log-out", onSelect: onSignOut },
      ]}
    >
      {(trigger) => (
        <Button
          {...trigger}
          variant="plain"
          aria-label={`${texts.shell.account}: ${name}`}
          class={cx(
            "flex items-center gap-2.5 text-left hover:bg-hover aria-expanded:bg-hover",
            look === "full" ? "h-10 w-full px-1.5 touch:h-11" : "size-(--control-h) justify-center",
          )}
        >
          <span aria-hidden="true" class="grid size-6 shrink-0 place-items-center rounded-full bg-accent-soft text-2xs font-semibold text-accent">
            {initials}
          </span>
          {look === "full" && (
            <>
              <span class="min-w-0 flex-1 leading-4">
                <span class="block truncate font-medium">{name}</span>
                <span class="block truncate text-xs text-ink-2">{email}</span>
              </span>
              <Icon name="chevrons-up-down" class="text-ink-2" />
            </>
          )}
        </Button>
      )}
    </Menu>
  );
}
