import { remember } from "./storage";
import { createStore } from "./store";

export type Theme = "light" | "dark" | "system";

const key = "theme"; // public/theme.js reads it when the page loads

const chosen = document.documentElement.dataset.theme;
const theme = createStore<Theme>(chosen === "light" || chosen === "dark" ? chosen : "system");

/** What the reader has chosen. To know whether the page is dark, use isDark. */
export const useTheme = () => theme.use();

/** Changes the colours at once, and keeps the choice for this browser. The colours are in styles.css. */
export function setTheme(next: Theme) {
  const root = document.documentElement;
  if (next === "system") delete root.dataset.theme;
  else root.dataset.theme = next;
  remember(key, next === "system" ? null : next);
  theme.set(next);
}

/** Reports whether the page is dark now, by choice or because the system is. */
export function isDark(): boolean {
  return theme.get() === "dark" || (theme.get() === "system" && matchMedia("(prefers-color-scheme: dark)").matches);
}
