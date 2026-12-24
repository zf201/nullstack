import { useEffect, useState } from "preact/hooks";

/**
 * State of the whole page that is changed from outside a component, such as the
 * toasts. Everything else belongs in useState, or in the address with useFilters.
 */
export function createStore<T>(initial: T) {
  let value = initial;
  const listeners = new Set<(value: T) => void>();

  return {
    get: () => value,
    set(next: T) {
      value = next;
      listeners.forEach((listener) => listener(value));
    },
    use(): T {
      const [current, setCurrent] = useState(value);
      useEffect(() => {
        const listener = (next: T) => setCurrent(() => next);
        listener(value); // it may have changed since the first render
        listeners.add(listener);
        return () => void listeners.delete(listener);
      }, []);
      return current;
    },
  };
}
