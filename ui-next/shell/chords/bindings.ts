import {
  createKeymap,
  defaultKeymap,
  overlaps,
  type CommandChoice,
  type Context,
  type DefaultRow,
  type Keymap,
} from '../core/keymap/keymap';
import {
  actionBindingsOf,
  actionCommand,
  actionContexts,
  decodeDocument,
  deleteScheme,
  duplicateScheme,
  EMPTY_DOCUMENT,
  exportScheme,
  importScheme,
  isActionCommand,
  renameScheme,
  sameAction,
  withAction,
  withActive,
  withChords,
  withCommand,
  withoutAction,
  withoutChoices,
  withoutCommand,
  withoutCollisions,
  type ActionEntry,
  type ActionIdentity,
  type Held,
  type KeymapDocument,
} from '../core/keymap/document';
import { builtinRows, resolveSchemes, type Resolution } from '../core/keymap/schemes';
import { platformOf, resolveChord, type Platform } from '../core/chords';
import { isNativeWindow } from '../core/native';
import type { HostDocument, HostDocumentId, HostDocumentSnapshot } from '../settings/hostDocument';

// What the window's chord router asks for the keymap, and the store that holds a person's bindings. The router reads `keymapOf(window)`: the keymap of the store the host installed for the window, or the
// defaults alone where none is (a window that has no host to ask, the Settings window, a test). The store keeps the settings category `keymap` through the host's document client
// (`../settings/hostDocument.ts`: the same one the layout uses, which follows the commits that wrote to this category and no others), and keeps what P4 promised of an accepted action's chord: a stale editor
// never overwrites a newer choice (`'changed'`), a chord is validated (`'invalid'`, `'reserved'`, `'collision'`), and a run can check that the binding it was started by is still the current one
// (`snapshot().actions` and `subscribe`).
//
// The document is version 2 (`../core/keymap/document.ts`): schemes, and an active one. What the keymap holds is the active scheme's: the rows of the built-in scheme its chain ends in, the choices of the user schemes of
// the chain (the nearest scheme's entry for a command decides), and the accepted actions of the chain. An edit made while a built-in scheme is active is made on a copy of it, which becomes the active scheme.

/** Where the person's bindings are kept: the host's category `keymap`, its text setting `bindings` (`internal/settings/keymap.go`). */
export const KEYMAP_DOCUMENT: HostDocumentId = { category: 'keymap', setting: 'bindings' };

/** What a person's edit comes to when it is not saved: what refuses the chord, a binding that changed under the editor, another window's write that kept winning, or no way to write. */
export type KeymapProblem =
  | 'invalid'
  | 'reserved'
  | 'collision'
  | 'changed'
  | 'conflict'
  | 'storage';

export type AcceptedAction = ActionIdentity & { readonly chord: string; readonly revision: string };

export type KeymapSnapshot = {
  readonly keymap: Keymap;
  /** The accepted actions, with the revision each was given when it was accepted or last changed. */
  readonly actions: readonly AcceptedAction[];
  /** The host commands the active scheme's chain chose chords for, or none for. */
  readonly commands: ReadonlyMap<string, CommandChoice>;
  /** The document this is of, as the window reads it. */
  readonly document: KeymapDocument;
  /** The built-in scheme the active scheme's chain ends in: its rows are the defaults of `keymap`. */
  readonly base: string;
};

/** What accepting several suggestions came to: the ones that were saved, and each one left out with the reason. */
export type AcceptOutcome = {
  readonly saved: readonly ActionIdentity[];
  readonly skipped: ReadonlyArray<{
    readonly identity: ActionIdentity;
    readonly problem: KeymapProblem;
  }>;
};

/** What the router needs: the keymap now, and to be told when it changes. */
export type KeymapSource = {
  readonly getSnapshot: () => { readonly keymap: Keymap };
  readonly subscribe: (listener: () => void) => () => void;
};

export type KeymapBindings = {
  /** What the window holds of the person's bindings: the defaults alone until the host has answered, and while it cannot be asked. The same object until the document changes. */
  readonly getSnapshot: () => KeymapSnapshot;
  /** Tells when the snapshot changes. The first listener starts the reading and the host's events; the last one to go stops listening. */
  readonly subscribe: (listener: () => void) => () => void;
  /** What would refuse this chord for a host command now, or `undefined`. */
  readonly validateCommand: (
    command: string,
    chord: string,
  ) => 'invalid' | 'reserved' | 'collision' | undefined;
  /** What would refuse this chord for an action now, or `undefined`. */
  readonly validateAction: (
    identity: ActionIdentity,
    chord: string,
  ) => 'invalid' | 'reserved' | 'collision' | undefined;
  readonly setCommand: (command: string, chord: string) => Promise<KeymapProblem | undefined>;
  /** Every chord that runs a host command, none leaving it without one. Each is held to what `validateCommand` refuses. */
  readonly setChords: (
    command: string,
    chords: readonly string[],
  ) => Promise<KeymapProblem | undefined>;
  /** Leaves a host command with no chord at all. */
  readonly clearCommand: (command: string) => Promise<KeymapProblem | undefined>;
  /** Gives a host command what the scheme the active one is based on gives it, unless another command holds one of those chords now (`'collision'`). */
  readonly resetCommand: (command: string) => Promise<KeymapProblem | undefined>;
  /** The active scheme gives what the scheme it is based on gives: none of its own choices, and no accepted action. A built-in scheme has none to take away. */
  readonly resetAll: () => Promise<KeymapProblem | undefined>;
  /** Makes a scheme, built in or the person's, the active one. `'invalid'` for an id that is no scheme. */
  readonly setScheme: (id: string) => Promise<KeymapProblem | undefined>;
  /** Copies a scheme (built in: an empty one based on it) and makes the copy active. */
  readonly duplicateScheme: (id: string) => Promise<KeymapProblem | undefined>;
  /** `'invalid'` for a built-in scheme, a blank title or one that another scheme has. */
  readonly renameScheme: (id: string, title: string) => Promise<KeymapProblem | undefined>;
  /** The schemes based on it keep what it gave them. `'invalid'` for a built-in scheme. */
  readonly deleteScheme: (id: string) => Promise<KeymapProblem | undefined>;
  /** Adds a scheme written by `exportScheme` and makes it active. `'invalid'` for a text that is no such file. */
  readonly importScheme: (text: string) => Promise<KeymapProblem | undefined>;
  /** A scheme as a file, for another machine, or `undefined` for an id that is no scheme. */
  readonly exportScheme: (id: string) => string | undefined;
  /** Compares the revision the editor observed (`undefined`: it was unassigned) with the latest. */
  readonly setAction: (
    identity: ActionIdentity,
    chord: string,
    expectedRevision: string | undefined,
  ) => Promise<KeymapProblem | undefined>;
  readonly removeAction: (
    identity: ActionIdentity,
    expectedRevision: string | undefined,
  ) => Promise<KeymapProblem | undefined>;
  /** Accepts each chord that does not conflict, one after the other against what the earlier ones took, and answers the ones it left out. */
  readonly acceptActions: (
    suggestions: ReadonlyArray<{ readonly identity: ActionIdentity; readonly chord: string }>,
  ) => Promise<AcceptOutcome>;
};

type Env = { readonly platform: Platform; readonly nativeWindow: boolean };

const BASES = new WeakMap<Env, Map<string, Keymap>>();

/** The keymap of a built-in scheme's rows alone: what a choice of a command that has none of its own is run in. Made once for each scheme and window. */
function baseKeymap(env: Env, base: string): Keymap {
  let held = BASES.get(env);
  if (held === undefined) {
    held = new Map();
    BASES.set(env, held);
  }

  let keymap = held.get(base);
  if (keymap === undefined) {
    keymap =
      base === 'omniview'
        ? defaultKeymap(env.platform, env.nativeWindow)
        : createKeymap({ ...env, defaults: builtinRows(base) });
    held.set(base, keymap);
  }

  return keymap;
}

const contextsOfEntry = (entry: Held, base: Keymap): readonly Context[] =>
  entry.kind === 'action'
    ? actionContexts(entry.scope)
    : (entry.contexts ?? base.contextsOf(entry.command));

/** What a scheme chain resolved to, as the entries that must not collide: a choice for each host command and the accepted actions. */
const heldOf = ({ choices, actions }: Resolution): readonly Held[] => [
  ...[...choices].map(([command, choice]): Held => ({ kind: 'command', command, ...choice })),
  ...actions,
];

const SYSTEMS = ['mac', 'other'] as const;

/**
 * Whether a default row and a chord a person chose, in the contexts they chose it for, can both answer one key: on a system the row is for (a row of one platform is held to that platform), and where the contexts
 * overlap. Defaults that overlap one another by design (the three Escapes) are not asked.
 */
function holds(row: DefaultRow, chord: string, contexts: readonly Context[]): boolean {
  return (
    contexts.some((context) => overlaps(row.context, context, row.chord)) &&
    SYSTEMS.some((system) => {
      const mine = resolveChord(row.chord, system);
      return (
        (row.platform ?? system) === system &&
        mine !== undefined &&
        mine === resolveChord(chord, system)
      );
    })
  );
}

function derive(document: KeymapDocument, env: Env): KeymapSnapshot {
  const resolution = resolveSchemes(document);
  const base = baseKeymap(env, resolution.base);
  const entries = withoutCollisions(heldOf(resolution), (entry) => contextsOfEntry(entry, base));
  const commands = new Map(
    entries.flatMap((entry): Array<[string, CommandChoice]> =>
      entry.kind === 'command' ? [[entry.command, entry]] : [],
    ),
  );
  const actions: AcceptedAction[] = entries.flatMap((entry) =>
    entry.kind === 'action' ? [entry] : [],
  );
  const keymap = createKeymap({
    ...env,
    defaults: builtinRows(resolution.base),
    commands,
    actions: actionBindingsOf(entries),
  });
  return { keymap, actions, commands, document, base: resolution.base };
}

/** The tries one edit makes when another window wrote first each time. */
const ATTEMPTS = 4;

/** What a person's edit asks of the document the host holds: the document to write (the same one when nothing changes) or what refuses it. `keymap` is the keymap of that document. */
type Edit = (latest: KeymapDocument, keymap: Keymap) => KeymapDocument | KeymapProblem;

export function createKeymapBindings(document: HostDocument | undefined, env: Env): KeymapBindings {
  // The snapshot is made again when the document's own changes: once for each revision of it that the window sees, and for no other change.
  let cached: {
    readonly source: HostDocumentSnapshot | undefined;
    readonly snapshot: KeymapSnapshot;
  } = { source: undefined, snapshot: derive(EMPTY_DOCUMENT, env) };
  const getSnapshot = (): KeymapSnapshot => {
    const source = document?.getSnapshot();
    if (source !== cached.source) {
      cached = { source, snapshot: derive(decodeDocument(source?.value) ?? EMPTY_DOCUMENT, env) };
    }

    return cached.snapshot;
  };

  /** The edits so far: each waits for the one before it, so that two made at once are both kept. */
  let writing: Promise<unknown> = Promise.resolve();

  /**
   * One edit, made on the document the window holds and written as the next revision of it. The guard refuses a write on a revision that is not the host's, and the document then says `conflict` after reading the host's own: the edit
   * is made again on that, a few times. A host that cannot be asked, or that holds a document this build does not read, is not written over.
   */
  const write = async (change: Edit): Promise<KeymapProblem | undefined> => {
    if (document === undefined) {
      return 'storage';
    }

    for (let attempt = 0; attempt < ATTEMPTS; attempt += 1) {
      const known = document.getSnapshot();
      const read = known.phase === 'ready' ? known : await document.read();
      const latest = read.phase === 'ready' ? decodeDocument(read.value) : undefined;
      if (latest === undefined) {
        return 'storage';
      }

      const edited = change(latest, derive(latest, env).keymap);
      if (typeof edited === 'string') {
        return edited;
      }

      if (edited === latest) {
        return undefined;
      }

      const answer = await document.swap(read.revision, edited);
      if (answer.kind === 'swapped') {
        return undefined;
      }

      if (answer.kind === 'failed') {
        return 'storage';
      }
    }

    return 'conflict';
  };

  const edit = async (change: Edit): Promise<KeymapProblem | undefined> => {
    const result = writing.then(async () => write(change));
    writing = result.catch(() => undefined);
    return result;
  };

  const actionOf = (latest: KeymapDocument, identity: ActionIdentity): ActionEntry | undefined =>
    resolveSchemes(latest).actions.find((entry) => sameAction(entry, identity));

  /** A scheme edit that `undefined` refuses. */
  const schemeEdit = async (
    change: (latest: KeymapDocument) => KeymapDocument | undefined,
  ): Promise<KeymapProblem | undefined> => edit((latest) => change(latest) ?? 'invalid');

  return {
    getSnapshot,
    subscribe: (listener) =>
      document === undefined ? () => undefined : document.subscribe(listener),
    validateCommand: (command, chord) => {
      const { keymap } = getSnapshot();
      return keymap.validate(command, keymap.contextsOf(command), chord, 'command');
    },
    validateAction: (identity, chord) =>
      getSnapshot().keymap.validate(
        actionCommand(identity),
        actionContexts(identity.scope),
        chord,
        'action',
      ),
    setCommand: async (command, chord) =>
      edit((latest, keymap) => {
        if (isActionCommand(command)) {
          return 'invalid';
        }

        return (
          keymap.validate(command, keymap.contextsOf(command), chord, 'command') ??
          withCommand(latest, command, chord)
        );
      }),
    setChords: async (command, chords) =>
      edit((latest, keymap) => {
        if (isActionCommand(command)) {
          return 'invalid';
        }

        for (const chord of chords) {
          const problem = keymap.validate(command, keymap.contextsOf(command), chord, 'command');
          if (problem !== undefined) {
            return problem;
          }
        }

        return withChords(latest, command, [...new Set(chords)]);
      }),
    clearCommand: async (command) => edit((latest) => withCommand(latest, command, null)),
    resetCommand: async (command) =>
      edit((latest) => {
        const active = latest.schemes.find((scheme) => scheme.id === latest.active);
        if (!active?.bindings.some((entry) => entry.command === command)) {
          return latest;
        }

        // What the scheme this one is based on gives comes back as it is, so a chord that a person gave another command since (this one was cleared, and its chord went to another) is not taken from that command.
        const parent = resolveSchemes({ ...latest, active: active.parent });
        const choice = parent.choices.get(command);
        const restored: readonly DefaultRow[] =
          choice === undefined
            ? builtinRows(parent.base).filter(
                (row) =>
                  row.command === command &&
                  (row.platform ?? env.platform) === env.platform &&
                  (row.window === undefined || (row.window === 'app') === env.nativeWindow),
              )
            : choice.chords.flatMap((chord) =>
                (choice.contexts ?? baseKeymap(env, parent.base).contextsOf(command)).map(
                  (context): DefaultRow => ({ chord, command, context }),
                ),
              );
        const base = baseKeymap(env, parent.base);
        const taken = heldOf(resolveSchemes(latest)).some((entry) => {
          if (entry.kind === 'command' && entry.command === command) {
            return false;
          }

          const contexts = contextsOfEntry(entry, base);
          return (entry.kind === 'command' ? entry.chords : [entry.chord]).some((chord) =>
            restored.some((row) => holds(row, chord, contexts)),
          );
        });
        return taken ? 'collision' : withoutCommand(latest, command);
      }),
    resetAll: async () => edit((latest) => withoutChoices(latest)),
    setScheme: async (id) => schemeEdit((latest) => withActive(latest, id)),
    duplicateScheme: async (id) => schemeEdit((latest) => duplicateScheme(latest, id)),
    renameScheme: async (id, title) => schemeEdit((latest) => renameScheme(latest, id, title)),
    deleteScheme: async (id) => schemeEdit((latest) => deleteScheme(latest, id)),
    importScheme: async (text) => schemeEdit((latest) => importScheme(latest, text)),
    exportScheme: (id) => exportScheme(getSnapshot().document, id),
    setAction: async (identity, chord, expectedRevision) =>
      edit((latest, keymap) => {
        const previous = actionOf(latest, identity);
        if (previous?.revision !== expectedRevision) {
          return 'changed';
        }

        const problem = keymap.validate(
          actionCommand(identity),
          actionContexts(identity.scope),
          chord,
          'action',
        );
        if (problem !== undefined) {
          return problem;
        }

        return previous?.chord === chord
          ? latest
          : withAction(latest, identity, chord, crypto.randomUUID());
      }),
    removeAction: async (identity, expectedRevision) =>
      edit((latest) => {
        const previous = actionOf(latest, identity);
        if (previous?.revision !== expectedRevision) {
          return 'changed';
        }

        return previous === undefined ? latest : withoutAction(latest, identity);
      }),
    acceptActions: async (suggestions) => {
      // The edit is made again on a conflict: what it answers is what the last try came to.
      let outcome: AcceptOutcome = { saved: [], skipped: [] };
      const problem = await edit((latest, keymap) => {
        const saved: ActionIdentity[] = [];
        const skipped: Array<AcceptOutcome['skipped'][number]> = [];
        let next = latest;
        let held = keymap;
        for (const { identity, chord } of suggestions) {
          const refused =
            actionOf(next, identity) === undefined
              ? held.validate(
                  actionCommand(identity),
                  actionContexts(identity.scope),
                  chord,
                  'action',
                )
              : 'changed';
          if (refused !== undefined) {
            skipped.push({ identity, problem: refused });
            continue;
          }

          next = withAction(next, identity, chord, crypto.randomUUID());
          held = derive(next, env).keymap;
          saved.push(identity);
        }

        outcome = { saved, skipped };
        return saved.length === 0 ? latest : next;
      });
      if (problem !== undefined) {
        return { saved: [], skipped: suggestions.map(({ identity }) => ({ identity, problem })) };
      }

      return outcome;
    },
  };
}

type Holder = { source?: KeymapSource; stop?: () => void; readonly listeners: Set<() => void> };

const holders = new WeakMap<Window, Holder>();

function holderOf(scope: Window): Holder {
  let holder = holders.get(scope);
  if (holder === undefined) {
    holder = { listeners: new Set() };
    holders.set(scope, holder);
  }

  return holder;
}

const tell = (holder: Holder): void => {
  for (const listener of [...holder.listeners]) {
    listener();
  }
};

/** The keymap the router asks for this window: the installed store's, and the defaults alone where there is none. */
export function keymapOf(scope: Window): Keymap {
  return (
    holders.get(scope)?.source?.getSnapshot().keymap ??
    defaultKeymap(platformOf(scope.navigator), isNativeWindow(scope))
  );
}

/** Tells when the window's keymap changes: a store is installed or removed, or the person's bindings change. */
export function watchKeymap(scope: Window, listener: () => void): () => void {
  const holder = holderOf(scope);
  holder.listeners.add(listener);
  return () => {
    holder.listeners.delete(listener);
  };
}

/** Makes this the window's keymap until the returned function is called. */
export function installKeymap(scope: Window, source: KeymapSource): () => void {
  const holder = holderOf(scope);
  holder.stop?.();
  holder.source = source;
  holder.stop = source.subscribe(() => {
    tell(holder);
  });
  tell(holder);
  return () => {
    if (holder.source === source) {
      holder.stop?.();
      holder.stop = undefined;
      holder.source = undefined;
      tell(holder);
    }
  };
}
