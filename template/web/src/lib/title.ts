import { useEffect } from "preact/hooks";

/** Sets the title of the browser tab. Every page calls it. */
export function useTitle(title: string) {
  useEffect(() => {
    document.title = title;
  }, [title]);
}
