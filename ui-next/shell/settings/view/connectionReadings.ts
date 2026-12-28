import { GraphQueryClient } from '@omniviewdev/runtime/api';
import type { GraphCatalogResult, GraphHistoryInfo } from '@omniviewdev/runtime/models';
import { useEffect, useRef, useState } from 'react';
import type { ListedPlugin } from '../connectionsService';
import { recordsConnection, type RecordedState } from '../model/recordedConnections';
import { UNKNOWN, type ConnectionFigures, type ConnectionSize } from './historyUsage';
import { cancelledWith, nothingRecorded, type AccessSource, type Nothing } from './recordedAccess';

// What the Resource history page reads of the connections it lists, as the host says it: for each recorded connection its `Info` (whether recording comes to anything, since when its history begins, and how much it holds of what it may hold) and,
// while it is connected and the host has named its environment, its catalog (how many live resources it reaches). Every call is cancelled when the page hides, the list changes or the page goes. A
// call that fails marks nothing and says nothing: not knowing is not a claim. They are read once the list is drawn and again when the host says that what it records changed, never by the clock; a catalog that was read is not read again while
// the page is open, and one that could not be read is asked for again then.

/** What the host says of the live resources a connection reaches now: its catalog. Rejects when the host cannot answer, which is no count. Cancelled when `signal` aborts. */
export type ResourcesSource = (
  plugin: string,
  connection: string,
  signal: AbortSignal,
) => Promise<GraphCatalogResult>;

/** The host's own reading, cancelled with the signal. */
export const hostResources: ResourcesSource = async (plugin, connection, signal) =>
  cancelledWith(
    GraphQueryClient.Catalog({ target: { pluginID: plugin, route: { connection } } }),
    signal,
  );

/** How many calls of the host the page has in flight at once: a window of many connections asks for each of them, and the host answers a few at a time. */
export const READ_AT_ONCE = 6;

export type Readings = {
  /** Why a recorded connection records nothing, for the ones that record nothing. */
  readonly nothing: ReadonlyMap<string, Nothing>;
  /** What each recorded connection holds, as far as the host says. */
  readonly figures: ReadonlyMap<string, ConnectionFigures>;
};

const NO_NOTHING: ReadonlyMap<string, Nothing> = new Map();
const NO_FIGURES: ReadonlyMap<string, ConnectionFigures> = new Map();
export const NO_READINGS: Readings = { nothing: NO_NOTHING, figures: NO_FIGURES };

export const keyOf = (plugin: string, connection: string): string => `${plugin}\u0000${connection}`;

/**
 * Runs `run` over `items`, at most `limit` at a time, and answers each result in the order of the items. A call that failed has no result: it is `undefined`, and the others are as they were.
 */
export async function inPool<Item, Answer>(
  items: readonly Item[],
  limit: number,
  run: (item: Item) => Promise<Answer>,
): Promise<ReadonlyArray<Answer | undefined>> {
  const answers: Array<Answer | undefined> = items.map(() => undefined);
  let next = 0;
  const work = async (): Promise<void> => {
    while (next < items.length) {
      const at = next++;
      const item = items[at];
      if (item !== undefined) {
        answers[at] = await run(item).catch(() => undefined);
      }
    }
  };

  await Promise.all(Array.from({ length: Math.min(limit, items.length) }, work));
  return answers;
}

/** When a connection's history begins, as the host says it: only to a connection that is connected and reaches something of it. */
const sinceOf = (info: GraphHistoryInfo): string | undefined =>
  info.available && info.recording?.connected === true && info.historyStart !== ''
    ? info.historyStart
    : undefined;

/** How much the history holds of what a connection reads, and how much it may hold, as the host says it, and when it said so. The host tells it only to a connection that reaches something of the history and only to the person's own window, and says zero otherwise: zero is no figure. */
const sizeOf = (info: GraphHistoryInfo, at: number): ConnectionSize | undefined => {
  if (
    !info.available ||
    info.recording?.connected !== true ||
    (info.size.usedBytes === 0 && info.size.capBytes === 0)
  ) {
    return undefined;
  }

  return { used: info.size.usedBytes, cap: info.size.capBytes, over: info.size.overCap, at };
};

/** Whether the host can say what a connection reaches: it is connected and the host has named its environment. */
const reachable = (info: GraphHistoryInfo): boolean =>
  info.available && info.recording?.connected === true && info.recording.environment;

/** The live resources a catalog counts, and whether the count is a lower bound: the host cut the list of kinds, or some population of what the connection reaches was not observed. */
export function countedOf(
  catalog: GraphCatalogResult,
): Pick<ConnectionFigures, 'resources' | 'atLeast'> {
  return {
    resources: catalog.types.reduce((total, { count }) => total + count, 0),
    atLeast: catalog.truncation.truncated || catalog.coverage.partial,
  };
}

/** Whether two readings say the same, so that a reading that changes nothing draws nothing. */
function same(a: Readings, b: Readings): boolean {
  const figures = (x: ConnectionFigures | undefined, y: ConnectionFigures | undefined): boolean =>
    x?.resources === y?.resources &&
    x?.atLeast === y?.atLeast &&
    x?.since === y?.since &&
    x?.size?.used === y?.size?.used &&
    x?.size?.cap === y?.size?.cap &&
    x?.size?.over === y?.size?.over;
  return (
    a.nothing.size === b.nothing.size &&
    [...b.nothing].every(([key, why]) => a.nothing.get(key) === why) &&
    a.figures.size === b.figures.size &&
    [...b.figures].every(([key, value]) => figures(a.figures.get(key), value))
  );
}

export type ReadingsInput = {
  /** Whether the page reads at all: its history is on and what the host records is known. */
  readonly active: boolean;
  /** What the host lists, and which of it the mode records. */
  readonly plugins: readonly ListedPlugin[];
  /** The answer of the host's list that `plugins` is from: when the host lists again, because the status of a connection changed, the batch is asked again, whether or not the list says what it did. */
  readonly listing: unknown;
  readonly record: Pick<RecordedState, 'mode' | 'chosen' | 'excluded'>;
  readonly access: AccessSource;
  readonly resources: ResourcesSource;
  /** How many times the host said that what it records changed (`useHistoryChanges`), so that the page reads again and never by the clock. */
  readonly heard: number;
  /** The time in milliseconds, which the host's answer about how much a connection's history holds is stamped with. */
  readonly now: () => number;
};

/**
 * The page's readings of the host. Asked once the list is drawn, again when the list, the recorded set or a status changes and when the host says that what it records changed (a connection that was refused after it began to record says so then). A batch
 * still waiting is not asked again, and what is waiting is cancelled when the effect goes. What the host said while a batch was waiting may be what that batch did not see: it is read again when the batch ends.
 */
export function useReadings({
  active,
  plugins,
  listing,
  record,
  access,
  resources,
  heard,
  now,
}: ReadingsInput): Readings {
  const [readings, setReadings] = useState<Readings>(NO_READINGS);
  const { mode, chosen, excluded } = record;
  // The batch that is drawn, asked again when the host says that what it records changed.
  const reread = useRef<(() => void) | undefined>(undefined);
  useEffect(() => {
    if (!active) {
      return undefined;
    }

    const asked = plugins.flatMap(({ plugin, connections: held }) =>
      held
        .filter(({ id }) =>
          recordsConnection({ mode, chosen, excluded }, { plugin, connection: id }),
        )
        .map(({ id }) => ({ plugin, connection: id })),
    );
    const controller = new AbortController();
    const { signal } = controller;
    // What a catalog counted stays for as long as the page is open: the connections whose catalog could not be read are asked for again, and no other is.
    const counted = new Map<string, Pick<ConnectionFigures, 'resources' | 'atLeast'>>();
    let reading = false;
    let again = false;
    const read = (): void => {
      if (reading) {
        again = true;
        return;
      }

      reading = true;
      // A batch ends, and what was said while it ran is read at once.
      const done = (): void => {
        reading = false;
        if (again && !signal.aborted) {
          again = false;
          read();
        }
      };

      void (async () => {
        const infos = await inPool(asked, READ_AT_ONCE, async ({ plugin, connection }) =>
          access(plugin, connection, signal),
        );
        if (signal.aborted) {
          return;
        }

        const said = now();
        const nothing = new Map<string, Nothing>();
        const since = new Map<string, string | undefined>();
        const sizes = new Map<string, ConnectionSize | undefined>();
        const connected: Array<(typeof asked)[number]> = [];
        asked.forEach(({ plugin, connection }, at) => {
          const info = infos[at];
          if (info === undefined) {
            return;
          }

          const key = keyOf(plugin, connection);
          const why = nothingRecorded(info);
          if (why !== undefined) {
            nothing.set(key, why);
          }

          since.set(key, sinceOf(info));
          sizes.set(key, sizeOf(info, said));
          if (reachable(info) && !counted.has(key)) {
            connected.push({ plugin, connection });
          }
        });
        const publish = (): void => {
          const figures = new Map<string, ConnectionFigures>();
          for (const [key, start] of since) {
            figures.set(key, {
              ...UNKNOWN,
              ...counted.get(key),
              since: start,
              size: sizes.get(key),
            });
          }

          const next: Readings = { nothing, figures };
          setReadings((held) => (same(held, next) ? held : next));
        };

        publish();
        const catalogs = await inPool(connected, READ_AT_ONCE, async ({ plugin, connection }) =>
          resources(plugin, connection, signal),
        );
        if (signal.aborted) {
          return;
        }

        connected.forEach(({ plugin, connection }, at) => {
          const catalog = catalogs[at];
          if (catalog !== undefined) {
            counted.set(keyOf(plugin, connection), countedOf(catalog));
          }
        });
        publish();
      })().then(done, done);
    };

    read();
    reread.current = read;
    return () => {
      controller.abort();
      reread.current = undefined;
    };
  }, [active, plugins, listing, mode, chosen, excluded, access, resources, now]);

  // What the host says changed after the batch began is read at once, or when the batch that is waiting ends (`read` keeps the ask).
  const told = useRef(heard);
  useEffect(() => {
    if (told.current !== heard) {
      told.current = heard;
      reread.current?.();
    }
  }, [heard]);

  return active ? readings : NO_READINGS;
}
