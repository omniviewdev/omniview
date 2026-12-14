import { onEventsReconnect } from '@omniviewdev/runtime/runtime';
import { isPlainObject } from '../core/tabs/json';
import { HOST_SCOPE, type HostCommit, type HostSnapshot, type SettingsClient } from './model/types';
import { runtimeClient } from './runtime';

// The window's client of ONE document that a host settings category keeps as a text setting (`internal/settings/layout.go` is the model: a JSON object with a `version` and a `revision`, and a commit guard that accepts only the next revision).
// It knows no member of the document but its `revision`: what the document holds is the caller's. The read is the host's snapshot (`SettingsService.GetSnapshot`), the write a commit of the whole text (`Commit`), and the window follows
// the document through the host's `settings/changed` and the events connection coming back (nothing told while it was down is replayed). A question that fails is asked again after a wait, while somebody listens.
//
// A SNAPSHOT is published when its phase or its revision changes, and not for an answer that says what the client holds already: the echo of this window's own write tells nobody. The revision is the document's own, so two reads that found the
// same revision found the same document.
//
// A WRITE is made on the revision that was read: the document written is the caller's with `revision + 1`. The guard refuses a stale window and a document it will not keep, and a refusal reaches the window as a rejected commit with no usable
// code (`CommitError` says only that the settings could not be saved), so a rejection is followed by a read: another revision is another window's write (`conflict`), the same one is a failure of this write (`failed`).

/** The waits before a question that failed is asked again, one for each try (the Settings session's own): a host that cannot be asked for their sum is left alone until its next event. */
const RETRY_WAITS_MS: readonly number[] = [500, 1_000, 2_000, 4_000, 8_000];

/** What the window needs of the host's settings service for one document. */
export type HostDocumentClient = {
  /** The host's snapshot of its own settings. */
  readonly snapshot: () => Promise<HostSnapshot>;
  /** Commits values by `category.setting`, as the settings service takes them. */
  readonly commit: (values: Readonly<Record<string, unknown>>) => Promise<HostCommit>;
  /** Listens for a change of the HOST's settings (a plugin's are not the document's). Answers the function that stops it. */
  readonly onChanged: (listener: () => void) => () => void;
  /** Listens for the page's events connection coming back after it dropped. Answers the function that stops it. */
  readonly onReconnect: (listener: () => void) => () => void;
};

/** Which setting holds the document: `category` and `setting` of the host's settings, as the snapshot names them. */
export type HostDocumentId = { readonly category: string; readonly setting: string };

export type HostDocumentSnapshot = {
  /** `loading` before the first answer; `ready` when `value` is what the host holds; `error` when the host could not be asked or holds no readable document, and `value` and `revision` are what was read last. */
  readonly phase: 'loading' | 'ready' | 'error';
  /** The document, parsed. `undefined` before the first answer. */
  readonly value: unknown;
  /** The document's own `revision`, as text; the empty text before the first answer. */
  readonly revision: string;
};

export type HostDocumentSwap =
  | { readonly kind: 'swapped' }
  | { readonly kind: 'conflict' }
  | { readonly kind: 'failed'; readonly error: unknown };

export type HostDocument = {
  /** What the window holds of the document. The same object until its phase or its revision changes. */
  readonly getSnapshot: () => HostDocumentSnapshot;
  /** Tells when the snapshot changes. The first listener starts the reading and the host's events; the last one to go stops listening. */
  readonly subscribe: (listener: () => void) => () => void;
  /** Asks the host now and answers what the window holds then: `ready` with the host's document, or `error` when the host could not be asked. It never rejects. */
  readonly read: () => Promise<HostDocumentSnapshot>;
  /** Writes `value` (a JSON object) as the next revision after `expectedRevision`. It answers after the document was read again: `swapped`, `conflict` (another window wrote first) or `failed`. It never rejects. */
  readonly swap: (expectedRevision: string, value: unknown) => Promise<HostDocumentSwap>;
};

const LOADING: HostDocumentSnapshot = { phase: 'loading', value: undefined, revision: '' };

/** The document a snapshot holds: its text parsed, and its revision. Nothing for a host that declares no such setting, a text that is not a JSON object, or a document with no revision. */
function documentOf(snapshot: HostSnapshot, { category, setting }: HostDocumentId): { readonly value: Record<string, unknown>; readonly revision: string } | undefined {
  const held = snapshot.categories[category]?.settings[setting];
  const text = held?.value ?? held?.default;
  if (typeof text !== 'string') {
    return undefined;
  }

  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return undefined;
  }

  if (!isPlainObject(value) || typeof value.revision !== 'number' || !Number.isSafeInteger(value.revision) || value.revision < 0) {
    return undefined;
  }

  return { value, revision: String(value.revision) };
}

/** The window's client of the document of one setting. */
export function createHostDocument(client: HostDocumentClient, id: HostDocumentId): HostDocument {
  const listeners = new Set<() => void>();
  let current = LOADING;
  /** The questions asked and the writes made: an answer that is not the newest is stale, and is not published. */
  let asked = 0;
  let stops: Array<() => void> = [];
  let failures = 0;
  let retry: ReturnType<typeof setTimeout> | undefined;

  const publish = (next: HostDocumentSnapshot): void => {
    if (next.phase === current.phase && next.revision === current.revision) {
      return;
    }

    current = next;
    for (const listener of [...listeners]) {
      if (listeners.has(listener)) {
        listener();
      }
    }
  };

  /** What the host said: the document it holds, or that it holds none this window can read. Answers whether it held one. */
  const hear = (snapshot: HostSnapshot): boolean => {
    const read = documentOf(snapshot, id);
    publish(read === undefined ? { ...current, phase: 'error' } : { phase: 'ready', ...read });
    return read !== undefined;
  };

  const ask = async (): Promise<void> => {
    clearTimeout(retry);
    asked += 1;
    const mine = asked;
    try {
      const snapshot = await client.snapshot();
      if (mine === asked) {
        failures = 0;
        hear(snapshot);
      }
    } catch {
      if (mine !== asked) {
        return;
      }

      publish({ ...current, phase: 'error' });
      const wait: number | undefined = RETRY_WAITS_MS[failures];
      failures += 1;
      if (wait !== undefined && listeners.size > 0) {
        retry = setTimeout(() => {
          void ask();
        }, wait);
      }
    }
  };

  /** The host's document as it is now, for a write that was refused or a reader that asks: `undefined` when it cannot be read. */
  const readAgain = async (): Promise<HostDocumentSnapshot | undefined> => {
    asked += 1;
    try {
      return hear(await client.snapshot()) ? current : undefined;
    } catch {
      return undefined;
    }
  };

  return {
    getSnapshot: () => current,
    subscribe: (listener) => {
      listeners.add(listener);
      if (listeners.size === 1) {
        const again = (): void => {
          void ask();
        };

        stops = [client.onChanged(again), client.onReconnect(again)];
        failures = 0;
        void ask();
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          clearTimeout(retry);
          for (const stop of stops) {
            stop();
          }

          stops = [];
        }
      };
    },
    read: async () => {
      const fresh = await readAgain();
      if (fresh === undefined) {
        publish({ ...current, phase: 'error' });
      }

      return current;
    },
    swap: async (expectedRevision, value) => {
      const revision = Number(expectedRevision);
      if (expectedRevision === '' || !Number.isSafeInteger(revision) || !isPlainObject(value)) {
        return { kind: 'failed', error: new Error('The document has not been read, so it is not written.') };
      }

      asked += 1;
      try {
        const answer = await client.commit({ [`${id.category}.${id.setting}`]: JSON.stringify({ ...value, revision: revision + 1 }) });
        // The newest answer: a question asked before it can no longer publish. The commit's own snapshot is the document as it is now; one that holds none (the host could not make it) is read again.
        asked += 1;
        if (!hear(answer.snapshot)) {
          await ask();
        }

        return { kind: 'swapped' };
      } catch (error) {
        const fresh = await readAgain();
        return fresh !== undefined && fresh.revision !== expectedRevision ? { kind: 'conflict' } : { kind: 'failed', error };
      }
    },
  };
}

/** The host's settings service as a document reads it: the runtime's own calls and its `settings/changed`, for the host's scope only. */
export function runtimeHostDocumentClient(settings: SettingsClient = runtimeClient()): HostDocumentClient {
  return {
    snapshot: async () => settings.snapshot(HOST_SCOPE),
    commit: async (values) => settings.commit(HOST_SCOPE, values),
    onChanged: (listener) => settings.onChanged((scope) => {
      if (scope.kind === 'host') {
        listener();
      }
    }),
    onReconnect: (listener) => onEventsReconnect(listener),
  };
}
