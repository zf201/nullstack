// What jsdom lacks of a browser: dialogs, popovers and a few measures. Only what
// the components use, and only so far that their tests are true: that the page
// behind a dialog is out of reach, for example, cannot be tested here.

const openers = new WeakMap<Element, Element | null>();

function remember(element: Element) {
  openers.set(element, document.activeElement);
}

function giveFocusBack(element: HTMLElement) {
  const opener = openers.get(element);
  if (opener instanceof HTMLElement && (element.contains(document.activeElement) || document.activeElement === document.body)) opener.focus();
}

HTMLDialogElement.prototype.showModal = function () {
  remember(this);
  this.open = true;
  this.querySelector<HTMLElement>("button, input, a")?.focus();
};
HTMLDialogElement.prototype.close = function () {
  if (!this.open) return;
  this.open = false;
  giveFocusBack(this);
  setTimeout(() => this.dispatchEvent(new Event("close")));
};

// Preact finds the name of an event by its handler on the element.
for (const handler of ["onbeforetoggle", "ontoggle"]) if (!(handler in HTMLElement.prototype)) Object.assign(HTMLElement.prototype, { [handler]: null });

const shown = new WeakSet<Element>();
const toggled = (type: string, newState: string) => Object.assign(new Event(type), { newState });

HTMLElement.prototype.showPopover = function () {
  if (shown.has(this)) return;
  remember(this);
  this.dispatchEvent(toggled("beforetoggle", "open"));
  shown.add(this);
  this.style.display = "block"; // the style sheet of jsdom hides every popover
  setTimeout(() => this.dispatchEvent(toggled("toggle", "open")));
};
HTMLElement.prototype.hidePopover = function () {
  if (!shown.has(this)) return;
  this.dispatchEvent(toggled("beforetoggle", "closed"));
  shown.delete(this);
  this.style.display = "";
  giveFocusBack(this);
  setTimeout(() => this.dispatchEvent(toggled("toggle", "closed")));
};
document.addEventListener("click", (event) => {
  const id = event.target instanceof Element && event.target.closest("[popovertarget]")?.getAttribute("popovertarget");
  const popover = id && document.getElementById(id);
  if (!popover) return;
  if (shown.has(popover)) popover.hidePopover();
  else popover.showPopover();
});

window.ResizeObserver = class {
  observe() {}
  unobserve() {}
  disconnect() {}
};
Element.prototype.getAnimations = () => [];
Element.prototype.scrollIntoView = () => {};
window.scrollTo = () => {};
window.matchMedia = (media) => Object.assign(new EventTarget(), { media, matches: false }) as MediaQueryList;

export {};
