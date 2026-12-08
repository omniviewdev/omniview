import { Button, Notice, Stack, Text, Toggle } from '@omniviewdev/kit';
import { useContext, useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { SettingsWindowShown } from '../context';
import { runtimeConnections, type ConnectionsClient, type ListedPlugin } from '../connectionsService';
import { createRecordedStore, isRecorded, type RecordedClient } from '../model/recordedConnections';
import { runtimeClient } from '../runtime';
import styles from './GraphHistoryConnections.module.css';

// Resource history in Settings: which connections the host records. A switch for each connection of each plugin, and for each one the list holds that no plugin lists now (it can be turned off here and nowhere else).
// The host applies a change as it is made: a connection turned on is recorded from its next connect, or at once when it is connected.

type Level = 'h3' | 'h4';

type ListedState = { readonly phase: 'loading' } | { readonly phase: 'ready'; readonly plugins: readonly ListedPlugin[] } | { readonly phase: 'failed' };

export type GraphHistoryConnectionsProps = {
  readonly level: Level;
  /** The host's settings service. Absent: the runtime's. */
  readonly settings?: RecordedClient | undefined;
  /** The host's list of connections. Absent: the runtime's. */
  readonly connections?: ConnectionsClient | undefined;
};

export function GraphHistoryConnections({ level, settings, connections = runtimeConnections }: GraphHistoryConnectionsProps) {
  const shown = useContext(SettingsWindowShown);
  return shown ? <Editor level={level} settings={settings} connections={connections} /> : null;
}

function Editor({ level, settings, connections }: { readonly level: Level; readonly settings: RecordedClient | undefined; readonly connections: ConnectionsClient }) {
  const [store] = useState(() => createRecordedStore(settings ?? runtimeClient()));
  const { phase, recorded } = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const [listed, setListed] = useState<ListedState>({ phase: 'loading' });
  const [serial, setSerial] = useState(0);
  const [pending, setPending] = useState<string>();
  const [problem, setProblem] = useState<string>();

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

  // The connections a plugin lists, and then the ones only the list holds: a connection that was removed after it was turned on stays in the list until it is turned off.
  const rows = useMemo(() => {
    const plugins = listed.phase === 'ready' ? listed.plugins : [];
    const known = new Set(plugins.flatMap(({ plugin, connections: held }) => held.map(({ id }) => `${plugin}\u0000${id}`)));
    const unlisted = recorded.filter(({ plugin, connection }) => !known.has(`${plugin}\u0000${connection}`));
    return { plugins, unlisted };
  }, [listed, recorded]);

  const blocked = pending !== undefined || phase !== 'ready' ? 'Unavailable' : undefined;
  const record = async (plugin: string, connection: string, on: boolean): Promise<void> => {
    setPending(`${plugin}\u0000${connection}`);
    setProblem(undefined);
    try {
      await store.record({ plugin, connection }, on);
    } catch (error) {
      setProblem(error instanceof Error && error.message !== '' ? error.message : 'The recorded connections could not be saved.');
    } finally {
      setPending(undefined);
    }
  };

  return (
    <Stack gap={12}>
      {phase === 'loading' || listed.phase === 'loading' ? <Text as="p" tone="muted">Loading connections…</Text> : null}
      {phase === 'failed' ? <Notice tone="error" live="alert" actions={<Button onClick={() => {
        void store.refresh();
      }}>Retry</Button>}>The recorded connections are unavailable.</Notice> : null}
      {listed.phase === 'failed' ? <Notice tone="error" actions={<Button onClick={() => {
        setSerial(serial + 1);
      }}>Retry</Button>}>The list of connections is unavailable.</Notice> : null}
      {problem === undefined ? null : <Notice tone="error" live="alert">{problem}</Notice>}
      <Stack gap={8}>
        <Text as={level} variant="title">Recorded connections</Text>
        <Text as="p" variant="caption" tone="muted">The host records how the resources of a connection and their relationships change while it is connected, so that you can look back at them. Nothing is recorded until you turn a connection on. A connection is recorded, and read, only as far as its own access reaches: a kind of resource it can’t read is left out. Of the kinds it can read it shows everything recorded of them, including what other connections to the same system recorded and what was recorded before its own access began.</Text>
        {rows.plugins.length === 0 && rows.unlisted.length === 0 && listed.phase === 'ready' ? <Text tone="muted">No plugin lists a connection yet.</Text> : null}
        {rows.plugins.map(({ plugin, connections: held }) => (
          <Stack key={plugin} gap={4}>
            <Text variant="caption" tone="muted">{plugin}</Text>
            <ul aria-label={`Connections of ${plugin}`} className={styles.list}>
              {held.map(({ id, name }) => (
                <li key={id} className={styles.row}>
                  <Text>{name}</Text>
                  <Toggle label={`Record history of ${name}`} checked={isRecorded(recorded, { plugin, connection: id })} disabledReason={blocked} onCheckedChange={(on) => {
                    void record(plugin, id, on);
                  }} />
                </li>
              ))}
            </ul>
          </Stack>
        ))}
        {rows.unlisted.length === 0 ? null : (
          <Stack gap={4}>
            <Text variant="caption" tone="muted">Not listed by their plugin now</Text>
            <ul aria-label="Recorded connections no plugin lists" className={styles.list}>
              {rows.unlisted.map(({ plugin, connection }) => (
                <li key={`${plugin}\u0000${connection}`} className={styles.row}>
                  <Stack gap={4}>
                    <Text>{connection}</Text>
                    <Text variant="caption" tone="muted">{plugin}</Text>
                  </Stack>
                  <Toggle label={`Record history of ${connection} of ${plugin}`} checked disabledReason={blocked} onCheckedChange={(on) => {
                    void record(plugin, connection, on);
                  }} />
                </li>
              ))}
            </ul>
          </Stack>
        )}
      </Stack>
    </Stack>
  );
}
