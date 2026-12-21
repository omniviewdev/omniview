import type { GraphChangeKind, GraphNeighbourhood, GraphNode, GraphResource } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { edge, incarnate, neighbourhood, node, resource } from '../testing';
import { applyChanges, type Changes, type EdgeChange, type NodeChange } from './delta';

// What a page does with the changes the host tells it: it applies a change to the graph it holds only when the result is shown to be what a read gives, and that is one thing: a modification of a resource it holds that moved no key. Everything else that is after the instant the read is
// complete up to is a read again, because only the hub says what a neighbourhood holds.

/** An instant of the history, in microseconds, `units` from the start. */
const at = (units: number): string => String(1_000_000 + units);
const none = { truncated: false, causes: [] } as const;
/** A page that is a delta of a watch: it tells the changes of keys of its window, and here there are none. */
const delta = (nodes: readonly NodeChange[] = [], edges: readonly EdgeChange[] = [], settled?: string): Changes => ({ nodes, edges, truncation: none, keys: [], ...(settled === undefined ? {} : { settled }) });
const modified = (when: string, held: GraphResource, kind: GraphChangeKind = 'modified'): NodeChange => ({ kind, at: when, resource: held });
const joined = (when: string, source: GraphResource, target: GraphResource, kind: GraphChangeKind = 'added'): EdgeChange => ({ kind, at: when, source, target, type: 'owns', label: '' });

const W = resource('widgets', 'w');
const A = resource('sprockets', 'a');
const B = resource('sprockets', 'b');
const OPTIONS = { after: 1_000_000n, steps: 2 } as const;

/** w owns a and b. */
const read = (): GraphNeighbourhood => neighbourhood([node('widgets', 'w', 0), node('sprockets', 'a', 1), node('sprockets', 'b', 1)], [edge(0, 1), edge(0, 2)]);

describe('applying the changes the host tells', () => {
  it('applies a modification of a resource it holds, when the page tells that no key moved, and the graph is the one it held', () => {
    const before = read();

    expect(applyChanges(before, [delta([modified(at(10), A), modified(at(11), W)])], OPTIONS), 'the same object: nothing drawn of it is made again').toEqual({ kind: 'applied', read: before });
    expect(applyChanges(before, [delta([modified(at(10), A)]), delta([modified(at(20), B)])], OPTIONS).kind).toBe('applied');
  });

  it('reads again for a modification that may have moved a key: a page that omits the changes of keys, and one that tells some', () => {
    const omitted: Changes = { nodes: [modified(at(10), A)], edges: [], truncation: none };

    expect(applyChanges(read(), [omitted], OPTIONS).kind, 'a page of changes that was read tells no keys').toBe('again');
    expect(applyChanges(read(), [{ ...delta([modified(at(10), A)]), keys: [{ kind: 'added' }] }], OPTIONS).kind).toBe('again');
    expect(applyChanges(read(), [{ ...delta(), keys: [{ kind: 'added' }] }], OPTIONS).kind, 'a key that was gained with no resource or relationship changed may join a resource to what the read does not hold').toBe('again');
    expect(applyChanges(read(), [{ ...delta([modified(at(10), A)]), keys: [{ kind: 'added' }] }, delta([modified(at(20), B)])], OPTIONS).kind).toBe('again');
  });

  it('reads again for a page that cannot tell the changes of keys and reaches past what the read holds, though it holds no change, and keeps the graph for one that does not', () => {
    const typed = (settled?: string): Changes => ({ nodes: [], edges: [], truncation: none, ...(settled === undefined ? {} : { settled }) });

    expect(applyChanges(read(), [typed(at(20))], OPTIONS).kind, 'its window reaches past the read: a key may have moved in it').toBe('again');
    expect(applyChanges(read(), [typed()], OPTIONS).kind, 'it does not say how far it reaches').toBe('again');
    expect(applyChanges(read(), [typed(at(0))], OPTIONS).kind, 'its window ends where the read does').toBe('applied');
  });

  it('reads again for a modification of a resource at the last step of the walk, which may have gained a relationship beyond it that the page does not tell, and keeps the graph for one inside', () => {
    const edge1 = neighbourhood([node('widgets', 'w', 0), node('sprockets', 'a', 1), node('sprockets', 'far', 2)], [edge(0, 1), edge(1, 2)]);
    const far = resource('sprockets', 'far');

    expect(applyChanges(edge1, [delta([modified(at(10), far)])], OPTIONS).kind, 'it stands at the last step').toBe('again');
    expect(applyChanges(edge1, [delta([modified(at(10), A)])], OPTIONS).kind, 'inside it').toBe('applied');
    expect(applyChanges(edge1, [delta([modified(at(10), far)])], { ...OPTIONS, steps: 3 }).kind, 'and inside a longer walk').toBe('applied');
  });

  it('reads again for a modification when the read lacked populations, unless the page says the same of them', () => {
    const lacking = neighbourhood([node('widgets', 'w', 0), node('sprockets', 'a', 1)], [edge(0, 1)], { partial: true, unobserved: [{ type: 'pods', scope: '' }], unobservedTotal: 1 });
    const page = (coverage?: Changes['coverage']): Changes => ({ ...delta([modified(at(10), A)]), ...(coverage === undefined ? {} : { coverage }) });
    const same = { partial: true, beforeHistoryStart: false, skipped: [], unobserved: [{ type: 'pods', scope: '' }] };

    expect(applyChanges(lacking, [page()], OPTIONS).kind, 'a page that says nothing of coverage').toBe('again');
    expect(applyChanges(lacking, [page({ ...same, unobserved: [] })], OPTIONS).kind, 'one that says other populations').toBe('again');
    expect(applyChanges(lacking, [page({ ...same, partial: false })], OPTIONS).kind, 'one that says all were observed').toBe('again');
    expect(applyChanges(lacking, [page(same)], OPTIONS).kind, 'the same').toBe('applied');
  });

  it('reads again for a modification of a resource that is not the object that is held: another incarnation, one that gains an incarnation, a name, one it does not hold, and a stub', () => {
    const old = incarnate(node('sprockets', 'a', 1), 'old');
    const stubbed: GraphNode = { ...node('sprockets', 'stub', 1), stub: { plugin: 'x', type: 'y' } };
    const held = neighbourhood([node('widgets', 'w', 0), old, { ...node('sprockets', 'u', 1), unresolved: true }, stubbed], [edge(0, 1), edge(0, 2), edge(0, 3)]);
    const withIncarnation = (held_: GraphResource, name: string): GraphResource => ({ ...held_, reference: { ...held_.reference, incarnation: name } });

    expect(applyChanges(held, [delta([modified(at(10), old.resource)])], OPTIONS).kind, 'the object that is held').toBe('applied');
    expect(applyChanges(held, [delta([modified(at(10), withIncarnation(old.resource, 'new'))])], OPTIONS).kind, 'another object').toBe('again');
    expect(applyChanges(read(), [delta([modified(at(10), withIncarnation(A, 'gained'))])], OPTIONS).kind, 'a name that held none and now names an object').toBe('again');
    expect(applyChanges(held, [delta([modified(at(10), resource('sprockets', 'u'))])], OPTIONS).kind, 'the history holds a state of what was only a name').toBe('again');
    expect(applyChanges(read(), [delta([modified(at(10), resource('sprockets', 'out'))])], OPTIONS).kind, 'a resource that the graph does not hold').toBe('again');
    expect(applyChanges(held, [delta([modified(at(10), resource('sprockets', 'stub'))])], OPTIONS).kind, 'a stub has no state to modify').toBe('again');
  });

  it('reads again for every resource and every relationship that came or went, whatever the graph holds', () => {
    const outside = resource('sprockets', 'out');

    for (const kind of ['added', 'removed'] as const) {
      expect(applyChanges(read(), [delta([modified(at(10), A, kind)])], OPTIONS).kind, `a resource that the graph holds, ${kind}`).toBe('again');
      expect(applyChanges(read(), [delta([modified(at(10), outside, kind)])], OPTIONS).kind, `a resource that it does not, ${kind}`).toBe('again');
      expect(applyChanges(read(), [delta([], [joined(at(10), W, A, kind)])], OPTIONS).kind, `a relationship of what it holds, ${kind}`).toBe('again');
      expect(applyChanges(read(), [delta([], [joined(at(10), outside, resource('sprockets', 'elsewhere'), kind)])], OPTIONS).kind, `one of what it does not, ${kind}`).toBe('again');
    }

    expect(applyChanges(read(), [delta([], [joined(at(10), W, A, 'modified')])], OPTIONS).kind, 'a relationship that is modified').toBe('again');
  });

  it('reads again for what the host says cannot be trusted: a reset, a cut page, a page that has more, a window before the history or without a connection, and one that is missing what the read held', () => {
    const cover = { partial: false, beforeHistoryStart: false, skipped: [] };

    expect(applyChanges(read(), [{ ...delta(), reset: {} }], OPTIONS).kind).toBe('again');
    expect(applyChanges(read(), [{ ...delta(), truncation: { truncated: true, causes: ['scan'] } }], OPTIONS).kind).toBe('again');
    expect(applyChanges(read(), [{ ...delta(), next: 'more' }], OPTIONS).kind).toBe('again');
    expect(applyChanges(read(), [{ ...delta(), more: true }], OPTIONS).kind).toBe('again');
    expect(applyChanges(read(), [{ ...delta(), coverage: { ...cover, beforeHistoryStart: true } }], OPTIONS).kind).toBe('again');
    expect(applyChanges(read(), [{ ...delta(), coverage: { ...cover, skipped: [{}] } }], OPTIONS).kind).toBe('again');
    expect(applyChanges(read(), [{ ...delta(), coverage: { ...cover, partial: true } }], OPTIONS).kind, 'a window that is missing a population that the read was not').toBe('again');
    expect(applyChanges(read(), [{ ...delta(), coverage: cover }], OPTIONS).kind).toBe('applied');
  });

  it('skips what is at or before the instant the read is complete up to, and the instant that the pages before say they are complete up to, and reads again for what is after', () => {
    const outside = resource('sprockets', 'out');

    expect(applyChanges(read(), [delta([modified(at(0), outside, 'added')], [joined(at(0), W, outside)])], OPTIONS).kind, 'it is in the read').toBe('applied');
    expect(applyChanges(read(), [delta([], [], at(30)), delta([modified(at(20), outside, 'added')])], OPTIONS).kind, 'it is in what the page before it is complete up to').toBe('applied');
    expect(applyChanges(read(), [delta([modified(at(20), outside, 'added')], [], at(30)), delta([modified(at(40), outside, 'added')])], OPTIONS).kind, 'and the first is after the read').toBe('again');
    expect(applyChanges(read(), [delta([modified(at(40), outside, 'added')])], { ...OPTIONS, after: 1_000_030n }).kind).toBe('again');
    expect(applyChanges(read(), [delta([modified(at(20), outside, 'added')])], { ...OPTIONS, after: 1_000_030n }).kind).toBe('applied');
    expect(applyChanges(read(), [delta([modified(at(20), outside, 'added')])], { ...OPTIONS, after: undefined }).kind, 'without the instant every change is after it').toBe('again');
  });
});

// ---- Whatever the changes are, the graph is the same or it is read again ----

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

describe('whatever the changes are, the page keeps the graph it holds or reads it again', () => {
  const SEEDS = Array.from({ length: 200 }, (_, seed) => seed + 1);
  const KINDS = ['added', 'removed', 'modified'] as const;
  const totals = { applied: 0, again: 0 };

  it.each(SEEDS)('for the changes of seed %i', (seed) => {
    const random = generator(seed);
    const below = (limit: number): number => Math.floor(random() * limit);
    const held = neighbourhood(
      [node('widgets', 'w', 0), incarnate(node('sprockets', 'a', 1), 'one'), node('sprockets', 'b', 1), { ...node('sprockets', 'u', 2), unresolved: true }],
      [edge(0, 1), edge(0, 2), edge(1, 3)],
    );
    const known = [W, incarnate(node('sprockets', 'a', 1), 'one').resource, B, resource('sprockets', 'u'), resource('sprockets', 'out'), { ...A, reference: { ...A.reference, incarnation: 'two' } }];
    const pick = (): GraphResource => known[below(known.length)] ?? W;

    for (let round = 0; round < 20; round += 1) {
      const nodes: NodeChange[] = Array.from({ length: below(4) }, () => ({ kind: KINDS[below(3)] ?? 'modified', at: at(below(60)), resource: pick() }));
      const edges: EdgeChange[] = Array.from({ length: below(3) }, () => joined(at(below(60)), pick(), pick(), KINDS[below(3)] ?? 'added'));
      const keys = below(3) === 0 ? undefined : below(4) === 0 ? [{}] : [];
      const page: Changes = { nodes, edges, truncation: none, ...(keys === undefined ? {} : { keys }) };
      const floor = 1_000_030n;
      const done = applyChanges(held, [page], { after: floor, steps: 2 });
      const unseenNodes = nodes.filter((change) => BigInt(change.at) > floor);
      const unseenEdges = edges.filter((change) => BigInt(change.at) > floor);
      const harmless = unseenEdges.length === 0 && unseenNodes.every((change) => {
        const now = held.nodes.find((entry) => entry.resource.addressKey === change.resource.addressKey);
        return change.kind === 'modified' && now?.unresolved === false && Math.abs(now.depth) < 2 && (now.resource.reference.incarnation ?? '') === (change.resource.reference.incarnation ?? '');
      });
      const evidence = keys?.length === 0;
      if (done.kind === 'applied') {
        totals.applied += 1;
        expect(done.read, 'the graph that it held').toBe(held);
        expect(harmless && evidence, `${JSON.stringify([nodes, edges, keys])} is applied only when it changes no more than facts of what is held`).toBe(true);
      } else {
        totals.again += 1;
        expect(harmless && evidence, 'and what changes no more than that, with the evidence, is applied').toBe(false);
      }
    }
  });

  it('applies some of what it is told and reads again for some, so that the seeds check both', () => {
    expect(totals.applied).toBeGreaterThan(100);
    expect(totals.again).toBeGreaterThan(100);
  });
});
