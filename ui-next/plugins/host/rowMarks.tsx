import { MissingValue, PendingValue, StatusMark, type DataTableColumn, type StatusRole } from '@omniviewdev/kit';
import { Events } from '@wailsio/runtime';
import { useSyncExternalStore, type RefObject } from 'react';
import * as checks from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/service';
import type { DrawnRows } from '../../page/drawnRows';
import { signal } from './rowReads';
import { LANE, type MarkedList } from './useRowMarks';

// The lane of marks of a list: the host's own "Problems", the worst open finding the checks have on each row in the list's connection. The host answers for the rows that are drawn, and is asked again when it says that findings changed
// (`checks:findings`). A place is empty only where the checks of the row have judged it and found nothing: not known is `?`, and on its way is the placeholder.

/** The topic the host says changes of findings on (`checks/desktop/events.go`). */
const TOPIC = 'checks:findings';
/** The most rows of one call (`marks.go`), and the rows whose marks are kept. */
const CALL = 100;
const HELD = 2000;

type Mark = { readonly worst: string; readonly open: number; readonly titles: readonly string[]; readonly why: string; readonly unjudged: number; readonly unconfirmed: number };
type Shown = Mark | 'failed';

const ROLES: Readonly<Record<string, StatusRole>> = { fatal: 'error', error: 'error', warning: 'attention' };

/** Why a row is not checked, for the words of the host that are not "not yet". */
const WHY: Readonly<Record<string, string>> = {
  'off': 'Checks are off.', 'turned-off': 'Checks are turned off.', 'no-check': 'No check reads this type.', 'gone': 'The object is gone.', 'could-not-judge': 'No check could judge it.',
};

/** A row of the connection as its page vouches for it. */
type Named = { readonly key: string; readonly incarnation: string };
const identity = ({ key, incarnation }: Named): string => `${incarnation}\n${key}`;

function Cell({ mark }: { readonly mark: Shown | undefined }) {
  if (mark === undefined) {
    return <PendingValue />;
  }

  if (mark !== 'failed' && mark.open > 0) {
    const said = `${String(mark.open)} ${mark.open === 1 ? 'problem' : 'problems'}${mark.titles.length === 0 ? '' : `: ${mark.titles.join(', ')}`}`;
    return <span role="img" aria-label={said} data-ov-tip={said}><StatusMark role={ROLES[mark.worst] ?? 'info'} /></span>;
  }

  if (mark !== 'failed' && (mark.why === 'not-yet' || mark.why === 'waiting')) {
    return <PendingValue />;
  }

  const why = mark === 'failed' ? 'Could not be read.' : mark.why !== '' ? WHY[mark.why] ?? 'Not checked.' : mark.unjudged > 0 ? 'Not every check could judge it.' : mark.unconfirmed > 0 ? 'Not confirmed.' : undefined;
  return why === undefined ? null : <MissingValue state="unknown" name="Problems" reason={why} data-ov-tip={why} />;
}

export type MarksFollower<TRow> = {
  /** The lane as the list takes it now: declared once the type is known to have checks, or while it is ticked. */
  readonly columns: (ticked: boolean, drawn: DrawnRows<TRow>) => Array<DataTableColumn<TRow> & { readonly group: string }>;
  readonly offered: () => ReadonlyArray<{ readonly id: string; readonly header: string; readonly group: string; readonly defaultHidden: true }>;
  readonly refresh: () => void;
  readonly stop: () => void;
};

export function followMarks<TRow>(latest: RefObject<MarkedList<TRow>>, changed: () => void): MarksFollower<TRow> {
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
      return evidence?.route.connection === readIn && evidence.addressKey ? { key: evidence.addressKey, incarnation: evidence.record.reference.incarnation ?? '' } : undefined;
    } catch {
      // A faulty page adapter vouches for nothing.
      return undefined;
    }
  };

  /** Asks the host of `rows`: its answer says whether the type has checks too. */
  async function ask(rows: readonly Named[]) {
    try {
      const answer = await checks.Marks(JSON.stringify({ plugin: pluginID, connection: readIn, type, rows }));
      if (!live || answer === null) {
        return;
      }

      const has = answer.why !== 'no-check' && answer.why !== 'off';
      rows.forEach((subject, at) => {
        const id = identity(subject);
        marks.delete(id);
        marks.set(id, answer.rows[at]);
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
        if (!marks.has(id)) {
          marks.set(id, 'failed');
        }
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
      const rows = ticked ? drawn.rows().flatMap((row) => named(row) ?? []).filter((one) => all || !marks.has(identity(one))) : [];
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
  const stopEvents = Events.On(TOPIC, () => {
    if (ticked) {
      refresh();
    }
  });
  // Whether there is a lane to offer.
  void ask([]);

  const column: DataTableColumn<TRow> & { readonly group: string } = { ...LANE, cell: (row) => <MarkOf row={row} /> };

  function MarkOf({ row }: { readonly row: TRow }) {
    const one = named(row);
    const mark = useSyncExternalStore(told.subscribe, () => (one === undefined ? 'failed' : marks.get(identity(one))));
    return <Cell mark={mark} />;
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
    offered: () => (checked === true ? [{ id: LANE.id, header: LANE.header, group: LANE.group, defaultHidden: LANE.defaultHidden }] : []),
    refresh,
    stop() {
      live = false;
      stopDrawn();
      stopEvents();
    },
  };
}
