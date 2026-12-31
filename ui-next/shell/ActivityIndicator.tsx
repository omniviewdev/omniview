import {
  ActivityTrack,
  Button,
  formatUnit,
  Icon,
  IconButton,
  Popover,
  Status,
  Text,
  tip,
  useAge,
} from '@omniviewdev/kit';
import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type KeyboardEvent,
  type MouseEvent,
} from 'react';
import { activity } from './activity';
import {
  CLASS_GLYPHS,
  counted,
  endedWhen,
  hold,
  isOpenFailure,
  isQuietRead,
  listed,
  nameOf,
  OWN_WORK,
  segmentsOf,
  successWhen,
  tally,
  trackOf,
  whyOf,
  windowWorkOf,
  type Tally,
  workedSince,
} from './activity/model';
import { stateOf } from './activity/OperationState';
import { hasEnded, StopQuestion } from './activity/run/StopQuestion';
import { useSeen, type Seeable } from './activity/useSeen';
import { TIMING } from './core/notices';
import { useMaybeNotices } from './notices/context';
import { useMaybePanel } from './panel/context';
import type { Operation, Operations, OperationsSnapshot } from './panel/operations/types';
import {
  OPERATIONS_ICON,
  OPERATIONS_TOOL_ID,
  OPERATIONS_UNAVAILABLE,
  OPERATIONS_WORDS,
} from './panel/operations/tool';
import { onlyWatches, stopHeld, stopLabel } from './panel/operations/words';
import type { OpenSubject } from './panel/subject';
import styles from './StatusBar.module.css';

/** What the bar reads of the host's activity service, and how a row opens what it is about. */
export type ActivityBinding = {
  readonly operations: Pick<
    Operations,
    'getSnapshot' | 'subscribe' | 'markRead' | 'clear' | 'restore' | 'askStop' | 'cancel'
  >;
  readonly open: OpenSubject;
  /** Told how many records the host did not clear, or did not bring back. */
  readonly clearFailed: (count: number, what: 'clear' | 'undo') => void;
};

const NO_CONTACT = 'No contact';

const NO_ROWS: Pick<OperationsSnapshot, 'rows' | 'unavailable'> = {
  rows: [],
  unavailable: undefined,
};
const noRows = () => NO_ROWS;
const never = () => () => undefined;
const NO_RECORDS: Seeable = {
  getSnapshot: () => ({ rows: [], unread: { ids: [] } }),
  markRead: never,
};
const NOBODY: ReadonlySet<string> = new Set();
const nobody = () => NOBODY;

const recordOf = (row: Operation): string => row.attempt?.id ?? row.id;

type RowProps = {
  readonly row: Operation;
  readonly now: number;
  readonly lost: boolean;
  /** It was cleared here, and that can be taken back. */
  readonly undo: boolean;
  readonly onOpen: (row: Operation, event: MouseEvent) => void;
  /** Asks whether to stop it. */
  readonly onStop: (row: Operation) => void;
  readonly onClear: (rows: readonly Operation[]) => void;
  readonly onUndo: (rows: readonly Operation[]) => void;
};

/** The second press of a double click, which may land on what the first one made of the button. */
const isSecond = (event: MouseEvent): boolean => event.detail > 1;

function Row({ row, now, lost, undo, onOpen, onStop, onClear, onUndo }: RowProps) {
  const name = nameOf(row);
  const face = stateOf(row);
  const track = trackOf(row);
  const place = [
    [row.target, row.scope].filter((part) => part !== undefined).join(' / ') || undefined,
    row.actorLabel === 'You' ? undefined : row.actorLabel,
  ]
    .filter((part) => part !== undefined)
    .join(' · ');
  const ended = useAge(row.active ? undefined : (row.endedAt ?? row.startedAt), endedWhen);
  // How long work runs, on the one clock of the open popover; for what ended, when it did.
  const took = Math.max(0, Math.floor(((row.endedAt ?? now) - workedSince(row)) / 1000));
  const length = took < 1 ? '<1 s' : formatUnit(took, 'seconds');
  const when = row.active ? length : ended;
  const why = track === undefined ? whyOf(row) : track.text;
  // The spaces are not drawn: they keep the visible text, read as one string, in the words of the name.
  const words = (
    <>
      <span className={styles.activityName} data-ov-clip="">
        {name}
      </span>{' '}
      <span className={styles.activityPlace} data-ov-clip="">
        {place}
      </span>{' '}
      <span
        className={styles.activityWhen}
        {...tip(row.endedAt === undefined ? undefined : `took ${length}`)}
      >
        {when}
      </span>{' '}
      <span className={styles.activityState}>
        {lost ? (
          <Status role="attention">{NO_CONTACT}</Status>
        ) : face.role === 'progress' ? (
          <Status role="progress" queued={face.queued} motion="still">
            {face.word}
          </Status>
        ) : (
          <Status role={face.role}>{face.word}</Status>
        )}
      </span>{' '}
      {track === undefined ? (
        <span className={styles.activityWhy} data-ov-clip="">
          {why}
        </span>
      ) : (
        <span className={styles.activityTrack}>
          <span>
            <ActivityTrack
              label={name}
              total={track.total}
              parts={track.parts}
              valueText={track.text}
              still={lost || row.state === 'paused'}
            />
          </span>
          {why === undefined ? null : (
            <span className={styles.activityWhy} data-ov-clip="">
              {why}
            </span>
          )}
        </span>
      )}
    </>
  );
  return (
    <li
      className={styles.activityRow}
      tabIndex={-1}
      data-activity={row.id}
      data-run={row.id}
      data-dealt={row.dealt ? '' : undefined}
    >
      {row.subject === undefined ? (
        <div className={styles.activityFace}>{words}</div>
      ) : (
        <button
          type="button"
          tabIndex={0}
          className={styles.activityFace}
          aria-label={[name, place, when, lost ? NO_CONTACT : face.word, why]
            .filter((part) => part !== undefined && part !== '')
            .join(', ')}
          onClick={(event) => {
            onOpen(row, event);
          }}
        >
          {words}
        </button>
      )}
      {undo || isOpenFailure(row) ? (
        <IconButton
          icon={undo ? 'undo' : 'close'}
          variant="ghost"
          size="row"
          label={`${undo ? 'Undo clear' : 'Clear'} ${name}`}
          {...tip(undo ? 'Undo clear' : 'Clear')}
          onClick={(event) => {
            if (!isSecond(event)) {
              (undo ? onUndo : onClear)([row]);
            }
          }}
        />
      ) : row.cancel === 'none' ? null : (
        <IconButton
          icon="octagon-x"
          variant="ghost"
          size="row"
          label={`${stopLabel(row)} ${name}`}
          disabledReason={stopHeld(row.cancel)}
          {...tip(
            stopHeld(row.cancel) ?? `${stopLabel(row)} ${name}${onlyWatches(row) ? '' : '…'}`,
          )}
          onClick={() => {
            onStop(row);
          }}
        />
      )}
    </li>
  );
}

/** Up and Down go from row to row, Home and End to the ends. Every control stays a Tab stop. */
function onArrow(event: KeyboardEvent<HTMLElement>): void {
  const rows = [...event.currentTarget.querySelectorAll<HTMLElement>('li')];
  const at = rows.findIndex((row) => row.contains(document.activeElement));
  const to = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: rows.length - 1 }[event.key];
  if (to === undefined || at < 0) {
    return;
  }

  event.preventDefault();
  // A row that opens nothing and has nothing to clear holds no control: the next one that does is meant.
  const step = event.key === 'ArrowUp' || event.key === 'End' ? -1 : 1;
  for (let index = to; index >= 0 && index < rows.length; index += step) {
    const control = rows[index]?.querySelector<HTMLElement>('button');
    if (control) {
      control.focus();
      return;
    }
  }
}

type GlanceProps = Pick<RowProps, 'onOpen' | 'onStop' | 'onClear' | 'onUndo'> & {
  readonly all: Tally;
  /** The rows that were cleared here and can be brought back. */
  readonly undoable: ReadonlySet<string>;
  /** What a row will say once the host has answered. */
  readonly shownAs: (row: Operation) => Operation;
  /** Leads to the tool. Absent: the window has none. */
  readonly showAll: (() => void) | undefined;
  /** The records of the host, which are read once they were in sight. */
  readonly records: Seeable | undefined;
};

// The popover unmounts this on close, and with it the clock and the order of the rows.
function Glance({
  all,
  undoable,
  shownAs,
  showAll,
  records,
  onOpen,
  onStop,
  onClear,
  onUndo,
}: GlanceProps) {
  const [before, setHeld] = useState(() => hold(all, undefined, undoable));
  const held = hold(all, before);
  if (held !== before) {
    setHeld(held);
  }

  const rows = held.rows.map(shownAs);
  const [list, setList] = useState<HTMLUListElement | null>(null);
  useSeen(records ?? NO_RECORDS, list, true);
  useSeen(OWN_WORK, list, true);
  const focused = useRef<string | undefined>(undefined);
  // A control may go with what it is for, never the focus: it stays on the row, else in the popover.
  useLayoutEffect(() => {
    if (document.activeElement === document.body) {
      const row = [...(list?.children ?? [])].find(
        (child) => child.getAttribute('data-activity') === focused.current,
      );
      ((row as HTMLElement | undefined) ?? list?.closest<HTMLElement>('[role="dialog"]'))?.focus({
        preventScroll: true,
      });
    }
  });

  const [now, setNow] = useState(() => Date.now());
  const runs = rows.some((row) => row.active);
  useEffect(() => {
    if (!runs) {
      return undefined;
    }

    const timer = window.setInterval(() => {
      setNow(Date.now());
    }, 1000);
    return () => {
      window.clearInterval(timer);
    };
  }, [runs]);

  const ids = new Set(held.rows.map((row) => row.id));
  const lost = new Set(all.lost);
  const more = listed(all).filter(
    (row) => windowWorkOf(row) === undefined && !ids.has(row.id),
  ).length;
  const later = rows.length - held.opened;
  // What came since the list was opened may not have been seen.
  const offered = new Set(held.rows.slice(0, held.opened).map((row) => row.id));
  const failed = [...all.failed, ...all.unknown].filter(
    (row) => (held.failed.has(row.id) || offered.has(row.id)) && isOpenFailure(shownAs(row)),
  );
  const back = [...all.ended, ...all.failed, ...all.unknown].filter((row) => undoable.has(row.id));
  return (
    <>
      <ul
        ref={setList}
        data-run-list=""
        className={styles.activityRows}
        style={{ '--_rows': held.opened }}
        aria-label={OPERATIONS_WORDS.name}
        onKeyDown={onArrow}
        onFocus={(event) => {
          focused.current = event.target.closest('li')?.getAttribute('data-activity') ?? undefined;
        }}
      >
        {rows.map((row, index) => (
          <Row
            key={row.id}
            row={row}
            now={now}
            lost={lost.has(held.rows[index] ?? row)}
            undo={undoable.has(row.id)}
            onOpen={onOpen}
            onStop={onStop}
            onClear={onClear}
            onUndo={onUndo}
          />
        ))}
      </ul>
      <div className={styles.activityFoot}>
        <span>
          {showAll === undefined ? null : (
            <Button size="compact" variant="ghost" icon="panel-bottom" onClick={showAll}>
              {more > 0 ? `Show all · ${String(more)} more` : 'Show all'}
            </Button>
          )}
        </span>
        {later === 0 ? null : (
          <Button
            size="compact"
            variant="ghost"
            onClick={() => {
              const last = list?.lastElementChild;
              last?.scrollIntoView({ block: 'nearest' });
              (last as HTMLElement | null | undefined)?.focus({ preventScroll: true });
            }}
          >
            {`${String(later)} new`}
          </Button>
        )}
        {back.length < 2 ? null : (
          <Button
            size="compact"
            variant="ghost"
            onClick={(event) => {
              if (!isSecond(event)) {
                onUndo(back);
              }
            }}
          >
            Undo clear
          </Button>
        )}
        {failed.length < 2 ? null : (
          <Button
            size="compact"
            variant="ghost"
            onClick={(event) => {
              if (!isSecond(event)) {
                onClear(failed);
              }
            }}
          >
            {`Clear ${String(failed.length)}`}
          </Button>
        )}
      </div>
    </>
  );
}

/**
 * What runs, what failed and what ended last, in the status bar: the counts of the one tally (`activity/model.ts`), or one activity by its name, and a glance at what goes on and what ended last. A failure is counted until
 * it was in sight, and stays in the list until it is cleared or a later run of the same work succeeds. The one ring that turns in the window is here.
 */
export function ActivityIndicator({ binding }: { readonly binding?: ActivityBinding | undefined }) {
  const work = useSyncExternalStore(activity.subscribe, activity.getSnapshot);
  const service = useSyncExternalStore(
    binding?.operations.subscribe ?? never,
    binding?.operations.getSnapshot ?? noRows,
  );
  const panel = useMaybePanel();
  const [open, setOpen] = useState(false);
  const [stopping, setStopping] = useState<Operation>();
  // What was cleared in this window can be brought back while the popover is open, and for some seconds after.
  const [undoable, setUndoable] = useState<ReadonlySet<string>>(() => new Set());
  // What was asked of the host, until the row it was asked of is another: the host's answer.
  const [asked, setAsked] = useState<
    ReadonlyMap<string, { readonly row: Operation; readonly dealt: boolean }>
  >(() => new Map());
  // One write after the other: an undo never overtakes its clear.
  const writes = useRef(Promise.resolve());
  useEffect(() => {
    if (open || undoable.size === 0) {
      return undefined;
    }

    const timer = window.setTimeout(() => {
      setUndoable(new Set());
      setAsked(new Map());
    }, TIMING.undo);
    return () => {
      window.clearTimeout(timer);
    };
  }, [open, undoable]);
  const all = tally(service, work);
  const runs = useMaybeNotices()?.runs;
  const told = useSyncExternalStore(runs?.subscribe ?? never, runs?.told ?? nobody);
  const segments = segmentsOf(all, told);
  const [first] = segments;
  const when = useAge(first?.at, first?.class === 'ended' ? successWhen : endedWhen);
  if (
    !open &&
    stopping === undefined &&
    segments.length === 0 &&
    [all.failed, all.unknown, all.ended].every((rows) => rows.every(isQuietRead))
  ) {
    return null;
  }

  const shown = first?.class === 'ended' && when === '' ? [] : segments;
  const wordsOf = ({ text, sub, at }: (typeof segments)[number]): string =>
    [text, sub, at === undefined ? undefined : when].filter((part) => part !== undefined).join(' ');
  const label =
    shown.length === 0
      ? OPERATIONS_WORDS.name
      : `${OPERATIONS_WORDS.name}: ${shown.map(wordsOf).join(', ')}`;

  /** Clears rows, or brings them back, by their own ids. */
  const deal = (rows: readonly Operation[], dealt: boolean): void => {
    const records = new Map<string, string>();
    for (const row of rows) {
      const id = windowWorkOf(row);
      if (id === undefined) {
        records.set(recordOf(row), row.id);
      } else if (dealt) {
        activity.clear(id);
      } else {
        activity.restore(id);
      }
    }

    const mark = (ids: Iterable<string>, on: boolean) => {
      setUndoable((before) => {
        const after = new Set(before);
        for (const id of ids) {
          if (on) {
            after.add(id);
          } else {
            after.delete(id);
          }
        }

        return after;
      });
    };

    mark(
      rows.map((row) => row.id),
      dealt,
    );
    if (binding === undefined || records.size === 0) {
      return;
    }

    const { operations, clearFailed } = binding;
    const current = new Map(service.rows.map((row) => [row.id, row]));
    setAsked(
      (before) =>
        new Map([
          ...before,
          ...rows.flatMap((row) => {
            const now = current.get(row.id);
            return now === undefined ? [] : [[row.id, { row: now, dealt }] as const];
          }),
        ]),
    );
    writes.current = writes.current.then(async () => {
      const refused = await (dealt
        ? operations.clear([...records.keys()])
        : operations.restore([...records.keys()]));
      if (refused.length === 0) {
        return;
      }

      const ids = refused.flatMap((id) => records.get(id) ?? []);
      setAsked((before) => new Map([...before].filter(([id]) => !ids.includes(id))));
      mark(ids, !dealt);
      clearFailed(refused.length, dealt ? 'clear' : 'undo');
    });
  };

  const shownAs = (row: Operation): Operation => {
    const ask = asked.get(row.id);
    return ask?.row === row && ask.dealt !== row.dealt ? { ...row, dealt: ask.dealt } : row;
  };

  return (
    <div className={styles.activity}>
      <Popover
        label={label}
        description={
          first !== undefined && first.at !== undefined
            ? counted(all, first.class)[0]?.message
            : undefined
        }
        align="end"
        width="wide"
        open={open}
        onOpenChange={setOpen}
        data-shell-part="activity"
        face={
          shown.length === 0 ? (
            <span className={styles.activitySegment}>
              <Icon name={OPERATIONS_ICON} />
              {OPERATIONS_WORDS.name}
            </span>
          ) : (
            shown.map((segment) => (
              <span
                key={segment.class}
                className={styles.activitySegment}
                data-class={segment.isQuiet ? 'quiet' : segment.isCutShort ? 'look' : segment.class}
              >
                <Icon
                  name={
                    segment.isQuiet
                      ? 'circle-minus'
                      : CLASS_GLYPHS[segment.isCutShort ? 'look' : segment.class]
                  }
                  motion={segment.class === 'running' ? 'spin' : undefined}
                />
                <span className={styles.activityCaption}>{segment.text}</span>{' '}
                {segment.sub === undefined ? null : (
                  <span className={styles.activityStep} data-ov-clip="">
                    {segment.sub}
                    {segment.at === undefined ? '' : ` ${when}`}
                  </span>
                )}{' '}
              </span>
            ))
          )
        }
      >
        {service.unavailable === undefined ? null : (
          <Text as="p" tone="muted">
            {OPERATIONS_UNAVAILABLE.title}
          </Text>
        )}
        <Glance
          all={all}
          undoable={undoable}
          shownAs={shownAs}
          records={binding?.operations}
          showAll={
            panel === null || binding === undefined
              ? undefined
              : () => {
                  setOpen(false);
                  panel.store.show({ tool: OPERATIONS_TOOL_ID });
                }
          }
          onOpen={(row, event) => {
            setOpen(false);
            if (row.subject !== undefined && binding !== undefined) {
              if (row.unread !== undefined) {
                void binding.operations.markRead([recordOf(row)]);
              }

              binding.open(row.subject, event);
            }
          }}
          onStop={(row) => {
            // A question takes the place of the popover. Where none comes, the row shows what became of it.
            setOpen(onlyWatches(row));
            setStopping(row);
          }}
          onClear={(rows) => {
            deal(rows, true);
          }}
          onUndo={(rows) => {
            deal(rows, false);
          }}
        />
      </Popover>
      {stopping === undefined || binding === undefined ? null : (
        <StopQuestion
          row={stopping}
          ended={hasEnded(stopping, service.rows)}
          operations={binding.operations}
          onClose={() => {
            setStopping(undefined);
          }}
        />
      )}
    </div>
  );
}
