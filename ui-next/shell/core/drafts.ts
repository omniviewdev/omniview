// What a person has typed that no tab holds: a dialog, a sheet, a form of a window or of a page's own store. The window tells the host of it with its tabs' drafts, and the host asks before a
// close or a quit loses it. Only input that is worth a question is held: not an empty form, nor one as it opened.

/**
 * A draft as the host is told of it (`window.UnsavedTab`). `plugin`: the plugin whose end drops it, empty for one that outlives its plugin's. `owner`: the plugin of the page that a form of another plugin is on, whose end drops it too.
 * `kept`: the window keeps the text for a new load of the plugin too (`keptDrafts.ts`), so that only an end that takes the plugin away loses it, not one after which it runs again. `stays`: the window keeps it for as long as its plugin's load, so a new load
 * of the page's plugin, another, takes nothing of it.
 */
export type UnsavedDraft = {
  readonly id: string;
  readonly title: string;
  readonly plugin: string;
  readonly owner?: string | undefined;
  readonly kept?: boolean | undefined;
  readonly stays?: boolean | undefined;
};

/** One of the held drafts. `tab`: the tab whose page it is typed in, where it is typed in one. */
type Held = {
  readonly title: string;
  readonly plugin: string;
  readonly tab: string | undefined;
  readonly kept: KeptText | undefined;
};

/** Of a text that the window keeps (`keptDrafts.ts`): the plugin of the page it was typed on, and whether a new load of its plugin gets it (`UnsavedDraft.kept`). */
export type KeptText = { readonly owner: string; readonly outlasts: boolean };

/** What the window holds beside its tabs, each by its id. A window is a page of its own, so this is one window's. */
const held = new Map<string, Held>();
const listeners = new Set<() => void>();
/** Calls `listener` in the commit that changes what is held, so it writes no React state and no store. Returns the function that stops it. */
export function watchDrafts(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

const changed = (): void => {
  for (const listener of [...listeners]) {
    listener();
  }
};

/** How the host is told the id of a held draft. */
export const keyOf = (id: string): string => `held:${id}`;

/** Holds a draft, or says it anew, under `id`. `plugin` and `tab` as `Held` and `UnsavedDraft` say them. `kept`: for a text that the window keeps. Returns the function that lets it go. */
export function holdDraft(
  id: string,
  title: string,
  plugin = '',
  tab?: string,
  kept?: KeptText,
): () => void {
  const key = keyOf(id);
  const was = held.get(key);
  if (was?.title !== title || was.plugin !== plugin || was.tab !== tab) {
    held.set(key, { title, plugin, tab, kept });
    changed();
  }

  return () => {
    if (held.delete(key)) {
      changed();
    }
  };
}

let owners = 0;

/** An id that no other draft of the window has, also one of another React root. */
export function draftId(): string {
  owners += 1;
  return `own-${String(owners)}`;
}

/** The one draft of something that is no component (a model, a store): holds it under the title it is given, and lets it go when it is given none. */
export function draftHold(): (title: string | undefined) => void {
  const id = draftId();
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

/**
 * The held drafts, without those that a tab of `tabs` speaks for: its page says itself that it is unsaved, and one question is asked about it. A tab speaks only for drafts that end with the plugin it names. `ownerOf`: the plugin of a tab's page. A kept text
 * is spoken for by no tab, and its page is the one it was typed on, whatever the tab shows now.
 */
export const heldDrafts = (
  tabs: readonly UnsavedDraft[] = [],
  ownerOf: (tab: string) => string | undefined = () => undefined,
): readonly UnsavedDraft[] =>
  [...held].flatMap(([id, { title, plugin, tab, kept }]) => {
    if (
      kept === undefined &&
      plugin !== '' &&
      tabs.some((one) => one.id === tab && one.plugin === plugin)
    ) {
      return [];
    }

    const owner = kept?.owner ?? (plugin === '' || tab === undefined ? undefined : ownerOf(tab));
    return [
      {
        id,
        title,
        plugin,
        ...(owner === undefined || owner === plugin ? {} : { owner }),
        ...(kept === undefined ? {} : { stays: true }),
        ...(kept?.outlasts === true ? { kept: true } : {}),
      },
    ];
  });

const tabsHolding = (keeping: boolean): ReadonlySet<string> =>
  new Set(
    [...held.values()].flatMap(({ plugin, tab, kept }) =>
      plugin === '' || tab === undefined || (kept !== undefined) !== keeping ? [] : [tab],
    ),
  );

/** The tabs whose pages hold a form of a plugin with typed text that goes with the form. */
export const tabsWithForms = (): ReadonlySet<string> => tabsHolding(false);

/** The tabs for which the window keeps a form's typed text, which a move within the tab does not lose. */
export const tabsKeeping = (): ReadonlySet<string> => tabsHolding(true);

/** How long a yes stands: what it was asked for stops what runs first, and then loads the plugin again. */
const AGREED_MS = 120_000;
const agreed = new Set<string>();

/** A person agreed to lose these, named as the host was told of them (a tab by its id). A tab speaks for the forms in its page. */
export function agreeDrafts(ids: readonly string[]): void {
  const all = [
    ...ids,
    ...[...held].flatMap(([key, { tab }]) => (tab !== undefined && ids.includes(tab) ? [key] : [])),
  ];
  for (const id of all) {
    agreed.add(id);
  }

  setTimeout(() => {
    for (const id of all) {
      agreed.delete(id);
    }
  }, AGREED_MS);
}

/** Whether a person agreed to lose this draft. A yes is for one loss: what is typed under the same id afterwards was not asked about. */
export const takeAgreed = (id: string): boolean => agreed.delete(id);

const lostListeners = new Set<(plugin: string, name: string | undefined) => void>();
const losing = new Set<string>();

/** Calls `listener` when typed text of a plugin in development was dropped without a question (`draftLost`). Returns the function that stops it. */
export function watchLostDrafts(
  listener: (plugin: string, name: string | undefined) => void,
): () => void {
  lostListeners.add(listener);
  return () => {
    lostListeners.delete(listener);
  };
}

/** A plugin in development loaded again over typed text. All that one step of the window drops is told once. `name`: what the load that held it was called, where its caller knows. */
export function draftLost(plugin: string, name?: string): void {
  if (!losing.has(plugin)) {
    losing.add(plugin);
    queueMicrotask(() => {
      losing.delete(plugin);
      for (const listener of [...lostListeners]) {
        listener(plugin, name);
      }
    });
  }
}

/**
 * Tells the host what the window holds unsaved, the tabs' drafts first: at the start too, for a page that loaded again holds nothing of the one before it, and after each change (`report` for a
 * change of the tabs). One word is on its way at a time, so that they arrive in order, each says what there is when it leaves, and what the host did not take is said again at the next change.
 */
export function reportDrafts(
  send: (drafts: readonly UnsavedDraft[]) => Promise<unknown>,
  tabs: () => readonly UnsavedDraft[] = () => [],
  /** `ownerOf` of `heldDrafts`, and what else `send` says, so that a change of it alone is told too. */
  window: {
    readonly ownerOf?: (tab: string) => string | undefined;
    readonly beside?: () => string;
  } = {},
) {
  let said: string | undefined;
  let word = Promise.resolve();
  const report = (): void => {
    word = word
      .then(async () => {
        const unsaved = tabs();
        const drafts = [...unsaved, ...heldDrafts(unsaved, window.ownerOf)];
        const text = JSON.stringify(drafts) + (window.beside?.() ?? '');
        if (text !== said) {
          await send(drafts);
          said = text;
        }
      })
      .catch((error: unknown) => {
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
