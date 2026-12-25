// The texts of ui/, layouts/ and lib/ in one place, so that they can be translated.
// Texts of a feature stay in the feature.

/** Decides how dates and numbers are written. */
export const locale = "en-GB";

export const texts = {
  actions: "Actions",
  actionsFor: (name: string) => `Actions for ${name}`,
  cancel: "Cancel",
  clear: "Clear",
  close: "Close",
  dismiss: "Dismiss",
  loading: "Loading…",
  optional: "(optional)",
  tryAgain: "Try again",

  days: {
    today: (time: string) => `Today, ${time}`,
    yesterday: (time: string) => `Yesterday, ${time}`,
  },
  discard: {
    title: "Discard your changes?",
    text: "What you typed is not saved.",
    confirm: "Discard",
    cancel: "Keep editing",
  },
  delete: {
    title: (name: string) => `Delete ${name}?`,
    text: "This cannot be undone.",
    confirm: (noun: string) => `Delete ${noun}`,
    done: (name: string) => `${name} was deleted`,
    failed: (name: string) => `${name} could not be deleted.`,
  },
  form: {
    changedByOthers: (value: string) => `Somebody else changed this${value ? ` to “${value}”` : ""}. Saving replaces it.`,
    incomplete: "is not complete",
    isRequired: "is required",
    noAmount: (example: string) => `must be an amount such as ${example}, without separators between thousands`,
    noNumber: "must be a number",
    noWhole: "must be a whole number, with digits only, such as 1200",
    reload: "Load the newer version",
    reloaded: "This is the newer version, with what you typed.",
  },
  goTo: {
    title: "Go to",
    button: "Go to…",
    placeholder: "Go to a page or an action…",
    pages: "Pages",
    actions: "Actions",
    noMatch: (text: string) => `Nothing matches “${text}”.`,
    lightTheme: "Switch to light theme",
    darkTheme: "Switch to dark theme",
  },
  couldNotLoad: (what: string) => `${what} could not be loaded`,
  list: {
    clearFilters: "Clear filters",
    loadMore: "Load more",
    noMatch: (noun: string, search: string) => (search ? `No ${noun} match “${search}”` : `No ${noun} match these filters`),
    noMatchHint: "Try another search, or clear the filters.",
    clearSearch: "Clear search",
    search: (noun: string) => `Search ${noun}`,
    showing: (count: number) => `Showing ${count}`,
  },
  notFound: {
    title: "Page not found",
    text: "The address may be wrong, or the page was removed.",
    home: "Go to the start",
  },
  picker: {
    clear: "Clear the choice",
    failed: "Could not search. Press Enter to try again.",
    noMatch: (text: string) => (text ? `No results for “${text}”.` : "There is nothing to choose from yet."),
    results: (count: number) => (count === 1 ? "1 result" : `${count} results`),
    searching: "Searching…",
  },
  page: "This page",
  pageBroke: "This page could not be shown",
  problem: {
    again: "Try again, or open another page.",
    invalid: "Validation failed",
    noConnection: "Could not reach the server. Check your connection and try again.",
    server: "Something went wrong on the server. Please try again later.",
    signedOut: "You are not signed in.",
    timeout: "The server did not answer in time. If you were saving, look whether it worked.",
    unexpected: "The server gave an unexpected answer. Please try again later.",
  },
  shell: {
    account: "Account",
    collapse: "Collapse sidebar",
    expand: "Expand sidebar",
    navigation: "Navigation",
    openNavigation: "Open navigation",
    signedOut: "Not signed in",
    skip: "Skip to content",
    theme: "Theme",
    themes: { light: "Light", dark: "Dark", system: "System" },
  },
};
