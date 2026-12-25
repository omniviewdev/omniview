import type { StatusRole } from '@omniviewdev/kit';
import type { Operation } from '../../panel/operations/types';
import type { Subject } from '../../panel/subject';
import { nameOf } from '../model';

export type RunState = 'waiting' | 'running' | 'blocked' | 'done' | 'failed' | 'skipped';

/** One thing a run is about to finish. */
export type RunItem = { readonly id: string; readonly title: string; /** Where its name goes. */ readonly subject?: Subject | undefined; readonly state: RunState; readonly reason?: string | undefined; readonly message?: string | undefined; /** The text `message` came in, where it says it in other words. */ readonly raw?: string | undefined };
export type RunDetail = { readonly items: readonly RunItem[]; readonly moreItems: number };

export type RunFace = { readonly role: StatusRole; readonly queued?: boolean | undefined; readonly word: string };

export const RUN_FACES: Readonly<Record<RunState, RunFace>> = {
  waiting: { role: 'progress', queued: true, word: 'Waiting' },
  running: { role: 'progress', word: 'Running' },
  blocked: { role: 'attention', word: 'Blocked' },
  done: { role: 'healthy', word: 'Done' },
  failed: { role: 'error', word: 'Failed' },
  skipped: { role: 'stopped', word: 'Skipped' },
};

const ORDER: Readonly<Record<RunState, number>> = { failed: 0, blocked: 1, running: 2, waiting: 3, done: 4, skipped: 5 };
export const byTrouble = (a: { readonly state: RunState }, b: { readonly state: RunState }): number => ORDER[a.state] - ORDER[b.state];

const MEMBER: Readonly<Record<Operation['state'], readonly [state: RunState, word?: string]>> = {
  starting: ['waiting'], running: ['running'], paused: ['blocked', 'Paused'], succeeded: ['done'], failed: ['failed'], denied: ['skipped', 'Denied'], cancelled: ['skipped', 'Canceled'], unknown: ['blocked', 'Outcome unknown'],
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
