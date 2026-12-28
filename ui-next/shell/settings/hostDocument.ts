import { onEventsReconnect } from '@omniviewdev/runtime/runtime';
import { isPlainObject } from '../core/tabs/json';
import { HOST_SCOPE, type HostCommit, type HostSnapshot, type SettingsClient } from './model/types';
import { runtimeClient } from './runtime';

// The window's client of ONE document that a host settings category keeps as a text setting (`internal/settings/layout.go` is the model: a JSON object with a `version` and a `revision`, and a commit guard that accepts only the next revision).
// It knows no member of the document but its `revision`: what the document holds is the caller's. The read is the host's snapshot (`SettingsService.GetSnapshot`), the write a commit of the whole text (`Commit`), and the window follows
// the document through the host's `settings/changed`, for the commits that wrote to its category and no others, and the events connection coming back (nothing told while it was down is replayed). A question that fails is asked again after a
// wait, while somebody listens.
//
// A SNAPSHOT is published when its phase or its revision changes, and not for an answer that says what the client holds already: the echo of this window's own write tells nobody. The revision is the document's own, so two reads that found the
// same revision found the same document, and it only goes up: an answer with a lower one than the client holds is an old answer that came late (a question the host took before a write, the commit's own answer after another window's write), and is
// dropped. An answer is published when its question is the newest asked, and, whichever question it answers, when it holds a higher revision than the client does: that is news, and the newest question brings it or a later one. The first answer
// to the newest question after the events connection came back is published whatever its revision: the host may be another one (restarted on a fresh state directory), and its revisions start again.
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
  /** Listens for a commit of the HOST's settings (a plugin's are not the document's), and tells the listener the ids of the categories it wrote to. Answers the function that stops it. */
  readonly onChanged: (listener: (categories: readonly string[]) => void) => () => void;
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

/** A revision to compare by: the empty one, before the first answer, is below every revision. */
const rank = (revision: string): number => (revision === '' ? -1 : Number(revision));

/** A document as a snapshot holds it: its text parsed, and its revision. */
type Read = { readonly value: Record<string, unknown>; readonly revision: string };

/** The document a snapshot holds. Nothing for a host that declares no such setting, a text that is not a JSON object, or a document with no revision. */
function documentOf(
  snapshot: HostSnapshot,
  { category, setting }: HostDocumentId,
): Read | undefined {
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

  if (
    !isPlainObject(value) ||
    typeof value.revision !== 'number' ||
    !Number.isSafeInteger(value.revision) ||
    value.revision < 0
  ) {
    return undefined;
  }

  return { value, revision: String(value.revision) };
}

/** The window's client of the document of one setting. */
export function createHostDocument(client: HostDocumentClient, id: HostDocumentId): HostDocument {
  const listeners = new Set<() => void>();
  let current = LOADING;
  /** The questions asked and the writes begun, in order: the answer to one that is not the newest may hold less than a newer one will. */
  let asked = 0;
  /** The events connection came back, and no answer to the newest question has been taken since: the host may be another one, whose revisions start again. */
  let restarted = false;
  let stops: Array<() => void> = [];
  let failures = 0;
  let retry: ReturnType<typeof setTimeout> | undefined;

  /** Makes `next` what the window holds, and tells the listeners when its phase or its revision is new to them. A lower revision is an old answer that came late and is not published, unless `restart` says that the host's revisions start again. */
  const publish = (next: HostDocumentSnapshot, restart = false): void => {
    if (
      (!restart && rank(next.revision) < rank(current.revision)) ||
      (next.phase === current.phase && next.revision === current.revision)
    ) {
      return;
    }

    current = next;
    for (const listener of [...listeners]) {
      if (listeners.has(listener)) {
        listener();
      }
    }
  };

  /**
   * The document the host held at an answer: published when the question it answers is the newest, and, whichever it is, when its revision is higher than the one held. The first answer to the newest question after the events connection
   * came back is published whatever its revision (`restarted`). Answers the document.
   */
  const take = (read: Read, newest: boolean): HostDocumentSnapshot => {
    const document: HostDocumentSnapshot = { phase: 'ready', ...read };
    const restart = newest && restarted;
    if (restart) {
      restarted = false;
    }

    if (newest || rank(document.revision) > rank(current.revision)) {
      publish(document, restart);
    }

    return document;
  };

  /** What the host said to a question: the document it holds, or `undefined` when it holds none this window can read, which the newest question says as an error. */
  const hear = (snapshot: HostSnapshot, newest: boolean): HostDocumentSnapshot | undefined => {
    const read = documentOf(snapshot, id);
    if (read === undefined) {
      if (newest) {
        publish({ ...current, phase: 'error' });
      }

      return undefined;
    }

    return take(read, newest);
  };

  const ask = async (): Promise<void> => {
    clearTimeout(retry);
    asked += 1;
    const mine = asked;
    try {
      const snapshot = await client.snapshot();
      if (mine === asked) {
        failures = 0;
      }

      hear(snapshot, mine === asked);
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

  /** The host's document as it is now, for a write that was refused or a reader that asks: the document it held, `undefined` when it cannot be read. It is published as any answer is. */
  const readAgain = async (): Promise<HostDocumentSnapshot | undefined> => {
    asked += 1;
    const mine = asked;
    try {
      return hear(await client.snapshot(), mine === asked);
    } catch {
      if (mine === asked) {
        publish({ ...current, phase: 'error' });
      }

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

        stops = [
          client.onChanged((categories) => {
            if (categories.includes(id.category)) {
              again();
            }
          }),
          client.onReconnect(() => {
            // The host may be another one (it restarted on a fresh state directory): its revisions start again, and the one held is no reason to ignore the answer.
            restarted = true;
            again();
          }),
        ];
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
      await readAgain();
      return current;
    },
    swap: async (expectedRevision, value) => {
      const revision = Number(expectedRevision);
      if (expectedRevision === '' || !Number.isSafeInteger(revision) || !isPlainObject(value)) {
        return {
          kind: 'failed',
          error: new Error('The document has not been read, so it is not written.'),
        };
      }

      // A question asked before the write took the document as it was before it.
      asked += 1;
      const mine = asked;
      try {
        const answer = await client.commit({
          [`${id.category}.${id.setting}`]: JSON.stringify({ ...value, revision: revision + 1 }),
        });
        // The commit's snapshot is the document as the host took it with this write: the revision after the one that was read, unless another window has written since. A question asked while the write was out is not dropped (the event of
        // another window's write asks one): its answer brings this revision or a later one. A snapshot that holds no document (the host could not make it) is asked for again.
        const read = documentOf(answer.snapshot, id);
        if (read === undefined) {
          await ask();
        } else {
          take(read, mine === asked);
        }

        return { kind: 'swapped' };
      } catch (error) {
        const fresh = await readAgain();
        return fresh !== undefined && fresh.revision !== expectedRevision
          ? { kind: 'conflict' }
          : { kind: 'failed', error };
      }
    },
  };
}

/** The host's settings service as a document reads it: the runtime's own calls and its `settings/changed`, for the host's scope only. */
export function runtimeHostDocumentClient(
  settings: SettingsClient = runtimeClient(),
): HostDocumentClient {
  return {
    snapshot: async () => settings.snapshot(HOST_SCOPE),
    commit: async (values) => settings.commit(HOST_SCOPE, values),
    onChanged: (listener) =>
      settings.onChanged((change) => {
        if (change.kind === 'host') {
          listener(change.categories);
        }
      }),
    onReconnect: (listener) => onEventsReconnect(listener),
  };
}
