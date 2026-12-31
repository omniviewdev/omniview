import { draftHold } from '../core/drafts';
import type { Binding, Saved, SignIn, Target, TestResult } from './types';
import { holdsUser, keyOf, type Asked } from './model';
import type { Refused } from './parts/refusal';
import { addListener, tellAll } from '../../listen';

// What a person has open and has typed, above the layout: it stays while the page is not drawn (another tab is on screen), for as long as the window lives. A typed secret is held here and nowhere else, and is dropped with its draft.

export type Step = 'type' | 'address' | 'test' | 'use';

/** `from`: the source that was open, or whose card or row gets the focus back. `native`: a plugin that takes no source, opened in the Workbench. */
export type View =
  | { readonly kind: 'overview'; readonly from?: string | undefined }
  | { readonly kind: 'wizard' }
  | { readonly kind: 'source'; readonly key: string }
  | { readonly kind: 'native'; readonly plugin: string }
  | { readonly kind: 'found'; readonly key: string };

/** A test that runs or ran: `result` is absent while it runs, and after a refusal, which `refused` says in the host's words. */
export type Tried = {
  readonly asked: Asked;
  readonly running: boolean;
  readonly result?: TestResult | undefined;
  readonly refused?: string | undefined;
};

/** `none`, `saved:<credential id>` or `new:<credential type>`. */
export type SignInChoice = string;

export type Draft = {
  /** The key of the product, and empty while none is chosen. */
  readonly product: string;
  readonly step: Step;
  readonly name: string;
  readonly values: ReadonlyMap<string, string>;
  readonly signIn: SignInChoice;
  /** What the form was filled from, for a draft of something that was found. */
  readonly from?: string | undefined;
  /** What was found that it is a draft of: its keys, and its address where one is known. */
  readonly found?: { readonly keys: readonly string[]; readonly address: string } | undefined;
  /** What it held when it was filled ([typedIn]), until a test is made of it: the same still, it holds nothing of a person's. */
  readonly filled?: string | undefined;
  /** The draft as it started: what a close would lose is what differs from it, also after a test. Absent: it started empty. */
  readonly started?: Draft | undefined;
  /** What is ticked was chosen, by the person or by what asked for the source, none included: it is not what a product starts with. */
  readonly ticked?: boolean | undefined;
  /** The address field was left: from then on what is wrong with what it holds is said. */
  readonly left?: boolean | undefined;
  /** The fields of a sign-in that is typed now. */
  readonly material: ReadonlyMap<string, string>;
  readonly tried?: Tried | undefined;
  readonly precheck?: Refused | undefined;
  /** The connections that will read the source, by their keys. */
  readonly share: ReadonlySet<string>;
  readonly saving: boolean;
  /** Why the save did not happen, in the host's words. */
  readonly refused?: string | undefined;
};

/** What a person could have changed of a draft, as one text. */
export const typedIn = ({ product, name, values, signIn, material, share }: Draft): string =>
  JSON.stringify([product, name, filledOf(values), signIn, filledOf(material), [...share].sort()]);

/** The fields that hold something: an emptied one, or a switch that is off, holds what one nobody touched does. */
const filledOf = (fields: ReadonlyMap<string, string>): ReadonlyArray<readonly [string, string]> =>
  [...fields]
    .filter(([, value]) => value !== '' && value !== 'false')
    .sort(([a], [b]) => a.localeCompare(b));

export const NEW_DRAFT: Draft = {
  product: '',
  step: 'type',
  name: '',
  values: new Map(),
  signIn: '',
  material: new Map(),
  share: new Set(),
  saving: false,
};

/** A draft that holds nothing of a person's yet: what it starts with is no change of theirs. */
export const startOfDraft = (draft: Draft): Draft => ({
  ...draft,
  filled: typedIn(draft),
  started: { ...draft, started: undefined },
});

/** Whether a draft holds something that is not as it started. An emptied name is nothing typed. */
const isTyped = (draft: Draft): boolean => {
  const start = draft.started ?? NEW_DRAFT;
  return (
    typedIn(draft.name.trim() === '' ? { ...draft, name: start.name } : draft) !== typedIn(start)
  );
};

/** A change of a saved source that is not saved yet. */
export type Edit = {
  readonly key: string;
  readonly name: string;
  readonly values: ReadonlyMap<string, string>;
  readonly slot: string;
  /** What it held when it was opened ([typedInEdit]). */ readonly opened?: string | undefined;
  readonly tried?: Tried | undefined;
  readonly precheck?: Refused | undefined;
  readonly left?: boolean | undefined;
};

/** What a person could have changed of a saved source, as one text. */
export const typedInEdit = ({ name, values, slot }: Edit): string =>
  JSON.stringify([name, filledOf(values), slot]);

/** What a binding calls the connection, as it is saved; empty for none. */
export const savedName = (binding: Binding | undefined, input: string): string =>
  nameIn(binding?.values ?? [], input);

/** One of the names that a binding holds or is to hold; empty for none. */
export const nameIn = (values: Binding['values'], input: string): string =>
  values.find((each) => each.name === input)?.value ?? '';

/** What a connection is called in a source, typed and not saved. */
export type TypedName = {
  readonly value: string;
  /** What was saved as it was first typed. */
  readonly over: string;
  /** What the window calls it when it asks. */
  readonly title: string;
};
/** By what is named. */
export type TypedNames = ReadonlyMap<string, TypedName>;

/** A connection that reads a source, as the key of what is typed of it. */
export const bindingKey = (provider: Target, datasource: string, about: Target): string =>
  JSON.stringify([keyOf(provider), datasource, keyOf(about)]);

export type Tab = 'sources' | 'coverage';

export type PageState = {
  readonly tab: Tab;
  /** The cell of Coverage that is open, by its connection's key and its kind; and what its search holds. */
  readonly cell: { readonly about: string; readonly kind: string } | undefined;
  readonly find: string;
  readonly view: View;
  readonly draft: Draft | undefined;
  /** The changes of saved sources that are not saved, by their keys: each stays until it is saved or given up. */
  readonly edits: ReadonlyMap<string, Edit>;
  /** By [bindingKey]: each stays until it is saved, or its field is gone (`names.ts`). */
  readonly names: ReadonlyMap<string, TypedNames>;
  /** The connection whose binding was changed last: a page opened meanwhile reads it again. */
  readonly rebound: { readonly about: Target } | undefined;
  /** The last test of each saved source made in this window, by its key. */
  readonly tests: ReadonlyMap<string, Tried>;
  /** The ids of sources that were saved after a test that failed. */
  readonly untested: ReadonlySet<string>;
  readonly search: string;
};

export type PageStore = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => PageState;
  readonly set: (next: (state: PageState) => Partial<PageState>) => void;
  /** Changes the draft, when there is one. */
  readonly write: (next: (draft: Draft) => Partial<Draft>) => void;
  /** Changes what is edited of one source; `undefined` gives the changes up. */
  readonly edit: (key: string, next: Edit | undefined) => void;
  /** Changes the typed names of a binding. */
  readonly name: (key: string, next: (typed: TypedNames) => TypedNames) => void;
  /**
   * The bindings, by [bindingKey], whose typed names no list can answer for: `running` while they are saved, and then, where the list could not be read after it, the last one that was. Nothing is drawn from it.
   */
  readonly saving: Map<string, 'running' | Saved['bindings'] | undefined>;
  /** How far each view was scrolled, by what it shows: the same in every layout. Nothing is drawn from it. */
  readonly scrolls: Map<string, number>;
};

export function createPageStore(): PageStore {
  let state: PageState = {
    tab: 'sources',
    cell: undefined,
    find: '',
    view: { kind: 'overview' },
    draft: undefined,
    edits: new Map(),
    names: new Map(),
    rebound: undefined,
    tests: new Map(),
    untested: new Set(),
    search: '',
  };
  const listeners = new Set<() => void>();
  // What is typed here outlives the page and its tab, so the window holds it from the store and not from anything drawn.
  const holds = new Map<string, ReturnType<typeof draftHold>>();
  const hold = (): void => {
    const unsaved = new Map<string, string>();
    const { draft, edits, names } = state;
    // A draft with a typed secret is the tab's to ask about (`DataSourcesPage.tsx`): a close of the tab loses the secret too.
    if (draft !== undefined && !holdsTypedSecret(draft) && isTyped(draft)) {
      unsaved.set('', draft.name.trim() === '' ? 'New data source' : draft.name.trim());
    }

    for (const [key, edit] of edits) {
      if (typedInEdit(edit) !== edit.opened) {
        unsaved.set(key, edit.name.trim() === '' ? 'Data source' : edit.name.trim());
      }
    }

    for (const [key, typed] of names) {
      for (const [input, { title }] of typed) {
        unsaved.set(JSON.stringify([key, input]), title);
      }
    }

    for (const key of new Set([...holds.keys(), ...unsaved.keys()])) {
      const held = holds.get(key) ?? draftHold();
      holds.set(key, held);
      held(unsaved.get(key));
    }
  };

  const set: PageStore['set'] = (next) => {
    state = { ...state, ...next(state) };
    hold();
    tellAll(listeners);
  };

  return {
    subscribe: (listener) => addListener(listeners, listener),
    getSnapshot: () => state,
    set,
    write: (next) => {
      set(({ draft }) => (draft === undefined ? {} : { draft: { ...draft, ...next(draft) } }));
    },
    edit: (key, next) => {
      set((now) => {
        const edits = new Map(now.edits);
        if (next === undefined) {
          edits.delete(key);
        } else {
          edits.set(key, next);
        }

        return { edits };
      });
    },
    name: (key, next) => {
      set(({ names }) => ({ names: new Map(names).set(key, next(names.get(key) ?? new Map())) }));
    },
    saving: new Map(),
    scrolls: new Map(),
  };
}

/** The sign-in of a choice, as the host takes it; `null` for none. */
export function signInOf(
  choice: SignInChoice,
  material: ReadonlyMap<string, string>,
  name: string,
): SignIn | null {
  if (choice.startsWith('saved:')) {
    return { credential: choice.slice('saved:'.length) };
  }

  if (choice.startsWith('new:')) {
    return { type: choice.slice('new:'.length), name, material: Object.fromEntries(material) };
  }

  return null;
}

/** The fields of an address that hold a password typed into it. */
const passwordsIn = (draft: Draft | undefined): readonly string[] =>
  [...(draft?.values ?? [])].filter(([, value]) => holdsUser(value)).map(([name]) => name);

/** Whether a draft holds a secret that a person typed: a sign-in, or a password in an address. */
export const holdsTypedSecret = (draft: Draft | undefined): boolean =>
  [...(draft?.material.values() ?? [])].some((value) => value !== '') ||
  passwordsIn(draft).length > 0;

/** A typed secret is held only while its wizard is open: what was tried with it goes with it, and the sign-in is asked for again. So is a password typed into an address. */
export function forgetSecrets(store: PageStore): void {
  const draft = store.getSnapshot().draft;
  const inAddress = passwordsIn(draft);
  if ((draft?.material.size ?? 0) === 0 && inAddress.length === 0) {
    return;
  }

  store.write((now) => ({
    material: new Map(),
    values: new Map([...now.values].filter(([name]) => !inAddress.includes(name))),
    tried: undefined,
    step: now.step === 'type' ? 'type' : 'address',
  }));
}
