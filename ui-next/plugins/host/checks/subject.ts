import { addressKey } from '@omniviewdev/runtime/ui/v2';
import type { CoverageAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type { ResourceAddress } from '../../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import type { Condition } from '../../../shell/panel/problems/types';
import { conditionOfRow, sourceNameOf } from '../problems/condition';
import { reading } from '../../../shell/core/reading';
import type { HostProblems } from '../../../shell/panel/problems/hostProblems';
import type { FindingApi } from '../../../shell/checks/api';
import { uncovered, unjudged, type Uncovered } from '../../../shell/checks/coverage';
import { FINDING_KEY } from '../../../shell/checks/words';

// What the page of one object knows of its findings: the open ones, why its type is not covered where it is not, and else whether a check could not judge. All are read again at each change the host says.

export type FindingsSubject = {
  readonly plugin: string;
  readonly connection: string;
  readonly address: ResourceAddress;
};

export type SubjectSnapshot = {
  /** The open findings of the object, in the host's order. */
  readonly rows: ReadonlyArray<
    Condition & { /** The check that found it. */ readonly check: string }
  >;
  readonly gap: Uncovered | undefined;
  /** Where it is covered: how many checks are known not to judge it. */
  readonly unjudged: number;
  /** The last read failed: what is shown may be old, and nothing shown says nothing. */
  readonly failed: boolean;
};

export type Followed<Snapshot> = {
  readonly getSnapshot: () => Snapshot;
  /** Reads and follows the changes until the function it answers is called. */
  readonly subscribe: (listener: () => void) => () => void;
  readonly retry: () => void;
};

/** What `read` answers of the host, read once for all its listeners and again at each change the host says, while something listens. */
export function followed<Snapshot>(
  host: HostProblems,
  initial: Snapshot,
  read: (api: FindingApi) => Promise<Snapshot>,
  failed: (held: Snapshot) => Snapshot,
): Followed<Snapshot> {
  const listeners = new Set<() => void>();
  let snapshot = initial;
  let api: FindingApi | undefined;
  let stop: (() => void) | undefined;

  function publish(next: Snapshot): void {
    snapshot = next;
    for (const listener of [...listeners]) {
      listener();
    }
  }

  const fail = (): void => {
    publish(failed(snapshot));
  };

  const again = reading(async (current) => {
    const from = api;
    if (from === undefined || listeners.size === 0) {
      return;
    }

    const next = await read(from);
    if (current()) {
      publish(next);
    }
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
      void again();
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
        void again();
      }
    },
  };
}

/** The views of what is read now, by the window and by the text that names it: readers of one share its read, and the last to leave ends it. */
export function sharedViews<Snapshot>() {
  const views = new WeakMap<
    HostProblems,
    Map<string, { readonly view: Followed<Snapshot>; listeners: number }>
  >();
  return {
    watch(
      host: HostProblems,
      key: string,
      make: () => Followed<Snapshot>,
      listener: () => void,
    ): () => void {
      let held = views.get(host);
      if (held === undefined) {
        held = new Map();
        views.set(host, held);
      }

      let entry = held.get(key);
      if (entry === undefined) {
        entry = { view: make(), listeners: 0 };
        held.set(key, entry);
      }

      const { view } = entry;
      entry.listeners += 1;
      const stop = view.subscribe(listener);
      // The reader was told "loading" before this code had come.
      listener();
      return () => {
        stop();
        entry.listeners -= 1;
        if (entry.listeners === 0) {
          held.delete(key);
        }
      };
    },
    snapshot: (host: HostProblems, key: string): Snapshot | undefined =>
      views.get(host)?.get(key)?.view.getSnapshot(),
  };
}

/**
 * What the host holds of one object, as its page and its plugin are told it: its findings of every state, what the checks of its connection cover, and why its type is not covered where it is not. `covered` is the read of that coverage, which the
 * caller asks: of one object alone, or once for many of its connection.
 */
export async function readSubject(
  api: FindingApi,
  {
    plugin,
    connection,
    type,
    addressKey: key,
  }: {
    readonly plugin: string;
    readonly connection: string;
    readonly type: string;
    readonly addressKey: string;
  },
  covered: PromiseLike<CoverageAnswer | null>,
) {
  const [answer, coverage] = await Promise.all([
    api.subject(JSON.stringify({ plugin, connection, addressKey: key })),
    covered,
  ]);
  if (answer === null || coverage === null) {
    throw new Error('The host did not answer.');
  }

  const findings = answer.rows.filter(
    (row) => row.source === 'checks' && row.key.startsWith(FINDING_KEY),
  );
  // A finding of any state says that its check judged the object.
  const found = new Set(findings.map((row) => row.labels?.check ?? ''));
  return { findings, found, coverage, gap: uncovered(coverage, type) };
}

export function createSubjectFindings(
  host: HostProblems,
  { plugin, connection, address }: FindingsSubject,
): Followed<SubjectSnapshot> {
  return followed<SubjectSnapshot>(
    host,
    { rows: [], gap: undefined, unjudged: 0, failed: false },
    async (api) => {
      const { findings, found, coverage, gap } = await readSubject(
        api,
        { plugin, connection, type: address.type, addressKey: addressKey(address) ?? '' },
        api.coverage(JSON.stringify({ plugin, connection })),
      );
      const rows = findings
        .filter((row) => row.state === 'open')
        .map((row) => ({
          ...conditionOfRow(row, sourceNameOf(host, row), undefined),
          check: row.labels?.check ?? '',
        }));
      return {
        rows,
        gap,
        unjudged: gap === undefined ? unjudged(coverage, address.type, found) : 0,
        failed: false,
      };
    },
    (held) => ({ ...held, failed: true }),
  );
}
