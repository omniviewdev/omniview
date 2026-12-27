// The typed text that the window keeps for a plugin (`useDraft`), so that what draws it may go and come back: another section or tab of a page, a tab that is hidden, a view that is drawn again, a new load of its plugin. It is in memory only: a window that
// closes loses it, and says so first (`drafts.ts`). Nothing of it is written anywhere or told to anyone; the host is told only its title, to ask before an end loses it.

import { draftId, holdDraft } from './drafts';

/** The most JSON that the window keeps of all values together, in characters: beyond it a value is held and not kept. */
export const KEPT_IN_ALL = 8_388_608;

/** Whose a kept text is and where it was typed: what drops it. `tab`: none for a form that is in no tab. `owner`: the plugin of the page. `page`: the place in the tab. `offer`: the contribution, for a form of one. */
export type KeptAt = {
  readonly plugin: string;
  readonly owner: string;
  readonly offer: string | undefined;
  readonly tab: string | undefined;
  readonly page: string;
  readonly connection: string | undefined;
};

export type Kept = KeptAt & {
  /** The value as JSON: what a new load of the plugin reads. None for a value that is not kept: it goes with the forms that show it, and is held as `useUnsaved` holds. */
  readonly text: string | undefined;
  /** The value as `by` reads it, so that it is the same object while nothing changes it. */
  readonly value: unknown;
  /** The load of the plugin that read or wrote `value`. */
  readonly by: AbortSignal;
  /** `by` can make nothing of the text. */
  readonly unreadable?: boolean;
  /** What a question calls it: the form's title, the thing it is for, and where. */
  readonly name: string;
  /** The form that wrote it last. */
  readonly writer: string;
};

const kept = new Map<string, Kept & { readonly id: string; readonly release: () => void }>();
const listeners = new Set<() => void>();
/** The forms that are drawn for each key, hidden ones too: each by the id of its component. */
const forms = new Map<string, Set<string>>();

export function watchKept(listener: () => void): () => void {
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

/** A form of `key` is drawn. Answers how many are, and what says that this one is gone and answers how many are left. */
export function mountForm(key: string, writer: string): { readonly count: number; readonly leave: () => number } {
  const own = forms.get(key) ?? new Set();
  forms.set(key, own.add(writer));
  return {
    count: own.size,
    leave: () => {
      own.delete(writer);
      if (own.size === 0 && forms.get(key) === own) {
        forms.delete(key);
      }

      return own.size;
    },
  };
}

export const formDrawn = (key: string, writer: string): boolean => forms.get(key)?.has(writer) === true;

export const formsOf = (key: string): number => forms.get(key)?.size ?? 0;

export const keptDraft = (key: string): Kept | undefined => kept.get(key);

/** The characters of JSON that are kept beside those of `key`. */
export const keptBeside = (key: string): number => [...kept].reduce((sum, [each, { text }]) => (each === key ? sum : sum + (text?.length ?? 0)), 0);

/** The draft of `key` with the value as the load `by` reads it: `parse` is asked once for each load, and not at all for the load that wrote it. */
export function readKept(key: string, by: AbortSignal, parse: (json: unknown) => unknown): Kept | undefined {
  const draft = kept.get(key);
  if (draft === undefined || draft.by === by) {
    return draft;
  }

  // A cache of what this load makes of the text, so nothing is told of it. What is not kept is its own load's alone.
  let value: unknown;
  try {
    value = draft.text === undefined ? undefined : parse(JSON.parse(draft.text));
  } catch {
    value = undefined;
  }

  const read = { ...draft, value, by, unreadable: value === undefined };
  kept.set(key, read);
  return read;
}

/** Keeps a value under `key`, held as a draft of the window, until it is dropped. The name it had first stays: it says where it was typed. */
export function keepDraft(key: string, next: Kept): void {
  const was = kept.get(key);
  const id = was?.id ?? draftId();
  const name = was?.name ?? next.name;
  const keeps = next.text !== undefined;
  let release = was?.release;
  if (was === undefined || (was.text !== undefined) !== keeps) {
    was?.release();
    release = holdDraft(id, name, next.plugin, next.tab, keeps ? next.owner : undefined);
  }

  kept.set(key, { ...next, name, id, release: release! });
  changed();
}

export function dropDraft(key: string): void {
  const was = kept.get(key);
  if (was && kept.delete(key)) {
    was.release();
    changed();
  }
}

export function dropDrafts(which: (draft: Kept) => boolean): void {
  let any = false;
  for (const [key, draft] of kept) {
    if (which(draft)) {
      kept.delete(key);
      draft.release();
      any = true;
    }
  }

  if (any) {
    changed();
  }
}

export const anyKept = (which: (draft: Kept) => boolean): boolean => [...kept.values()].some(which);

// A page that changes its own parameters (`setParams`: a step, a sheet, a filter) is the same place for what is typed on it: by tab and page key, the key it was gone to with.
const places = new Map<string, Map<string, string>>();

/** Where a text typed in `tab` on the page of `key` is kept. */
export const placeIn = (tab: string, key: string): string => places.get(tab)?.get(key) ?? key;

/** The page of `tab` moved itself from the key `from` to `to`. */
export function samePlace(tab: string, from: string, to: string): void {
  if (from !== to) {
    let own = places.get(tab);
    if (own === undefined) {
      places.set(tab, own = new Map());
    }

    own.set(to, placeIn(tab, from));
  }
}

/** Lets go of what was kept for the tabs that are no longer open. */
export function forgetTabs(open: readonly string[]): void {
  for (const tab of places.keys()) {
    if (!open.includes(tab)) {
      places.delete(tab);
    }
  }

  dropDrafts((draft) => draft.tab !== undefined && !open.includes(draft.tab));
}

/** What was typed for a connection goes with it: a removal, or a move to another target, where the same page is another object. */
export const dropConnectionDrafts = (plugin: string, connection: string): void => {
  dropDrafts((draft) => draft.owner === plugin && draft.connection === connection);
};

/** What a question about closing a tab calls the texts that are kept for it. */
export const keptNames = (tab: string): readonly string[] => [...kept.values()].flatMap((draft) => (draft.tab === tab && draft.text !== undefined ? [draft.name] : []));
