import { act, renderHook } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { standIn, useListStanding } from './listStanding';
import type { SourceViewClient } from './store';

function view(snapshot: object) {
  const listeners = new Set<() => void>();
  return {
    listeners,
    say(next: object) {
      snapshot = next;
      for (const listener of listeners) listener();
    },
    client: {
      getSnapshot: () => snapshot,
      subscribe: vi.fn((listener: () => void) => {
        listeners.add(listener);
        return () => listeners.delete(listener);
      }),
    } as unknown as SourceViewClient,
  };
}

it('says what the lists of a type were refused and when they were confirmed, and listens only while it is read', () => {
  const first = view({ state: {} });
  const leave = standIn('p', 'c', 'pods', first.client);
  expect(first.listeners.size).toBe(0);
  const { result, unmount } = renderHook(() => useListStanding('p', 'c', 'pods'));
  expect(result.current).toEqual({ refused: [] });

  act(() => {
    first.say({
      state: { asOf: '2026-12-30T12:00:00Z' },
      status: { refused: { dimension: 'zone', values: ['north'] } },
    });
  });
  expect(result.current).toEqual({
    refused: [{ dimension: 'zone', values: ['north'], more: 0 }],
    confirmedAt: Date.parse('2026-12-30T12:00:00Z'),
  });

  const later = view({ state: { asOf: '2026-12-30T12:05:00Z' } });
  let leaveLater = () => {};
  act(() => {
    leaveLater = standIn('p', 'c', 'pods', later.client);
    standIn('p', 'other', 'pods', view({ state: { asOf: '2026-12-30T13:00:00Z' } }).client);
  });
  expect(result.current.confirmedAt).toBe(Date.parse('2026-12-30T12:05:00Z'));
  act(() => {
    leave();
    leaveLater();
  });
  expect(result.current).toEqual({ refused: [] });
  expect(first.listeners.size + later.listeners.size).toBe(0);
  unmount();
});

const some = (...values: string[]) => [{ dimension: 'zone', match: 'oneOf', values }];
const all = [{ dimension: 'zone', match: 'any' }];
const at = (minute: number, ...refused: string[]) =>
  view({
    state: { asOf: new Date(Date.UTC(2026, 11, 30, 12, minute)).toISOString() },
    status: refused.length === 0 ? {} : { refused: { dimension: 'zone', values: refused } },
  }).client;
const minute = (value: number) => Date.UTC(2026, 11, 30, 12, value);

// A list stays open behind the page for a while after the person chose another scope.
it.each([
  ['another choice', some('north'), { refused: [], confirmedAt: minute(2) }],
  [
    'the choice, in another order',
    some('south', 'north'),
    { refused: [{ dimension: 'zone', values: ['north'], more: 0 }], confirmedAt: minute(1) },
  ],
  ['a part of a list', some('south'), { refused: [], confirmedAt: minute(3) }],
  ['everything', all, { refused: [], confirmedAt: minute(3) }],
])('hears only of the list that shows %s', (_, chosen, told) => {
  const leave = [
    standIn('p', 'c', 'pods', at(1, 'north'), some('north', 'south')),
    standIn('p', 'c', 'pods', at(2), some('north')),
    standIn('p', 'c', 'pods', at(3), all),
  ];
  const { result, unmount } = renderHook(() => useListStanding('p', 'c', 'pods', chosen));
  expect(result.current).toEqual(told);
  unmount();
  for (const one of leave) one();
});

it('takes no list with a constraint that was not chosen for the list of the page', () => {
  const named = [...some('north'), { dimension: 'name', match: 'oneOf', values: ['one'] }];
  const leave = [
    standIn('p', 'c', 'pods', at(1), some('north')),
    standIn('p', 'c', 'pods', at(9), named),
  ];
  const { result, unmount } = renderHook(() => useListStanding('p', 'c', 'pods', some('north')));
  expect(result.current).toEqual({ refused: [], confirmedAt: minute(1) });
  unmount();
  for (const one of leave) one();
});

it('says that a part was refused also where the host names none of what the page shows', () => {
  const { client } = view({
    state: {},
    status: { refused: { dimension: 'zone', values: ['a', 'b'], more: 3 } },
  });
  const leave = standIn('p', 'c', 'pods', client, some('a', 'b', 'c', 'd', 'e', 'f'));
  const { result, unmount } = renderHook(() => useListStanding('p', 'c', 'pods', some('e', 'f')));
  expect(result.current).toEqual({ refused: [{ dimension: 'zone', values: [], more: 3 }] });
  unmount();
  leave();
});

it('says of a list that is read once that a read serves those who ask soon after', () => {
  const { client } = view({ state: { asOf: '2026-12-30T12:00:00Z' } });
  const leave = standIn('p', 'c', 'pods', Object.assign(client, { mode: 'snapshot' }), all);
  const { result, unmount } = renderHook(() => useListStanding('p', 'c', 'pods', all));
  expect(result.current.readOnce).toBe(true);
  unmount();
  leave();
});
