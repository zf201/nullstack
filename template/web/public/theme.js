// Applies the theme that was chosen in the app before the page is painted. It is a
// file because the Content-Security-Policy forbids scripts inside the page.
// src/lib/theme.ts stores the choice.
try {
  const theme = localStorage.getItem("theme");
  if (theme === "light" || theme === "dark") document.documentElement.dataset.theme = theme;
} catch {
  // Without storage the system decides.
}
