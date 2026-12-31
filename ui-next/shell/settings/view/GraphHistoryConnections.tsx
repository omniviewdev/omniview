import {
  Badge,
  Chip,
  EmptyState,
  Line,
  SegmentedControl,
  Stack,
  Status,
  Text,
  Toggle,
  tip,
} from '@omniviewdev/kit';
import { useContext, useEffect, useId, useMemo, useState, useSyncExternalStore } from 'react';
import { ConnectionLabel } from '../../ConnectionLabel';
import { SettingsWindowShown } from '../context';
import {
  runtimeConnections,
  type ConnectionsClient,
  type ListedPlugin,
} from '../connectionsService';
import {
  recordsConnection,
  type RecordMode,
  type RecordedClient,
} from '../model/recordedConnections';
import { recordedConnections } from '../runtime';
import { NotLiveMark } from '../../core/history/NotLive';
import { useClearing } from './clearing';
import type { GraphHistoryClearClient } from './clearClient';
import { hostCompact, hostCompactionCost, type CompactionCostSource } from './compactionCost';
import { hostResources, keyOf, useReadings, type ResourcesSource } from './connectionReadings';
import { useHistoryChanges } from './historySignal';
import { historyFigures, shareOf, totalResources, type ConnectionFigures } from './historyUsage';
import { CONNECTIONS, RECORD, SECTION } from './historyWords';
import { RowFigures, SizeMark } from './UsageFigures';
import { hostAccess, type AccessSource, type Nothing, type Outage } from './recordedAccess';
import styles from './GraphHistoryConnections.module.css';

// Resource history in Settings: which connections the host records. The mode is one control with two values: every connection while it is connected (All, the default), or only the ones a person chose (Chosen). Then a switch for each connection of each plugin
// that means "record this one" in both modes (in All it leaves the connection out when it is off), and for each one the list holds that no plugin lists now (it can be turned off here and nowhere else). The host applies a change as it is made: a connection
// turned on is recorded from its next connect, or at once when it is connected. The list says no sentence: a state of it is a mark or a state screen of a few words, and what recording is and how far a connection's access reaches is in the page's guide.
// A recorded connection that records nothing is marked as the Graph page marks it ("No access", "Can't record"), since its switch would say the opposite of what the host does. So is every switch that is on while the history itself records
// nothing ("History unavailable"), and the title when no switch is on; the host says it and takes it back without the page being opened again.
//
// What each connection's history holds is drawn in its row (`UsageFigures.tsx`): the size it uses of its limit, with a mark when it is near it, at it or over it, the live resources the connection has and the day its history begins. Those are read
// once the list is drawn, with the marks of a connection that records nothing: `connectionReadings.ts` says what is asked of the host (one `Info` for each recorded connection, and a catalog for each one that is connected), and
// never holds the list: the rows and their switches are there whatever the host answers, and the calls are cancelled when the window hides, the list changes or the page goes. A row whose history the host knows, recording on or off, has a small control that opens its menu,
// where Clear history is: the control, the line under the row, the confirm dialogs and the mark of a lost record are `useClearing`'s.

type Level = 'h3' | 'h4';

type ListedState =
  | { readonly phase: 'loading' }
  | { readonly phase: 'ready'; readonly plugins: readonly ListedPlugin[] }
  | { readonly phase: 'failed' };

export type GraphHistoryConnectionsProps = {
  readonly level: Level;
  /** The settings the list of recorded connections is read from and written to. Absent: the window's one store of them (`recordedConnections()`). */
  readonly settings?: RecordedClient | undefined;
  /** The host's list of connections. Absent: the runtime's. */
  readonly connections?: ConnectionsClient | undefined;
  /** What the host says of the recording of a connection and of the history as a whole, to mark one that records nothing and to say what the history holds. Absent: the host's. */
  readonly access?: AccessSource | undefined;
  /** What the host says of the live resources a connection has. Absent: the host's. */
  readonly resources?: ResourcesSource | undefined;
  /** The time in milliseconds, which the days the history holds are counted to. Absent: the clock's. */
  readonly now?: (() => number) | undefined;
  /** The host's service that clears a history. Absent: no row offers to clear one, and nothing is asked. */
  readonly clear?: GraphHistoryClearClient | undefined;
  /** Compacts the history, for a row whose history was cleared. Absent: the host's. */
  readonly compact?: (() => Promise<void>) | undefined;
  /** Reads what compacting asks of the disk. Absent: the host's. */
  readonly cost?: CompactionCostSource | undefined;
};

const NO_FIGURES: ReadonlyMap<string, ConnectionFigures> = new Map();
const NO_PLUGINS: readonly ListedPlugin[] = [];

export function GraphHistoryConnections({
  level,
  settings,
  connections = runtimeConnections,
  access = hostAccess,
  resources = hostResources,
  now = Date.now,
  clear,
  compact = hostCompact,
  cost = hostCompactionCost,
}: GraphHistoryConnectionsProps) {
  const shown = useContext(SettingsWindowShown);
  return shown ? (
    <Editor
      level={level}
      settings={settings}
      connections={connections}
      access={access}
      resources={resources}
      now={now}
      clear={clear}
      compact={compact}
      cost={cost}
    />
  ) : null;
}

/** The mark of a recorded connection that records nothing, as the Graph page draws a connection that does: the stopped glyph and the word. What it means is its tip and its description. */
function RecordsNothing({ why }: { readonly why: Nothing | Outage }) {
  const described = useId();
  const words = CONNECTIONS[why];
  return (
    <span
      {...tip(`${words.word}\n${words.detail}`)}
      role="img"
      aria-label={words.word}
      aria-describedby={described}
      tabIndex={0}
      data-ov-tip-target=""
      data-ov-part="records-nothing"
      data-ov-why={why}
    >
      <Status role="stopped">{words.word}</Status>
      <span id={described} hidden>
        {words.detail}
      </span>
    </span>
  );
}

/** The key of what a save is about: a connection's, or the mode's. */
const MODE_KEY = 'mode';

function Editor({
  level,
  settings,
  connections,
  access,
  resources,
  now,
  clear,
  compact,
  cost,
}: {
  readonly level: Level;
  readonly settings: RecordedClient | undefined;
  readonly connections: ConnectionsClient;
  readonly access: AccessSource;
  readonly resources: ResourcesSource;
  readonly now: () => number;
  readonly clear: GraphHistoryClearClient | undefined;
  readonly compact: () => Promise<void>;
  readonly cost: CompactionCostSource;
}) {
  // What the host says of the history, and whether it keeps this page told: the lists below are read again for it, and never by the clock.
  const { serial: heard, live: told, outage: down } = useHistoryChanges();
  const [store] = useState(() => recordedConnections(settings));
  const state = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const { phase, mode, chosen, excluded, on: historyOn } = state;
  const [listed, setListed] = useState<ListedState>({ phase: 'loading' });
  const [serial, setSerial] = useState(0);
  const [pending, setPending] = useState<string>();
  const [problem, setProblem] = useState<{ readonly key: string; readonly text: string }>();

  // What the host lists, asked again whenever the status of a connection changes (one added or removed shows as a status) and when the person asks.
  useEffect(() => {
    let live = true;
    const ask = (): void => {
      connections.list().then(
        (plugins) => {
          if (live) {
            setListed({ phase: 'ready', plugins });
          }
        },
        () => {
          if (live) {
            setListed({ phase: 'failed' });
          }
        },
      );
    };

    ask();
    const stop = connections.onChanged(ask);
    return () => {
      live = false;
      stop();
    };
  }, [connections, serial]);

  // What the host says of the recorded connections and of the history: asked once the list is drawn, again when the list, the recorded set or a status changes, and when the host says that what it records changed (a connection that was refused after it began
  // to record says so then).
  const readings = useReadings({
    active: historyOn && phase === 'ready' && listed.phase === 'ready',
    plugins: listed.phase === 'ready' ? listed.plugins : NO_PLUGINS,
    listing: listed,
    record: { mode, chosen, excluded },
    access,
    resources,
    heard,
    now,
  });

  // The connections a plugin lists, and then the ones only the list of the mode holds: a connection that was removed after it was turned on stays in it until it is turned off (in All, a connection that was left out stays there until it is turned on).
  const rows = useMemo(() => {
    const plugins = listed.phase === 'ready' ? listed.plugins : [];
    const known = new Set(
      plugins.flatMap(({ plugin, connections: held }) => held.map(({ id }) => keyOf(plugin, id))),
    );
    const unlisted = (mode === 'all' ? excluded : chosen).filter(
      ({ plugin, connection }) => !known.has(keyOf(plugin, connection)),
    );
    return { plugins, unlisted };
  }, [listed, mode, chosen, excluded]);

  /** The name a plugin gave a connection, for the dialog that clears its history, and none when no plugin lists the connection: that is what tells a connection that was removed from one that was added again. */
  const nameOf = (plugin: string, connection: string): string | undefined =>
    rows.plugins
      .find((one) => one.plugin === plugin)
      ?.connections.find((held) => held.id === connection)?.name;
  const clearing = useClearing(clear, nameOf, compact, cost, heard);
  // A connection a person removed that still has a history is listed as removed, by the name it had, unless a plugin lists it again, and is no longer one of the recorded connections that no plugin lists.
  const removedKeys = new Set(
    clearing.removed.map(({ plugin, connection }) => keyOf(plugin, connection)),
  );
  const unlisted = rows.unlisted.filter(
    ({ plugin, connection }) => !removedKeys.has(keyOf(plugin, connection)),
  );
  /** Whether the host records the connection now: the mode says so, and the whole history is on. */
  const recorded = (plugin: string, connection: string): boolean =>
    historyOn && recordsConnection(state, { plugin, connection });

  // While the whole history is off nothing is recorded, whatever the lists hold: every switch is drawn off and cannot be pressed, and the switch of the whole history is the one way to turn it on.
  const blocked = !historyOn
    ? CONNECTIONS.historyOff
    : pending !== undefined || phase !== 'ready'
      ? CONNECTIONS.unavailable
      : undefined;
  /** One save at a time: whether it was saved or not, nothing is pending any more (no `finally`: the React Compiler does not take one). */
  const save = async (key: string, write: () => Promise<void>): Promise<void> => {
    setPending(key);
    setProblem(undefined);
    try {
      await write();
    } catch (error) {
      setProblem({
        key,
        text:
          error instanceof Error && error.message !== ''
            ? error.message
            : CONNECTIONS.saveFailedFallback,
      });
    }

    setPending(undefined);
  };

  const record = async (plugin: string, connection: string, on: boolean): Promise<void> =>
    save(keyOf(plugin, connection), async () => store.record({ plugin, connection }, on));
  const chooseMode = async (next: RecordMode): Promise<void> =>
    save(MODE_KEY, async () => store.setMode(next));

  /** The mark of a row whose last change could not be saved: its words are the host's. */
  const failed = (key: string) =>
    problem?.key === key ? (
      <Badge
        icon="status-error"
        tone="error"
        label={CONNECTIONS.saveFailed}
        detail={problem.text}
      />
    ) : null;

  // What each recorded connection holds: its history against its limit, and the resources it has, as a share of the largest. Nothing is drawn of what the host does not say.
  const figures = historyOn ? readings.figures : NO_FIGURES;
  const counted = [...figures.values()].filter((held) => held.resources !== undefined);
  const total = totalResources(counted);
  const largest = Math.max(0, ...counted.map((held) => held.resources ?? 0));

  // While the history itself records nothing, every switch that is on says so; with none on, the title does. A history that is turned off is not one: its switches are drawn off.
  const outage = historyOn ? down : undefined;
  const marked =
    phase === 'ready' &&
    listed.phase === 'ready' &&
    (rows.plugins.some(({ plugin, connections: held }) =>
      held.some(({ id }) => recorded(plugin, id)),
    ) ||
      unlisted.some(({ plugin, connection }) => recorded(plugin, connection)) ||
      clearing.removed.some(({ plugin, connection }) => recorded(plugin, connection)));
  const title = (
    <>
      <Text as={level} variant="title">
        {SECTION.connections}
      </Text>
      {outage === undefined || marked ? null : <RecordsNothing why={outage} />}
    </>
  );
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
        <NotLiveMark live={told} />
        <span className={styles.mode} data-ov-part="record-mode">
          {failed(MODE_KEY)}
          <SegmentedControl
            label={RECORD.label}
            value={mode}
            onValueChange={(next) => {
              void chooseMode(next);
            }}
            options={[
              {
                value: 'all',
                label: RECORD.all.label,
                icon: 'layers',
                tip: RECORD.all.tip,
                disabledReason: pending !== undefined ? CONNECTIONS.unavailable : undefined,
              },
              {
                value: 'chosen',
                label: RECORD.chosen.label,
                icon: 'circle-check',
                tip: RECORD.chosen.tip,
                disabledReason: pending !== undefined ? CONNECTIONS.unavailable : undefined,
              },
            ]}
          />
        </span>
      </div>
      {clearing.notice}
      {rows.plugins.length === 0 && unlisted.length === 0 && clearing.removed.length === 0 ? (
        <EmptyState compact icon="unplug" title={CONNECTIONS.empty} />
      ) : null}
      {rows.plugins.map(({ plugin, connections: held }) => (
        <Stack key={plugin} gap={4}>
          <Text variant="caption" tone="muted" data-ov-prose="data">
            {plugin}
          </Text>
          <ul aria-label={CONNECTIONS.groupOf(plugin)} className={styles.list}>
            {held.map(({ id, name }) => {
              const key = keyOf(plugin, id);
              const on = recorded(plugin, id);
              // What was read last stays until the next read; a connection that is not recorded any more shows none of it.
              const why = on ? (outage ?? readings.nothing.get(key)) : undefined;
              // While the history records nothing there is nothing to show of what a row holds, and the mark stands in its place.
              const numbers = on && outage === undefined ? figures.get(key) : undefined;
              const share = shareOf(numbers?.resources, total);
              const held =
                numbers?.size === undefined
                  ? undefined
                  : historyFigures(numbers.size, numbers.since ?? '');
              return (
                <li key={id} className={styles.row}>
                  <span className={styles.name}>
                    <Text data-ov-prose="data">
                      <ConnectionLabel connection={{ plugin, key: id, name }} />
                    </Text>
                  </span>
                  <span className={styles.end}>
                    <SizeMark held={held} />
                    {why === undefined ? null : <RecordsNothing why={why} />}
                    {failed(key)}
                    {numbers === undefined ? null : (
                      <RowFigures figures={numbers} share={share} largest={largest} held={held} />
                    )}
                    {clearing.menu(plugin, id, name)}
                    <Toggle
                      label={CONNECTIONS.toggle(name)}
                      checked={on}
                      disabledReason={blocked}
                      onCheckedChange={(next) => {
                        void record(plugin, id, next);
                      }}
                    />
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
          <Text variant="caption" tone="muted">
            {CONNECTIONS.notListed}
          </Text>
          <ul aria-label={CONNECTIONS.unlistedGroup} className={styles.list}>
            {unlisted.map(({ plugin, connection }) => (
              <li key={keyOf(plugin, connection)} className={styles.row}>
                <Line gap={8}>
                  <Badge
                    icon="circle-dashed"
                    label={CONNECTIONS.notListed}
                    detail={CONNECTIONS.notListedDetail}
                  />
                  <span className={styles.name}>
                    <Text data-ov-prose="data">
                      <ConnectionLabel connection={{ plugin, key: connection, name: connection }} />
                    </Text>
                  </span>
                  <Chip size="small" tone="muted" data-ov-prose="data">
                    {plugin}
                  </Chip>
                </Line>
                <span className={styles.end}>
                  {outage !== undefined && recorded(plugin, connection) ? (
                    <RecordsNothing why={outage} />
                  ) : null}
                  {failed(keyOf(plugin, connection))}
                  {clearing.menu(plugin, connection, connection)}
                  <Toggle
                    label={CONNECTIONS.toggleUnlisted(connection, plugin)}
                    checked={recorded(plugin, connection)}
                    disabledReason={blocked}
                    onCheckedChange={(next) => {
                      void record(plugin, connection, next);
                    }}
                  />
                </span>
                {clearing.line(plugin, connection, connection)}
              </li>
            ))}
          </ul>
        </Stack>
      )}
      {clearing.removed.length === 0 ? null : (
        <Stack gap={4}>
          <Text variant="caption" tone="muted">
            {CONNECTIONS.removed}
          </Text>
          <ul aria-label={CONNECTIONS.removedGroup} className={styles.list}>
            {clearing.removed.map(({ plugin, connection, name }) => {
              const key = keyOf(plugin, connection);
              return (
                <li key={key} className={styles.row}>
                  <Line gap={8}>
                    <Badge
                      icon="circle-dashed"
                      label={CONNECTIONS.removed}
                      detail={CONNECTIONS.removedDetail}
                    />
                    <span className={styles.removed}>
                      <Text tone="muted" data-ov-prose="data">
                        {name}
                      </Text>
                    </span>
                    <Chip size="small" tone="muted" data-ov-prose="data">
                      {plugin}
                    </Chip>
                  </Line>
                  <span className={styles.end}>
                    {outage !== undefined && recorded(plugin, connection) ? (
                      <RecordsNothing why={outage} />
                    ) : null}
                    {failed(key)}
                    {clearing.menu(plugin, connection, name)}
                    {recordsConnection(state, { plugin, connection }) ? (
                      <Toggle
                        label={CONNECTIONS.toggle(name)}
                        checked={historyOn}
                        disabledReason={blocked}
                        onCheckedChange={(next) => {
                          void record(plugin, connection, next);
                        }}
                      />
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
