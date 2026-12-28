import { expect, it } from 'vitest';
import { byNeed, type Needs } from './order';

it('has open questions first, then what is unread by whose it is, then what was read by its time alone', () => {
  const one = (name: string, more: Partial<Needs>) =>
    ({ name, asks: false, unread: false, rank: 3, time: 0, ...more }) as const;
  const all = [
    one('read, mine', { rank: 1, time: 1 }),
    one('read message', { time: 9 }),
    one('unread message', { unread: true, time: 8 }),
    one('agent', { unread: true, rank: 2, time: 2 }),
    one('mine, older', { unread: true, rank: 1, time: 1 }),
    one('mine', { unread: true, rank: 1, time: 3 }),
    one('question', { asks: true, unread: true, rank: 0, time: 0 }),
  ];
  expect(all.sort(byNeed).map(({ name }) => name)).toEqual([
    'question',
    'mine',
    'mine, older',
    'agent',
    'unread message',
    'read message',
    'read, mine',
  ]);
});
