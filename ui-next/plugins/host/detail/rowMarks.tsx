import {
  Icon,
  MissingValue,
  PendingValue,
  StatusMark,
  type DataTableColumn,
  type StatusRole,
} from '@omniviewdev/kit';
import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import { useSyncExternalStore, type RefObject } from 'react';
import * as checks from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/service';
import type { DrawnRows } from '../../../page/drawnRows';
import { snoozedWords } from '../../../shell/panel/problems/words';
import { signal } from './rowReads';
import styles from './rowMarks.module.css';
import { LANE, type MarkedList } from './useRowMarks';

// The lane of marks of a list: the host's own "Problems", the worst open finding the checks have on each row in the list's connection. The host answers for the rows that are drawn, and is asked again when it says that findings changed
// (`checks:findings`). A place is empty only where the checks of the row have judged it and found nothing: not known is `?`, and on its way is the placeholder.

/** The topic the host says changes of findings on (`checks/desktop/events.go`). */
const TOPIC = 'checks:findings';
/** The list of problems takes up what the checks say a moment later, and alone changes on a snooze or a cause. */
const LIST_TOPIC = 'problems:changes';
/** The most rows of one call (`marks.go`), and the rows whose marks are kept. */
const CALL = 100;
const HELD = 2000;

type Mark = {
  readonly worst: string;
  readonly open: number;
  readonly titles: readonly string[];
  readonly why: string;
  readonly unjudged: number;
  readonly unconfirmed: number;
  readonly snoozed: number;
  readonly snoozedUntil: string;
  readonly suppressed: number;
  readonly causes: ReadonlyArray<{ readonly name: string; readonly probable: boolean }> | null;
};
/** What the lane holds of a row: the last mark read of it, if any, and whether a later read failed, which makes that mark old. */
type Shown = { readonly mark?: Mark | undefined; readonly at: number; readonly old: boolean };

/** The role and the word of each severity: the worst one is said, so that the words tell what the glyph tells. */
const ROLES: Readonly<Record<string, readonly [StatusRole, string]>> = {
  fatal: ['error', 'Fatal'],
  error: ['error', 'Error'],
  warning: ['attention', 'Warning'],
};
const INFO = ['info', 'Info'] as const;
/** A row its page does not vouch for is never read. */
const UNNAMED: Shown = { at: 0, old: true };

/** Why a row is not checked, for the words of the host that are not "not yet". */
const WHY: Readonly<Record<string, string>> = {
  off: 'Checks are off.',
  'turned-off': 'Checks are turned off.',
  'no-check': 'No check reads this type.',
  gone: 'The object is gone.',
  'could-not-judge': 'No check could judge it.',
};

/** A row of the connection as its page vouches for it. */
type Named = { readonly key: string; readonly incarnation: string };
const identity = ({ key, incarnation }: Named): string => `${incarnation}\n${key}`;

/** A row whose findings a person put away: not clean, and nothing to look at now. */
function PutAway({
  mark,
  old,
  at,
}: {
  readonly mark: Mark;
  readonly old: boolean;
  readonly at: number;
}) {
  let said = mark.snoozed === 0 ? 'Suppressed' : snoozedWords(mark.snoozedUntil);
  if (old) {
    said += `\nNot read since ${new Date(at).toLocaleTimeString()}`;
  }

  return (
    <span
      role="img"
      aria-label={said.replace('\n', ', ')}
      data-ov-tip={said}
      data-ov-role="stopped"
      className={old ? `${styles.mark} ${styles.old}` : styles.mark}
    >
      <StatusMark role="stopped" />
    </span>
  );
}

/** A row with open findings: the glyph of the worst, and in its tip each finding on a line of its own. */
function Found({
  mark,
  old,
  at,
}: {
  readonly mark: Mark;
  readonly old: boolean;
  readonly at: number;
}) {
  const [role, word] = ROLES[mark.worst] ?? INFO;
  const count = `${word}, ${String(mark.open)} ${mark.open === 1 ? 'problem' : 'problems'}`;
  // The host names no more than a few, and none of a check that is not loaded.
  const rest = mark.open - mark.titles.length;
  const lines: string[] =
    mark.titles.length === 0
      ? []
      : [...mark.titles, ...(rest > 0 ? [`and ${String(rest)} more`] : [])];
  for (const cause of mark.causes ?? []) {
    lines.push(`${cause.probable ? 'Probably because' : 'Because'} of ${cause.name}`);
  }

  if (mark.snoozed > 0) {
    lines.push(`${String(mark.snoozed)} snoozed`);
  }

  if (old) {
    lines.push(`Not read since ${new Date(at).toLocaleTimeString()}`);
  }

  return (
    <span
      role="img"
      aria-label={lines.length === 0 ? count : `${count}: ${lines.join(', ')}`}
      data-ov-tip={[count, ...lines].join('\n')}
      data-ov-role={role}
      className={old ? `${styles.mark} ${styles.old}` : styles.mark}
    >
      {role === 'info' ? (
        <span className={`${styles.mark} ${styles.info}`}>
          <Icon name="info" />
        </span>
      ) : (
        <StatusMark role={role} />
      )}
    </span>
  );
}

function Cell({ shown }: { readonly shown: Shown | undefined }) {
  if (shown === undefined) {
    return <PendingValue />;
  }

  const { mark, old, at } = shown;
  if (mark !== undefined && mark.open > 0) {
    return <Found mark={mark} old={old} at={at} />;
  }

  if (mark !== undefined && (mark.snoozed > 0 || mark.suppressed > 0)) {
    return <PutAway mark={mark} old={old} at={at} />;
  }

  if (mark !== undefined && (mark.why === 'not-yet' || mark.why === 'waiting')) {
    return <PendingValue />;
  }

  let why: string | undefined;
  if (mark === undefined) {
    why = 'Could not be read.';
  } else if (mark.why !== '') {
    why = WHY[mark.why] ?? 'Not checked.';
  } else if (mark.unjudged > 0) {
    why = 'Not every check could judge it.';
  } else if (mark.unconfirmed > 0) {
    why = 'Not confirmed.';
  } else if (old) {
    // Nothing was found when it was last read, which says nothing of now.
    why = 'Could not be read again.';
  }

  return why === undefined ? null : (
    <MissingValue state="unknown" name="Problems" reason={why} data-ov-tip={why} />
  );
}

export type MarksFollower<TRow> = {
  /** The lane as the list takes it now: declared once the type is known to have checks, or while it is ticked. */
  readonly columns: (
    ticked: boolean,
    drawn: DrawnRows<TRow>,
  ) => Array<DataTableColumn<TRow> & { readonly group: string }>;
  readonly offered: () => ReadonlyArray<{
    readonly id: string;
    readonly header: string;
    readonly group: string;
    readonly defaultHidden: true;
  }>;
  readonly refresh: () => void;
  readonly stop: () => void;
};

export function followMarks<TRow>(
  latest: RefObject<MarkedList<TRow>>,
  changed: () => void,
): MarksFollower<TRow> {
  const { pluginID, readIn = '', resourceType = '', drawn } = latest.current;
  const type = resourceType.slice(resourceType.indexOf('/') + 1);
  const marks = new Map<string, Shown>();
  const told = signal();
  let ticked = false;
  /** Whether a check reads the type: not known until the host answered. */
  let checked: boolean | undefined;
  let live = true;
  let running = false;
  /** Rows to ask again though they are answered: the host said that findings changed. */
  let stale = false;
  let again = false;

  const named = (row: TRow): Named | undefined => {
    try {
      const evidence = latest.current.recordOf?.(row);
      return evidence?.route.connection === readIn && evidence.addressKey
        ? { key: evidence.addressKey, incarnation: evidence.record.reference.incarnation ?? '' }
        : undefined;
    } catch {
      // A faulty page adapter vouches for nothing.
      return undefined;
    }
  };

  /** Asks the host of `rows`: its answer says whether the type has checks too. */
  async function ask(rows: readonly Named[]) {
    try {
      const answer = await checks.Marks(
        JSON.stringify({ plugin: pluginID, connection: readIn, type, rows }),
      );
      if (!live || answer === null) {
        return;
      }

      const has = answer.why !== 'no-check' && answer.why !== 'off';
      rows.forEach((subject, at) => {
        const id = identity(subject);
        marks.delete(id);
        marks.set(id, { mark: answer.rows[at], at: Date.now(), old: false });
      });
      while (marks.size > HELD) {
        marks.delete(marks.keys().next().value!);
      }

      if (checked !== has) {
        checked = has;
        changed();
      }
    } catch {
      // What was read of a row stands; a row with nothing is not known.
      rows.forEach((subject) => {
        const id = identity(subject);
        const before = marks.get(id);
        marks.set(
          id,
          before === undefined ? { at: Date.now(), old: true } : { ...before, old: true },
        );
      });
    }

    told.tell();
  }

  /** One call at a time: what is asked for while it is out is asked after it. */
  async function read() {
    if (running) {
      again = true;
      return;
    }

    running = true;
    do {
      again = false;
      const all = stale;
      stale = false;
      const rows = ticked
        ? drawn
            .rows()
            .flatMap((row) => named(row) ?? [])
            .filter((one) => all || (marks.get(identity(one))?.old ?? true))
        : [];
      if (all) {
        // What is kept of rows that are not drawn is of before the change: it is read when they are drawn.
        const now = new Set(rows.map(identity));
        for (const id of marks.keys()) {
          if (!now.has(id)) {
            marks.delete(id);
          }
        }
      }

      for (let from = 0; from < rows.length && live; from += CALL) {
        await ask(rows.slice(from, from + CALL));
      }
    } while (again && live);

    running = false;
  }

  const refresh = () => {
    stale = true;
    void read();
  };

  const stopDrawn = drawn.subscribe(() => {
    void read();
  });
  // Also while the lane is not ticked: what was kept is then of before the change.
  const stops = [
    Events.On(TOPIC, refresh),
    Events.On(LIST_TOPIC, refresh),
    onEventsReconnect(refresh),
  ];
  // Whether there is a lane to offer.
  void ask([]);

  const column: DataTableColumn<TRow> & { readonly group: string } = {
    ...LANE,
    cell: (row) => <MarkOf row={row} />,
  };

  function MarkOf({ row }: { readonly row: TRow }) {
    const one = named(row);
    const shown = useSyncExternalStore(told.subscribe, () =>
      one === undefined ? UNNAMED : marks.get(identity(one)),
    );
    return <Cell shown={shown} />;
  }

  return {
    columns(next) {
      if (next !== ticked) {
        ticked = next;
        queueMicrotask(() => {
          void read();
        });
      }

      return ticked || checked === true ? [column] : [];
    },
    offered: () =>
      checked === true
        ? [
            {
              id: LANE.id,
              header: LANE.header,
              group: LANE.group,
              defaultHidden: LANE.defaultHidden,
            },
          ]
        : [],
    refresh,
    stop() {
      live = false;
      stopDrawn();
      for (const stop of stops) {
        stop();
      }
    },
  };
}
