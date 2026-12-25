import { ActivityTrack, Button, Chip, DataView, ErrorBody, IconButton, SearchField, SegmentedControl, Select, tip, useAge, type DataTableColumn } from '@omniviewdev/kit';
import { createContext, useContext, useDeferredValue, useMemo, useState, useSyncExternalStore, type KeyboardEvent, type ReactElement, type ReactNode } from 'react';
import { flushSync } from 'react-dom';
import { HOST_SCOPES, useHostColumns } from '../../../page/columnLayout';
import { activity } from '../../activity';
import { endedWhen, nameOf, trackOf } from '../../activity/model';
import { OperationState } from '../../activity/OperationState';
import { countKind, isSection, keyOf, narrowed, NO_FILTERS, pluginsOf, rowsOf, runsOf, targetsOf, type Filters, type Kind, type Row } from '../../activity/rows';
import { runningFor, runOfBatch } from '../../activity/run/model';
import { openLabel, RunView, type RunCommands } from '../../activity/run/RunView';
import { placeOf, StopQuestion } from '../../activity/run/StopQuestion';
import { useListFocus } from '../../activity/useListFocus';
import { useSeen } from '../../activity/useSeen';
import { useSteadyRows } from '../../activity/useSteadyRows';
import { PanelEmpty } from '../PanelEmpty';
import type { OpenSubject } from '../subject';
import { ToolColumn } from '../ToolColumn';
import { stampOf } from './stamp';
import styles from './Operations.module.css';
import { OPERATIONS_EMPTY, OPERATIONS_ICON, OPERATIONS_UNAVAILABLE, OPERATIONS_WORDS } from './tool';
import type { Operation, Operations } from './types';
import { CANCELING, OPEN_ICON, OPENING_RETRY } from './words';

// The Operations tool: every run of every plugin in one list, by what a person has to do about it (needs an answer, running, ended today, earlier), and the one that is chosen beside it. It draws what the models say
// (`./model.ts`, `../../activity/rows.ts`) and decides nothing. The columns a person chose are the host's own (`HOST_SCOPES.operations`), so the ids of the columns are never changed.

/** Names the column of tools: what its commands are for. */
const TOOLS_LABEL = `${OPERATIONS_WORDS.name} tools`;

/** A cell is a function of its row alone, so what it can do comes down by context. */
type List = { readonly commands: RunCommands; readonly chosen: string | undefined; readonly choose: (id: string) => void };
const ListContext = createContext<List | null>(null);

function useList(): List {
  const list = useContext(ListContext);
  if (list === null) {
    throw new Error('A cell of the Operations list was rendered outside its body.');
  }

  return list;
}

function NameCell({ row }: { readonly row: Operation }) {
  const { chosen, choose } = useList();
  const isChosen = chosen === row.id;
  const by = row.actorLabel === 'You' ? undefined : row.actorLabel;
  return (
    <button type="button" tabIndex={0} className={styles.name} data-run={row.id} aria-current={isChosen ? 'true' : undefined} data-current={isChosen ? '' : undefined} onClick={() => {
      choose(row.id);
    }}>
      <span className={styles.clip} data-ov-clip="">{nameOf(row)}</span>
      {by === undefined ? null : <Chip size="small" tone="muted">{by}</Chip>}
      {row.attempt === undefined || row.attempt.number < 2 ? null : <Chip size="small" tone="muted">{`Attempt ${String(row.attempt.number)}`}</Chip>}
    </button>
  );
}

function ProgressCell({ row }: { readonly row: Operation }) {
  const track = trackOf(row);
  if (track === undefined || row.asks) {
    return <Muted>{row.asks === true || row.state === 'succeeded' ? undefined : row.message}</Muted>;
  }

  return (
    <span className={styles.progress}>
      <span className={styles.bar}><ActivityTrack label={nameOf(row)} total={track.total} parts={track.parts} valueText={track.text} /></span>
      <Muted>{track.text}</Muted>
    </span>
  );
}

/** How long a run goes on, or when it ended; when it began is the tip. */
function TimeCell({ row }: { readonly row: Operation }) {
  const running = useAge(row.active ? row.startedAt : undefined, runningFor);
  const ended = useAge(row.active ? undefined : (row.endedAt ?? row.startedAt), endedWhen);
  return Number.isFinite(row.startedAt) ? <time className={styles.time} dateTime={new Date(row.startedAt).toISOString()} {...tip(`Started ${stampOf(row.startedAt)}`)}>{row.active ? running : ended}</time> : null;
}

/** Words of a cell that may be cut: the window's one tooltip says them whole while they are. */
function Muted({ children }: { readonly children: ReactNode }) {
  return children === undefined || children === '' ? null : <span className={styles.muted} data-ov-clip="">{children}</span>;
}

/** The connection, which is a link to it, and where in it the work is. */
function PlaceCell({ row }: { readonly row: Operation }) {
  const { commands } = useList();
  const { connection, target } = row;
  if (connection === undefined || target === undefined) {
    return <Muted>{placeOf(row)}</Muted>;
  }

  return (
    <span className={styles.place}>
      <button type="button" tabIndex={0} className={styles.link} data-ov-clip="" onClick={(event) => {
        commands.open({ subject: connection }, event);
      }}>{target}</button>
      {row.scope === undefined ? null : <Muted>{`/ ${row.scope}`}</Muted>}
    </span>
  );
}

/** Stop, Retry, Open: each has a place of its own, so that none comes under a pointer that was on its way to another. */
function ActionsCell({ row }: { readonly row: Operation }) {
  const { commands } = useList();
  const name = nameOf(row);
  const stopping = row.cancel === 'requested';
  const opening = row.retry === 'requested';
  return (
    <span className={styles.actions}>
      {row.cancel === 'none' ? <span /> : <IconButton icon="octagon-x" variant="ghost" size="row" label={`Stop ${name}`} disabledReason={stopping ? CANCELING : undefined} {...tip(stopping ? CANCELING : `Stop ${name}…`)} onClick={() => {
        commands.stop(row);
      }} />}
      {row.retry === undefined ? <span /> : <IconButton icon="rotate-cw" variant="ghost" size="row" label={`Retry ${name}`} disabledReason={opening ? OPENING_RETRY : undefined} {...tip(opening ? OPENING_RETRY : `Retry ${name}`)} onClick={() => {
        commands.retry(row);
      }} />}
      {row.subject === undefined ? null : <IconButton icon={OPEN_ICON} variant="ghost" size="row" label={openLabel(row)} {...tip(openLabel(row))} onClick={(event) => {
        commands.open(row, event);
      }} />}
    </span>
  );
}

const run = (cell: (row: Operation) => ReactElement) => (row: Row): ReactElement | null => (isSection(row) ? null : cell(row));

/** The room of the progress, the same whatever the runs say: a run that ends must not move the columns under a pointer. */
const PROGRESS_ROOM = 'The words of a run';

/** One list for the life of the module: the table's cells and its fit are made from it once. */
const COLUMNS: ReadonlyArray<DataTableColumn<Row>> = [
  {
    id: 'operation', header: 'Operation', fit: 'id', lead: 12, text: (row) => (isSection(row) ? row.title : `${nameOf(row)}${row.actorLabel === 'You' || row.actorLabel === undefined ? '' : ` ${row.actorLabel}`}`),
    cell: (row) => (isSection(row) ? <span className={styles.section}><strong>{row.title}</strong>{row.count === 0 ? null : <span>{row.count.toLocaleString('en-US')}</span>}</span> : <NameCell row={row} />),
  },
  { id: 'state', header: 'State', fit: 'fixed', width: 152, cell: run((row) => <OperationState row={row} />) },
  { id: 'progress', header: 'Progress', fit: 'flex', text: () => PROGRESS_ROOM, cell: run((row) => <ProgressCell row={row} />) },
  { id: 'target', header: 'Connection', fit: 'fixed', width: 176, cell: run((row) => <PlaceCell row={row} />) },
  { id: 'source', header: 'Plugin', fit: 'fixed', width: 128, cell: run(({ source }) => <Muted>{source.name === '' ? 'Omniview' : source.name}</Muted>) },
  { id: 'started', header: 'Time', fit: 'fixed', width: 96, align: 'end', cell: run((row) => <TimeCell row={row} />) },
  { id: 'actions', header: 'Actions', hideHeader: true, fit: 'fixed', width: 100, cell: run((row) => <ActionsCell row={row} />) },
];

/** Beside the run that is shown, which says the rest. */
const BESIDE = COLUMNS.filter(({ id }) => id === 'operation' || id === 'state' || id === 'started');

const startOfToday = (): number => new Date().setHours(0, 0, 0, 0);

export type OperationsBodyProps = {
  readonly operations: Operations;
  /** Opens where a row goes, in the way the click or key that chose it says (a background tab, a new tab): the host's. */
  readonly open: OpenSubject;
};

export function OperationsBody({ operations, open }: OperationsBodyProps): ReactElement {
  const snapshot = useSyncExternalStore(operations.subscribe, operations.getSnapshot);
  const work = useSyncExternalStore(activity.subscribe, activity.getSnapshot);
  const columns = useHostColumns(HOST_SCOPES.operations, COLUMNS, 'tools');
  const [filters, setFilters] = useState<Filters>(NO_FILTERS);
  const [chosen, setChosen] = useState<string>();
  const [stopping, setStopping] = useState<Operation>();
  const [view, setView] = useState<HTMLDivElement | null>(null);

  const words = useDeferredValue(filters.words);
  const runs = useMemo(() => runsOf(snapshot, work), [snapshot, work]);
  const left = useMemo(() => narrowed(runs, snapshot.rows, { ...filters, words }), [runs, snapshot.rows, filters, words]);
  const midnight = startOfToday();
  const wanted = useMemo(() => rowsOf(left, filters.kind, midnight), [left, filters.kind, midnight]);
  const listed = useMemo(() => new Set(wanted.map(keyOf)), [wanted]);
  const focus = useListFocus(view, listed);
  const { rows, fresh, moved, update } = useSteadyRows(wanted, runs, focus.busy, JSON.stringify([filters.kind, filters.plugin, filters.target, words]));
  useSeen(operations, view);
  // React writes the attributes of a controlled field again at each draw: the field is drawn when its words change, not at each step of a run.
  const search = useMemo(() => (
    <span className={styles.search}>
      <SearchField label={`Search ${OPERATIONS_WORDS.many}`} placeholder="Search" value={filters.words} onValueChange={(next) => {
        setFilters((before) => ({ ...before, words: next }));
      }} />
    </span>
  ), [filters.words]);
  const plugins = useMemo(() => pluginsOf(runs), [runs]);
  const targets = useMemo(() => targetsOf(runs), [runs]);
  const shown = chosen === undefined ? undefined : runs.find(({ id }) => id === chosen);
  const detail = useMemo(() => (shown === undefined ? undefined : runOfBatch(shown, snapshot.rows)), [shown, snapshot.rows]);

  const commands = useMemo<RunCommands>(() => ({
    stop: setStopping,
    retry: (row) => {
      void operations.retry(row.id, row.attempt?.id ?? row.id);
    },
    open: (row, event) => {
      if (row.subject !== undefined) {
        open(row.subject, event);
      }
    },
  }), [operations, open]);
  const context = useMemo<List>(() => ({ commands, chosen, choose: setChosen }), [commands, chosen]);

  const frame = (content: ReactNode): ReactElement => (
    <div className={styles.operations}>
      {columns.chooser === undefined ? null : <ToolColumn label={TOOLS_LABEL}>{columns.chooser}</ToolColumn>}
      {content}
    </div>
  );

  // A failed read and a read of no activity both hold no row: only the second is "No operations".
  if (runs.length === 0) {
    return frame(snapshot.unavailable === undefined
      ? <PanelEmpty icon={OPERATIONS_ICON} title={OPERATIONS_EMPTY.title} />
      : <div className={styles.view}><ErrorBody title={OPERATIONS_UNAVAILABLE.title} message={snapshot.unavailable} /></div>);
  }

  const close = () => {
    setChosen(undefined);
    focus.focusRun(chosen);
  };

  /** Escape closes the run that is shown, wherever the focus is but in a field. */
  const onKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    if (event.key === 'Escape' && shown !== undefined && !event.defaultPrevented && !(event.target instanceof HTMLInputElement)) {
      event.preventDefault();
      event.stopPropagation();
      close();
    }
  };

  /** Up and Down go from run to run, over the headings, and take the shown one along; Home and End to the first and the last. It hears them before the table's own arrows, which move the focus alone. */
  const onRunKey = (event: KeyboardEvent<HTMLElement>) => {
    const at = event.target instanceof HTMLElement ? event.target.dataset.run : undefined;
    const step = { ArrowDown: 1, ArrowUp: -1, Home: 1, End: -1 }[event.key];
    if (at === undefined || step === undefined || event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) {
      return;
    }

    event.preventDefault();
    event.stopPropagation();
    const isEnd = event.key === 'Home' || event.key === 'End';
    let index = !isEnd ? rows.findIndex((row) => keyOf(row) === at) + step : step > 0 ? 0 : rows.length - 1;
    while (rows[index] !== undefined && isSection(rows[index])) {
      index += step;
    }

    const next = rows[index];
    if (next === undefined) {
      return;
    }

    if (isEnd) {
      focus.focusEnd(keyOf(next), step > 0 ? 'first' : 'last');
    } else {
      focus.focusRun(keyOf(next));
    }

    if (shown !== undefined) {
      setChosen(keyOf(next));
    }
  };

  const set = (change: Partial<Filters>) => {
    setFilters((before) => ({ ...before, ...change }));
  };

  const option = (value: Kind, label: string) => {
    const count = countKind(left, value);
    return { value, label: count === 0 ? label : `${label} ${count.toLocaleString('en-US')}` };
  };

  const isFiltered = filters.kind !== 'all' || filters.plugin !== '' || filters.target !== '' || filters.words !== '';
  const waiting = fresh > 0 ? `${fresh.toLocaleString('en-US')} new` : moved && focus.byKeys ? 'Update list' : undefined;
  const asked = stopping === undefined ? undefined : runs.find(({ id }) => id === stopping.id);
  return frame(
    // The list and the run share their keys: Escape in the run closes it.
    <div ref={setView} className={styles.view} onKeyDown={onKeyDown} {...focus.view}>
      <div className={styles.filters}>
        <div className={styles.tools} role="group" aria-label="Filters">
          <div className={styles.line}>
            <SegmentedControl<Kind> label="State" value={filters.kind} onValueChange={(kind) => {
              set({ kind });
            }} options={[{ value: 'all', label: 'All' }, option('asks', 'Needs an answer'), option('running', 'Running'), option('failed', 'Failed'), option('unknown', 'Unknown'), { value: 'ended', label: 'Ended' }]} />
            {/* Its room is always there: a word that comes must not move the list. Under the pointer the list takes what waits when the pointer leaves it; the keys have to say so. */}
            <span className={styles.waiting}>
              {waiting === undefined ? null : !focus.byKeys ? <span className={styles.muted}>{waiting}</span> : <Button size="compact" variant="ghost" data-fresh="" onClick={() => {
                flushSync(update);
                focus.focusRun(undefined);
              }}>{waiting}</Button>}
            </span>
          </div>
          <div className={styles.line}>
            {search}
            {plugins.length < 2 && filters.plugin === '' ? null : <Select label="Plugin" value={filters.plugin} options={[{ value: '', label: 'All plugins' }, ...plugins]} onValueChange={(plugin) => {
              set({ plugin });
            }} />}
            {targets.length < 2 && filters.target === '' ? null : <Select label="Connection" value={filters.target} options={[{ value: '', label: 'All connections' }, ...targets.map((name) => ({ value: name, label: name }))]} onValueChange={(target) => {
              set({ target });
            }} />}
            {isFiltered ? <Button size="compact" variant="ghost" onClick={() => {
              setFilters(NO_FILTERS);
            }}>Clear filters</Button> : null}
          </div>
        </div>
      </div>
      <div className={styles.split} data-detail={shown === undefined ? undefined : ''}>
        <div className={styles.list} onKeyDownCapture={onRunKey} {...focus.list}>
          {columns.waiting ? null : (
            <ListContext value={context}>
              <DataView<Row>
                label={OPERATIONS_WORDS.name}
                state={rows.length > 0 ? { kind: 'ready' } : { kind: 'no-match', title: 'No match' }}
                table={{
                  rows, getRowKey: keyOf, columns: shown === undefined ? COLUMNS : BESIDE, layout: columns.layout, onLayoutChange: shown === undefined ? columns.onLayoutChange : undefined, lines: 1, rowsAreImmutable: true,
                  onRowActivate: (row) => {
                    if (!isSection(row)) {
                      context.choose(row.id);
                    }
                  },
                }}
                footer={{ shown: rows.length, total: { kind: 'exact', value: runs.length }, noun: OPERATIONS_WORDS.one, plural: OPERATIONS_WORDS.many }}
                hideFooter
              />
            </ListContext>
          )}
        </div>
        {shown === undefined ? null : <div className={styles.detail}><RunView key={shown.id} row={shown} run={detail} commands={commands} onClose={close} /></div>}
      </div>
      {stopping === undefined ? null : <StopQuestion row={stopping} ended={asked?.active !== true} onStop={() => {
        void operations.cancel(stopping.id, stopping.attempt?.id ?? stopping.id);
      }} onClose={() => {
        setStopping(undefined);
      }} />}
    </div>,
  );
}
