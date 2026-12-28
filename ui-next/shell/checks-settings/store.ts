import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import type {
  ChecksAnswer,
  CoverageAnswer,
  Suppression,
} from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import { reading } from '../../plugins/host/problems/reading';
import type { ChecksSettingsApi } from './api';

// What the Checks page knows. It reads one connection at a time, again at each change the host tells, and changes nothing itself: an action is run, which the host asks the person about, and what holds then is read.

export type ConnectionRef = {
  readonly key: string;
  readonly plugin: string;
  readonly connection: string;
  readonly name: string;
};

export type Held = {
  /** The key of the connection this is of. */
  readonly of: string;
  readonly checks: ChecksAnswer;
  readonly coverage: CoverageAnswer;
  /** Absent for a page of a browser, which is told none. */
  readonly suppressions: readonly Suppression[] | undefined;
};

export type ChecksSnapshot = {
  /** Absent while they have not been listed. */
  readonly connections: readonly ConnectionRef[] | undefined;
  readonly selected: ConnectionRef | undefined;
  /** What was last read of the chosen connection: kept when a later read fails. */
  readonly held: Held | undefined;
  readonly failed: boolean;
  /** An action is out: its question, and then its change. */
  readonly running: boolean;
  /** Why the last command did nothing. */
  readonly refused: string | undefined;
};

export type ChecksStore = {
  readonly getSnapshot: () => ChecksSnapshot;
  /** Reads and follows until the function it answers is called. */
  readonly subscribe: (listener: () => void) => () => void;
  readonly select: (key: string) => void;
  readonly retry: () => void;
  /** Runs an action of the host on the chosen connection, `action` its id and `input` what it takes besides the connection. Answers whether it was done. */
  readonly run: (action: string, input?: Readonly<Record<string, unknown>>) => Promise<boolean>;
  readonly exportSuppressions: () => Promise<void>;
};

async function suppressionsOf(
  api: ChecksSettingsApi,
  plugin: string,
  connection: string,
): Promise<readonly Suppression[] | undefined> {
  const found: Suppression[] = [];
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

    found.push(...(page?.suppressions ?? []));
    cursor = page?.next ?? '';
  } while (cursor !== '');

  return found;
}

export function createChecksStore(api: ChecksSettingsApi): ChecksStore {
  const listeners = new Set<() => void>();
  let snapshot: ChecksSnapshot = {
    connections: undefined,
    selected: undefined,
    held: undefined,
    failed: false,
    running: false,
    refused: undefined,
  };
  let stop: (() => void) | undefined;

  function publish(patch: Partial<ChecksSnapshot>): void {
    snapshot = { ...snapshot, ...patch };
    for (const listener of [...listeners]) {
      listener();
    }
  }

  const failed = (): void => {
    publish({ failed: true });
  };

  const read = reading(async (current) => {
    const at = snapshot.selected;
    if (at === undefined || listeners.size === 0) {
      return;
    }

    const request = JSON.stringify({ plugin: at.plugin, connection: at.connection });
    const [checks, coverage, suppressions] = await Promise.all([
      api.checks(request),
      api.coverage(request),
      suppressionsOf(api, at.plugin, at.connection),
    ]);
    if (checks === null || coverage === null) {
      throw new Error('The host answered nothing.');
    }

    // Of another connection than the one that is chosen now: the read that the choice asked for follows.
    if (current() && snapshot.selected?.key === at.key) {
      publish({ held: { of: at.key, checks, coverage, suppressions }, failed: false });
    }
  }, failed);

  function choose(selected: ConnectionRef | undefined): void {
    publish(
      selected?.key === snapshot.selected?.key
        ? { selected }
        : { selected, held: undefined, failed: false, refused: undefined },
    );
    void read();
  }

  const list = reading(async (current) => {
    const plugins = await api.connections.list();
    const connections = plugins.flatMap(({ plugin, connections: held }) =>
      held.map(({ id, name }): ConnectionRef => ({
        key: `${plugin}\n${id}`,
        plugin,
        connection: id,
        name: `${name} (${plugin})`,
      })),
    );
    if (current()) {
      publish({ connections });
      choose(connections.find(({ key }) => key === snapshot.selected?.key) ?? connections[0]);
    }
  }, failed);

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      if (stop === undefined) {
        const stops = [
          api.onChange(() => {
            void read();
          }),
          // A status also changes what is covered: the listing reads the connection again.
          api.connections.onChanged(() => {
            void list();
          }),
        ];
        stop = () => {
          for (const one of stops) {
            one();
          }
        };

        void list();
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          stop?.();
          stop = undefined;
        }
      };
    },
    select: (key) => {
      choose(snapshot.connections?.find((one) => one.key === key));
    },
    retry: () => {
      publish({ failed: false });
      void (snapshot.connections === undefined ? list() : read());
    },
    run: async (action, input = {}) => {
      const at = snapshot.selected;
      if (at === undefined || snapshot.running) {
        return false;
      }

      publish({ running: true, refused: undefined });
      try {
        await api.run(
          JSON.stringify({
            action,
            input: { plugin: at.plugin, connection: at.connection, ...input },
          }),
        );
      } catch (error) {
        const { code, detail } = parseAppError(error);
        // A person who says no changed nothing, and is told nothing.
        publish({ running: false, refused: code === 'DECLINED' ? undefined : detail });
        return false;
      }

      publish({ running: false });
      void read();
      return true;
    },
    exportSuppressions: async () => {
      const at = snapshot.selected;
      if (at === undefined) {
        return;
      }

      publish({ refused: undefined });
      try {
        const answer = await api.exportSuppressions(
          JSON.stringify({ plugin: at.plugin, connection: at.connection }),
        );
        if (answer !== null) {
          // A connection's id may hold a path's separator, which no file name does.
          await api.save(
            `suppressions-${at.connection.replace(/[^\w.-]+/g, '_')}.yaml`,
            answer.yaml,
          );
        }
      } catch {
        publish({ refused: 'The suppressions could not be saved.' });
      }
    },
  };
}
