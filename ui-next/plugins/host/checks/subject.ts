import { addressKey } from '@omniviewdev/runtime/ui/v2';
import type { ResourceAddress } from '../../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import type { Condition } from '../../../shell/panel/problems/types';
import { conditionOfRow, sourceNameOf } from '../problems/condition';
import { reading } from '../problems/reading';
import type { HostProblems } from '../problems/store';
import type { FindingApi } from './api';
import { uncovered, unjudged, type Uncovered, type Unjudged } from './coverage';
import { FINDING_KEY } from './words';

// What the page of one object knows of its findings: the open ones, why its type is not covered where it is not, and else whether a check could not judge. All are read again at each change the host says.

export type FindingsSubject = { readonly plugin: string; readonly connection: string; readonly address: ResourceAddress };

export type SubjectSnapshot = {
  /** The open findings of the object, in the host's order. */
  readonly rows: readonly Condition[];
  readonly gap: Uncovered | undefined;
  /** Where it is covered: the checks that could not judge objects of its type. */
  readonly unjudged: Unjudged | undefined;
  /** The last read failed: what is shown may be old, and nothing shown says nothing. */
  readonly failed: boolean;
};

export type SubjectFindings = {
  readonly getSnapshot: () => SubjectSnapshot;
  /** Reads and follows the changes until the function it answers is called. */
  readonly subscribe: (listener: () => void) => () => void;
  readonly retry: () => void;
};

export function createSubjectFindings(host: HostProblems, { plugin, connection, address }: FindingsSubject): SubjectFindings {
  const listeners = new Set<() => void>();
  let snapshot: SubjectSnapshot = { rows: [], gap: undefined, unjudged: undefined, failed: false };
  let api: FindingApi | undefined;
  let stop: (() => void) | undefined;

  function publish(next: SubjectSnapshot): void {
    snapshot = next;
    for (const listener of [...listeners]) {
      listener();
    }
  }

  const fail = (): void => {
    publish({ ...snapshot, failed: true });
  };

  const read = reading(async (current) => {
    const from = api;
    if (from === undefined || listeners.size === 0) {
      return;
    }

    const [answer, coverage] = await Promise.all([
      from.subject(JSON.stringify({ plugin, connection, addressKey: addressKey(address) ?? '' })),
      from.coverage(JSON.stringify({ plugin, connection })),
    ]);
    if (!current()) {
      return;
    }

    if (answer === null || coverage === null) {
      throw new Error('The host did not answer.');
    }

    const rows = answer.rows
      .filter((row) => row.source === 'checks' && row.key.startsWith(FINDING_KEY) && row.state === 'open')
      .map((row) => conditionOfRow(row, sourceNameOf(host, row), undefined));
    const gap = uncovered(coverage, address.type);
    publish({ rows, gap, unjudged: gap === undefined ? unjudged(coverage, address.type) : undefined, failed: false });
  }, fail);

  async function follow(): Promise<void> {
    try {
      api ??= await host.api?.findings();
    } catch {
      fail();
      return;
    }

    // Gone, or followed already, while the calls were loaded.
    if (api === undefined || listeners.size === 0 || stop !== undefined) {
      return;
    }

    const changed = (): void => {
      void read();
    };

    const stops = [api.onChange(changed), host.follow(changed, changed)];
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
  };
}
