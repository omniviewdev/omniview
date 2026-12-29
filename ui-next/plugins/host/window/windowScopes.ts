import { READ_DEADLINE_MS, type WindowState } from '../../../shell/session';
import type {
  ListedConnection,
  ListedConnections,
} from '../../../shell/connections/connectionName';
import {
  createScopeSelection,
  loadScopes,
  SCOPES_SLOT,
  type LoadedScopes,
  type ScopesStorage,
  type ScopeSelectionStore,
  type ScopeValuesStore,
} from '../scopes';

// What a window is given to know the scope a person chose in each connection of its plugins (SC1), and where it keeps the choice. The window's choices are saved in the host's window service in a slot of their own, as the session's and the notifications' are
// (`shell/session/window.ts`, `shell/notices/storage.ts`), so they come back with the window after a reload and a restart. They are read before the window draws, and the read is bounded as the session's is: a host that has hung must not hold the first frame back.

/** What the window is given to know the scope a person chose: the choices, and what a dimension of a connection offers to be chosen. Absent from a window that has neither (a test of another part): no control is drawn and no page is told a choice. */
export type WindowScopes = {
  /** The window's choices, read before it drew (`loadScopesWithin`), and the way to start saving them. */
  readonly saved: LoadedScopes;
  /** The values each dimension of a connection offers, read from the plugin's backend when a picker opens (`createScopeValues`). */
  readonly values: ScopeValuesStore;
};

export type ScopesStorageOptions = {
  /** The two calls of the host's window service, as the generated binding has them. */
  readonly client: WindowState;
  /** The name of the window this page is in (the runtime knows it). Asked for once, and again after a failure. */
  readonly name: () => Promise<string>;
};

/** The choices as text in the slot `scopes` of the window the page is in, one for each window. */
export function scopesStorage({ client, name }: ScopesStorageOptions): ScopesStorage {
  let named: Promise<string> | undefined;
  const windowName = async (): Promise<string> => {
    named ??= name().catch((error: unknown) => {
      named = undefined;
      throw error;
    });
    return named;
  };

  return {
    read: async () => (await client.GetState(await windowName()))[SCOPES_SLOT],
    write: async (text) => {
      await client.SaveState(await windowName(), SCOPES_SLOT, text);
    },
  };
}

export type LoadWithinOptions = {
  /** How long the place may take to answer. Default: the session's, `READ_DEADLINE_MS`. */
  readonly deadline?: number | undefined;
  /** Hears every note. Default: the console, as a warning. */
  readonly log?: ((message: string, detail?: unknown) => void) | undefined;
};

const defaultLog = (message: string, detail?: unknown): void => {
  console.warn(`[scopes] ${message}`, detail);
};

/**
 * The window's choices, read before it draws: `loadScopes`, which never rejects, bounded by a deadline as `loadSession` is. A place that does not answer in time is a window that starts with every value chosen and saves none, since a write would replace what
 * the place holds, and says so. What the place answers after that is not taken.
 */
export async function loadScopesWithin(
  storage: ScopesStorage,
  { deadline = READ_DEADLINE_MS, log = defaultLog }: LoadWithinOptions = {},
): Promise<LoadedScopes> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<undefined>((resolve) => {
    timer = setTimeout(resolve, deadline, undefined);
  });
  try {
    const loaded = await Promise.race([loadScopes(storage, { log }), late]);
    if (loaded !== undefined) {
      return loaded;
    }
  } finally {
    clearTimeout(timer);
  }

  log(
    `The saved scope choices could not be read (it did not answer in ${String(deadline)} ms), so this window starts with every value and does not save any: a write would replace what is there.`,
  );
  return { store: createScopeSelection(), attach: () => () => undefined };
}

const idOf = ({ plugin, key }: ListedConnection): string => JSON.stringify([plugin, key]);

/**
 * Lets go of what the stores cached for a connection that leaves the window's list of connections (a plugin that stops, a connection removed): the answers the selection gave, and the values the picker read, with the reads still in flight. A connection is the one of its plugin and its key, so a
 * rename (the name changes, the key does not) and a connection that has no name yet are no departure. The choice saved for it stays: the connection may come back, and the window's next start has it. Told by the list itself, once for each time a connection leaves.
 * Answers the function that stops it.
 */
export function forgetDropped(
  list: ListedConnections,
  scopes: {
    readonly selection: Pick<ScopeSelectionStore, 'forget'>;
    readonly values: Pick<ScopeValuesStore, 'forget'>;
  },
): () => void {
  let held = list.getSnapshot().connections;
  let known = new Map(held.map((connection) => [idOf(connection), connection]));
  return list.subscribe(() => {
    const { connections } = list.getSnapshot();
    if (connections === held) {
      return;
    }

    held = connections;
    const now = new Set(connections.map(idOf));
    for (const [id, gone] of known) {
      if (!now.has(id)) {
        scopes.selection.forget(gone.plugin, gone.key);
        scopes.values.forget(gone.plugin, gone.key);
      }
    }

    known = new Map(connections.map((connection) => [idOf(connection), connection]));
  });
}
