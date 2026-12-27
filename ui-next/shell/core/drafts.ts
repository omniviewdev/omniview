// What a person has typed that no tab holds: a dialog, a sheet, a form of a window or of a page's own store. The window tells the host of it with its tabs' drafts, and the host asks before a
// close or a quit loses it. Only input that is worth a question is held: not an empty form, nor one as it opened.

/** A draft as the host is told of it (`window.UnsavedTab`). `plugin`: the plugin whose end drops it, empty for one that outlives its plugin's. */
export type UnsavedDraft = { readonly id: string; readonly title: string; readonly plugin: string };

/** What the window holds beside its tabs: each title by its id. A window is a page of its own, so this is one window's. */
const held = new Map<string, string>();
const listeners = new Set<() => void>();
const changed = (): void => {
  for (const listener of [...listeners]) {
    listener();
  }
};

/** Holds a draft, or says its title anew, under `id`. Returns the function that lets it go. */
export function holdDraft(id: string, title: string): () => void {
  const key = `held:${id}`;
  if (held.get(key) !== title) {
    held.set(key, title);
    changed();
  }

  return () => {
    if (held.delete(key)) {
      changed();
    }
  };
}

let owners = 0;

/** The one draft of something that is no component (a model, a store): holds it under the title it is given, and lets it go when it is given none. */
export function draftHold(): (title: string | undefined) => void {
  owners += 1;
  const id = `own-${String(owners)}`;
  let release: (() => void) | undefined;
  return (title) => {
    if (title === undefined) {
      release?.();
      release = undefined;
    } else {
      release = holdDraft(id, title);
    }
  };
}

/** The tabs whose draft outlives their plugin: an end of the plugin's process does not drop it, so the host is not told the plugin with it. */
const lasting = new Set<string>();

export function lastingTabDraft(tabId: string): () => void {
  lasting.add(tabId);
  changed();
  return () => {
    if (lasting.delete(tabId)) {
      changed();
    }
  };
}

export const outlivesPlugin = (tabId: string): boolean => lasting.has(tabId);

export const heldDrafts = (): readonly UnsavedDraft[] => [...held].map(([id, title]) => ({ id, title, plugin: '' }));

/**
 * Tells the host what the window holds unsaved, the tabs' drafts first: at the start too, for a page that loaded again holds nothing of the one before it, and after each change (`report` for a
 * change of the tabs). One word is on its way at a time, so that they arrive in order, each says what there is when it leaves, and what the host did not take is said again at the next change.
 */
export function reportDrafts(send: (drafts: readonly UnsavedDraft[]) => Promise<unknown>, tabs: () => readonly UnsavedDraft[] = () => []) {
  let said: string | undefined;
  let word = Promise.resolve();
  const report = (): void => {
    word = word.then(async () => {
      const drafts = [...tabs(), ...heldDrafts()];
      const text = JSON.stringify(drafts);
      if (text !== said) {
        await send(drafts);
        said = text;
      }
    }).catch((error: unknown) => {
      console.warn('[window] the unsaved changes could not be told', error);
    });
  };

  listeners.add(report);
  report();
  return {
    report,
    /** Settles once what was reported so far is told. */
    told: async () => word,
    stop: (): void => {
      listeners.delete(report);
    },
  };
}
