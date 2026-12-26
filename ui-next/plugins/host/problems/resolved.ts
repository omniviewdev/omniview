import type { ResolvedAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { GapLine, Resolved, ResolvedCondition, ResolvedSnapshot } from '../../../shell/panel/problems/types';
import { conditionOfRow, sourceNameOf } from './condition';
import { reading } from './reading';
import type { HostProblems } from './store';

// What resolved, as the host's list keeps it, and when its connections were not read: one page, read again when the host says something changed, while somebody shows it. Every text is made when it is read, and no
// clock draws it again. Home and the Problems tool show the same one.

const PAGE = 500;

const NOTHING: ResolvedSnapshot = { rows: [], total: 0, gaps: [], since: '', unseen: '', open: false };

const CLOCK = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
const DAY = new Intl.DateTimeFormat(undefined, { weekday: 'short' });

/** A time of today is its clock; another day says which. */
function clock(at: Date, now: Date): string {
  return at.toDateString() === now.toDateString() ? CLOCK.format(at) : `${DAY.format(at)} ${CLOCK.format(at)}`;
}

function span(from: string, to: string | undefined, now: Date): string {
  const start = new Date(from);
  if (to === undefined || to === '') {
    return `since ${clock(start, now)}`;
  }

  const end = new Date(to);
  return `${clock(start, now)} \u2013 ${end.toDateString() === start.toDateString() ? CLOCK.format(end) : clock(end, now)}`;
}

function length(milliseconds: number): string {
  const minutes = Math.max(1, Math.round(milliseconds / 60_000));
  return minutes < 60 ? `${String(minutes)} min` : `${String(Math.round(minutes / 60))} h`;
}

/** The time of all the gaps together, one that lasts until now. */
function unseenOf(gaps: ResolvedAnswer['gaps'], now: Date): string {
  const all = (gaps ?? []).flatMap((one) => one.gaps ?? []);
  if (all.length === 0) {
    return '';
  }

  return `Not seen ${length(all.reduce((sum, gap) => sum + (gap.to === undefined || gap.to === '' ? now.getTime() : Date.parse(gap.to)) - Date.parse(gap.from), 0))}`;
}

function gapLine(host: HostProblems, { plugin, connection, gaps }: ResolvedAnswer['gaps'][number], now: Date): GapLine {
  const all = gaps ?? [];
  const spans = all.map((gap) => span(gap.from, gap.to, now));
  const last = all[all.length - 1];
  let summary = `Not seen ${spans[spans.length - 1] ?? ''}`;
  // One that lasts is what a person needs; of several that are over, how often and how long.
  if (all.length > 1 && last !== undefined && last.to !== undefined && last.to !== '') {
    const total = all.reduce((sum, gap) => sum + (Date.parse(gap.to ?? '') - Date.parse(gap.from)), 0);
    summary = `Not seen ${String(all.length)} times \u00b7 ${length(total)}`;
  }

  return { key: `${plugin}\n${connection}`, connection: host.nameOfConnection(plugin, connection) ?? connection, summary, spans };
}

export function createResolved(host: HostProblems): Resolved {
  const listeners = new Set<() => void>();
  let snapshot = NOTHING;
  let answer: ResolvedAnswer | undefined;
  let unfollow: (() => void) | undefined;
  let made = new Map<string, { readonly said: string; readonly row: ResolvedCondition }>();
  let gapsSaid = '';

  function tell(after: ResolvedSnapshot): void {
    if ((Object.keys(after) as Array<keyof ResolvedSnapshot>).every((member) => after[member] === snapshot[member])) {
      return;
    }

    snapshot = after;
    for (const listener of [...listeners]) {
      listener();
    }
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
      const when = after === undefined || after === '' ? span(row.firstSeen, at, now) : `by ${clock(new Date(at), now)}`;
      const resolved = times > 1 ? `${when} \u00b7 ${String(times)} times` : when;
      const said = JSON.stringify([row, resolved, name, named]);
      let held = made.get(row.id);
      if (held?.said !== said) {
        held = { said, row: { ...conditionOfRow(row, name, undefined, false, named), resolved } };
      }

      next.set(row.id, held);
      return held.row;
    });
    made = next;

    const lines = (answer.gaps ?? []).map((one) => gapLine(host, one, now));
    const linesSaid = JSON.stringify(lines);
    const gaps = linesSaid === gapsSaid ? snapshot.gaps : lines;
    gapsSaid = linesSaid;
    const same = rows.length === snapshot.rows.length && rows.every((row, index) => row === snapshot.rows[index]);
    tell({ rows: same ? snapshot.rows : rows, total: answer.total, gaps, since: clock(new Date(answer.since), now), unseen: unseenOf(answer.gaps, now), open: snapshot.open });
  }

  const read = reading(
    async (current) => {
      if (listeners.size === 0 || host.api === undefined) {
        return;
      }

      const found = await host.api.resolved(JSON.stringify({ limit: PAGE }));
      if (found === null || !current()) {
        return;
      }

      answer = found;
      show();
    },
    (error) => {
      console.error('[problems] could not read what resolved', error);
    },
  );

  /** `reading` answers its own failures. */
  const changed = (): undefined => {
    read().catch(() => undefined);
    return undefined;
  };

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      if (unfollow === undefined) {
        unfollow = host.follow(changed, show);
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
    setOpen: (open) => {
      tell({ ...snapshot, open });
    },
  };
}
