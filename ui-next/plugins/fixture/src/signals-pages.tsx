import { EventList, LineChart, LogView, Stack, Stat, Text, type LogFeed } from '@omniviewdev/kit';
import { openSignalLogs, useBinding, useConnectionReadiness, useSignalEvents, useSignalQuery, useTableSignalDemand, type TableSignalDemand } from '@omniviewdev/runtime/ui/v2';
import type { CustomPageContextV1, CustomPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useChosenConnection } from './connection';
import styles from './fixture.module.css';

// The page of the signals fixture (`fixture-h-signals`): one of each way a plugin reads a signal. The value of a station now (`Stat`), its load over ten minutes (`LineChart`), the stations as the rows of a table that asks only for those in view
// (`useTableSignalDemand`), its log (`LogView` over `openSignalLogs`) and the events of the connection (`EventList` over `useSignalEvents`). The process behind it is `../signals-process`.

/** The id the build writes into the bundle. */
declare const FIXTURE_PLUGIN_ID: string;

const STATION = 'fixture::v1::Station';
const RANGE = { range: { durationMs: 600_000, stepMs: 10_000 } };
const NOW = 'fixture.load';
const HISTORY = 'fixture.load_history';
const percent = (value: number | null | undefined): string => (typeof value === 'number' ? `${String(Math.round(value * 100))}%` : '—');

type Station = NonNullable<ReturnType<typeof useStations>>[number];

function useStations(connection: string) {
  return useBinding({ source: 'resources', plugin: FIXTURE_PLUGIN_ID, connection, type: STATION }).data;
}

function LoadCell({ demand, station }: { readonly demand: TableSignalDemand; readonly station: Station }) {
  const { register } = demand;
  useEffect(() => register(station), [register, station]);
  const token = demand.tokenFor(station);
  const value = token === undefined ? undefined : demand.metrics.get(token)?.get(NOW)?.series[0]?.values[0];
  return <Text data-station-load={station.record.reference.address.id}>{`${station.record.reference.address.id} ${demand.isLoadingFor(station, NOW) ? '…' : percent(value)}`}</Text>;
}

function Stations({ connection, stations }: { readonly connection: string; readonly stations: readonly Station[] }) {
  // The demand table's body is the record itself.
  const recordsByBody = useMemo(() => new WeakMap<Station, Station>(stations.map((station) => [station, station])), [stations]);
  const demand = useTableSignalDemand({ ownerPluginID: FIXTURE_PLUGIN_ID, ownerConnectionID: connection, resourceKey: STATION, signalIDs: [NOW], recordsByBody, intervalMs: 15_000 });
  return (
    <Stack gap={4} data-signals-part="table">
      {stations.map((station) => <LoadCell key={station.key} demand={demand} station={station} />)}
    </Stack>
  );
}

function Load({ station }: { readonly station: Station }) {
  const subjects = useMemo(() => [{ route: station.route, reference: station.record.reference }], [station]);
  const now = useSignalQuery({ subjects, signals: [NOW], intervalMs: 15_000 });
  const history = useSignalQuery({ subjects, signals: [HISTORY], window: RANGE, intervalMs: 15_000 });
  const series = history.resultOf(subjects[0], HISTORY)?.series[0];
  const points = series?.times.flatMap((time, row) => (time === null ? [] : [{ timeMs: time / 1000, value: series.values[row] ?? null }])) ?? [];
  return (
    <>
      <Stat label="Load now" value={percent(now.resultOf(subjects[0], NOW)?.series[0]?.values[0])} data-signals-part="now" />
      <div data-signals-part="history">
        <LineChart label="Load, last ten minutes" series={[{ id: 'load', label: 'Load', tone: 'info', points }]} format={percent} max={1} />
      </div>
    </>
  );
}

function Lines({ connection, station }: { readonly connection: string; readonly station: Station }) {
  const [feed, setFeed] = useState<LogFeed | undefined>(undefined);
  // The session lives as long as the box its view is in.
  const open = useCallback(() => {
    const session = openSignalLogs({ plugin: FIXTURE_PLUGIN_ID, connection, signal: 'fixture.logs', subject: { reference: station.record.reference } });
    setFeed(session);
    return () => {
      void session.close();
    };
  }, [connection, station]);
  return (
    <div ref={open} data-signals-part="log" className={styles.pane}>
      {feed === undefined ? null : <LogView label="Station log" feed={feed} />}
    </div>
  );
}

function Happenings({ connection }: { readonly connection: string }) {
  const { events, phase, error } = useSignalEvents({ subject: { route: { connection } }, signal: 'fixture.events' });
  return (
    <div data-signals-part="events" data-signals-phase={phase} className={styles.pane}>
      {error === undefined ? null : <Text tone="muted">{error.detail}</Text>}
      {phase === 'ended' ? <Text tone="muted">The source ended.</Text> : null}
      <EventList aria-label="Events" events={events} emptyText={phase === 'loading' ? 'Loading events.' : 'No events.'} />
    </div>
  );
}

function Signals({ connection }: { readonly connection: string }) {
  // Opening the page starts no connection: the page asks for its own.
  const { phase, connect } = useConnectionReadiness({ pluginID: FIXTURE_PLUGIN_ID, connectionID: connection });
  useEffect(() => {
    if (phase === 'disconnected') {
      void connect();
    }
  }, [phase, connect]);
  const stations = useStations(connection);
  const [first] = stations ?? [];
  if (stations === undefined || first === undefined) {
    return <Text tone="muted">Loading…</Text>;
  }

  return (
    <Stack gap={12}>
      <Load station={first} />
      <Stations connection={connection} stations={stations} />
      <Lines connection={connection} station={first} />
      <Happenings connection={connection} />
    </Stack>
  );
}

function Body({ context }: { readonly context: CustomPageContextV1 }) {
  const { chosen } = useChosenConnection(FIXTURE_PLUGIN_ID, context.route.connection);
  return chosen === undefined ? <Text tone="muted">Loading…</Text> : <Signals connection={chosen.id} />;
}

export const signalsPage = { kind: 'custom', scope: 'connection', title: 'Signals', icon: 'activity', Body } satisfies CustomPageV1;
