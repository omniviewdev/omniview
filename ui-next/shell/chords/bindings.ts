import { DEFAULT_ROWS } from '../core/keymap/defaults';
import { createKeymap, defaultKeymap, overlaps, type Context, type DefaultRow, type Keymap } from '../core/keymap/keymap';
import {
  actionBindingsOf, actionCommand, actionContexts, commandChoicesOf, decodeDocument, EMPTY_DOCUMENT, isActionCommand, sameAction,
  withAction, withCommand, withoutAction, withoutCommand, withoutCollisions,
  type ActionEntry, type ActionIdentity, type KeymapDocument, type KeymapEntry,
} from '../core/keymap/document';
import { platformOf, resolveChord, type Platform } from '../core/chords';
import { isNativeWindow } from '../core/native';
import type { HostDocument, HostDocumentId, HostDocumentSnapshot } from '../settings/hostDocument';

// What the window's chord router asks for the keymap, and the store that holds a person's bindings. The router reads `keymapOf(window)`: the keymap of the store the host installed for the window, or the
// defaults alone where none is (a window that has no host to ask, the Settings window, a test). The store keeps the settings category `keymap` through the host's document client
// (`../settings/hostDocument.ts`: the same one the layout uses, which follows the commits that wrote to this category and no others), and keeps what P4 promised of an accepted action's chord: a stale editor
// never overwrites a newer choice (`'changed'`), a chord is validated (`'invalid'`, `'reserved'`, `'collision'`), and a run can check that the binding it was started by is still the current one
// (`snapshot().actions` and `subscribe`).

/** Where the person's bindings are kept: the host's category `keymap`, its text setting `bindings` (`internal/settings/keymap.go`). */
export const KEYMAP_DOCUMENT: HostDocumentId = { category: 'keymap', setting: 'bindings' };

/** What a person's edit comes to when it is not saved: what refuses the chord, a binding that changed under the editor, another window's write that kept winning, or no way to write. */
export type KeymapProblem = 'invalid' | 'reserved' | 'collision' | 'changed' | 'conflict' | 'storage';

export type AcceptedAction = ActionIdentity & { readonly chord: string; readonly revision: string };

export type KeymapSnapshot = {
  readonly keymap: Keymap;
  /** The accepted actions, with the revision each was given when it was accepted or last changed. */
  readonly actions: readonly AcceptedAction[];
  /** The host commands the person chose a chord for, or none for. */
  readonly commands: ReadonlyMap<string, string | null>;
};

/** What accepting several suggestions came to: the ones that were saved, and each one left out with the reason. */
export type AcceptOutcome = {
  readonly saved: readonly ActionIdentity[];
  readonly skipped: ReadonlyArray<{ readonly identity: ActionIdentity; readonly problem: KeymapProblem }>;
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
  readonly validateCommand: (command: string, chord: string) => 'invalid' | 'reserved' | 'collision' | undefined;
  /** What would refuse this chord for an action now, or `undefined`. */
  readonly validateAction: (identity: ActionIdentity, chord: string) => 'invalid' | 'reserved' | 'collision' | undefined;
  readonly setCommand: (command: string, chord: string) => Promise<KeymapProblem | undefined>;
  /** Leaves a host command with no chord at all. */
  readonly clearCommand: (command: string) => Promise<KeymapProblem | undefined>;
  /** Gives a host command its defaults back, unless another command holds one of them now (`'collision'`). */
  readonly resetCommand: (command: string) => Promise<KeymapProblem | undefined>;
  /** Every host command to its defaults, and every action without a chord. */
  readonly resetAll: () => Promise<KeymapProblem | undefined>;
  /** Compares the revision the editor observed (`undefined`: it was unassigned) with the latest. */
  readonly setAction: (identity: ActionIdentity, chord: string, expectedRevision: string | undefined) => Promise<KeymapProblem | undefined>;
  readonly removeAction: (identity: ActionIdentity, expectedRevision: string | undefined) => Promise<KeymapProblem | undefined>;
  /** Accepts each chord that does not conflict, one after the other against what the earlier ones took, and answers the ones it left out. */
  readonly acceptActions: (suggestions: ReadonlyArray<{ readonly identity: ActionIdentity; readonly chord: string }>) => Promise<AcceptOutcome>;
};

type Env = { readonly platform: Platform; readonly nativeWindow: boolean };

function contextsOfEntry(entry: KeymapEntry, env: Env): readonly Context[] {
  return entry.kind === 'action' ? actionContexts(entry.scope) : defaultKeymap(env.platform, env.nativeWindow).contextsOf(entry.command);
}

const SYSTEMS = ['mac', 'other'] as const;

/**
 * Whether a default row and a chord a person chose, in the contexts they chose it for, can both answer one key: on a system the row is for (a row of one platform is held to that platform), and where the contexts
 * overlap. Defaults that overlap one another by design (the three Escapes) are not asked.
 */
function holds(row: DefaultRow, chord: string, contexts: readonly Context[]): boolean {
  return contexts.some((context) => overlaps(row.context, context, row.chord)) &&
    SYSTEMS.some((system) => {
      const mine = resolveChord(row.chord, system);
      return (row.platform ?? system) === system && mine !== undefined && mine === resolveChord(chord, system);
    });
}

function derive(document: KeymapDocument, env: Env): KeymapSnapshot {
  const entries = withoutCollisions(document.bindings, (entry) => contextsOfEntry(entry, env));
  const commands = commandChoicesOf(entries);
  const actions: AcceptedAction[] = entries.flatMap((entry) => (entry.kind === 'action' ? [entry] : []));
  return { keymap: createKeymap({ ...env, commands, actions: actionBindingsOf(entries) }), actions, commands };
}

/** The tries one edit makes when another window wrote first each time. */
const ATTEMPTS = 4;

/** What a person's edit asks of the document the host holds: the document to write (the same one when nothing changes) or what refuses it. `keymap` is the keymap of that document. */
type Edit = (latest: KeymapDocument, keymap: Keymap) => KeymapDocument | KeymapProblem;

export function createKeymapBindings(document: HostDocument | undefined, env: Env): KeymapBindings {
  // The snapshot is made again when the document's own changes: once for each revision of it that the window sees, and for no other change.
  let cached: { readonly source: HostDocumentSnapshot | undefined; readonly snapshot: KeymapSnapshot } = { source: undefined, snapshot: derive(EMPTY_DOCUMENT, env) };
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
    latest.bindings.find((entry): entry is ActionEntry => entry.kind === 'action' && sameAction(entry, identity));

  return {
    getSnapshot,
    subscribe: (listener) => (document === undefined ? () => undefined : document.subscribe(listener)),
    validateCommand: (command, chord) => {
      const { keymap } = getSnapshot();
      return keymap.validate(command, keymap.contextsOf(command), chord, 'command');
    },
    validateAction: (identity, chord) => getSnapshot().keymap.validate(actionCommand(identity), actionContexts(identity.scope), chord, 'action'),
    setCommand: async (command, chord) => edit((latest, keymap) => {
      if (isActionCommand(command)) {
        return 'invalid';
      }

      return keymap.validate(command, keymap.contextsOf(command), chord, 'command') ?? withCommand(latest, command, chord);
    }),
    clearCommand: async (command) => edit((latest) => withCommand(latest, command, null)),
    resetCommand: async (command) => edit((latest) => {
      if (!latest.bindings.some((entry) => entry.kind === 'command' && entry.command === command)) {
        return latest;
      }

      // The defaults come back as the defaults are, so a chord that a person gave another command since (this one was cleared, and its chord went to another) is not taken from that command.
      const restored = DEFAULT_ROWS.filter((row) => row.command === command && (row.platform ?? env.platform) === env.platform && (row.window === undefined || (row.window === 'app') === env.nativeWindow));
      const taken = latest.bindings.some((entry) => {
        if (entry.chord === null || (entry.kind === 'command' && entry.command === command)) {
          return false;
        }

        const { chord } = entry;
        const contexts = contextsOfEntry(entry, env);
        return restored.some((row) => holds(row, chord, contexts));
      });
      return taken ? 'collision' : withoutCommand(latest, command);
    }),
    resetAll: async () => edit((latest) => (latest.bindings.length === 0 ? latest : { ...latest, bindings: [] })),
    setAction: async (identity, chord, expectedRevision) => edit((latest, keymap) => {
      const previous = actionOf(latest, identity);
      if (previous?.revision !== expectedRevision) {
        return 'changed';
      }

      const problem = keymap.validate(actionCommand(identity), actionContexts(identity.scope), chord, 'action');
      if (problem !== undefined) {
        return problem;
      }

      return previous?.chord === chord ? latest : withAction(latest, identity, chord, crypto.randomUUID());
    }),
    removeAction: async (identity, expectedRevision) => edit((latest) => {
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
          const refused = actionOf(next, identity) === undefined
            ? held.validate(actionCommand(identity), actionContexts(identity.scope), chord, 'action')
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
  return holders.get(scope)?.source?.getSnapshot().keymap ?? defaultKeymap(platformOf(scope.navigator), isNativeWindow(scope));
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
