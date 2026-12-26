/** Keeps a choice of this browser. Without storage it lasts until the page is left. */
export const remember = (name: string, value: string | null) => write(() => localStorage, name, value);
/** What remember has kept, or null. */
export const remembered = (name: string): string | null => read(() => localStorage, name);

/** The same for this tab only, until it is closed. */
export const rememberInTab = (name: string, value: string | null) => write(() => sessionStorage, name, value);
/** What rememberInTab has kept, or null. */
export const rememberedInTab = (name: string): string | null => read(() => sessionStorage, name);

// Private windows of some browsers refuse storage, already when it is named.

function write(storage: () => Storage, name: string, value: string | null) {
  try {
    if (value === null) storage().removeItem(name);
    else storage().setItem(name, value);
  } catch {
    // The page works without.
  }
}

function read(storage: () => Storage, name: string): string | null {
  try {
    return storage().getItem(name);
  } catch {
    return null;
  }
}
