import { createSaver } from '../../../shell/core/saver';
import { migrate } from '../../../shell/core/tabs/persist';
import { browserLifecycle, type Lifecycle } from '../../../shell/session';
import {
  createScopeSelection,
  MAX_CHOICES,
  MAX_NAME_LENGTH,
  SCOPES_VERSION,
  valuesOf,
  type SavedChoice,
  type ScopeSelectionStore,
} from './selection';

// Where the choices are kept, how they are read before the window draws, and how they are saved. The place is injected (the host's window service, in a slot of its own, as the session's and the notifications' are: `shell/session/window.ts`,
// `shell/notices/storage.ts`), so what is here is tested with a string in memory. What the place answers is not believed: it is text a person, an older build or a damaged disk may have written, so it is parsed, checked for each
// choice and cut to the limits (`selection.ts`), and a choice that is damaged is dropped alone. A window always starts: a place that cannot be read is a window that starts with every value chosen, and says so.

/** The slot of a window that holds its choices: the name the window wiring gives to the host's `SaveState`. */
export const SCOPES_SLOT = 'scopes';

/** A place to keep the choices as text, one for each window. `read` answers `undefined` when nothing was saved and rejects when the place cannot be read; `write` replaces what it holds. */
export type ScopesStorage = {
  readonly read: () => Promise<string | undefined>;
  readonly write: (text: string) => Promise<void>;
};

/** Why saved text cannot be used at all: it is not a document (`unreadable`), or a newer build wrote it (`foreign-version`). */
export type Unusable = 'unreadable' | 'foreign-version';

export type RestoredScopes = {
  /** Set when the text could not be used. A window then starts with every value and must not write over it: it is what a newer build, or a person, left. Absent for nothing saved and for a document that was read, damaged choices dropped or not. */
  readonly reason?: Unusable | undefined;
  /** The choices that could be used, each of a different dimension of a connection; at most `MAX_CHOICES`. */
  readonly choices: readonly SavedChoice[];
  /** What was dropped or fixed, one sentence for each; empty when nothing was wrong. */
  readonly problems: readonly string[];
};

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

const isName = (value: unknown): value is string =>
  typeof value === 'string' && value.length > 0 && value.length <= MAX_NAME_LENGTH;

/** Reads saved text into the choices it holds. Never throws: text that cannot be read is no choices, and a choice that cannot be read is dropped alone. */
export function restoreScopes(text: string | undefined): RestoredScopes {
  if (text === undefined) {
    return { choices: [], problems: [] };
  }

  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch (error) {
    return {
      choices: [],
      reason: 'unreadable',
      problems: [
        `the text is not JSON (${error instanceof Error ? error.message : String(error)})`,
      ],
    };
  }

  const migrated = migrate(parsed, { current: SCOPES_VERSION, steps: {} });
  if (!migrated.ok) {
    return migrated.reason === 'missing'
      ? { choices: [], problems: [] }
      : { choices: [], reason: migrated.reason, problems: [migrated.detail] };
  }

  const entries: unknown = migrated.value.choices;
  if (!Array.isArray(entries)) {
    return { choices: [], reason: 'unreadable', problems: ['the list of choices is not a list'] };
  }

  const problems: string[] = [];
  const choices: SavedChoice[] = [];
  for (const [index, entry] of entries.entries()) {
    if (choices.length >= MAX_CHOICES) {
      problems.push(`more than ${String(MAX_CHOICES)} choices, the rest were dropped`);
      break;
    }

    if (
      !isRecord(entry) ||
      !isName(entry.plugin) ||
      !isName(entry.connection) ||
      !isName(entry.dimension) ||
      !Array.isArray(entry.values)
    ) {
      problems.push(`choice ${String(index)} is not a choice`);
      continue;
    }

    const values = valuesOf(entry.values as readonly unknown[], false);
    if (values.length === 0) {
      problems.push(`choice ${String(index)} has no value that can be read`);
      continue;
    }

    choices.push({
      plugin: entry.plugin,
      connection: entry.connection,
      dimension: entry.dimension,
      values,
    });
  }

  return { choices, problems };
}

type Log = (message: string, detail?: unknown) => void;

const defaultLog: Log = (message, detail) => {
  console.warn(`[scopes] ${message}`, detail);
};

const messageOf = (error: unknown): string =>
  error instanceof Error ? error.message : String(error);

export type LoadOptions = {
  /** Hears every note. Default: the console, as a warning. */
  readonly log?: Log | undefined;
};

export type AttachOptions = {
  /** Quiet time after the last change before the write. Default: the saver's, 400 ms. */
  readonly delay?: number | undefined;
  /** When the page is hidden or going away, what is owed is written at once. Default: the browser's. */
  readonly lifecycle?: Lifecycle | undefined;
};

export type LoadedScopes = {
  /** The choices of the window, as they were saved (every value, for a window that had none or whose place could not be read). */
  readonly store: ScopeSelectionStore;
  /** Starts saving the choices. Answers the function that stops it, after writing what is owed. A window whose place could not be read saves none. */
  readonly attach: (options?: AttachOptions) => () => void;
};

/** Reads the choices before the window draws. Never rejects: whatever the place does, the answer is a store to start from. */
export async function loadScopes(
  storage: ScopesStorage,
  { log = defaultLog }: LoadOptions = {},
): Promise<LoadedScopes> {
  let text: string | undefined;
  try {
    text = await storage.read();
  } catch (error) {
    log(
      `The saved scope choices could not be read (${messageOf(error)}), so this window starts with every value and does not save any: a write would replace what is there.`,
      error,
    );
    return { store: createScopeSelection(), attach: () => () => undefined };
  }

  const { choices, problems, reason } = restoreScopes(text);
  if (reason !== undefined) {
    log(
      `The saved scope choices could not be used (${problems.join('; ')}), so this window starts with every value and does not save any: a write would replace them.`,
      problems,
    );
    return { store: createScopeSelection(), attach: () => () => undefined };
  }

  if (problems.length > 0) {
    log(`The saved scope choices were repaired or dropped: ${problems.join('; ')}.`, problems);
  }

  const store = createScopeSelection(choices);
  // The writes, one at a time and in order: a failed one is said and left behind, and the next change writes the choices as they are then.
  let chain: Promise<void> = Promise.resolve();
  return {
    store,
    attach: ({ delay, lifecycle = browserLifecycle() } = {}) => {
      const saver = createSaver({
        store: { getSnapshot: store.serialise, subscribe: store.subscribe },
        serialise: (document) => document,
        write: (document) => {
          const written = JSON.stringify(document);
          chain = chain.then(async () => {
            try {
              await storage.write(written);
            } catch (error) {
              log(`The scope choices could not be saved (${messageOf(error)}).`, error);
            }
          });
        },
        delay,
      });
      const stopHide = lifecycle.onHide(() => {
        saver.flush();
      });
      return () => {
        stopHide();
        saver.flush();
        saver.dispose();
      };
    },
  };
}
