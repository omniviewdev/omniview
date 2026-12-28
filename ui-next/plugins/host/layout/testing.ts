import type { HostCommit, HostSnapshot } from '../../../shell/settings/model/types';
import type { HostDocumentClient } from '../../../shell/settings/hostDocument';

// The host's settings service as far as the layout document goes, kept in memory, for the tests of the window's layout and for the probes that draw the host's own tables with the person's choices. It decides a commit as the host's guard does
// (`internal/settings/layout.go`): a JSON object of version 1 whose revision is the stored one plus one and that is at most 256 KiB, and a refusal reaches the window as a rejected commit with no code, as it does there. Every window is a
// `client()`; a commit is told to every window's `onChanged`, the one that wrote it too, as the host's `settings/changed` is, with the category it wrote to.

/** What the host answers to a refused commit: the words of the real one, which carry no code. */
export const REFUSED = 'Settings could not be saved. Check the values and try again.';

export const EMPTY_DOCUMENT = '{"version":1,"revision":0,"lists":{},"details":{},"chrome":{}}';

export type MemoryLayoutHost = {
  /** One window's client of the service. */
  readonly client: () => HostDocumentClient;
  /** The document as the host holds it, parsed. */
  readonly document: () => unknown;
  /** The commits the host took, in order, as the documents that were committed. */
  readonly commits: readonly unknown[];
  /** The commits asked for, taken or refused. */
  readonly attempts: () => number;
  /** The reads of the host's snapshot, in every window. */
  readonly reads: () => number;
  /** A commit that wrote to other categories than the layout's: every window is told, as the host tells them. */
  readonly elsewhere: (categories: readonly string[]) => void;
  /** Another window's write, taken as it is: the host's own revision + 1 is set on `value`. */
  readonly remote: (value: Record<string, unknown>) => void;
  /** From now on the host tells no window that its settings changed, until `release`: a window that does not hear is a window that writes on what it last read. */
  readonly mute: () => void;
  /** Tells the windows that the settings changed, if they were not told while muted. */
  readonly release: () => void;
  /** The next `count` reads and commits fail, as a host that cannot be reached does. */
  readonly fail: (count?: number) => void;
};

export function memoryLayoutHost(initial: unknown = JSON.parse(EMPTY_DOCUMENT)): MemoryLayoutHost {
  let text = JSON.stringify(initial);
  let muted = false;
  let missed = false;
  let failing = 0;
  let attempts = 0;
  let reads = 0;
  const commits: unknown[] = [];
  const listeners = new Set<(categories: readonly string[]) => void>();

  const snapshot = (): HostSnapshot => ({
    categories: {
      layout: {
        id: 'layout',
        label: 'Layout',
        description: '',
        icon: '',
        settings: {
          document: { id: 'document', label: 'Layout', description: '', type: 'text', value: text },
        },
      },
    },
  });

  const say = (categories: readonly string[]): void => {
    queueMicrotask(() => {
      for (const listener of [...listeners]) {
        listener(categories);
      }
    });
  };

  const tell = (): void => {
    if (muted) {
      missed = true;
      return;
    }

    say(['layout']);
  };

  const revisionOf = (value: string): number => {
    const parsed: unknown = JSON.parse(value);
    return typeof parsed === 'object' &&
      parsed !== null &&
      'revision' in parsed &&
      typeof parsed.revision === 'number'
      ? parsed.revision
      : 0;
  };

  const guard = (proposed: unknown): string => {
    if (typeof proposed !== 'string' || new TextEncoder().encode(proposed).length > 256 * 1024) {
      throw new Error(REFUSED);
    }

    let value: unknown;
    try {
      value = JSON.parse(proposed);
    } catch {
      throw new Error(REFUSED);
    }

    if (
      typeof value !== 'object' ||
      value === null ||
      Array.isArray(value) ||
      !('version' in value) ||
      value.version !== 1 ||
      revisionOf(proposed) !== revisionOf(text) + 1
    ) {
      throw new Error(REFUSED);
    }

    return proposed;
  };

  const unreachable = (): void => {
    if (failing > 0) {
      failing -= 1;
      throw new Error('The host did not answer.');
    }
  };

  return {
    client: () => ({
      snapshot: async () => {
        reads += 1;
        unreachable();
        return snapshot();
      },
      commit: async (values): Promise<HostCommit> => {
        attempts += 1;
        unreachable();
        text = guard(values['layout.document']);
        commits.push(JSON.parse(text));
        tell();
        return { snapshot: snapshot(), applied: true, uncertain: false, message: '' };
      },
      onChanged: (listener) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
      onReconnect: () => () => undefined,
    }),
    document: () => JSON.parse(text),
    commits,
    attempts: () => attempts,
    reads: () => reads,
    elsewhere: say,
    remote: (value) => {
      text = JSON.stringify({ ...value, revision: revisionOf(text) + 1 });
      tell();
    },
    mute: () => {
      muted = true;
    },
    release: () => {
      muted = false;
      if (missed) {
        missed = false;
        tell();
      }
    },
    fail: (count = 1) => {
      failing = count;
    },
  };
}
