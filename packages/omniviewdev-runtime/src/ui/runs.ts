import { Events } from '@wailsio/runtime';
import { useCallback, useSyncExternalStore } from 'react';
import { runAction } from '../action/service';
import { onEventsReconnect } from '../eventsReconnect';
import { useOwnerPluginId } from '../hooks/boundPlugin';
import { tellAll } from '../listen';
import type { AccessRoute } from '../resource/v2/domain';
import { encodeRequestJSON } from '../resource/v2/requestJSON';
import type { RunView } from './createObject';

// The runs of a plugin's creates, live. The host's record is the truth and this side keeps none of its own: the event `runs/changed` says that something changed and has no words, and each question that is on screen is then read again.

/** One run as the host sends it: its view, and what the window needs beside it to draw and to serve its line. */
export type RunEntry = {
  readonly run: RunView;
  readonly connection: string;
  readonly type: string;
  /** The plugin's display name. */
  readonly pluginName: string;
  /** When the words change by themselves, as those with a time do. */
  readonly againMs?: number;
};

/** What the host says of a change. An empty member stands for any. */
type RunsChanged = {
  readonly plugin: string;
  readonly run: string;
  readonly connection: string;
  readonly type: string;
};

type Asked = { readonly run: string } | { readonly route: AccessRoute; readonly type: string };

/** When a read that failed is made again. */
const RETRY_MS = 5_000;

type Snapshot = { readonly entries: readonly RunEntry[]; readonly runs: readonly RunView[] };
const NONE: Snapshot = Object.freeze({ entries: Object.freeze([]), runs: Object.freeze([]) });

type Query = {
  snapshot: Snapshot;
  readonly listeners: Set<() => void>;
  readonly close: () => void;
};

/** The questions on screen, by their key: the JSON of the plugin and of what is asked. One that nobody shows is let go of. */
const queries = new Map<string, Query>();

function concerns(asked: Asked, changed: RunsChanged): boolean {
  if ('run' in asked) return changed.run === '' || changed.run === asked.run;
  return (
    (changed.connection === '' || changed.connection === asked.route.connection) &&
    (changed.type === '' || changed.type === asked.type)
  );
}

function openQuery(key: string): Query {
  const [pluginID, asked] = JSON.parse(key) as [string, Asked];
  const encoded = encodeRequestJSON(asked, [pluginID, 'runs']);
  const listeners = new Set<() => void>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let closed = false;
  let reading = false;
  let stale = false;
  let held = '[]';

  const read = async (): Promise<void> => {
    if (reading) {
      stale = true;
      return;
    }

    clearTimeout(timer);
    reading = true;
    stale = false;
    let wait: number | undefined;
    try {
      // Go leaves out an empty list.
      const { runs: entries = [] } = await runAction(pluginID, 'runs', encoded);
      for (const { againMs } of entries) {
        if (againMs !== undefined && (wait === undefined || againMs < wait)) wait = againMs;
      }

      const text = JSON.stringify(entries);
      if (!closed && text !== held) {
        held = text;
        query.snapshot = { entries, runs: entries.map(({ run }) => run) };
        tellAll(listeners);
      }
    } catch {
      // What was read last stands until the host can be asked.
      wait = RETRY_MS;
    }

    reading = false;
    if (closed) return;
    if (stale) void read();
    else if (wait !== undefined) timer = setTimeout(() => void read(), wait);
  };

  const again = () => void read();
  const offEvent = Events.On('runs/changed', ({ data }: { data: RunsChanged }) => {
    if (data.plugin === pluginID && concerns(asked, data)) again();
  });
  // What was told while the connection of the events was down is not told again.
  const offReconnect = onEventsReconnect(again);
  const query: Query = {
    snapshot: NONE,
    listeners,
    close: () => {
      closed = true;
      clearTimeout(timer);
      offEvent();
      offReconnect();
    },
  };
  // Asked once the event is heard, so that no change falls between the two.
  again();
  return query;
}

function subscribeTo(key: string, listener: () => void): () => void {
  const query = queries.get(key) ?? openQuery(key);
  queries.set(key, query);
  query.listeners.add(listener);
  return () => {
    query.listeners.delete(listener);
    if (query.listeners.size === 0 && queries.get(key) === query) {
      queries.delete(key);
      query.close();
    }
  };
}

const nothing = () => undefined;

function useQuery(asked: Asked | undefined): Snapshot {
  const pluginID = useOwnerPluginId();
  const key =
    pluginID === undefined || asked === undefined ? undefined : JSON.stringify([pluginID, asked]);
  const subscribe = useCallback(
    (listener: () => void) => (key === undefined ? nothing : subscribeTo(key, listener)),
    [key],
  );
  const read = () => (key === undefined ? undefined : queries.get(key)?.snapshot) ?? NONE;
  return useSyncExternalStore(subscribe, read, read);
}

/** `useRun` with what the line of a run needs beside its view. Not exported from `ui/v2`. */
export function useRunEntry(id: string | undefined): RunEntry | undefined {
  return useQuery(id === undefined ? undefined : { run: id }).entries[0];
}

/**
 * One create of the page's own plugin, live from the host's record: `id` is the `run.id` of a `createObject`. `undefined` until the host has answered, for no `id`, and for a run whose record is gone (a day after its end, 30 days where the outcome is not known).
 * A MINOR addition, on the terms of rule 4: a host that predates it has an entry without the name, so a plugin tests for it.
 */
export function useRun(id: string | undefined): RunView | undefined {
  return useRunEntry(id)?.run;
}

/**
 * The creates of the page's own plugin of one type in one connection, live from the host's record, the newest first: also those of an earlier start of Omniview, whose ids the page has lost. Draw each with `RunLine` above the list of the type.
 * A MINOR addition, on the terms of rule 4, as `useRun`.
 */
export function useRuns(where: {
  readonly route: AccessRoute;
  readonly type: string;
}): readonly RunView[] {
  const { route, type } = where;
  return useQuery({ route: { connection: route.connection }, type }).runs;
}
