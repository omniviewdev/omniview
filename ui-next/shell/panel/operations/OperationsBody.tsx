import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import {
  ActivityTrack,
  Button,
  Chip,
  DataView,
  ErrorBody,
  Icon,
  IconButton,
  RichSelect,
  SearchField,
  SegmentedControl,
  Select,
  tip,
  useAge,
  type DataTableColumn,
  Avatar,
} from '@omniviewdev/kit';
import {
  createContext,
  useContext,
  useDeferredValue,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type KeyboardEvent,
  type ReactElement,
  type ReactNode,
} from 'react';
import { flushSync } from 'react-dom';
import { HOST_SCOPES, useHostColumns } from '../../../page/columnLayout';
import { activity } from '../../activity';
import {
  endedWhen,
  isOpenFailure,
  nameOf,
  reachedOf,
  trackOf,
  workedSince,
} from '../../activity/model';
import { OperationState } from '../../activity/OperationState';
import { SourceName } from '../../activity/SourceName';
import {
  countKind,
  isSection,
  keyOf,
  narrowed,
  NO_FILTERS,
  pluginsOf,
  rowsOf,
  runsOf,
  targetsOf,
  type Filters,
  type Kind,
  type Row,
} from '../../activity/rows';
import { runningFor, runOfBatch } from '../../activity/run/model';
import { LeftOpenRow } from '../../activity/leftopen/LeftOpenRow';
import type { LeftOpen, LeftOpenRowData } from '../../activity/leftopen/types';
import { openLabel, RunView, type RunCommands } from '../../activity/run/RunView';
import { hasEnded, placeOf, StopQuestion } from '../../activity/run/StopQuestion';
import { useListFocus } from '../../activity/useListFocus';
import { useSeen } from '../../activity/useSeen';
import { useRun } from '../../activity/run/useRun';
import { useRunCommands } from '../../activity/run/useRunCommands';
import { foldsOf, type Folds } from '../../core/notices';
import { useSteadyRows } from '../../activity/useSteadyRows';
import { PanelEmpty } from '../PanelEmpty';
import type { OpenSubject } from '../subject';
import { ToolColumn } from '../ToolColumn';
import { stampOf } from './stamp';
import styles from './Operations.module.css';
import {
  OPERATIONS_EMPTY,
  OPERATIONS_ICON,
  OPERATIONS_UNAVAILABLE,
  OPERATIONS_WORDS,
} from './tool';
import type { DrawFinding, Operation, Operations, OperationsSnapshot } from './types';
import type { FindingRef } from '../problems/types';
import {
  ANSWER,
  OPEN_ICON,
  OPENING_RETRY,
  ORIGIN_CHIPS,
  onlyWatches,
  stopHeld,
  stopLabel,
} from './words';

// The Operations tool: every run of every plugin in one list, by what a person has to do about it (needs an answer, running, ended today, earlier), and the one that is chosen beside it. It draws what the models say
// (`./model.ts`, `../../activity/rows.ts`) and decides nothing. The columns a person chose are the host's own (`HOST_SCOPES.operations`), so the ids of the columns are never changed.

/** Names the column of tools: what its commands are for. */
const TOOLS_LABEL = `${OPERATIONS_WORDS.name} tools`;

/** A cell is a function of its row alone, so what it can do comes down by context. */
type List = {
  readonly commands: RunCommands;
  readonly chosen: string | undefined;
  readonly choose: (id: string) => void;
  /** The column that has Answer in it: the first of these three that the list draws. */
  readonly answerIn: 'progress' | 'actions' | 'state';
  /** No column says whose a message is, so its name does. */
  readonly signs: boolean;
  /** The messages that stand under a line of their own. */
  readonly folds: Folds;
};
const ListContext = createContext<List | null>(null);

function useList(): List {
  const list = useContext(ListContext);
  if (list === null) {
    throw new Error('A cell of the Operations list was rendered outside its body.');
  }

  return list;
}

function NameCell({ row }: { readonly row: Operation }) {
  const { chosen, choose, signs, folds } = useList();
  const isChosen = chosen === row.id;
  const by = row.actorLabel === 'You' ? undefined : row.actorLabel;
  const times = row.pile?.count ?? row.told?.times ?? 1;
  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.name}
      data-member={folds.get(row.id)?.line !== undefined ? '' : undefined}
      data-run={row.id}
      aria-expanded={row.pile?.isOpen}
      aria-current={isChosen ? 'true' : undefined}
      onClick={() => {
        choose(row.id);
      }}
    >
      {row.pile === undefined ? null : (
        <Icon name={row.pile.isOpen ? 'chevron-down' : 'chevron-right'} />
      )}
      <span className={styles.clip} data-ov-clip="">
        {nameOf(row)}
      </span>
      {row.told === undefined || !signs ? null : <SourceName source={row.source} />}
      {times < 2 ? null : (
        <Chip size="small" tone="muted" data-times="">{`×${times.toLocaleString('en-US')}`}</Chip>
      )}
      {row.origin === undefined ? null : (
        <Chip size="small" tone="muted">
          {ORIGIN_CHIPS[row.origin.kind]}
        </Chip>
      )}
      {by === undefined ? null : (
        <Chip size="small" tone="muted">
          {by}
        </Chip>
      )}
      {row.attempt === undefined || row.attempt.number < 2 ? null : (
        <Chip size="small" tone="muted">{`Attempt ${String(row.attempt.number)}`}</Chip>
      )}
    </button>
  );
}

function AnswerButton({ row }: { readonly row: Operation }) {
  const { commands } = useList();
  return (
    <Button
      size="compact"
      description={nameOf(row)}
      onClick={() => {
        commands.answer(row);
      }}
    >
      {ANSWER}
    </Button>
  );
}

/** Beside the run that is shown there is no other place for Answer, and its heading says the state. */
function StateCell({ row }: { readonly row: Operation }) {
  const { answerIn } = useList();
  return row.asks && answerIn === 'state' ? (
    <AnswerButton row={row} />
  ) : (
    <OperationState row={row} />
  );
}

function ProgressCell({ row }: { readonly row: Operation }) {
  if (row.asks) {
    return <AnswerButton row={row} />;
  }

  const track = trackOf(row);
  if (track === undefined) {
    return (
      <Muted>
        {row.told !== undefined
          ? row.message
          : row.state === 'succeeded'
            ? undefined
            : row.batch === undefined
              ? (row.message ?? reachedOf(row))
              : (reachedOf(row) ?? row.message)}
      </Muted>
    );
  }

  return (
    <span className={styles.progress}>
      <span className={styles.bar}>
        <ActivityTrack
          label={nameOf(row)}
          total={track.total}
          parts={track.parts}
          valueText={track.text}
        />
      </span>
      <Muted>{track.text}</Muted>
    </span>
  );
}

/** How long a run goes on, or when it ended; when it began is the tip. */
function TimeCell({ row }: { readonly row: Operation }) {
  const running = useAge(row.active ? workedSince(row) : undefined, runningFor);
  const ended = useAge(row.active ? undefined : (row.endedAt ?? row.startedAt), endedWhen);
  return Number.isFinite(row.startedAt) ? (
    <time
      className={styles.time}
      dateTime={new Date(row.startedAt).toISOString()}
      {...tip(
        row.told === undefined
          ? `Started ${stampOf(row.startedAt)}`
          : row.told.times > 1
            ? `First ${stampOf(row.startedAt)}`
            : stampOf(row.startedAt),
      )}
    >
      {row.active ? running : ended}
    </time>
  ) : null;
}

/** Words of a cell that may be cut: the window's one tooltip says them whole while they are. */
function Muted({ children }: { readonly children: ReactNode }) {
  return children === undefined || children === '' ? null : (
    <span className={styles.muted} data-ov-clip="">
      {children}
    </span>
  );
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
      <Avatar
        identity={connectionIdentity({
          plugin: connection.plugin,
          key: connection.connection,
          name: target,
        })}
        size={16}
      />
      <button
        type="button"
        tabIndex={0}
        className={styles.link}
        data-ov-clip=""
        onClick={(event) => {
          commands.open({ subject: connection }, event);
        }}
      >
        {target}
      </button>
      {row.scope === undefined ? null : <Muted>{`/ ${row.scope}`}</Muted>}
    </span>
  );
}

/** Stop, Retry, Open: each has a place of its own, so that none comes under a pointer that was on its way to another. */
function ActionsCell({ row }: { readonly row: Operation }) {
  const { commands, answerIn } = useList();
  if (row.asks && answerIn === 'actions') {
    return (
      <span className={styles.answer}>
        <AnswerButton row={row} />
      </span>
    );
  }

  const name = nameOf(row);
  const stopping = stopHeld(row.cancel);
  const opening = row.retry === 'requested';
  return (
    <span className={styles.actions}>
      {row.cancel === 'none' ? (
        <span />
      ) : (
        <IconButton
          icon="octagon-x"
          variant="ghost"
          size="row"
          label={`${stopLabel(row)} ${name}`}
          disabledReason={stopping}
          {...tip(stopping ?? `${stopLabel(row)} ${name}${onlyWatches(row) ? '' : '…'}`)}
          onClick={() => {
            commands.stop(row);
          }}
        />
      )}
      {row.retry === undefined ? (
        <span />
      ) : (
        <IconButton
          icon="rotate-cw"
          variant="ghost"
          size="row"
          label={`Retry ${name}`}
          disabledReason={opening ? OPENING_RETRY : undefined}
          {...tip(opening ? OPENING_RETRY : `Retry ${name}`)}
          onClick={() => {
            commands.retry(row);
          }}
        />
      )}
      {row.subject === undefined ? null : (
        <IconButton
          icon={OPEN_ICON}
          variant="ghost"
          size="row"
          label={openLabel(row)}
          {...tip(openLabel(row))}
          onClick={(event) => {
            commands.open(row, event);
          }}
        />
      )}
    </span>
  );
}

const run =
  (cell: (row: Operation) => ReactElement) =>
  (row: Row): ReactElement | null =>
    isSection(row) ? null : cell(row);

/** One list for the life of the module: the table's cells and its fit are made from it once. Every column but the name has its width, and the name takes the rest: nothing a run says moves a column. */
const COLUMNS: ReadonlyArray<DataTableColumn<Row>> = [
  {
    id: 'operation',
    header: 'Activity',
    fit: 'id',
    lead: 12,
    text: (row) =>
      isSection(row)
        ? row.title
        : row.told !== undefined
          ? `${nameOf(row)} ${row.source.name}`
          : [
              nameOf(row),
              row.origin === undefined ? '' : ORIGIN_CHIPS[row.origin.kind],
              row.actorLabel === 'You' ? '' : (row.actorLabel ?? ''),
            ]
              .filter(Boolean)
              .join(' '),
    cell: (row) =>
      isSection(row) ? (
        <span className={styles.section}>
          <strong>{row.title}</strong>
          {row.count === 0 ? null : <span>{row.count.toLocaleString('en-US')}</span>}
        </span>
      ) : (
        <NameCell row={row} />
      ),
  },
  {
    id: 'state',
    header: 'State',
    fit: 'fixed',
    width: 152,
    cell: run((row) => <StateCell row={row} />),
  },
  {
    id: 'progress',
    header: 'Progress',
    fit: 'fixed',
    width: 240,
    cell: run((row) => <ProgressCell row={row} />),
  },
  {
    id: 'target',
    header: 'Connection',
    fit: 'fixed',
    width: 176,
    cell: run((row) => <PlaceCell row={row} />),
  },
  {
    id: 'source',
    header: 'Plugin',
    fit: 'fixed',
    width: 152,
    cell: run(({ source }) => <SourceName source={source} />),
  },
  {
    id: 'started',
    header: 'Time',
    fit: 'fixed',
    width: 96,
    align: 'end',
    cell: run((row) => <TimeCell row={row} />),
  },
  {
    id: 'actions',
    header: 'Actions',
    hideHeader: true,
    fit: 'fixed',
    width: 100,
    cell: run((row) => <ActionsCell row={row} />),
  },
];

/** What a view with room to spare gives the words that are longest. */
const wider = (by: Readonly<Record<string, number>>) =>
  COLUMNS.map((column) =>
    column.width === undefined ? column : { ...column, width: column.width + (by[column.id] ?? 0) },
  );

const without = (...ids: readonly string[]) => COLUMNS.filter(({ id }) => !ids.includes(id));

/** Beside the run that is shown, which says the rest. */
const BESIDE = without('progress', 'target', 'source', 'actions');

/** What a view of at least this width has room for, the name included. Under the last one the run that is shown takes the place of the list. */
const ROOMS = [
  [1320, wider({ progress: 120, target: 72 })],
  [1200, wider({ progress: 56, target: 40 })],
  [1080, COLUMNS],
  [960, without('source')],
  [760, without('source', 'target')],
  [0, without('source', 'target', 'progress')],
] as const;
const NARROW = 760;

/** The step of `ROOMS` that the view has, which changes only from step to step. A view that is not laid out has room for all. */
function useRoom(view: HTMLElement | null): (typeof ROOMS)[number] {
  const [step, setStep] = useState(0);
  useLayoutEffect(() => {
    if (view === null) {
      return undefined;
    }

    let last = -1;
    const read = () => {
      const width = view.clientWidth;
      const next = width > 0 ? ROOMS.findIndex(([least]) => width >= least) : last;
      // To set the state it has may draw the body once more.
      if (next !== last) {
        last = next;
        setStep(next);
      }
    };

    read();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const sizes = new ResizeObserver(read);
    sizes.observe(view);
    return () => {
      sizes.disconnect();
    };
  }, [view]);
  return ROOMS[step] ?? ROOMS[0];
}

/** The runs that ended badly and that nobody had looked at, since the tool was opened: to be read must not move a row. */
function useFresh(runs: readonly Operation[]): ReadonlySet<string> {
  const [fresh, setFresh] = useState<ReadonlySet<string>>(() => new Set());
  const added = runs.filter(
    (row) => row.unread !== undefined && isOpenFailure(row) && !fresh.has(row.id),
  );
  if (added.length === 0) {
    return fresh;
  }

  const next = new Set([...fresh, ...added.map(({ id }) => id)]);
  setFresh(next);
  return next;
}

const NOT_FOLDED: Folds = new Map();

/** Which messages take one line: said when the list has its first rows, and for each that comes while it is open. */
function useFolds({ rows, messages }: OperationsSnapshot): Folds {
  const [folds, setFolds] = useState<Folds>();
  const next =
    folds === undefined && rows.length + messages.length === 0
      ? undefined
      : foldsOf(
          messages.map(({ id, told }) => ({ id, pile: told?.pile, unread: told?.isNew === true })),
          folds,
        );
  if (next !== folds) {
    setFolds(next);
  }

  return next ?? NOT_FOLDED;
}

const startOfToday = (): number => new Date().setHours(0, 0, 0, 0);

const NOTHING_LEFT: readonly LeftOpenRowData[] = [];
const noneLeft = () => NOTHING_LEFT;
const never = () => () => undefined;
const noneDropped = () => 0;
const saved = () => false;
const notChosen = () => false;

type Leaving = {
  readonly dismiss: (entry: LeftOpenRowData['entry']) => void;
  readonly look: LeftOpen['look'];
  readonly open: OpenSubject;
};
const LeavingContext = createContext<Leaving | null>(null);

function LeftCell({ row: { entry, offReason, run: onRun } }: { readonly row: LeftOpenRowData }) {
  const leaving = useContext(LeavingContext);
  const look = leaving?.look;
  // The table draws the rows in view: those are the ones whose rights are asked.
  useLayoutEffect(() => look?.(entry.id), [look, entry.id]);
  return leaving === null ? null : (
    <LeftOpenRow
      entry={entry}
      offReason={offReason}
      onRun={onRun}
      onDismiss={leaving.dismiss}
      onOpen={(_entry, event) => {
        if (entry.target !== undefined) {
          const { provider, type, id, scope } = entry.target.reference.address;
          leaving.open(
            {
              kind: 'resource',
              plugin: entry.plugin,
              connection: entry.target.route.connection,
              address: { provider, type, id, scope },
            },
            event,
          );
        }
      }}
    />
  );
}

/** One column: the row is the same one that Home draws, and the table draws only those in view. */
const LEFT_COLUMNS: ReadonlyArray<DataTableColumn<LeftOpenRowData>> = [
  {
    id: 'left',
    header: 'Left open',
    hideHeader: true,
    fit: 'id',
    cell: (row) => <LeftCell row={row} />,
  },
];
const leftKey = ({ entry }: LeftOpenRowData) => entry.id;

export type OperationsBodyProps = {
  /** What was left open. Absent: the window has none to ask. */
  readonly leftOpen?: LeftOpen | undefined;
  readonly operations: Operations;
  /** Opens where a row goes, in the way the click or key that chose it says (a background tab, a new tab): the host's. */
  readonly open: OpenSubject;
  /** Draws the sheet of the finding that a run's fix was for: mounting is opening, and `close` takes it away. */
  readonly finding: DrawFinding;
};

export function OperationsBody({
  operations,
  open,
  finding,
  leftOpen,
}: OperationsBodyProps): ReactElement {
  const [opened, setOpened] = useState<FindingRef | null>(null);
  const leftRows = useSyncExternalStore(
    leftOpen?.subscribe ?? never,
    leftOpen?.getSnapshot ?? noneLeft,
  );
  const dropped = useSyncExternalStore(
    leftOpen?.subscribe ?? never,
    leftOpen?.getDropped ?? noneDropped,
  );
  const unsaved = useSyncExternalStore(leftOpen?.subscribe ?? never, leftOpen?.getUnsaved ?? saved);
  // A list that was not kept is said even with no row: it must never go quietly.
  const hasLeft = leftRows.length > 0 || unsaved;
  const wantsLeft = useSyncExternalStore(
    leftOpen?.subscribe ?? never,
    leftOpen?.isChosen ?? notChosen,
  );
  const snapshot = useSyncExternalStore(operations.subscribe, operations.getSnapshot);
  const work = useSyncExternalStore(activity.subscribe, activity.getSnapshot);
  const columns = useHostColumns(HOST_SCOPES.operations, COLUMNS, 'tools');
  const [filters, setFilters] = useState<Filters>(NO_FILTERS);
  const [chosen, setChosen] = useState<string>();
  const [piles, setPiles] = useState<ReadonlySet<string>>(() => new Set());
  const [stopping, setStopping] = useState<Operation>();
  const [view, setView] = useState<HTMLDivElement | null>(null);
  const leftFocus = useRef<{ readonly gone: string; readonly next: string | undefined }>(undefined);
  const root = useRef<HTMLDivElement>(null);

  const leaving = useMemo<Leaving>(
    () => ({
      dismiss: (entry) => {
        const at = leftRows.findIndex((row) => row.entry.id === entry.id);
        leftFocus.current = {
          gone: entry.id,
          next: (leftRows[at + 1] ?? leftRows[at - 1])?.entry.id,
        };
        void leftOpen?.dismiss(entry);
      },
      look: leftOpen?.look ?? never,
      open,
    }),
    [leftOpen, leftRows, open],
  );
  // A dismissed row takes its button with it: the focus goes to the next one's, and after the last to the filter.
  useLayoutEffect(() => {
    const pending = leftFocus.current;
    if (pending === undefined || leftRows.some((row) => row.entry.id === pending.gone)) {
      return;
    }

    leftFocus.current = undefined;
    if (document.activeElement === document.body) {
      const next = [...(view?.querySelectorAll<HTMLElement>('[data-dismiss]') ?? [])].find(
        (one) => one.dataset.dismiss === pending.next,
      );
      // With no run either there is no filter left: the tool itself takes the focus.
      (
        next ??
        view?.querySelector<HTMLElement>('[role="radio"][aria-checked="true"]') ??
        root.current
      )?.focus();
    }
  }, [leftRows, view]);
  const words = useDeferredValue(filters.words);
  const runs = useMemo(() => runsOf(snapshot, work), [snapshot, work]);
  const left = useMemo(
    () => narrowed(runs, snapshot.rows, { ...filters, words }),
    [runs, snapshot.rows, filters, words],
  );
  const midnight = startOfToday();
  const unseen = useFresh(runs);
  const folds = useFolds(snapshot);
  const wanted = useMemo(
    () => rowsOf(left, filters.kind, midnight, unseen, folds, piles),
    [left, filters.kind, midnight, unseen, folds, piles],
  );
  const listed = useMemo(() => new Set(wanted.map(keyOf)), [wanted]);
  const focus = useListFocus(view, listed);
  const { rows, fresh, moved, update } = useSteadyRows(
    wanted,
    runs,
    focus.busy,
    JSON.stringify([filters.kind, filters.plugin, filters.target, words, ...piles]),
    focus.on,
  );
  useSeen(operations, view);
  // React writes the attributes of a controlled field again at each draw: the field is drawn when its words change, not at each step of a run.
  const search = useMemo(
    () => (
      <span className={styles.search}>
        <SearchField
          label="Search activity"
          placeholder="Search"
          value={filters.words}
          onValueChange={(next) => {
            setFilters((before) => ({ ...before, words: next }));
          }}
        />
      </span>
    ),
    [filters.words],
  );
  const plugins = useMemo(() => pluginsOf(runs), [runs]);
  const targets = useMemo(() => targetsOf(runs), [runs]);
  const shown = chosen === undefined ? undefined : runs.find(({ id }) => id === chosen);
  const [least, room] = useRoom(view);
  const isNarrow = least < NARROW;
  const replaced = isNarrow && shown !== undefined;
  // The run that takes the place of its list takes the focus with it.
  useLayoutEffect(() => {
    if (
      replaced &&
      document.activeElement?.closest('[data-ov-scroll-region]') != null &&
      view?.contains(document.activeElement)
    ) {
      view.querySelector<HTMLElement>('[data-run-shown] [data-close]')?.focus();
    }
  }, [replaced, view]);
  const told = useRun(operations, shown);
  const detail = useMemo(
    () => told ?? (shown === undefined ? undefined : runOfBatch(shown, snapshot.rows)),
    [told, shown, snapshot.rows],
  );

  const commands = useRunCommands(operations, open, setStopping, setOpened);
  const drawn = shown === undefined || isNarrow ? room : BESIDE;
  const isDrawn = (column: string) =>
    drawn.some(({ id }) => id === column) && columns.layout?.hidden?.includes(column) !== true;
  const answerIn = isDrawn('progress') ? 'progress' : isDrawn('actions') ? 'actions' : 'state';
  const signs = !isDrawn('source');
  const context = useMemo<List>(
    () => ({
      commands,
      chosen: shown?.id,
      choose: (id) => {
        if (!id.startsWith('pile:')) {
          setChosen(id);
          return;
        }

        setPiles(
          (before) =>
            new Set(before.has(id) ? [...before].filter((one) => one !== id) : [...before, id]),
        );
      },
      answerIn,
      signs,
      folds,
    }),
    [commands, shown?.id, answerIn, signs, folds],
  );

  const frame = (content: ReactNode): ReactElement => (
    <div ref={root} tabIndex={-1} className={styles.operations}>
      {columns.chooser === undefined ? null : (
        <ToolColumn label={TOOLS_LABEL}>{columns.chooser}</ToolColumn>
      )}
      {content}
    </div>
  );

  // A failed read and a read of no activity both hold no row: only the second is "No operations".
  if (runs.length === 0 && !hasLeft) {
    return frame(
      snapshot.unavailable === undefined ? (
        <PanelEmpty icon={OPERATIONS_ICON} title={OPERATIONS_EMPTY.title} />
      ) : (
        <div className={styles.view}>
          <ErrorBody title={OPERATIONS_UNAVAILABLE.title} message={snapshot.unavailable} />
        </div>
      ),
    );
  }

  const close = () => {
    flushSync(() => {
      setChosen(undefined);
    });
    focus.focusRun(chosen);
  };

  /** Escape closes the run that is shown, wherever the focus is but in a field. A question that is open is closed first, by itself. */
  const onKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    if (
      event.key === 'Escape' &&
      stopping === undefined &&
      shown !== undefined &&
      !event.defaultPrevented &&
      !(event.target instanceof HTMLInputElement)
    ) {
      event.preventDefault();
      event.stopPropagation();
      close();
    }
  };

  /** Up and Down go from run to run, over the headings, and take the shown one along; Home and End to the first and the last. It hears them before the table's own arrows, which move the focus alone. */
  const onRunKey = (event: KeyboardEvent<HTMLElement>) => {
    const at = event.target instanceof HTMLElement ? event.target.dataset.run : undefined;
    const step = { ArrowDown: 1, ArrowUp: -1, Home: 1, End: -1 }[event.key];
    if (
      at === undefined ||
      step === undefined ||
      event.metaKey ||
      event.ctrlKey ||
      event.altKey ||
      event.shiftKey
    ) {
      return;
    }

    event.preventDefault();
    event.stopPropagation();
    const isEnd = event.key === 'Home' || event.key === 'End';
    let index = !isEnd
      ? rows.findIndex((row) => keyOf(row) === at) + step
      : step > 0
        ? 0
        : rows.length - 1;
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

    if (shown !== undefined && !isSection(next) && next.pile === undefined) {
      setChosen(next.id);
    }
  };

  const set = (change: Partial<Filters>) => {
    setFilters((before) => ({ ...before, ...change }));
  };

  const option = (value: Kind, label: string) => ({ value, label, count: countKind(left, value) });

  const isFiltered =
    filters.kind !== 'all' ||
    filters.plugin !== '' ||
    filters.target !== '' ||
    filters.words !== '';
  // With nothing left open there is no filter for it, and the list of runs is back.
  const isLeft = wantsLeft && hasLeft;
  const waiting =
    fresh > 0
      ? `${fresh.toLocaleString('en-US')} new`
      : moved && focus.byKeys
        ? 'Update list'
        : undefined;
  const list = frame(
    // The list and the run share their keys: Escape in the run closes it.
    <div ref={setView} className={styles.view} onKeyDown={onKeyDown} {...focus.view}>
      <div className={styles.filters}>
        <div className={styles.tools} role="group" aria-label="Filters">
          <div className={styles.line}>
            <SegmentedControl<Kind | 'left'>
              label="State"
              value={isLeft ? 'left' : filters.kind}
              onValueChange={(kind) => {
                leftOpen?.choose(kind === 'left');
                if (kind !== 'left') {
                  set({ kind });
                }
              }}
              options={[
                { value: 'all', label: 'All' },
                option('asks', 'Questions'),
                option('running', 'Running'),
                option('failed', 'Failed'),
                option('unknown', 'Unknown'),
                { value: 'ended', label: 'Ended' },
                option('messages', 'Messages'),
                option('background', 'Background'),
                ...(!hasLeft
                  ? []
                  : [{ value: 'left' as const, label: 'Left open', count: leftRows.length }]),
              ]}
            />
            {/* Its room is always there: a word that comes must not move the list. Under the pointer the list takes what waits when the pointer leaves it; the keys have to say so. */}
            <span className={styles.waiting}>
              {waiting === undefined ? null : !focus.byKeys ? (
                <span className={styles.muted}>{waiting}</span>
              ) : (
                <Button
                  size="compact"
                  variant="ghost"
                  data-fresh=""
                  onClick={() => {
                    flushSync(update);
                    focus.focusRun(undefined);
                  }}
                >
                  {waiting}
                </Button>
              )}
            </span>
          </div>
          {isLeft ? null : (
            <div className={styles.line}>
              {search}
              {plugins.length < 2 && filters.plugin === '' ? null : (
                <Select
                  label="Plugin"
                  value={filters.plugin}
                  options={[{ value: '', label: 'All plugins' }, ...plugins]}
                  onValueChange={(plugin) => {
                    set({ plugin });
                  }}
                />
              )}
              {targets.length < 2 && filters.target === '' ? null : (
                <RichSelect
                  label="Connection"
                  value={filters.target}
                  options={[
                    { value: '', label: 'All connections' },
                    ...targets.map(({ name, connection }) => ({
                      value: name,
                      label: name,
                      ...(connection === undefined
                        ? {}
                        : {
                            identity: connectionIdentity({
                              plugin: connection.plugin,
                              key: connection.connection,
                              name,
                            }),
                          }),
                    })),
                  ]}
                  onValueChange={(target) => {
                    set({ target });
                  }}
                />
              )}
              <span className={styles.clear}>
                {isFiltered ? (
                  <Button
                    size="compact"
                    variant="ghost"
                    onClick={() => {
                      setFilters(NO_FILTERS);
                    }}
                  >
                    Clear filters
                  </Button>
                ) : null}
              </span>
            </div>
          )}
        </div>
      </div>
      {isLeft ? (
        <div className={styles.left}>
          {unsaved || dropped > 0 ? (
            <div className={styles.kept}>
              {unsaved ? <span>Not saved</span> : null}
              {dropped > 0 ? <span>{dropped.toLocaleString('en-US')} dropped</span> : null}
            </div>
          ) : null}
          <LeavingContext value={leaving}>
            <DataView<LeftOpenRowData>
              label="Left open"
              state={
                leftRows.length > 0
                  ? { kind: 'ready' }
                  : { kind: 'no-match', title: 'Nothing left open' }
              }
              table={{
                rows: leftRows,
                getRowKey: leftKey,
                columns: LEFT_COLUMNS,
                lines: 1,
                rowsAreImmutable: true,
              }}
              footer={{
                shown: leftRows.length,
                total: { kind: 'exact', value: leftRows.length },
                noun: 'entry',
                plural: 'entries',
              }}
              hideFooter
            />
          </LeavingContext>
        </div>
      ) : null}
      {/* The list of runs stays mounted: it is where it was when the filter is left. */}
      <div
        hidden={isLeft}
        className={styles.split}
        data-detail={shown === undefined ? undefined : ''}
        data-narrow={replaced ? '' : undefined}
      >
        <div className={styles.list} onKeyDownCapture={onRunKey} {...focus.list}>
          {runs.length === 0 && snapshot.unavailable !== undefined ? (
            <ErrorBody title={OPERATIONS_UNAVAILABLE.title} message={snapshot.unavailable} />
          ) : columns.waiting ? null : (
            <ListContext value={context}>
              <DataView<Row>
                label={OPERATIONS_WORDS.name}
                state={
                  rows.length > 0
                    ? { kind: 'ready' }
                    : { kind: 'no-match', title: isFiltered ? 'No match' : OPERATIONS_EMPTY.title }
                }
                table={{
                  rows,
                  getRowKey: keyOf,
                  isSection,
                  current: shown?.id,
                  columns: drawn,
                  layout: columns.layout,
                  onLayoutChange:
                    shown === undefined && room.length === COLUMNS.length
                      ? columns.onLayoutChange
                      : undefined,
                  lines: 1,
                  rowsAreImmutable: true,
                  onRowFocus: (row) => {
                    // What is shown beside the list follows the choice; a choice alone opens nothing.
                    if (
                      row !== undefined &&
                      shown !== undefined &&
                      !isSection(row) &&
                      row.id !== shown.id
                    ) {
                      context.choose(row.id);
                    }
                  },
                  onRowActivate: (row) => {
                    if (!isSection(row)) {
                      context.choose(row.id);
                    }
                  },
                }}
                footer={{
                  shown: rows.length,
                  total: { kind: 'exact', value: runs.length },
                  noun: OPERATIONS_WORDS.one,
                  plural: OPERATIONS_WORDS.many,
                }}
                hideFooter
              />
            </ListContext>
          )}
        </div>
        {shown === undefined ? null : (
          <div className={styles.detail}>
            <RunView key={shown.id} row={shown} run={detail} commands={commands} onClose={close} />
          </div>
        )}
      </div>
      {stopping === undefined ? null : (
        <StopQuestion
          row={stopping}
          ended={hasEnded(stopping, snapshot.rows)}
          operations={operations}
          onClose={() => {
            setStopping(undefined);
          }}
        />
      )}
    </div>,
  );
  // Outside the list, so that no key of the sheet is one of the list's.
  return (
    <>
      {list}
      {opened === null
        ? null
        : finding(opened, () => {
            setOpened(null);
          })}
    </>
  );
}
