import { useLayoutEffect, useRef } from "preact/hooks";

/**
 * Keeps the focus in a part of the page when what had it is gone, such as a deleted
 * row: otherwise the keyboard would start at the top again. Goes on an element with
 * tabIndex={-1}.
 */
export function useKeepFocus<E extends HTMLElement>() {
  const element = useRef<E>(null);
  const hasFocus = useRef(false);
  useLayoutEffect(() => {
    if (hasFocus.current && document.activeElement === document.body) element.current?.focus({ preventScroll: true });
  });
  return {
    ref: element,
    tabIndex: -1,
    onFocusIn: () => void (hasFocus.current = true),
    onFocusOut: (event: FocusEvent) => void (hasFocus.current = event.relatedTarget === null),
  };
}
