import { useLocation } from "preact-iso";
import { useId, useMemo, useState } from "preact/hooks";
import { activeShortcuts, isComposing } from "../lib/shortcuts";
import { texts } from "../lib/texts";
import { isDark, setTheme } from "../lib/theme";
import { Icon } from "../ui/Icon";
import type { IconName } from "../ui/icons";
import { Input } from "../ui/Input";
import { Kbd } from "../ui/Kbd";
import { Option, useListbox } from "../ui/listbox";
import { Modal } from "../ui/Modal";
import type { NavItem } from "./AppShell";

type Entry = { group: string; label: string; icon: IconName; keys?: string; run: () => void };

/**
 * Finds a page or an action by its name, on ⌘K. It lists the pages of src/nav.ts and
 * every Button on the page that has a shortcut. AppShell opens it.
 *
 * @example
 * {isOpen && <GoTo nav={nav} onClose={() => setIsOpen(false)} />}
 */
export function GoTo({ nav, onClose }: { nav: readonly NavItem[]; onClose: () => void }) {
  const listId = useId();
  const { route } = useLocation();
  const [text, setText] = useState("");
  const [shortcuts] = useState(() => activeShortcuts().filter(({ label }) => label !== ""));
  const [dark] = useState(isDark);

  const found = useMemo(() => {
    const { pages, actions, lightTheme, darkTheme } = texts.goTo;
    const all: Entry[] = [
      ...nav.map(({ href, label, icon }) => ({ group: pages, label, icon, run: () => route(href) })),
      ...shortcuts.map(({ label, keys, run }) => ({ group: actions, label, icon: "plus" as const, keys, run })),
      { group: actions, label: dark ? lightTheme : darkTheme, icon: dark ? "sun" : "moon", run: () => setTheme(dark ? "light" : "dark") },
    ];
    return all.filter(({ label }) => label.toLowerCase().includes(text.trim().toLowerCase()));
  }, [nav, route, shortcuts, dark, text]);
  const listbox = useListbox(listId, true, found);

  return (
    <Modal label={texts.goTo.title} onClose={onClose} class="mt-[12vh]! w-[min(440px,calc(100vw-32px))] rounded-xl border border-line p-1">
      {(close) => {
        const choose = (entry: Entry | undefined) => {
          if (!entry) return;
          close();
          entry.run();
        };
        return (
          <>
            <Input
              {...listbox.field}
              icon="search"
              aria-label={texts.goTo.title}
              placeholder={texts.goTo.placeholder}
              value={text}
              onValue={setText}
              onKeyDown={(event) => {
                if (isComposing(event) || listbox.move(event)) return;
                if (event.key !== "Enter") return;
                event.preventDefault(); // or the same key would send the form that opens
                choose(found[listbox.active]);
              }}
              class="py-1 [&_input]:border-transparent! [&_input]:outline-none"
            />
            <div id={listId} role="listbox" aria-label={texts.goTo.title} class="max-h-[50dvh] overflow-y-auto border-t border-line pt-1">
              {found.map((entry, i) => (
                <div key={`${entry.group} ${entry.label}`} role="presentation">
                  {entry.group !== found[i - 1]?.group && (
                    <p aria-hidden="true" class="px-2.5 pt-2 pb-1 text-2xs font-medium tracking-[0.04em] text-ink-2 uppercase">
                      {entry.group}
                    </p>
                  )}
                  <Option {...listbox.option(i)} onChoose={() => choose(entry)}>
                    <Icon name={entry.icon} class="text-ink-2" />
                    <span class="min-w-0 flex-1 truncate">{entry.label}</span>
                    {entry.keys && <Kbd keys={entry.keys} />}
                  </Option>
                </div>
              ))}
            </div>
            <p role="status" class={found.length === 0 ? "p-2 text-ink-2" : "sr-only"}>
              {found.length === 0 ? texts.goTo.noMatch(text) : texts.picker.results(found.length)}
            </p>
          </>
        );
      }}
    </Modal>
  );
}
