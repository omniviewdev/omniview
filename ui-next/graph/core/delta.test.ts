import type { GraphChangeKind, GraphResource } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { resource } from '../testing';
import { readsAgain, type Changes, type EdgeChange, type NodeChange } from './delta';

// What a page does with the changes the host tells it: it applies none, and decides whether the graph it holds covers them. A change at or before the instant the read is complete up to is covered and skipped; every other change is a read again.

/** An instant of the history, in microseconds, `units` from the start. */
const at = (units: number): string => String(1_000_000 + units);
const none = { truncated: false, causes: [] } as const;
/** A page that is a delta of a watch: it tells the changes of keys of its window, and here there are none. */
const delta = (
  nodes: readonly NodeChange[] = [],
  edges: readonly EdgeChange[] = [],
  settled?: string,
): Changes => ({
  nodes,
  edges,
  truncation: none,
  keys: [],
  ...(settled === undefined ? {} : { settled }),
});
const node = (
  when: string,
  held: GraphResource,
  kind: GraphChangeKind = 'modified',
): NodeChange => ({ kind, at: when, resource: held });
const edge = (
  when: string,
  source: GraphResource,
  target: GraphResource,
  kind: GraphChangeKind = 'added',
): EdgeChange => ({ kind, at: when, source, target, type: 'owns', label: '' });

const W = resource('widgets', 'w');
const A = resource('sprockets', 'a');
const AFTER = 1_000_000n;

/** A random number generator that a seed makes the same: the sequence of every run of a seed is one. */
function generator(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let value = Math.imul(state ^ (state >>> 15), 1 | state);
    value = (value + Math.imul(value ^ (value >>> 7), 61 | value)) ^ value;
    return ((value ^ (value >>> 14)) >>> 0) / 4294967296;
  };
}

describe('whatever the changes are, the page applies none: they are covered by the read or it reads again', () => {
  it.each(Array.from({ length: 100 }, (_, seed) => seed + 1))(
    'for the changes of seed %i',
    (seed) => {
      const random = generator(seed);
      const below = (limit: number): number => Math.floor(random() * limit);
      const kinds = ['added', 'removed', 'modified'] as const;
      const known = [W, A, resource('sprockets', 'b')];
      for (let round = 0; round < 20; round += 1) {
        const nodes = Array.from({ length: below(4) }, () =>
          node(at(below(60)), known[below(3)] ?? W, kinds[below(3)] ?? 'modified'),
        );
        const edges = Array.from({ length: below(3) }, () =>
          edge(
            at(below(60)),
            known[below(3)] ?? W,
            known[below(3)] ?? A,
            kinds[below(3)] ?? 'added',
          ),
        );
        const after = 1_000_030n;
        const page: Changes = { nodes, edges, truncation: none, keys: [] };
        const later = [...nodes, ...edges].some((change) => BigInt(change.at) > after);

        expect(
          readsAgain([page], after),
          'a change after the instant the read is complete up to is a read again, and one before it is covered',
        ).toBe(later);
      }
    },
  );
});

describe('whether the graph that was read covers the changes the host tells', () => {
  it('reads again for every kind of change after the instant the read is complete up to, whatever the change is of: nothing is applied, because what a neighbourhood holds is the hub’s to say', () => {
    for (const kind of ['added', 'removed', 'modified'] as const) {
      expect(readsAgain([delta([node(at(10), A, kind)])], AFTER), `a resource, ${kind}`).toBe(true);
      expect(
        readsAgain([delta([], [edge(at(10), W, A, kind)])], AFTER),
        `a relationship, ${kind}`,
      ).toBe(true);
    }
  });

  it('reads again for a change of keys, with a resource that changed or without one, and for a page that cannot tell them and reaches past the read, though it holds no change', () => {
    const typed = (settled?: string): Changes => ({
      nodes: [],
      edges: [],
      truncation: none,
      ...(settled === undefined ? {} : { settled }),
    });

    expect(readsAgain([{ ...delta(), keys: [{ kind: 'added' }] }], AFTER)).toBe(true);
    expect(
      readsAgain([typed(at(20))], AFTER),
      'its window reaches past the read: a key may have moved in it',
    ).toBe(true);
    expect(readsAgain([typed()], AFTER), 'it does not say how far it reaches').toBe(true);
    expect(readsAgain([typed(at(0))], AFTER), 'its window ends where the read does').toBe(false);
  });

  it('reads again for what the host says cannot be trusted: a reset, a cut page, a page that has more, a window before the history or without a connection', () => {
    const cover = { partial: false, beforeHistoryStart: false, skipped: [] };

    expect(readsAgain([{ ...delta(), reset: {} }], AFTER)).toBe(true);
    expect(
      readsAgain([{ ...delta(), truncation: { truncated: true, causes: ['scan'] } }], AFTER),
    ).toBe(true);
    expect(readsAgain([{ ...delta(), next: 'more' }], AFTER)).toBe(true);
    expect(readsAgain([{ ...delta(), more: true }], AFTER)).toBe(true);
    expect(
      readsAgain([{ ...delta(), coverage: { ...cover, beforeHistoryStart: true } }], AFTER),
    ).toBe(true);
    expect(readsAgain([{ ...delta(), coverage: { ...cover, skipped: [{}] } }], AFTER)).toBe(true);
    expect(
      readsAgain([{ ...delta(), coverage: cover }], AFTER),
      'a page that tells nothing and says nothing that cannot be trusted holds nothing more',
    ).toBe(false);
  });

  it('skips what is at or before the instant the read is complete up to, and the instant that the pages before say they are complete up to, and reads again for what is after', () => {
    expect(
      readsAgain([delta([node(at(0), A, 'added')], [edge(at(0), W, A)])], AFTER),
      'it is in the read',
    ).toBe(false);
    expect(
      readsAgain([delta([], [], at(30)), delta([node(at(20), A, 'added')])], AFTER),
      'it is in what the page before it is complete up to',
    ).toBe(false);
    expect(
      readsAgain(
        [delta([node(at(20), A, 'added')], [], at(30)), delta([node(at(40), A, 'added')])],
        AFTER,
      ),
      'and the second is after both',
    ).toBe(true);
    expect(readsAgain([delta([node(at(40), A)])], 1_000_030n)).toBe(true);
    expect(readsAgain([delta([node(at(20), A)])], 1_000_030n)).toBe(false);
    expect(
      readsAgain([delta([node(at(20), A)])], undefined),
      'without the instant every change is after it',
    ).toBe(true);
  });
});
