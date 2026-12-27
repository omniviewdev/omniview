import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import type { Explanation, Suppression } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { FindingRef } from '../../../shell/panel/problems/types';
import { reading } from '../problems/reading';
import type { HostProblems } from '../problems/store';
import type { FindingApi } from './api';
import { uncovered } from './coverage';
import { FINDING_KEY } from './words';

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
  /** What the window calls the plugin and the connection; the connection's id where it has no name. */
  readonly pluginName: string;
  readonly connectionName: string;
  /** Of a finding that a relist left unconfirmed: why its type is not fully read now, or nothing where it is. */
  readonly typeUnread: string | undefined;
  /** The last read failed: what is shown may be old. */
  readonly failed: boolean;
  /** An action is out: its question, and then its change. */
  readonly running: string | undefined;
  /** Why the last action changed nothing, or what the host does not know of it. */
  readonly refused: string | undefined;
};

const NOTHING = { explanation: undefined, absent: undefined, problem: undefined, suppression: undefined, typeUnread: undefined, failed: false, running: undefined, refused: undefined } as const;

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

const quoted = (value: string): string => `"${value.replace(/[\\"]/g, '\\$&')}"`;

/** The row of the list that is of a finding, among those of its check on its connection. */
async function listed(api: FindingApi, { plugin, connection, id }: FindingRef, check: string): Promise<Row | undefined> {
  const query = `source:checks plugin:${quoted(plugin)} connection:${quoted(connection)} check:${quoted(check)}`;
  let cursor = '';
  do {
    const page = await api.search(JSON.stringify({ query, cursor, limit: 500 }));
    const found = page?.rows.find((one) => one.source === 'checks' && one.key === `${FINDING_KEY}${id}`);
    if (found !== undefined) {
      return found;
    }

    cursor = page?.cursor ?? '';
  } while (cursor !== '');

  return undefined;
}

/** `opened` is the id of the row the sheet was opened from, where it was opened from one. */
export function createFindingView(host: HostProblems, finding: FindingRef, opened: string | undefined): FindingView {
  const listeners = new Set<() => void>();
  const names = () => ({ pluginName: host.nameOfPlugin(finding.plugin), connectionName: host.nameOfConnection(finding.plugin, finding.connection) ?? finding.connection });
  let row = opened;
  let snapshot: FindingSnapshot = { ...NOTHING, ...names() };
  let api: FindingApi | undefined;
  let stop: (() => void) | undefined;

  function publish(patch: Partial<FindingSnapshot>): void {
    snapshot = { ...snapshot, ...patch };
    for (const listener of [...listeners]) {
      listener();
    }
  }

  const coverageOf = (from: FindingApi) => from.coverage(JSON.stringify({ plugin: finding.plugin, connection: finding.connection }));

  async function whyAbsent(from: FindingApi): Promise<Absent> {
    const coverage = await coverageOf(from);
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

      const explanation = await held(from.explain(JSON.stringify({ plugin: finding.plugin, connection: finding.connection, id: finding.id })));
      let problem: Row | undefined;
      if (row !== undefined) {
        problem = await held(from.problem(JSON.stringify({ id: row })));
      } else if (explanation !== undefined) {
        problem = await listed(from, finding, explanation.detail.finding.check);
        row = problem?.id;
      }

      const relisted = explanation?.detail.finding.staleCause === 'relist' ? explanation.detail.finding.type : undefined;
      const coverage = relisted === undefined ? undefined : await coverageOf(from);
      const typeUnread = relisted === undefined || !coverage ? undefined : uncovered(coverage, relisted)?.reason;
      const absent = explanation === undefined ? await whyAbsent(from) : undefined;
      const by = explanation?.detail.finding.suppressedBy ?? '';
      const suppression = by === '' ? undefined : await suppressionOf(from, finding, by);
      if (current()) {
        publish({ explanation: explanation ?? snapshot.explanation, absent, problem, suppression, typeUnread, failed: false });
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

    const stops = [api.onChange(changed), host.follow(changed, () => {
      publish(names());
    })];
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
