import { useEffect } from "preact/hooks";
import { appName } from "./app";

/** Sets the title of the browser tab. ListPage and DetailPage do it; other pages call it. */
export function useTitle(title: string) {
  useEffect(() => {
    document.title = title ? `${title} · ${appName}` : appName;
  }, [title]);
}
