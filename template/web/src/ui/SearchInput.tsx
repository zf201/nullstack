import { useEffect, useRef, useState } from "preact/hooks";
import { useShortcut } from "../lib/shortcuts";
import { Input } from "./Input";
import { Kbd } from "./Kbd";

export const searchDelay = 300; // milliseconds without typing

type SearchInputProps = {
  value: string;
  /** Called with the new search once typing pauses. */
  onSearch: (search: string) => void;
  /** Says what is searched, and names the field: "Search customers". */
  placeholder: string;
  busy?: boolean;
  class?: string;
};

/**
 * Searches while somebody types. The key "/" leads to it. ListPage has one already.
 *
 * @example
 * <SearchInput value={search} onSearch={setSearch} placeholder="Search orders" />
 */
export function SearchInput({ value, onSearch, placeholder, busy, class: className }: SearchInputProps) {
  const element = useRef<HTMLInputElement>(null);
  const [text, setText] = useState(value);
  // The value that this input knows of. Another one comes from outside, such as
  // from the Back button, and replaces the text.
  const known = useRef(value);
  const search = useRef(onSearch);
  search.current = onSearch;
  useShortcut("/", () => element.current?.focus());

  useEffect(() => {
    if (value === known.current) return;
    known.current = value;
    setText(value);
  }, [value]);

  useEffect(() => {
    const next = text.trim();
    if (next === known.current) return;
    const send = () => {
      known.current = next;
      search.current(next);
    };
    if (next === "") return send(); // cleared, so there is nothing to wait for
    const timer = setTimeout(send, searchDelay);
    return () => clearTimeout(timer);
  }, [text]);

  return (
    <Input
      type="search"
      icon="search"
      busy={busy}
      end={<Kbd keys="/" />}
      aria-label={placeholder}
      aria-keyshortcuts="/"
      placeholder={placeholder}
      maxLength={254}
      inputRef={element}
      value={text}
      onValue={setText}
      class={className}
    />
  );
}
