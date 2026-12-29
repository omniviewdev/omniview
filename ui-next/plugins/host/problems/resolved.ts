import type { ResolvedAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/history/models';
import type {
  Condition,
  GapLine,
  Resolved,
  ResolvedCondition,
  ResolvedSnapshot,
} from '../../../shell/panel/problems/types';
import { RESOLVED_LABEL } from '../../../shell/panel/problems/words';
import { conditionOfRow, sourceNameOf } from './condition';
import { resolved as fromHost } from './historyApi';
import { reading } from '../../../shell/core/reading';
import type { HostProblems } from '../../../shell/panel/problems/hostProblems';

// What resolved, as the host's list keeps it, and when its connections were not read: one page, read again when the host says something changed, while somebody shows it. Every text is made when it is read, and no
// clock draws it again. Home and the Problems tool show the same one.

const PAGE = 500;
/** The most lines of connections that were not read before one line that opens the rest. */
const GAPS = 5;

const NOTHING: ResolvedSnapshot = {
  rows: [],
  total: 0,
  gaps: [],
  since: '',
  unseen: '',
  listed: [],
  reveal: false,
  failed: false,
};
/** The key of the head of the group. */
const HEAD = 'resolved';

const lineRow = (key: string, label: string, text: string, open?: boolean): Condition => ({
  key,
  severity: 'info',
  label,
  title: label,
  source: { id: '', name: '' },
  target: undefined,
  subject: undefined,
  line: { text, open },
});

const CLOCK = new Intl.DateTimeFormat(undefined, {
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
const DAY = new Intl.DateTimeFormat(undefined, { weekday: 'short' });
const DATE = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short' });
const COUNT = new Intl.NumberFormat();

const midnight = (day: Date, after = 0): number =>
  new Date(day.getFullYear(), day.getMonth(), day.getDate() + after).getTime();

/** A time of today is its clock; another day of the last week says which by its name, and an older one by its date. */
function clock(at: Date, now: Date): string {
  if (at.toDateString() === now.toDateString()) {
    return CLOCK.format(at);
  }

  const day = at.getTime() > midnight(now, -6) ? DAY : DATE;
  return `${day.format(at)} ${CLOCK.format(at)}`;
}

function span(from: string, to: string | undefined, now: Date): string {
  const start = new Date(from);
  if (to === undefined || to === '') {
    return `since ${clock(start, now)}`;
  }

  const end = new Date(to);
  const first = clock(start, now);
  if (end.toDateString() !== start.toDateString()) {
    return `${first} \u2013 ${clock(end, now)}`;
  }

  // One that begins and ends in one minute says it once.
  const last = CLOCK.format(end);
  return last === CLOCK.format(start) ? first : `${first} \u2013 ${last}`;
}

function length(milliseconds: number): string {
  const minutes = Math.max(1, Math.round(milliseconds / 60_000));
  return minutes < 60 ? `${String(minutes)} min` : `${String(Math.round(minutes / 60))} h`;
}

type Span = { readonly from: string; readonly to?: string | undefined };

const lasts = (gap: Span): boolean => gap.to === undefined || gap.to === '';

/** The time in which any of the gaps lasted, what two of them share counted once. While one lasts its length is not known: since when it does. */
function unseenOf(gaps: readonly Span[], now: Date): string {
  if (gaps.length === 0) {
    return '';
  }

  const running = gaps.filter(lasts).map((gap) => Date.parse(gap.from));
  if (running.length > 0) {
    return `Not seen since ${clock(new Date(Math.min(...running)), now)}`;
  }

  const spans = gaps
    .map((gap) => [Date.parse(gap.from), Date.parse(gap.to ?? '')] as const)
    .sort((a, b) => a[0] - b[0]);
  let total = 0;
  let until = -Infinity;
  for (const [from, to] of spans) {
    total += Math.max(0, to - Math.max(from, until));
    until = Math.max(until, to);
  }

  return `Not seen ${length(total)}`;
}

function gapLine(
  host: HostProblems,
  { plugin, connection, gaps }: ResolvedAnswer['gaps'][number],
  now: Date,
): GapLine {
  const all = gaps ?? [];
  const spans = all.map((gap) => span(gap.from, gap.to, now));
  const last = all[all.length - 1];
  let summary = `Not seen ${spans[spans.length - 1] ?? ''}`;
  // One that lasts is what a person needs: since when nothing was read. Of several that are over, how often and how long.
  if (last !== undefined && (last.to === undefined || last.to === '')) {
    summary = `Not seen since ${clock(new Date(last.from), now)}`;
  } else if (all.length > 1) {
    const total = all.reduce(
      (sum, gap) => sum + (Date.parse(gap.to ?? '') - Date.parse(gap.from)),
      0,
    );
    summary = `Not seen ${String(all.length)} times \u00b7 ${length(total)}`;
  }

  return {
    key: `${plugin}\n${connection}`,
    connection: host.nameOfConnection(plugin, connection) ?? connection,
    summary,
    unseen: unseenOf(all, now),
    spans,
    lasts: last !== undefined && lasts(last),
  };
}

export function createResolved(host: HostProblems): Resolved {
  const listeners = new Set<() => void>();
  let snapshot = NOTHING;
  let answer: ResolvedAnswer | undefined;
  let unfollow: (() => void) | undefined;
  let made = new Map<string, { readonly said: string; readonly row: ResolvedCondition }>();
  let gapsSaid = '';

  function tell(after: ResolvedSnapshot): void {
    if (
      (Object.keys(after) as Array<keyof ResolvedSnapshot>).every(
        (member) => after[member] === snapshot[member],
      )
    ) {
      return;
    }

    snapshot = after;
    for (const listener of [...listeners]) {
      listener();
    }
  }

  /** The lines that are open. */
  const open = new Set<string>();

  /** The rows of the table: the head, and where it is open the resolved ones and one line for each connection that was not read, with its times under it. */
  function listedOf({
    rows,
    total,
    gaps,
    since,
  }: Omit<ResolvedSnapshot, 'listed'>): readonly Condition[] {
    // With nothing resolved the gaps are said alone, under no heading.
    const head =
      total === 0
        ? undefined
        : lineRow(
            HEAD,
            RESOLVED_LABEL,
            `${COUNT.format(total)} \u00b7 since ${since}`,
            open.has(HEAD),
          );
    if (head !== undefined && !open.has(HEAD)) {
      return [head];
    }

    const said = (some: readonly GapLine[]): Condition[] =>
      some.flatMap((gap) => {
        const key = `gap:${gap.key}`;
        // One time is said by its line already.
        const more = gap.spans.length > 1;
        return [
          lineRow(key, gap.connection, gap.summary, more ? open.has(key) : undefined),
          ...(more && open.has(key)
            ? gap.spans.map((span) => lineRow(`${key}:${span}`, span, ''))
            : []),
        ];
      });
    const last =
      total > rows.length
        ? [
            lineRow(
              `${HEAD}:newest`,
              `Newest ${COUNT.format(rows.length)} of ${COUNT.format(total)}`,
              '',
            ),
          ]
        : [];
    const rest = `${HEAD}:more`;
    const more =
      gaps.length > GAPS
        ? [
            lineRow(rest, `and ${COUNT.format(gaps.length - GAPS)} more`, '', open.has(rest)),
            ...(open.has(rest) ? said(gaps.slice(GAPS)) : []),
          ]
        : [];
    const lines = [...said(gaps.slice(0, GAPS)), ...more];
    if (head === undefined) {
      return lines.length === 0 ? NOTHING.listed : lines;
    }

    return [head, ...rows, ...last, ...lines];
  }

  function relist(after: Omit<ResolvedSnapshot, 'listed'>): void {
    const listed = listedOf(after);
    const same =
      listed.length === snapshot.listed.length &&
      listed.every((row, index) => JSON.stringify(row) === JSON.stringify(snapshot.listed[index]));
    tell({ ...after, listed: same ? snapshot.listed : listed });
  }

  function show(): void {
    if (answer === undefined) {
      return;
    }

    const now = new Date();
    const next: typeof made = new Map();
    const rows = (answer.rows ?? []).map(({ row, at, after, times }) => {
      const name = sourceNameOf(host, row);
      const { plugin = '', connection = '' } = row.subject;
      const named = connection === '' ? undefined : host.nameOfConnection(plugin, connection);
      // A time that is not known says only the latest it can have been.
      const when =
        after === undefined || after === ''
          ? span(row.firstSeen, at, now)
          : `by ${clock(new Date(at), now)}`;
      const often = times > 1 ? `${String(times)} times` : undefined;
      const said = JSON.stringify([row, when, often, name, named]);
      let held = made.get(row.id);
      if (held?.said !== said) {
        // What resolved has nothing to fix: its button says Details, also where its check declares a fix.
        held = {
          said,
          row: {
            ...conditionOfRow(row, name, undefined, false, named),
            fixable: undefined,
            resolved: when,
            times: often,
            more: often,
          },
        };
      }

      next.set(row.id, held);
      return held.row;
    });
    made = next;

    // Those that still last come first: they are what a person can do something about.
    const running = (one: ResolvedAnswer['gaps'][number]): number =>
      Number(one.gaps?.some(lasts) ?? false);
    const lines = [...(answer.gaps ?? [])]
      .sort((a, b) => running(b) - running(a))
      .map((one) => gapLine(host, one, now));
    const linesSaid = JSON.stringify(lines);
    const gaps = linesSaid === gapsSaid ? snapshot.gaps : lines;
    gapsSaid = linesSaid;
    const same =
      rows.length === snapshot.rows.length &&
      rows.every((row, index) => row === snapshot.rows[index]);
    relist({
      rows: same ? snapshot.rows : rows,
      total: answer.total,
      gaps,
      since: clock(new Date(answer.since), now),
      unseen: unseenOf(
        (answer.gaps ?? []).flatMap((one) => one.gaps ?? []),
        now,
      ),
      reveal: snapshot.reveal,
      failed: snapshot.failed,
    });
  }

  const read = reading(
    async (current) => {
      if (listeners.size === 0 || host.api === undefined) {
        return;
      }

      // One page: the newest, however many there are.
      const found = await (host.api.resolved ?? fromHost)(JSON.stringify({ limit: PAGE }));
      if (found === null || !current()) {
        return;
      }

      answer = found;
      // Only a read that succeeds says that nothing failed: a new wording of the old answer does not.
      tell({ ...snapshot, failed: false });
      show();
    },
    (error) => {
      console.error('[problems] could not read what resolved', error);
      tell({ ...snapshot, failed: true });
    },
  );

  /** `reading` answers its own failures. */
  const changed = (): undefined => {
    read().catch(() => undefined);
    return undefined;
  };

  let turns: ReturnType<typeof setTimeout> | undefined;
  /** The words are of the day they were made on: made again when it turns, and when the window comes back. No clock ticks. */
  const atMidnight = (): void => {
    const now = new Date();
    turns = setTimeout(
      () => {
        show();
        atMidnight();
      },
      midnight(now, 1) - now.getTime() + 1000,
    );
  };

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      if (unfollow === undefined) {
        const stop = host.follow(changed, show);
        window.addEventListener('focus', show);
        atMidnight();
        unfollow = () => {
          stop();
          window.removeEventListener('focus', show);
          clearTimeout(turns);
        };

        changed();
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          unfollow?.();
          unfollow = undefined;
        }
      };
    },
    toggle: (key) => {
      if (!open.delete(key)) {
        open.add(key);
      }

      relist(snapshot);
    },
    showAll: () => {
      open.add(HEAD);
      relist({ ...snapshot, reveal: true });
    },
    retry: () => {
      changed();
    },
    revealed: () => {
      tell({ ...snapshot, reveal: false });
    },
  };
}

/** One for each window's problems, which Home and the Problems tool share. */
const LISTS = new WeakMap<HostProblems, Resolved>();

export function resolvedOf(host: HostProblems): Resolved {
  let list = LISTS.get(host);
  if (list === undefined) {
    list = createResolved(host);
    LISTS.set(host, list);
  }

  return list;
}
