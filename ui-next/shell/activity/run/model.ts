import type { ActivityTrackPart, StatusRole } from '@omniviewdev/kit';
import type { Operation } from '../../panel/operations/types';
import { UNFOLLOWED_FACE } from '../../panel/operations/words';
import { nameOf } from '../model';
import type { RunDetail, RunGroup, RunItem, RunPhase, RunState } from './types';

export type RunFace = {
  readonly role: StatusRole;
  readonly queued?: boolean | undefined;
  readonly word: string;
};

export const RUN_FACES: Readonly<Record<RunState, RunFace>> = {
  waiting: { role: 'progress', queued: true, word: 'Waiting' },
  running: { role: 'progress', word: 'Running' },
  blocked: { role: 'attention', word: 'Blocked' },
  done: { role: 'healthy', word: 'Done' },
  failed: { role: 'error', word: 'Failed' },
  unknown: { role: 'attention', word: 'Outcome unknown' },
  skipped: { role: 'stopped', word: 'Skipped' },
  stopped: { role: 'stopped', word: 'Stopped' },
  unstarted: { role: 'stopped', word: 'Not started' },
};

/** The part a state is in a track of one. What waits has none. */
export const PART_OF: Readonly<Record<RunState, ActivityTrackPart['role'] | undefined>> = {
  waiting: undefined,
  running: 'near',
  blocked: 'near',
  done: 'good',
  failed: 'bad',
  unknown: 'old',
  skipped: 'old',
  stopped: 'old',
  unstarted: undefined,
};

const ORDER: Readonly<Record<RunState, number>> = {
  failed: 0,
  unknown: 1,
  blocked: 2,
  running: 3,
  waiting: 4,
  done: 5,
  skipped: 6,
  stopped: 7,
  unstarted: 8,
};
const byTrouble = (a: { readonly state: RunState }, b: { readonly state: RunState }): number =>
  ORDER[a.state] - ORDER[b.state];
export const inTrouble = ({ state }: { readonly state: RunState }): boolean =>
  state === 'failed' || state === 'unknown' || state === 'blocked';

const MEMBER: Readonly<Record<Operation['state'], readonly [state: RunState, word?: string]>> = {
  starting: ['waiting'],
  running: ['running'],
  paused: ['blocked', 'Paused'],
  succeeded: ['done'],
  failed: ['failed'],
  denied: ['skipped', 'Denied'],
  cancelled: ['stopped'],
  unknown: ['unknown'],
};

/** A batch says of itself what it is made of: its members, those in trouble first. */
export function runOfBatch(row: Operation, rows: readonly Operation[]): RunDetail | undefined {
  if (row.batch?.kind !== 'parent') {
    return undefined;
  }

  // Where they stand in more than one place, each is named with its own: two of one name are told apart.
  const isMember = ({ batch }: Operation): boolean =>
    batch?.kind === 'child' && batch.parentId === row.id;
  const isApart = new Set(rows.filter(isMember).map(({ scope }) => scope)).size > 1;
  const items = rows
    .flatMap((member): readonly RunItem[] => {
      if (member.batch?.kind !== 'child' || !isMember(member)) {
        return [];
      }

      const [state, word] = MEMBER[member.state];
      return [
        {
          id: member.id,
          title:
            member.object === undefined
              ? nameOf(member)
              : isApart && member.scope !== undefined
                ? `${member.object} (${member.scope})`
                : member.object,
          subject: member.subject,
          state,
          reason: member.batch.skipped
            ? 'Skipped'
            : member.unfollowed
              ? UNFOLLOWED_FACE.word
              : word,
          message: member.message,
          ...(member.raw === undefined ? {} : { raw: member.raw }),
        },
      ];
    })
    .sort(byTrouble);
  return { items, moreItems: Math.max(0, row.batch.total - items.length) };
}

const hasBegun = (state: RunState): boolean => state === 'running' || state === 'blocked';

/**
 * How a run that has ended stands: nothing of it goes on, whatever its producer said last. What had not begun never did. What it left open was stopped with the run; else nobody knows, but for the one phase that was under way when the run failed.
 * What it came as is not changed.
 */
export function endedAs(run: RunDetail, state: Operation['state']): RunDetail {
  const left: RunState = state === 'cancelled' || state === 'denied' ? 'stopped' : 'unknown';
  const { phases, groups, items } = run;
  const isLast =
    state === 'failed' &&
    phases?.some((phase) => phase.state === 'failed') === false &&
    phases.filter((phase) => hasBegun(phase.state)).length === 1;
  const close = <T extends { readonly state: RunState }>(part: T, to: RunState = left): T =>
    hasBegun(part.state)
      ? { ...part, state: to }
      : part.state === 'waiting'
        ? { ...part, state: 'unstarted' }
        : part;
  // What blocked a group or an item is why the run failed.
  const closePart = <T extends RunGroup | RunItem>(part: T): T =>
    state === 'failed' && part.state === 'blocked' ? part : close(part);
  return {
    ...run,
    phases: phases?.map((phase) => close(phase, isLast && hasBegun(phase.state) ? 'failed' : left)),
    groups: groups?.map(closePart),
    items: items?.map(closePart),
  };
}

export type RunView = {
  /** What its producer said failed, is unknown or blocked, whatever it belongs to. */
  readonly trouble: readonly RunItem[];
  /** What it left open when it ended: nobody knows how that went. */
  readonly left: readonly RunItem[];
  readonly groups: readonly RunGroup[];
  readonly itemsOf: ReadonlyMap<string, readonly RunItem[]>;
  /** The title of the phase of a group, where the groups are of more than one. */
  readonly phaseOf: (group: RunGroup) => string | undefined;
  /** What is in no group and in no trouble. */
  readonly rest: readonly RunItem[];
};

/** `told` is the run as its producer left it. */
export function viewOf(
  { phases = [], groups = [], items = [] }: RunDetail,
  told: Pick<RunDetail, 'items'> = { items },
): RunView {
  const reported = new Set((told.items ?? []).filter(inTrouble).map(({ id }) => id));
  const trouble = items.filter(inTrouble).sort(byTrouble);
  const several = new Set(groups.map(({ phase }) => phase)).size > 1;
  const known = new Set(groups.map(({ id }) => id));
  const itemsOf = new Map<string, RunItem[]>();
  const rest: RunItem[] = [];
  for (const item of [...items].sort(byTrouble)) {
    if (item.group !== undefined && known.has(item.group)) {
      const members = itemsOf.get(item.group);
      if (members === undefined) {
        itemsOf.set(item.group, [item]);
      } else {
        members.push(item);
      }
    } else if (!inTrouble(item)) {
      rest.push(item);
    }
  }

  return {
    trouble: trouble.filter(({ id }) => reported.has(id)),
    left: trouble.filter(({ id }) => !reported.has(id)),
    groups: [...groups].sort(byTrouble),
    itemsOf,
    rest,
    phaseOf: ({ phase }) => (several ? phases.find(({ id }) => id === phase)?.title : undefined),
  };
}

/** The phases in their rows. A producer names what follows as `Rollback: Apply`: what stands before the colon is said once, before its row. */
export function rowsOfPhases(
  phases: readonly RunPhase[],
): ReadonlyArray<{ readonly title: string | undefined; readonly phases: readonly RunPhase[] }> {
  const rows: Array<{ title: string | undefined; phases: RunPhase[] }> = [];
  for (const phase of phases) {
    const at = phase.title.indexOf(': ');
    const title = at < 1 ? undefined : phase.title.slice(0, at);
    const last = rows.at(-1);
    const row = last !== undefined && last.title === title ? last : { title, phases: [] };
    if (row !== last) {
      rows.push(row);
    }

    row.phases.push(title === undefined ? phase : { ...phase, title: phase.title.slice(at + 2) });
  }

  return rows;
}

/** The parts of a group's track, which are never more than its total. What the group replaces is none of them. Where the counts are more than the total, what failed is kept. */
export function partsOf(
  { done = 0, failed = 0, total = Infinity }: RunGroup,
  items: readonly RunItem[],
): readonly ActivityTrackPart[] {
  const bad = Math.min(failed, total);
  const good = Math.min(done, total - bad);
  const near = Math.min(
    items.filter((item) => item.state === 'running' && item.old !== true).length,
    total - bad - good,
  );
  return [
    { role: 'good', count: good, label: 'done' },
    { role: 'near', count: near, label: 'running' },
    { role: 'bad', count: bad, label: 'failed' },
  ];
}

const two = (value: number): string => String(value).padStart(2, '0');

/** `2:06`, `1:02:06`. */
export function clock(ms: number): string {
  const all = Math.max(0, Math.floor(ms / 1000));
  const hours = Math.floor(all / 3600);
  const minutes = Math.floor((all % 3600) / 60);
  return hours > 0
    ? `${String(hours)}:${two(minutes)}:${two(all % 60)}`
    : `${String(minutes)}:${two(all % 60)}`;
}

/** How long something runs, for the kit's age clock. */
export const runningFor = (
  from: Date,
  now: number,
): { readonly text: string; readonly changesAt: number } => {
  const start = from.getTime();
  if (!Number.isFinite(start)) {
    return { text: '', changesAt: Infinity };
  }

  const passed = Math.max(0, now - start);
  return { text: clock(passed), changesAt: start + (Math.floor(passed / 1000) + 1) * 1000 };
};
