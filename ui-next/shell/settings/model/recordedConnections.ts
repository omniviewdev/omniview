import { HOST_SCOPE, touches, type HostSnapshot, type SettingsClient } from './types';

// Which connections the host records (`internal/settings/graph_history.go`). Every connection is recorded while it is connected (`all`, the default), except the ones a person left out; or only the ones a person chose (`chosen`, what recording was before it
// had a mode). Each mode has a list of its own, a JSON list of `{plugin, connection}`, and a mode keeps the list of the other. The page never shows the text; it draws one switch for each connection, which means "record this one" in both modes, and
// writes the whole list the mode uses when a switch is pressed. Plain TypeScript over the settings client, like `visualRules.ts`.

/** The commit id of the list of chosen connections, which is the one `chosen` reads. */
export const RECORDED_SETTING = 'graphHistory.connections';

/** The commit id of the list of connections left out, which is the one `all` reads. */
export const EXCLUDED_SETTING = 'graphHistory.excluded';

/** The commit id of the mode. */
export const RECORD_SETTING = 'graphHistory.record';

/** The commit id of the memory of the notice that recording began: a profile is told once. */
export const NOTICED_SETTING = 'graphHistory.noticed';

/** The commit id of the switch of the whole history, which is on until a person turns it off. */
export const ENABLED_SETTING = 'graphHistory.enabled';

/** The category of the host's settings that holds all of it: the store asks the host again for a commit that wrote to it, and for none other. */
const CATEGORY = 'graphHistory';

/** How many connections the host's lists can name. */
export const MAX_RECORDED_CONNECTIONS = 1024;

/** Which connections are recorded: every one while it is connected but the ones left out, or only the ones chosen. */
export type RecordMode = 'all' | 'chosen';

export type RecordedConnection = { readonly plugin: string; readonly connection: string };

/** What the editor needs of the host's settings service. */
export type RecordedClient = Pick<
  SettingsClient,
  'snapshot' | 'commit' | 'onChanged' | 'onReconnect'
>;

/**
 * What the host holds of how it records. `on` says whether the whole history is on, which is a switch of its own beside the lists: while it is off nothing is recorded, whatever they hold. `noticed` says that the profile was told that recording
 * began.
 */
export type RecordedState = {
  readonly phase: 'loading' | 'ready' | 'failed';
  readonly mode: RecordMode;
  /** The connections a person chose: the ones `chosen` records. Kept while the mode is `all`. */
  readonly chosen: readonly RecordedConnection[];
  /** The connections a person left out: the ones `all` does not record. Kept while the mode is `chosen`. */
  readonly excluded: readonly RecordedConnection[];
  readonly on: boolean;
  readonly noticed: boolean;
  /** Whether a person turned on the probable links (`graphHistory.weakLinks`): off until they do, and off for a host that declares no such setting. The Relationships section reads it. */
  readonly weakLinks: boolean;
};

export type RecordedStore = {
  readonly getSnapshot: () => RecordedState;
  readonly subscribe: (listener: () => void) => () => void;
  readonly refresh: () => Promise<void>;
  /**
   * Turns recording on or off for one connection, in the list the host's mode uses when the write begins: `chosen` adds it to the chosen ones or takes it out, `all` takes it out of the ones left out or puts it there. One write at a time; a write that changes
   * nothing is not made. It never touches the switch of the whole history: that switch is turned on in its own row of Settings, and only there.
   */
  readonly record: (entry: RecordedConnection, on: boolean) => Promise<void>;
  /** Chooses the mode. A person who chose it has seen what recording is, so the notice that it began is not shown to them later. */
  readonly setMode: (mode: RecordMode) => Promise<void>;
  /** Says that the notice that recording began was shown, so that no window shows it again. */
  readonly markNoticed: () => Promise<void>;
};

const NONE: readonly RecordedConnection[] = Object.freeze([]);

const UNAVAILABLE = 'The recorded connections are unavailable.';

const isText = (value: unknown): value is string => typeof value === 'string';

/** The list a stored text holds. A text the host would not have accepted is no list: the page then writes nothing over it. */
export function recordedOf(text: string): readonly RecordedConnection[] {
  const value: unknown = JSON.parse(text);
  if (!Array.isArray(value)) {
    throw new Error(UNAVAILABLE);
  }

  return value.map((entry: unknown) => {
    const plugin: unknown =
      typeof entry === 'object' && entry !== null && 'plugin' in entry ? entry.plugin : undefined;
    const connection: unknown =
      typeof entry === 'object' && entry !== null && 'connection' in entry
        ? entry.connection
        : undefined;
    if (!isText(plugin) || !isText(connection)) {
      throw new Error(UNAVAILABLE);
    }

    return { plugin, connection };
  });
}

/** The text of a list, as the host reads it. */
export const recordedText = (recorded: readonly RecordedConnection[]): string =>
  JSON.stringify(recorded.map(({ plugin, connection }) => ({ plugin, connection })));

/** Whether the list names the connection. */
export const isListed = (list: readonly RecordedConnection[], entry: RecordedConnection): boolean =>
  list.some((held) => held.plugin === entry.plugin && held.connection === entry.connection);

/** `list` with the connection in it or out of it: the same list when it already is so. */
export function withListed(
  list: readonly RecordedConnection[],
  entry: RecordedConnection,
  listed: boolean,
): readonly RecordedConnection[] {
  if (isListed(list, entry) === listed) {
    return list;
  }

  return listed
    ? [...list, { plugin: entry.plugin, connection: entry.connection }]
    : list.filter((held) => held.plugin !== entry.plugin || held.connection !== entry.connection);
}

/** Whether the mode records the connection: every one `all` does not leave out, and only the ones `chosen` names. Whether the whole history is on is `on`, and is not asked here. */
export const recordsConnection = (
  state: Pick<RecordedState, 'mode' | 'chosen' | 'excluded'>,
  entry: RecordedConnection,
): boolean =>
  state.mode === 'all' ? !isListed(state.excluded, entry) : isListed(state.chosen, entry);

const valueOf = (snapshot: HostSnapshot, id: string): unknown => {
  const setting = snapshot.categories.graphHistory?.settings[id];
  return setting?.value ?? setting?.default;
};

/** The text of a list. The list of chosen connections is declared by every host that declares the category; one that does not has no list to write. */
function storedText(snapshot: HostSnapshot, id: 'connections' | 'excluded'): string | undefined {
  const raw = valueOf(snapshot, id);
  if (raw === undefined && id === 'excluded') {
    // A host from before the mode has no list of left-out connections: none is left out.
    return undefined;
  }

  if (!isText(raw)) {
    throw new Error(UNAVAILABLE);
  }

  return raw;
}

/** The mode: `chosen` for a host that declares none, which is the only way such a host records. A value that is no mode is not read. */
function modeOf(snapshot: HostSnapshot): RecordMode {
  const raw = valueOf(snapshot, 'record');
  if (raw === undefined) {
    return 'chosen';
  }

  if (raw !== 'all' && raw !== 'chosen') {
    throw new Error(UNAVAILABLE);
  }

  return raw;
}

/** Whether the profile was told that recording began. A host that cannot remember it is never asked to show it. */
function wasNoticed(snapshot: HostSnapshot): boolean {
  const raw = valueOf(snapshot, 'noticed');
  return typeof raw === 'boolean' ? raw : true;
}

type Held = { text: string | undefined; list: readonly RecordedConnection[] };

/** The stored lists, read while something listens, and written one change at a time over what the host holds then. */
export function createRecordedStore(client: RecordedClient): RecordedStore {
  const listeners = new Set<() => void>();
  let state: RecordedState = {
    phase: 'loading',
    mode: 'all',
    chosen: NONE,
    excluded: NONE,
    on: true,
    noticed: true,
    weakLinks: false,
  };
  // The list of the last text read, so that a read that finds a list as it was draws nothing: the same array is held.
  const held: Record<'connections' | 'excluded', Held> = {
    connections: { text: undefined, list: NONE },
    excluded: { text: undefined, list: NONE },
  };
  let reads = 0;
  let writing: Promise<unknown> = Promise.resolve();
  let stops: ReadonlyArray<() => void> = [];

  const publish = (next: RecordedState): void => {
    if (
      state.phase !== next.phase ||
      state.mode !== next.mode ||
      state.chosen !== next.chosen ||
      state.excluded !== next.excluded ||
      state.on !== next.on ||
      state.noticed !== next.noticed ||
      state.weakLinks !== next.weakLinks
    ) {
      state = next;
      for (const listener of [...listeners]) {
        listener();
      }
    }
  };

  /** The list of a stored text: the one held when the text is the same. */
  const remember = (
    id: 'connections' | 'excluded',
    text: string | undefined,
  ): readonly RecordedConnection[] => {
    const slot = held[id];
    if (text === undefined) {
      return NONE;
    }

    if (text !== slot.text) {
      slot.list = recordedOf(text);
      slot.text = text;
    }

    return slot.list;
  };

  /** What a snapshot says, or throws when a part of it is not what the host would have written. */
  const stateOf = (snapshot: HostSnapshot): RecordedState => ({
    phase: 'ready',
    mode: modeOf(snapshot),
    chosen: remember('connections', storedText(snapshot, 'connections')),
    excluded: remember('excluded', storedText(snapshot, 'excluded')),
    // The whole history is on until a person turns it off, and a host that declares no switch has none that is off.
    on: valueOf(snapshot, 'enabled') !== false,
    noticed: wasNoticed(snapshot),
    weakLinks: valueOf(snapshot, 'weakLinks') === true,
  });

  const refresh = async (): Promise<void> => {
    const read = ++reads;
    try {
      const next = stateOf(await client.snapshot(HOST_SCOPE));
      if (read === reads) {
        publish(next);
      }
    } catch {
      if (read === reads) {
        publish({ ...state, phase: 'failed' });
      }
    }
  };

  /** One write at a time, each over what the host holds when it begins: `change` says what to commit from that, or nothing when there is nothing to change. */
  const write = async (
    change: (
      current: RecordedState,
      snapshot: HostSnapshot,
    ) => Readonly<Record<string, string | boolean>> | undefined,
  ): Promise<void> => {
    const turn = writing.then(async () => {
      const snapshot = await client.snapshot(HOST_SCOPE);
      const values = change(stateOf(snapshot), snapshot);
      if (values === undefined) {
        return;
      }

      const result = await client.commit(HOST_SCOPE, values);
      if (!result.applied || result.uncertain) {
        throw new Error(
          result.message === '' ? 'The recorded connections could not be saved.' : result.message,
        );
      }

      ++reads;
      publish(stateOf(result.snapshot));
    });
    writing = turn.catch(() => undefined);
    return turn;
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
          client.onChanged((change) => {
            if (touches(change, CATEGORY)) {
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
    record: async (entry, on) =>
      write((current) => {
        // The switch means "record this one" in both modes: in `all` that is a connection that is not left out.
        const all = current.mode === 'all';
        const list = all ? current.excluded : current.chosen;
        const next = withListed(list, entry, all ? !on : on);
        if (next === list) {
          return undefined;
        }

        if (next.length > MAX_RECORDED_CONNECTIONS) {
          throw new Error(
            `At most ${String(MAX_RECORDED_CONNECTIONS)} connections can be ${all ? 'left out' : 'recorded'}.`,
          );
        }

        return { [all ? EXCLUDED_SETTING : RECORDED_SETTING]: recordedText(next) };
      }),
    setMode: async (mode) =>
      write((current, snapshot) => {
        if (current.mode === mode) {
          return undefined;
        }

        return {
          [RECORD_SETTING]: mode,
          ...(snapshot.categories.graphHistory?.settings.noticed === undefined
            ? {}
            : { [NOTICED_SETTING]: true }),
        };
      }),
    markNoticed: async () =>
      write((current, snapshot) =>
        current.noticed || snapshot.categories.graphHistory?.settings.noticed === undefined
          ? undefined
          : { [NOTICED_SETTING]: true },
      ),
  };
}
