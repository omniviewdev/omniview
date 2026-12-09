import { Badge, Chip, EmptyState, Line, Stack, Status, Text, Toggle, tip } from '@omniviewdev/kit';
import type { GraphHistoryFollower } from '@omniviewdev/runtime/api';
import { useContext, useEffect, useId, useMemo, useState, useSyncExternalStore } from 'react';
import { SettingsWindowShown } from '../context';
import { runtimeConnections, type ConnectionsClient, type ListedPlugin } from '../connectionsService';
import { createRecordedStore, isRecorded, type RecordedClient } from '../model/recordedConnections';
import { runtimeClient } from '../runtime';
import { NotLive } from '../../core/history/NotLive';
import { useClearing } from './clearing';
import type { GraphHistoryClearClient } from './clearClient';
import { hostCompact, hostCompactionCost, type CompactionCostSource } from './compactionCost';
import { hostChanges } from './historySignal';
import { CONNECTIONS, SECTION } from './historyWords';
import { hostAccess, nothingRecorded, type AccessSource, type Nothing } from './recordedAccess';
import styles from './GraphHistoryConnections.module.css';

// Resource history in Settings: which connections the host records. A switch for each connection of each plugin, and for each one the list holds that no plugin lists now (it can be turned off here and nowhere else).
// The host applies a change as it is made: a connection turned on is recorded from its next connect, or at once when it is connected. The list says no sentence: a state of it is a mark or a state screen of a few words, and what
// recording is and how far a connection's access reaches is in the page's guide. A recorded connection that records nothing is marked as the Graph page marks it ("No access", "Can't record"), since its switch would say the opposite
// of what the host does. That is read once the list is drawn, one `Info` call for each recorded connection, and never holds the list: the rows and their switches are there whatever the host answers, and the calls are cancelled when the
// window hides, the list changes or the page goes. A row whose history the host knows, recording on or off, has a small control that opens its menu, where Clear history is: the control, the line under the row, the confirm dialogs and the mark of a lost record are `useClearing`'s.

type Level = 'h3' | 'h4';

type ListedState = { readonly phase: 'loading' } | { readonly phase: 'ready'; readonly plugins: readonly ListedPlugin[] } | { readonly phase: 'failed' };

export type GraphHistoryConnectionsProps = {
  readonly level: Level;
  /** The host's settings service. Absent: the runtime's. */
  readonly settings?: RecordedClient | undefined;
  /** The host's list of connections. Absent: the runtime's. */
  readonly connections?: ConnectionsClient | undefined;
  /** What the host says of the recording of a connection, to mark one that records nothing. Absent: the host's. */
  readonly access?: AccessSource | undefined;
  /** The host's service that clears a history. Absent: no row offers to clear one, and nothing is asked. */
  readonly clear?: GraphHistoryClearClient | undefined;
  /** Compacts the history, for a row whose history was cleared. Absent: the host's. */
  readonly compact?: (() => Promise<void>) | undefined;
  /** Reads what compacting asks of the disk. Absent: the host's. */
  readonly cost?: CompactionCostSource | undefined;
  /** What tells the list that the host's recording or record changed, so that it reads again and never by the clock. Absent: the window's own. */
  readonly changes?: GraphHistoryFollower | undefined;
};

const NONE: ReadonlyMap<string, Nothing> = new Map();

export function GraphHistoryConnections({ level, settings, connections = runtimeConnections, access = hostAccess, clear, compact = hostCompact, cost = hostCompactionCost, changes = hostChanges }: GraphHistoryConnectionsProps) {
  const shown = useContext(SettingsWindowShown);
  return shown ? <Editor level={level} settings={settings} connections={connections} access={access} clear={clear} compact={compact} cost={cost} changes={changes} /> : null;
}

const keyOf = (plugin: string, connection: string): string => `${plugin}\u0000${connection}`;

/** Whether two readings say the same, so that a reading that changes nothing draws nothing. */
const same = (a: ReadonlyMap<string, Nothing>, b: ReadonlyMap<string, Nothing>): boolean => a.size === b.size && [...b].every(([key, why]) => a.get(key) === why);

/** The mark of a recorded connection that records nothing, as the Graph page draws a connection that does: the stopped glyph and the word. What it means is its tip and its description. */
function RecordsNothing({ why }: { readonly why: Nothing }) {
  const described = useId();
  const words = CONNECTIONS[why];
  return (
    <span {...tip(`${words.word}\n${words.detail}`)} role="img" aria-label={words.word} aria-describedby={described} tabIndex={0} data-ov-part="records-nothing" data-ov-why={why}>
      <Status role="stopped">{words.word}</Status>
      <span id={described} hidden>
        {words.detail}
      </span>
    </span>
  );
}

function Editor({
  level,
  settings,
  connections,
  access,
  clear,
  compact,
  cost,
  changes,
}: {
  readonly level: Level;
  readonly settings: RecordedClient | undefined;
  readonly connections: ConnectionsClient;
  readonly access: AccessSource;
  readonly clear: GraphHistoryClearClient | undefined;
  readonly compact: () => Promise<void>;
  readonly cost: CompactionCostSource;
  readonly changes: GraphHistoryFollower;
}) {
  const [store] = useState(() => createRecordedStore(settings ?? runtimeClient()));
  const { phase, recorded, on: historyOn } = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const [listed, setListed] = useState<ListedState>({ phase: 'loading' });
  const [serial, setSerial] = useState(0);
  const [pending, setPending] = useState<string>();
  const [problem, setProblem] = useState<{ readonly key: string; readonly text: string }>();
  const [nothing, setNothing] = useState<ReadonlyMap<string, Nothing>>(NONE);

  // What the host lists, asked again whenever the status of a connection changes (one added or removed shows as a status) and when the person asks.
  useEffect(() => {
    let live = true;
    const ask = (): void => {
      connections.list().then((plugins) => {
        if (live) {
          setListed({ phase: 'ready', plugins });
        }
      }, () => {
        if (live) {
          setListed({ phase: 'failed' });
        }
      });
    };

    ask();
    const stop = connections.onChanged(ask);
    return () => {
      live = false;
      stop();
    };
  }, [connections, serial]);

  // The recorded connections that record nothing, as the host says now: asked once the list is drawn, again when the list, the recorded set or a status changes, and when the host says that what it records changed (a connection that was refused after it
  // began to record says so then). A batch still waiting is not asked again, and what is waiting is cancelled when the effect goes. A connection the host could not answer for is not marked.
  useEffect(() => {
    if (!historyOn || phase !== 'ready' || listed.phase !== 'ready') {
      return undefined;
    }

    const asked = listed.plugins.flatMap(({ plugin, connections: held }) => held.filter(({ id }) => isRecorded(recorded, { plugin, connection: id })).map(({ id }) => ({ plugin, connection: id })));
    if (asked.length === 0) {
      return undefined;
    }

    const controller = new AbortController();
    let reading = false;
    // What the host said while a batch was waiting may be what that batch did not see: it is read again when the batch ends.
    let again = false;
    const read = (): void => {
      if (reading) {
        again = true;
        return;
      }

      reading = true;
      void Promise.all(
        asked.map(async ({ plugin, connection }) =>
          access(plugin, connection, controller.signal).then(
            (info) => [keyOf(plugin, connection), nothingRecorded(info)] as const,
            () => undefined,
          ),
        ),
      ).then((found) => {
        reading = false;
        if (controller.signal.aborted) {
          return;
        }

        if (again) {
          again = false;
          read();
        }

        const next = new Map<string, Nothing>();
        for (const entry of found) {
          if (entry?.[1] !== undefined) {
            next.set(entry[0], entry[1]);
          }
        }

        setNothing((now) => (same(now, next) ? now : next));
      });
    };

    read();
    const stop = changes.onChange(undefined, ({ recording }) => {
      if (recording) {
        read();
      }
    });
    return () => {
      controller.abort();
      stop();
    };
  }, [access, changes, phase, listed, recorded, historyOn]);

  // The connections a plugin lists, and then the ones only the list holds: a connection that was removed after it was turned on stays in the list until it is turned off.
  const rows = useMemo(() => {
    const plugins = listed.phase === 'ready' ? listed.plugins : [];
    const known = new Set(plugins.flatMap(({ plugin, connections: held }) => held.map(({ id }) => keyOf(plugin, id))));
    const unlisted = recorded.filter(({ plugin, connection }) => !known.has(keyOf(plugin, connection)));
    return { plugins, unlisted };
  }, [listed, recorded]);

  /** The name a plugin gave a connection, for the dialog that clears its history, and none when no plugin lists the connection: that is what tells a connection that was removed from one that was added again. */
  const nameOf = (plugin: string, connection: string): string | undefined => rows.plugins.find((one) => one.plugin === plugin)?.connections.find((held) => held.id === connection)?.name;
  const clearing = useClearing(clear, nameOf, compact, cost, changes);
  // A connection a person removed that still has a history is listed as removed, by the name it had, unless a plugin lists it again, and is no longer one of the recorded connections that no plugin lists.
  const removedKeys = new Set(clearing.removed.map(({ plugin, connection }) => keyOf(plugin, connection)));
  const unlisted = rows.unlisted.filter(({ plugin, connection }) => !removedKeys.has(keyOf(plugin, connection)));

  // While the whole history is off nothing is recorded, whatever the list holds: every switch is drawn off and cannot be pressed, and the switch of the whole history is the one way to turn it on.
  const blocked = !historyOn ? CONNECTIONS.historyOff : pending !== undefined || phase !== 'ready' ? CONNECTIONS.unavailable : undefined;
  const record = async (plugin: string, connection: string, on: boolean): Promise<void> => {
    const key = keyOf(plugin, connection);
    setPending(key);
    setProblem(undefined);
    try {
      await store.record({ plugin, connection }, on);
    } catch (error) {
      setProblem({ key, text: error instanceof Error && error.message !== '' ? error.message : CONNECTIONS.saveFailedFallback });
    }

    // Whether the change was saved or not, nothing is pending any more (no `finally`: the React Compiler does not take one).
    setPending(undefined);
  };

  /** The mark of a row whose last change could not be saved: its words are the host's. */
  const failed = (key: string) => (problem?.key === key ? <Badge icon="status-error" tone="error" label={CONNECTIONS.saveFailed} detail={problem.text} /> : null);

  const title = <Text as={level} variant="title">{SECTION.connections}</Text>;
  if (phase === 'loading' || (phase === 'ready' && listed.phase === 'loading')) {
    return (
      <Stack gap={8}>
        {title}
        <div role="status">
          <Badge icon="loader-circle" spin label={CONNECTIONS.loading} />
        </div>
      </Stack>
    );
  }

  // A list whose state is not known is not drawn as a list of switches that are off: the state of the list says so, and has the one way out.
  if (phase === 'failed' || listed.phase === 'failed') {
    const recordedFailed = phase === 'failed';
    return (
      <Stack gap={8}>
        {title}
        <EmptyState
          compact
          icon="triangle-alert"
          title={recordedFailed ? CONNECTIONS.recordedFailed : CONNECTIONS.listFailed}
          action={{
            label: CONNECTIONS.retry,
            onSelect: () => {
              if (recordedFailed) {
                void store.refresh();
              } else {
                setSerial(serial + 1);
              }
            },
          }}
          {...tip(recordedFailed ? CONNECTIONS.recordedFailedDetail : CONNECTIONS.listFailedDetail)}
        />
      </Stack>
    );
  }

  return (
    <Stack gap={8}>
      <div className={styles.heading}>
        {title}
        {clearing.lost}
        <NotLive changes={changes} />
      </div>
      {clearing.notice}
      {rows.plugins.length === 0 && unlisted.length === 0 && clearing.removed.length === 0 ? <EmptyState compact icon="unplug" title={CONNECTIONS.empty} /> : null}
      {rows.plugins.map(({ plugin, connections: held }) => (
        <Stack key={plugin} gap={4}>
          <Text variant="caption" tone="muted" data-ov-prose="data">{plugin}</Text>
          <ul aria-label={CONNECTIONS.groupOf(plugin)} className={styles.list}>
            {held.map(({ id, name }) => {
              // What was read last stays until the next read; a connection that is not recorded any more shows none of it.
              const why = historyOn && isRecorded(recorded, { plugin, connection: id }) ? nothing.get(keyOf(plugin, id)) : undefined;
              return (
                <li key={id} className={styles.row}>
                  <Text data-ov-prose="data">{name}</Text>
                  <span className={styles.end}>
                    {why === undefined ? null : <RecordsNothing why={why} />}
                    {failed(keyOf(plugin, id))}
                    {clearing.menu(plugin, id, name)}
                    <Toggle label={CONNECTIONS.toggle(name)} checked={historyOn && isRecorded(recorded, { plugin, connection: id })} disabledReason={blocked} onCheckedChange={(on) => {
                      void record(plugin, id, on);
                    }} />
                  </span>
                  {clearing.line(plugin, id, name)}
                </li>
              );
            })}
          </ul>
        </Stack>
      ))}
      {unlisted.length === 0 ? null : (
        <Stack gap={4}>
          <Text variant="caption" tone="muted">{CONNECTIONS.notListed}</Text>
          <ul aria-label={CONNECTIONS.unlistedGroup} className={styles.list}>
            {unlisted.map(({ plugin, connection }) => (
              <li key={keyOf(plugin, connection)} className={styles.row}>
                <Line gap={8}>
                  <Badge icon="circle-dashed" label={CONNECTIONS.notListed} detail={CONNECTIONS.notListedDetail} />
                  <Text data-ov-prose="data">{connection}</Text>
                  <Chip size="small" tone="muted" data-ov-prose="data">{plugin}</Chip>
                </Line>
                <span className={styles.end}>
                  {failed(keyOf(plugin, connection))}
                  {clearing.menu(plugin, connection, connection)}
                  <Toggle label={CONNECTIONS.toggleUnlisted(connection, plugin)} checked={historyOn} disabledReason={blocked} onCheckedChange={(on) => {
                    void record(plugin, connection, on);
                  }} />
                </span>
                {clearing.line(plugin, connection, connection)}
              </li>
            ))}
          </ul>
        </Stack>
      )}
      {clearing.removed.length === 0 ? null : (
        <Stack gap={4}>
          <Text variant="caption" tone="muted">{CONNECTIONS.removed}</Text>
          <ul aria-label={CONNECTIONS.removedGroup} className={styles.list}>
            {clearing.removed.map(({ plugin, connection, name }) => {
              const key = keyOf(plugin, connection);
              return (
                <li key={key} className={styles.row}>
                  <Line gap={8}>
                    <Badge icon="circle-dashed" label={CONNECTIONS.removed} detail={CONNECTIONS.removedDetail} />
                    <span className={styles.removed}>
                      <Text tone="muted" data-ov-prose="data">{name}</Text>
                    </span>
                    <Chip size="small" tone="muted" data-ov-prose="data">{plugin}</Chip>
                  </Line>
                  <span className={styles.end}>
                    {failed(key)}
                    {clearing.menu(plugin, connection, name)}
                    {isRecorded(recorded, { plugin, connection }) ? (
                      <Toggle label={CONNECTIONS.toggle(name)} checked disabledReason={blocked} onCheckedChange={(on) => {
                        void record(plugin, connection, on);
                      }} />
                    ) : null}
                  </span>
                  {clearing.line(plugin, connection, name)}
                </li>
              );
            })}
          </ul>
        </Stack>
      )}
      {clearing.dialog}
    </Stack>
  );
}
