import type { ActivityTrackPart, StatusRole } from '@omniviewdev/kit';
import type { Operation } from '../../panel/operations/types';
import { nameOf } from '../model';
import type { RunDetail, RunGroup, RunItem, RunState } from './types';

export type RunFace = { readonly role: StatusRole; readonly queued?: boolean | undefined; readonly word: string };

export const RUN_FACES: Readonly<Record<RunState, RunFace>> = {
  waiting: { role: 'progress', queued: true, word: 'Waiting' },
  running: { role: 'progress', word: 'Running' },
  blocked: { role: 'attention', word: 'Blocked' },
  done: { role: 'healthy', word: 'Done' },
  failed: { role: 'error', word: 'Failed' },
  unknown: { role: 'attention', word: 'Outcome unknown' },
  skipped: { role: 'stopped', word: 'Skipped' },
  stopped: { role: 'stopped', word: 'Stopped' },
};

/** The part a state is in a track of one. What waits has none. */
export const PART_OF: Readonly<Record<RunState, ActivityTrackPart['role'] | undefined>> = { waiting: undefined, running: 'near', blocked: 'near', done: 'good', failed: 'bad', unknown: 'old', skipped: 'old', stopped: 'old' };

const ORDER: Readonly<Record<RunState, number>> = { failed: 0, unknown: 1, blocked: 2, running: 3, waiting: 4, done: 5, skipped: 6, stopped: 7 };
const byTrouble = (a: { readonly state: RunState }, b: { readonly state: RunState }): number => ORDER[a.state] - ORDER[b.state];
export const inTrouble = ({ state }: { readonly state: RunState }): boolean => state === 'failed' || state === 'unknown' || state === 'blocked';

const MEMBER: Readonly<Record<Operation['state'], readonly [state: RunState, word?: string]>> = {
  starting: ['waiting'], running: ['running'], paused: ['blocked', 'Paused'], succeeded: ['done'], failed: ['failed'], denied: ['skipped', 'Denied'], cancelled: ['skipped', 'Canceled'], unknown: ['unknown'],
};

/** A batch says of itself what it is made of: its members, those in trouble first. */
export function runOfBatch(row: Operation, rows: readonly Operation[]): RunDetail | undefined {
  if (row.batch?.kind !== 'parent') {
    return undefined;
  }

  const items = rows.flatMap((member): readonly RunItem[] => {
    if (member.batch?.kind !== 'child' || member.batch.parentId !== row.id) {
      return [];
    }

    const [state, word] = MEMBER[member.state];
    return [{ id: member.id, title: member.object ?? nameOf(member), subject: member.subject, state, reason: member.batch.skipped ? 'Skipped' : word, message: member.message, ...(member.raw === undefined ? {} : { raw: member.raw }) }];
  }).sort(byTrouble);
  return { items, moreItems: Math.max(0, row.batch.total - items.length) };
}

const hasBegun = (state: RunState): boolean => state === 'running' || state === 'blocked';
const isOpen = (state: RunState): boolean => hasBegun(state) || state === 'waiting';

/**
 * How a run that has ended stands: nothing of it goes on, whatever its producer said last. What it left open was stopped with the run; else nobody knows, but for the one phase that was under way when the run failed.
 * What it came as is not changed.
 */
export function endedAs(run: RunDetail, state: Operation['state']): RunDetail {
  const left: RunState = state === 'cancelled' || state === 'denied' ? 'stopped' : 'unknown';
  const { phases, groups, items } = run;
  const isLast = state === 'failed' && phases?.some((phase) => phase.state === 'failed') === false && phases.filter((phase) => hasBegun(phase.state)).length === 1;
  const close = <T extends { readonly state: RunState }>(part: T, to: RunState = left): T => (isOpen(part.state) ? { ...part, state: to } : part);
  // What blocked a group or an item is why the run failed.
  const closePart = <T extends RunGroup | RunItem>(part: T): T => (state === 'failed' && part.state === 'blocked' ? part : close(part));
  return { ...run, phases: phases?.map((phase) => close(phase, isLast && hasBegun(phase.state) ? 'failed' : left)), groups: groups?.map(closePart), items: items?.map(closePart) };
}

export type RunView = {
  /** What failed or is blocked, whatever it belongs to. */
  readonly trouble: readonly RunItem[];
  readonly groups: readonly RunGroup[];
  readonly itemsOf: ReadonlyMap<string, readonly RunItem[]>;
  /** The title of the phase of a group, where the groups are of more than one. */
  readonly phaseOf: (group: RunGroup) => string | undefined;
  /** What is in no group and in no trouble. */
  readonly rest: readonly RunItem[];
};

export function viewOf({ phases = [], groups = [], items = [] }: RunDetail): RunView {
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

  return { trouble: items.filter(inTrouble).sort(byTrouble), groups: [...groups].sort(byTrouble), itemsOf, rest, phaseOf: ({ phase }) => (several ? phases.find(({ id }) => id === phase)?.title : undefined) };
}

/** The counts of a group as the parts of its track. */
export function partsOf({ done = 0, failed = 0, old = 0 }: RunGroup): readonly ActivityTrackPart[] {
  return [{ role: 'good', count: done, label: 'done' }, { role: 'bad', count: failed, label: 'failed' }, { role: 'old', count: old, label: 'old' }];
}

const two = (value: number): string => String(value).padStart(2, '0');

/** `2:06`, `1:02:06`. */
export function clock(ms: number): string {
  const all = Math.max(0, Math.floor(ms / 1000));
  const hours = Math.floor(all / 3600);
  const minutes = Math.floor((all % 3600) / 60);
  return hours > 0 ? `${String(hours)}:${two(minutes)}:${two(all % 60)}` : `${String(minutes)}:${two(all % 60)}`;
}

/** How long something runs, for the kit's age clock. */
export const runningFor = (from: Date, now: number): { readonly text: string; readonly changesAt: number } => {
  const start = from.getTime();
  if (!Number.isFinite(start)) {
    return { text: '', changesAt: Infinity };
  }

  const passed = Math.max(0, now - start);
  return { text: clock(passed), changesAt: start + (Math.floor(passed / 1000) + 1) * 1000 };
};
