import { HOST_SCOPE, type HostSnapshot, type SettingsClient } from './types';

// The connections whose history the host records (`internal/settings/graph_history.go`): one setting that holds a JSON list of `{plugin, connection}`, none until a person turns a connection on. The page never shows
// the text; it draws one switch for each connection and writes the whole list when a switch is pressed. Plain TypeScript over the settings client, like `visualRules.ts`.

/** The commit id of the list. */
export const RECORDED_SETTING = 'graphHistory.connections';

/** The commit id of the switch of the whole history, which is on until a person turns it off. */
export const ENABLED_SETTING = 'graphHistory.enabled';

/** How many connections the host's list can name. */
export const MAX_RECORDED_CONNECTIONS = 1024;

export type RecordedConnection = { readonly plugin: string; readonly connection: string };

/** What the editor needs of the host's settings service. */
export type RecordedClient = Pick<SettingsClient, 'snapshot' | 'commit' | 'onChanged' | 'onReconnect'>;

/** `on` says whether the whole history is on, which is a switch of its own beside the list: while it is off nothing is recorded, whatever the list holds. */
export type RecordedState = { readonly phase: 'loading' | 'ready' | 'failed'; readonly recorded: readonly RecordedConnection[]; readonly on: boolean };

export type RecordedStore = {
  readonly getSnapshot: () => RecordedState;
  readonly subscribe: (listener: () => void) => () => void;
  readonly refresh: () => Promise<void>;
  /** Turns recording on or off for one connection, over the list the host holds when the write begins. One write at a time; a write that changes nothing is not made. It never touches the switch of the whole history: that switch is turned on in its own row of Settings, and only there. */
  readonly record: (entry: RecordedConnection, on: boolean) => Promise<void>;
};

const NONE: readonly RecordedConnection[] = Object.freeze([]);

const isText = (value: unknown): value is string => typeof value === 'string';

/** The list a stored text holds. A text the host would not have accepted is no list: the page then writes nothing over it. */
export function recordedOf(text: string): readonly RecordedConnection[] {
  const value: unknown = JSON.parse(text);
  if (!Array.isArray(value)) {
    throw new Error('The recorded connections are unavailable.');
  }

  return value.map((entry: unknown) => {
    const plugin: unknown = typeof entry === 'object' && entry !== null && 'plugin' in entry ? entry.plugin : undefined;
    const connection: unknown = typeof entry === 'object' && entry !== null && 'connection' in entry ? entry.connection : undefined;
    if (!isText(plugin) || !isText(connection)) {
      throw new Error('The recorded connections are unavailable.');
    }

    return { plugin, connection };
  });
}

/** The text of a list, as the host reads it. */
export const recordedText = (recorded: readonly RecordedConnection[]): string => JSON.stringify(recorded.map(({ plugin, connection }) => ({ plugin, connection })));

export const isRecorded = (recorded: readonly RecordedConnection[], entry: RecordedConnection): boolean => recorded.some((held) => held.plugin === entry.plugin && held.connection === entry.connection);

/** `recorded` with the connection turned on or off: the same list when it already is so. */
export function withRecording(recorded: readonly RecordedConnection[], entry: RecordedConnection, on: boolean): readonly RecordedConnection[] {
  if (isRecorded(recorded, entry) === on) {
    return recorded;
  }

  return on ? [...recorded, { plugin: entry.plugin, connection: entry.connection }] : recorded.filter((held) => held.plugin !== entry.plugin || held.connection !== entry.connection);
}

function storedText(snapshot: HostSnapshot): string {
  const setting = snapshot.categories.graphHistory?.settings.connections;
  const raw = setting?.value ?? setting?.default;
  if (typeof raw !== 'string') {
    throw new Error('The recorded connections are unavailable.');
  }

  return raw;
}

/** Whether the whole history is on: its first switch, on until a person turns it off. A host that declares none has none that is off. */
function historyIsOn(snapshot: HostSnapshot): boolean {
  const setting = snapshot.categories.graphHistory?.settings.enabled;
  return (setting?.value ?? setting?.default) !== false;
}

/** The stored list, read while something listens, and written one change at a time over what the host holds then. */
export function createRecordedStore(client: RecordedClient): RecordedStore {
  const listeners = new Set<() => void>();
  let state: RecordedState = { phase: 'loading', recorded: NONE, on: true };
  let held: string | undefined;
  let reads = 0;
  let writing: Promise<unknown> = Promise.resolve();
  let stops: ReadonlyArray<() => void> = [];

  const publish = (phase: RecordedState['phase'], recorded = state.recorded, on = state.on): void => {
    if (state.phase !== phase || state.recorded !== recorded || state.on !== on) {
      state = { phase, recorded, on };
      for (const listener of [...listeners]) {
        listener();
      }
    }
  };

  /** The list of a stored text: the one held when the text is the same, so a read that finds nothing new draws nothing. */
  const remember = (text: string): readonly RecordedConnection[] => {
    if (text !== held) {
      held = text;
      return recordedOf(text);
    }

    return state.recorded;
  };

  const refresh = async (): Promise<void> => {
    const read = ++reads;
    try {
      const snapshot = await client.snapshot(HOST_SCOPE);
      const recorded = remember(storedText(snapshot));
      if (read === reads) {
        publish('ready', recorded, historyIsOn(snapshot));
      }
    } catch {
      if (read === reads) {
        publish('failed');
      }
    }
  };

  return {
    getSnapshot: () => state,
    subscribe: (listener) => {
      listeners.add(listener);
      if (listeners.size === 1) {
        const changed = (): void => {
          void refresh();
        };

        stops = [
          client.onChanged((scope) => {
            if (scope.kind === 'host') {
              changed();
            }
          }),
          ...(client.onReconnect === undefined ? [] : [client.onReconnect(changed)]),
        ];
        changed();
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          ++reads;
          for (const stop of stops) {
            stop();
          }

          stops = [];
        }
      };
    },
    refresh,
    record: async (entry, on) => {
      const write = writing.then(async () => {
        const snapshot = await client.snapshot(HOST_SCOPE);
        const text = storedText(snapshot);
        const current = text === held ? state.recorded : recordedOf(text);
        const next = withRecording(current, entry, on);
        if (next === current) {
          return;
        }

        if (next.length > MAX_RECORDED_CONNECTIONS) {
          throw new Error(`At most ${String(MAX_RECORDED_CONNECTIONS)} connections can be recorded.`);
        }

        const result = await client.commit(HOST_SCOPE, { [RECORDED_SETTING]: recordedText(next) });
        if (!result.applied || result.uncertain) {
          throw new Error(result.message === '' ? 'The recorded connections could not be saved.' : result.message);
        }

        ++reads;
        publish('ready', remember(storedText(result.snapshot)), historyIsOn(result.snapshot));
      });
      writing = write.catch(() => undefined);
      return write;
    },
  };
}
