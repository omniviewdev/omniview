import {
  Button,
  EventList,
  LineChart,
  LogView,
  SectionCard,
  Stack,
  Stat,
  Text,
  type LogFeed,
} from '@omniviewdev/kit';
import {
  openSignalLogs,
  useBinding,
  useConnectionReadiness,
  useSignalEvents,
  useSignalQuery,
  useTableSignalDemand,
  type TableSignalDemand,
} from '@omniviewdev/runtime/ui/v2';
import type { CustomPageContextV1, CustomPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useChosenConnection } from './connection';
import styles from './fixture.module.css';

// The page of the signals fixture (`fixture-h-signals`): one of each way a plugin reads a signal. The value of a station now (`Stat`), its load over ten minutes (`LineChart`), the stations as the rows of a table that asks only for those in view
// (`useTableSignalDemand`), its log (`LogView` over `openSignalLogs`) and the events of the connection (`EventList` over `useSignalEvents`). The process behind it is `../signals-process`.

/** The id the build writes into the bundle. */
declare const FIXTURE_PLUGIN_ID: string;

const STATION = 'fixture::v1::Station';
// The step is the source's own sample period: a finer one leaves a gap between every two samples, and no line.
const RANGE = { range: { durationMs: 600_000, stepMs: 15_000 } };
const NOW = 'fixture.load';
const HISTORY = 'fixture.load_history';
const percent = (value: number | null | undefined): string =>
  typeof value === 'number' ? `${String(Math.round(value * 100))}%` : '—';

type Station = NonNullable<ReturnType<typeof useStations>['data']>[number];

function useStations(connection: string) {
  return useBinding({ source: 'resources', plugin: FIXTURE_PLUGIN_ID, connection, type: STATION });
}

function LoadCell({
  demand,
  station,
}: {
  readonly demand: TableSignalDemand;
  readonly station: Station;
}) {
  const { register } = demand;
  useEffect(() => register(station), [register, station]);
  const token = demand.tokenFor(station);
  const value =
    token === undefined ? undefined : demand.metrics.get(token)?.get(NOW)?.series[0]?.values[0];
  return (
    <Text
      data-station-load={station.record.reference.address.id}
    >{`${station.record.reference.address.id} ${demand.isLoadingFor(station, NOW) ? '…' : percent(value)}`}</Text>
  );
}

function Stations({
  connection,
  stations,
}: {
  readonly connection: string;
  readonly stations: readonly Station[];
}) {
  // The demand table's body is the record itself.
  const recordsByBody = useMemo(
    () => new WeakMap<Station, Station>(stations.map((station) => [station, station])),
    [stations],
  );
  const demand = useTableSignalDemand({
    ownerPluginID: FIXTURE_PLUGIN_ID,
    ownerConnectionID: connection,
    resourceKey: STATION,
    signalIDs: [NOW],
    recordsByBody,
    intervalMs: 15_000,
  });
  return (
    <Stack gap={4} data-signals-part="table">
      {stations.map((station) => (
        <LoadCell key={station.key} demand={demand} station={station} />
      ))}
    </Stack>
  );
}

function Load({ station }: { readonly station: Station }) {
  const subjects = useMemo(
    () => [{ route: station.route, reference: station.record.reference }],
    [station],
  );
  const now = useSignalQuery({ subjects, signals: [NOW], intervalMs: 15_000 });
  const history = useSignalQuery({
    subjects,
    signals: [HISTORY],
    window: RANGE,
    intervalMs: 15_000,
  });
  const series = history.resultOf(subjects[0], HISTORY)?.series[0];
  const points =
    series?.times.flatMap((time, row) =>
      time === null ? [] : [{ timeMs: time / 1000, value: series.values[row] ?? null }],
    ) ?? [];
  return (
    <Stack gap={12}>
      <Stat
        label="Load now"
        value={percent(now.resultOf(subjects[0], NOW)?.series[0]?.values[0])}
        data-signals-part="now"
      />
      <div data-signals-part="history">
        <LineChart
          label="Load, last ten minutes"
          series={[{ id: 'load', label: 'Load', tone: 'info', points }]}
          format={percent}
          max={1}
        />
      </div>
    </Stack>
  );
}

function Lines({
  connection,
  station,
}: {
  readonly connection: string;
  readonly station: Station;
}) {
  const [feed, setFeed] = useState<LogFeed | undefined>(undefined);
  // The session lives as long as the box its view is in.
  const open = useCallback(() => {
    const session = openSignalLogs({
      plugin: FIXTURE_PLUGIN_ID,
      connection,
      signal: 'fixture.logs',
      subject: { reference: station.record.reference },
    });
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

const EVENTS_SAID = {
  idle: 'Events are not read.',
  loading: 'Reading events.',
  ready: 'Following events.',
  ended: 'The source ended.',
  error: 'Events not read.',
} as const;

function Happenings({ connection }: { readonly connection: string }) {
  const { events, phase, error, incomplete, refresh } = useSignalEvents({
    subject: { route: { connection } },
    signal: 'fixture.events',
  });
  return (
    <>
      <Text tone="muted">{error?.detail ?? EVENTS_SAID[phase]}</Text>
      {incomplete ? <Text tone="muted">Some events are not listed.</Text> : null}
      {phase === 'error' || phase === 'ended' ? (
        <Button onClick={refresh}>Read again</Button>
      ) : null}
      <div data-signals-part="events" data-signals-phase={phase} className={styles.pane}>
        <EventList
          aria-label="Events"
          events={events}
          emptyText={phase === 'ready' || phase === 'ended' ? 'No events.' : EVENTS_SAID[phase]}
        />
      </div>
    </>
  );
}

// Each connection has its own, so that what a page asked of one is not held against another.
function Signals({ connection }: { readonly connection: string }) {
  // Opening the page starts no connection: the page asks for its own.
  const { phase, connect, message } = useConnectionReadiness({
    pluginID: FIXTURE_PLUGIN_ID,
    connectionID: connection,
  });
  // Once: a connection that a person disconnects afterwards stays disconnected.
  const asked = useRef(false);
  useEffect(() => {
    if (phase === 'disconnected' && !asked.current) {
      asked.current = true;
      void connect();
    }
  }, [phase, connect]);
  const { data: stations, state } = useStations(connection);
  const [first] = stations ?? [];
  if (stations === undefined || first === undefined) {
    if (phase !== 'checking' && phase !== 'connecting' && phase !== 'connected') {
      return <Text tone="muted">{message ?? 'The connection is not connected.'}</Text>;
    }

    return (
      <Text tone="muted">
        {phase === 'connected' && state.phase === 'ready' ? 'No stations.' : 'Loading…'}
      </Text>
    );
  }

  return (
    <Stack gap={12}>
      <SectionCard title="Load" pad>
        <Load station={first} />
      </SectionCard>
      <SectionCard title="Stations" pad>
        <Stations connection={connection} stations={stations} />
      </SectionCard>
      <SectionCard title="Log">
        <Lines connection={connection} station={first} />
      </SectionCard>
      <SectionCard title="Events">
        <Happenings connection={connection} />
      </SectionCard>
    </Stack>
  );
}

function Body({ context }: { readonly context: CustomPageContextV1 }) {
  const { chosen } = useChosenConnection(FIXTURE_PLUGIN_ID, context.route.connection);
  return chosen === undefined ? (
    <Text tone="muted">Loading…</Text>
  ) : (
    <Signals key={chosen.id} connection={chosen.id} />
  );
}

export const signalsPage = {
  kind: 'custom',
  scope: 'connection',
  title: 'Signals',
  icon: 'activity',
  Body,
} satisfies CustomPageV1;
