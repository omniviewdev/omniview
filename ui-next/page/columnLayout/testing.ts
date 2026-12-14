import type { PluginDataSnapshot, PluginDataSwap } from '@omniviewdev/runtime/ui/v2';
import { vi, type Mock } from 'vitest';
import { HOST_OWNER } from './hostColumns';
import { createColumnLayouts, type ColumnLayouts, type LayoutBackend } from './store';

// A stand-in for the runtime's `pluginData` store of one key, for the tests of the column layout store and of what draws from it. It is what the runtime's store is as far as the layout store reads it: a snapshot (`phase`, `value`,
// `revision`) that changes when the host's key is read again, and a compare-and-swap that answers after the key was read again. The host's key is its own (`host`), and nothing reads it until the test says the host answered (`answer`),
// as a first read that takes its time is the case to test; a write is decided as the host decides it (the revision that was read), or as the test says (`hold`, then `settle`).

export type Swap = { readonly expected: string; readonly value: unknown };

export type FakeBackend = LayoutBackend & {
  /** What the host keeps under the key. */
  readonly host: () => { readonly value: unknown; readonly revision: string };
  /** The host answers a read with what it keeps (the first read, or a later one): the phase is `ready`. */
  readonly answer: () => void;
  /** Another window wrote the key, and this one read it again. */
  readonly remote: (value: unknown) => void;
  /** Another window writes the key just after the next swap of this one lands, before this one reads the key again. */
  readonly interleave: (value: unknown) => void;
  /** A read fails: the phase is `error` and the last answer is kept. */
  readonly fail: () => void;
  /** The next read fails, whoever asked for it (the read that follows a swap, say). */
  readonly failNextRead: () => void;
  /** The swaps this backend was asked for, in order. */
  readonly swaps: readonly Swap[];
  /** From now on a swap waits for `settle`. */
  readonly hold: () => void;
  /** Answers the oldest swap that waits: as the host decides it, or as `kind` says. */
  readonly settle: (kind?: 'conflict' | 'failed' | 'refused') => void;
  /** How many listeners follow the snapshot. */
  readonly followers: () => number;
};

const copy = (value: unknown): unknown => (value === undefined ? undefined : JSON.parse(JSON.stringify(value)));

export function fakeBackend(stored?: unknown): FakeBackend {
  let host = { value: copy(stored), revision: stored === undefined ? '' : 'r0' };
  let sequence = 0;
  let snapshot: PluginDataSnapshot = { phase: 'loading', value: undefined, revision: '' };
  let holding = false;
  let readFails = false;
  let interleaved: { readonly value: unknown } | undefined;
  const listeners = new Set<() => void>();
  const swaps: Swap[] = [];
  const waiting: Array<(kind: 'conflict' | 'failed' | 'refused' | undefined) => void> = [];

  const publish = (next: PluginDataSnapshot): void => {
    if (next.phase === snapshot.phase && next.revision === snapshot.revision) {
      return;
    }

    snapshot = next;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const read = (): void => {
    if (readFails) {
      readFails = false;
      publish({ ...snapshot, phase: 'error' });
      return;
    }

    publish({ phase: 'ready', value: copy(host.value), revision: host.revision });
  };

  const decide = (expected: string, value: unknown, forced: 'conflict' | 'failed' | 'refused' | undefined): PluginDataSwap => {
    if (forced === 'refused') {
      return { kind: 'refused', reason: 'too-large' };
    }

    if (forced === 'failed') {
      read();
      return { kind: 'failed', error: new Error('The host did not answer.') };
    }

    if (forced === undefined && expected === host.revision) {
      sequence += 1;
      host = { value: copy(value), revision: `r${String(sequence)}` };
      if (interleaved !== undefined) {
        sequence += 1;
        host = { value: copy(interleaved.value), revision: `r${String(sequence)}` };
        interleaved = undefined;
      }

      read();
      return { kind: 'swapped' };
    }

    read();
    return { kind: 'conflict' };
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => snapshot,
    swap: async (expected, value) => {
      swaps.push({ expected, value: copy(value) });
      if (!holding) {
        return decide(expected, value, undefined);
      }

      const forced = await new Promise<'conflict' | 'failed' | 'refused' | undefined>((resolve) => {
        waiting.push(resolve);
      });
      return decide(expected, value, forced);
    },
    host: () => host,
    answer: read,
    remote: (value) => {
      sequence += 1;
      host = { value: copy(value), revision: `r${String(sequence)}` };
      read();
    },
    interleave: (value) => {
      interleaved = { value };
    },
    fail: () => {
      publish({ ...snapshot, phase: 'error' });
    },
    failNextRead: () => {
      readFails = true;
    },
    swaps,
    hold: () => {
      holding = true;
    },
    settle: (kind) => {
      waiting.shift()?.(kind);
    },
    followers: () => listeners.size,
  };
}

export type HostWindow = {
  readonly layouts: ColumnLayouts;
  readonly backend: FakeBackend;
  /** What the stores said of a problem of their own (a refused choice, a damaged document, a write the host could not take). */
  readonly reported: Mock;
};

/**
 * A window that keeps the choices of the host's own tables: the store of the host's owner over a stand-in for the host's saved state, started as the window starts it. The first read has been answered, unless `answered` says it has not
 * (the test then answers it with `backend.answer()`).
 */
export function hostWindow(stored?: unknown, { answered = true }: { readonly answered?: boolean } = {}): HostWindow {
  const backend = fakeBackend(stored);
  const reported = vi.fn();
  const layouts = createColumnLayouts({ backend: () => backend, lifecycle: { onHide: () => () => undefined }, report: reported });
  layouts.activate(HOST_OWNER);
  if (answered) {
    backend.answer();
  }

  return { layouts, backend, reported };
}
