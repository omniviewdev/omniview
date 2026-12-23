import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import type { Explanation, Suppression } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { FindingRef } from '../../../shell/panel/problems/types';
import { reading } from '../problems/reading';
import type { HostProblems } from '../problems/store';
import type { FindingApi } from './api';

// What a sheet knows of one finding. It holds the finding's id and asks the host again at each change, so a finding that clears, or whose connection drops, is followed while its row has left the list. It changes
// nothing here: an action is run, and what holds then is read.

/** Why the host does not answer the finding: the connection's checks are off, the connection is not checked now, or the host holds it no more. */
export type Absent = 'off' | 'unchecked' | 'forgotten';

export type FindingSnapshot = {
  /** The last that was read: kept when the finding cannot be read any more. */
  readonly explanation: Explanation | undefined;
  readonly absent: Absent | undefined;
  /** The row of the list, which alone says that the problem is snoozed. */
  readonly problem: Row | undefined;
  readonly suppression: Suppression | undefined;
  /** The last read failed: what is shown may be old. */
  readonly failed: boolean;
  /** An action is out: its question, and then its change. */
  readonly running: string | undefined;
  /** Why the last action changed nothing, or what the host does not know of it. */
  readonly refused: string | undefined;
};

const NOTHING: FindingSnapshot = { explanation: undefined, absent: undefined, problem: undefined, suppression: undefined, failed: false, running: undefined, refused: undefined };

export type FindingView = {
  readonly getSnapshot: () => FindingSnapshot;
  /** Reads the finding and follows its changes until the function it answers is called. */
  readonly subscribe: (listener: () => void) => () => void;
  readonly retry: () => void;
  /** Runs an action of the host, `action` its id. Answers whether it was done. */
  readonly run: (action: string, input: Readonly<Record<string, unknown>>) => Promise<boolean>;
  readonly openLink: (url: string) => void;
};

/** `read`, or nothing where the host says that it holds no such thing. */
async function held<T>(read: PromiseLike<T | null>): Promise<T | undefined> {
  try {
    return (await read) ?? undefined;
  } catch (error) {
    if (parseAppError(error).code !== 'NOT_FOUND') {
      throw error;
    }

    return undefined;
  }
}

async function suppressionOf(api: FindingApi, { plugin, connection }: FindingRef, id: string): Promise<Suppression | undefined> {
  let cursor = '';
  do {
    let page;
    try {
      page = await api.suppressions(JSON.stringify({ plugin, connection, cursor }));
    } catch (error) {
      // A page of a browser is told no value a person set.
      if (parseAppError(error).code !== 'FORBIDDEN') {
        throw error;
      }

      return undefined;
    }

    const found = page?.suppressions.find((one) => one.id === id);
    if (found !== undefined) {
      return found;
    }

    cursor = page?.next ?? '';
  } while (cursor !== '');

  return undefined;
}

export function createFindingView(host: HostProblems, finding: FindingRef, row: string): FindingView {
  const listeners = new Set<() => void>();
  let snapshot = NOTHING;
  let api: FindingApi | undefined;
  let stop: (() => void) | undefined;

  function publish(patch: Partial<FindingSnapshot>): void {
    snapshot = { ...snapshot, ...patch };
    for (const listener of [...listeners]) {
      listener();
    }
  }

  async function whyAbsent(from: FindingApi): Promise<Absent> {
    const coverage = await from.coverage(JSON.stringify({ plugin: finding.plugin, connection: finding.connection }));
    if (coverage?.off === true) {
      return 'off';
    }

    return (coverage?.unread ?? '') === '' ? 'forgotten' : 'unchecked';
  }

  const read = reading(
    async (current) => {
      const from = api;
      if (from === undefined || listeners.size === 0) {
        return;
      }

      const [explanation, problem] = await Promise.all([
        held(from.explain(JSON.stringify({ plugin: finding.plugin, connection: finding.connection, id: finding.id }))),
        held(from.problem(JSON.stringify({ id: row }))),
      ]);
      const absent = explanation === undefined ? await whyAbsent(from) : undefined;
      const by = explanation?.detail.finding.suppressedBy ?? '';
      const suppression = by === '' ? undefined : await suppressionOf(from, finding, by);
      if (current()) {
        publish({ explanation: explanation ?? snapshot.explanation, absent, problem, suppression, failed: false });
      }
    },
    () => {
      publish({ failed: true });
    },
  );

  async function follow(): Promise<void> {
    try {
      api ??= await host.api?.findings();
    } catch {
      publish({ failed: true });
      return;
    }

    // Closed, or followed already, while the calls were loaded.
    if (api === undefined || listeners.size === 0 || stop !== undefined) {
      return;
    }

    const changed = (): void => {
      void read();
    };

    const stops = [api.onChange(changed), host.follow(changed, () => undefined)];
    stop = () => {
      for (const one of stops) {
        one();
      }
    };

    changed();
  }

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      void follow();
      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          stop?.();
          stop = undefined;
        }
      };
    },
    retry: () => {
      if (api === undefined) {
        void follow();
      } else {
        void read();
      }
    },
    run: async (action, input) => {
      if (api === undefined || snapshot.running !== undefined) {
        return false;
      }

      publish({ running: action, refused: undefined });
      try {
        await api.run(JSON.stringify({ action, input }));
      } catch (error) {
        const { code, detail } = parseAppError(error);
        // A person who says no changed nothing, and is told nothing.
        publish({ running: undefined, refused: code === 'DECLINED' ? undefined : detail });
        return false;
      }

      publish({ running: undefined });
      void read();
      return true;
    },
    openLink: (url) => {
      void api?.openLink(url).catch(() => {
        publish({ refused: 'The host did not open this address.' });
      });
    },
  };
}
