import { createKeymap, defaultKeymap, type Context, type Keymap } from '../core/keymap/keymap';
import {
  actionBindingsOf, actionCommand, actionContexts, commandChoicesOf, DOCUMENT_LIMIT, decodeDocument, EMPTY_DOCUMENT, encodeDocument, isActionCommand, sameAction,
  withAction, withCommand, withoutAction, withoutCommand, withoutCollisions,
  type ActionEntry, type ActionIdentity, type KeymapDocument, type KeymapEntry,
} from '../core/keymap/document';
import type { Platform } from '../core/chords';
import { isNativeWindow } from '../core/native';
import { platformOf } from '../core/chords';
import type { HostDocument, HostDocumentCodec } from '../settings/hostDocument';

// What the window's chord router asks for the keymap, and the store that holds a person's bindings. The router reads `keymapOf(window)`: the keymap of the store the host installed for the window, or the
// defaults alone where none is (a window that has no host to ask, the Settings window, a test). The store reads and writes the settings category `keymap` through the host document client, and keeps what
// P4 promised of an accepted action's chord: a stale editor never overwrites a newer choice (`'changed'`), a chord is validated (`'invalid'`, `'reserved'`, `'collision'`), and a run can check that the
// binding it was started by is still the current one (`snapshot().actions` and `subscribe`).

export const KEYMAP_COMMIT_ID = 'keymap.bindings';

export const KEYMAP_CODEC: HostDocumentCodec<KeymapDocument> = {
  id: KEYMAP_COMMIT_ID,
  empty: EMPTY_DOCUMENT,
  decode: decodeDocument,
  encode: encodeDocument,
  limit: DOCUMENT_LIMIT,
};

/** What a person's edit comes to when it is not saved: what refuses the chord, a binding that changed under the editor, another window's write that kept winning, or no way to write. */
export type KeymapProblem = 'invalid' | 'reserved' | 'collision' | 'changed' | 'conflict' | 'storage';

export type AcceptedAction = ActionIdentity & { readonly chord: string; readonly revision: string };

export type KeymapSnapshot = {
  readonly keymap: Keymap;
  /** The accepted actions, with the revision each was given when it was accepted or last changed. */
  readonly actions: readonly AcceptedAction[];
  /** The host commands the person chose a chord for, or none for. */
  readonly commands: ReadonlyMap<string, string | null>;
  /** The revision of the document the snapshot was made from. */
  readonly revision: number;
};

/** What the router needs: the keymap now, and to be told when it changes. */
export type KeymapSource = {
  readonly getSnapshot: () => { readonly keymap: Keymap };
  readonly subscribe: (listener: () => void) => () => void;
};

export type KeymapBindings = {
  readonly getSnapshot: () => KeymapSnapshot;
  readonly subscribe: (listener: () => void) => () => void;
  /** Resolves once the host has answered the first question, or could not. */
  readonly settled: () => Promise<void>;
  /** What would refuse this chord for a host command now, or `undefined`. */
  readonly validateCommand: (command: string, chord: string) => 'invalid' | 'reserved' | 'collision' | undefined;
  /** What would refuse this chord for an action now, or `undefined`. */
  readonly validateAction: (identity: ActionIdentity, chord: string) => 'invalid' | 'reserved' | 'collision' | undefined;
  readonly setCommand: (command: string, chord: string) => Promise<KeymapProblem | undefined>;
  /** Leaves a host command with no chord at all. */
  readonly clearCommand: (command: string) => Promise<KeymapProblem | undefined>;
  /** Gives a host command its defaults back. */
  readonly resetCommand: (command: string) => Promise<KeymapProblem | undefined>;
  /** Every host command to its defaults, and every action without a chord. */
  readonly resetAll: () => Promise<KeymapProblem | undefined>;
  /** Compares the revision the editor observed (`undefined`: it was unassigned) with the latest. */
  readonly setAction: (identity: ActionIdentity, chord: string, expectedRevision: string | undefined) => Promise<KeymapProblem | undefined>;
  readonly removeAction: (identity: ActionIdentity, expectedRevision: string | undefined) => Promise<KeymapProblem | undefined>;
  /** Accepts each chord that does not conflict, one after the other against what the earlier ones took, and answers the ones it left out. */
  readonly acceptActions: (suggestions: ReadonlyArray<{ readonly identity: ActionIdentity; readonly chord: string }>) => Promise<{ readonly saved: readonly ActionIdentity[]; readonly skipped: ReadonlyArray<{ readonly identity: ActionIdentity; readonly problem: KeymapProblem }> }>;
};

type Env = { readonly platform: Platform; readonly nativeWindow: boolean };

function contextsOfEntry(entry: KeymapEntry, env: Env): readonly Context[] {
  return entry.kind === 'action' ? actionContexts(entry.scope) : defaultKeymap(env.platform, env.nativeWindow).contextsOf(entry.command);
}

function derive(document: KeymapDocument, env: Env): KeymapSnapshot {
  const entries = withoutCollisions(document.bindings, (entry) => contextsOfEntry(entry, env));
  const commands = commandChoicesOf(entries);
  const actions: AcceptedAction[] = entries.flatMap((entry) => (entry.kind === 'action' ? [entry] : []));
  return { keymap: createKeymap({ ...env, commands, actions: actionBindingsOf(entries) }), actions, commands, revision: document.revision };
}

export function createKeymapBindings(document: HostDocument<KeymapDocument> | undefined, env: Env): KeymapBindings {
  let source = document?.getSnapshot();
  let current = derive(source ?? EMPTY_DOCUMENT, env);
  const listeners = new Set<() => void>();
  let stop: (() => void) | undefined;
  const refresh = (): void => {
    const next = document?.getSnapshot();
    if (next !== source) {
      source = next;
      current = derive(next ?? EMPTY_DOCUMENT, env);
      for (const listener of [...listeners]) {
        listener();
      }
    }
  };

  const edit = async (change: (latest: KeymapDocument, keymap: Keymap) => KeymapDocument | KeymapProblem): Promise<KeymapProblem | undefined> => {
    if (document === undefined) {
      return 'storage';
    }

    const result = await document.update<KeymapProblem>((latest) => change(latest, derive(latest, env).keymap));
    refresh();
    return result === 'saved' || result === 'unchanged' ? undefined : result;
  };

  const actionOf = (latest: KeymapDocument, identity: ActionIdentity): ActionEntry | undefined =>
    latest.bindings.find((entry): entry is ActionEntry => entry.kind === 'action' && sameAction(entry, identity));

  return {
    getSnapshot: () => current,
    subscribe: (listener) => {
      listeners.add(listener);
      if (listeners.size === 1) {
        stop = document?.subscribe(refresh);
        refresh();
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          stop?.();
          stop = undefined;
        }
      };
    },
    settled: async () => {
      await document?.settled();
      refresh();
    },
    validateCommand: (command, chord) => current.keymap.validate(command, current.keymap.contextsOf(command), chord, 'command'),
    validateAction: (identity, chord) => current.keymap.validate(actionCommand(identity), actionContexts(identity.scope), chord, 'action'),
    setCommand: async (command, chord) => edit((latest, keymap) => {
      if (isActionCommand(command)) {
        return 'invalid';
      }

      return keymap.validate(command, keymap.contextsOf(command), chord, 'command') ?? withCommand(latest, command, chord);
    }),
    clearCommand: async (command) => edit((latest) => withCommand(latest, command, null)),
    resetCommand: async (command) => edit((latest) => withoutCommand(latest, command)),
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
      const saved: ActionIdentity[] = [];
      const skipped: Array<{ readonly identity: ActionIdentity; readonly problem: KeymapProblem }> = [];
      const problem = await edit((latest, keymap) => {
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

        return saved.length === 0 ? latest : next;
      });
      if (problem !== undefined) {
        return { saved: [], skipped: suggestions.map(({ identity }) => ({ identity, problem })) };
      }

      return { saved, skipped };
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
