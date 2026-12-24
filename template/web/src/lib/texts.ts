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
  problem: {
    noConnection: "Could not reach the server. Check your connection and try again.",
    server: "Something went wrong on the server. Please try again later.",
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
