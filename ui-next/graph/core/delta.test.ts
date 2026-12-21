import type { GraphEdge, GraphNeighbourhood, GraphNode, GraphResource, GraphSense } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { edge, incarnate, neighbourhood, node, resource } from '../testing';
import { applyChanges, type Changes, type EdgeChange, type NodeChange } from './delta';

// What a page does with the changes the host tells it: it applies them to the graph it holds only when that leaves everything else of the graph where it was, and says that the graph is to be read again when it does not. The property that holds the whole of it: whatever the changes were,
// a graph that was applied to is the graph that a read would give, and one that cannot be is read.

/** An instant of the history, in microseconds, `units` from the start. */
const at = (units: number): string => String(1_000_000 + units);
const none = { truncated: false, causes: [] } as const;
const page = (nodes: readonly NodeChange[] = [], edges: readonly EdgeChange[] = [], settled?: string): Changes => ({ nodes, edges, truncation: none, ...(settled === undefined ? {} : { settled }) });
const came = (when: string, held: GraphResource): NodeChange => ({ kind: 'added', at: when, resource: held });
const went = (when: string, held: GraphResource): NodeChange => ({ kind: 'removed', at: when, resource: held });
const joined = (when: string, source: GraphResource, target: GraphResource, kind: 'added' | 'removed' = 'added', sense?: GraphSense): EdgeChange => ({ kind, at: when, source, target, type: 'owns', label: '', ...(sense === undefined ? {} : { sense }) });
const names = (read: GraphNeighbourhood): string[] => read.nodes.map((held) => held.resource.reference.address.id).sort();
const depths = (read: GraphNeighbourhood): string[] => read.nodes.map((held) => `${held.resource.reference.address.id}@${String(held.depth)}`).sort();
const links = (read: GraphNeighbourhood): string[] => read.edges.map((held) => `${read.nodes[held.source]?.resource.reference.address.id ?? '?'}>${read.nodes[held.target]?.resource.reference.address.id ?? '?'}`).sort();

const W = resource('widgets', 'w');
const A = resource('sprockets', 'a');
const B = resource('sprockets', 'b');
const C = resource('sprockets', 'c');
const OPTIONS = { after: 1_000_000n, steps: 2, most: 100 } as const;

/** w owns a and b, and a owns c: the walk down from w reaches a and b at 1 and c at 2. */
const read = (): GraphNeighbourhood => neighbourhood([node('widgets', 'w', 0), node('sprockets', 'a', 1), node('sprockets', 'b', 1), node('sprockets', 'c', 2)], [edge(0, 1), edge(0, 2), edge(1, 3)]);

describe('applying the changes the host tells', () => {
  it('reads again when a resource comes again as another incarnation in the instant that the one it replaces goes, in either order, and is held as the object that is there when it names none', () => {
    const before = neighbourhood([node('widgets', 'w', 0), incarnate(node('sprockets', 'a', 1), 'old')], [edge(0, 1)]);
    const old = incarnate(node('sprockets', 'a', 1), 'old').resource;
    const fresh = incarnate(node('sprockets', 'a', 1), 'new').resource;

    expect(applyChanges(before, [page([came(at(10), fresh), went(at(10), old)])], OPTIONS).kind).toBe('again');
    expect(applyChanges(before, [page([went(at(10), old), came(at(10), fresh)])], OPTIONS).kind).toBe('again');
    expect(applyChanges(before, [page([went(at(10), fresh)])], OPTIONS).kind, 'one that goes is the one that is held, or it is the graph that is read').toBe('again');
    expect(applyChanges(before, [page([came(at(10), old)])], OPTIONS).kind, 'a resource that comes as the incarnation the read holds is the one it holds').toBe('applied');
  });

  it('reads again when a resource goes and comes again, in the instant it went or after it: the relationships it had are not told', () => {
    expect(applyChanges(read(), [page([went(at(10), A), came(at(10), A)])], OPTIONS).kind, 'a resource the graph holds').toBe('again');
    expect(applyChanges(read(), [page([went(at(10), resource('sprockets', 'out'))]), page([came(at(20), resource('sprockets', 'out'))], [joined(at(20), B, resource('sprockets', 'out'))])], OPTIONS).kind, 'and one it does not').toBe('again');
  });

  it('reads again when a relationship joins what the graph holds to a resource that it does not and the walk goes on to it, and not when the walk stops at the end it holds', () => {
    const outside = resource('sprockets', 'out');

    expect(applyChanges(read(), [page([], [joined(at(10), B, outside)])], OPTIONS).kind, 'b stands at 1 and the walk goes on to 2: the resource is one only a read can say').toBe('again');
    expect(applyChanges(read(), [page([], [joined(at(10), C, outside)])], OPTIONS), 'c stands at the last step: nothing beyond it is in the graph').toMatchObject({ kind: 'applied' });
    expect(applyChanges(read(), [page([], [joined(at(10), outside, B)])], OPTIONS), 'a relationship that reads to b is crossed up from it, and the sweep up has not reached b').toMatchObject({ kind: 'applied' });
    expect(applyChanges(read(), [page([], [joined(at(10), outside, resource('sprockets', 'elsewhere'))])], OPTIONS), 'two resources that the graph does not hold are not its business').toMatchObject({ kind: 'applied' });
    expect(applyChanges(read(), [page([], [joined(at(10), C, outside, 'added', 'symmetric')])], OPTIONS), 'a relationship with no sense is crossed from c up and down: nothing of it, as c stands at the last step down and up has not reached it').toMatchObject({ kind: 'applied' });
    expect(applyChanges(read(), [page([], [joined(at(10), outside, A, 'added', 'symmetric')])], OPTIONS).kind, 'and from a, which stands inside the walk').toBe('again');
  });

  it('reads again when what stays would stand elsewhere: a relationship that goes and deepens a resource, and one that comes and makes one nearer', () => {
    const shortcut = neighbourhood([node('widgets', 'w', 0), node('sprockets', 'a', 1), node('sprockets', 'b', 1)], [edge(0, 1), edge(0, 2), edge(1, 2)]);
    expect(applyChanges(shortcut, [page([], [joined(at(10), A, B, 'removed')])], OPTIONS).kind, 'b stands at 1 by w, and a relationship between a and b is no path to it').toBe('applied');
    expect(applyChanges(shortcut, [page([], [joined(at(10), W, B, 'removed')])], OPTIONS).kind, 'b stands at 2 by a now').toBe('again');
    expect(applyChanges(read(), [page([], [joined(at(10), W, C)])], OPTIONS).kind, 'c stands at 1 now').toBe('again');
  });

  it('is the walk of the host: two sweeps that never change direction, the nearer of the two for a resource that both reach, down when they are as near, and a relationship only when one sweep reached both of its ends', () => {
    // w is owned by x (x stands at -1) and owns x (x stands at 1): as near both ways, so down. z owns x, which is reached up from x only if the sweep up is not the one that stood x at 1.
    const cycle = neighbourhood([node('widgets', 'w', 0), node('sprockets', 'x', 1), node('sprockets', 'z', -2)], [edge(0, 1), edge(1, 0), edge(2, 1)]);
    const X = resource('sprockets', 'x');
    const leaf = resource('sprockets', 'leaf');
    const added = applyChanges(cycle, [page([came(at(10), leaf)], [joined(at(10), W, leaf)])], { ...OPTIONS, steps: 3 });
    expect(added.kind === 'applied' && depths(added.read), 'what the sweep up from x reaches stays, though x stands down').toEqual(['leaf@1', 'w@0', 'x@1', 'z@-2']);

    // a is reached down only and b up only: a relationship from b to a is read by neither sweep.
    const apart = neighbourhood([node('widgets', 'w', 0), node('sprockets', 'a', 1), node('sprockets', 'b', -1)], [edge(0, 1), edge(2, 0)]);
    const across = applyChanges(apart, [page([], [joined(at(10), B, A)])], OPTIONS);
    expect(across.kind === 'applied' && links(across.read), 'it is not an edge of the graph').toEqual(['b>w', 'w>a']);
    expect(applyChanges(apart, [page([], [joined(at(10), A, X)])], OPTIONS).kind, 'and a resource it does not hold is one that the sweep down from a goes on to').toBe('again');
  });

  it('applies after the instant the pages before it are complete up to and no sooner: a change that is told again is not what is there when it comes after what replaced it', () => {
    const removed = page([went(at(30), C)], [joined(at(30), A, C, 'removed')], at(30));
    const late = page([came(at(20), C)], [joined(at(20), A, C)], at(30));

    const together = applyChanges(read(), [removed, late], OPTIONS);
    expect(together.kind === 'applied' && names(together.read), 'a page that follows one that is complete up to 30 holds nothing at or before it').toEqual(['a', 'b', 'w']);
    expect(applyChanges(read(), [page([], [joined(at(30), A, C, 'removed')]), page([], [joined(at(20), A, C, 'removed')])], OPTIONS).kind, 'a page that says no instant is complete up to none: every change in it is applied').toBe('applied');
    const next = applyChanges(read(), [page([came(at(40), resource('sprockets', 'd'))], [joined(at(40), B, resource('sprockets', 'd'))])], { ...OPTIONS, after: 1_000_030n });
    expect(next.kind === 'applied' && names(next.read), 'and what is after it is').toEqual(['a', 'b', 'c', 'd', 'w']);
  });
});

// ---- Whatever the changes are, an applied graph is the graph that a read gives ----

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

type Standing = { readonly source: string; readonly target: string; readonly sense: 'forward' | 'symmetric' };
type World = { readonly resources: Map<string, GraphResource>; edges: Standing[] };

const keyOf = (held: GraphResource): string => held.addressKey;
const sameEdge = (a: Pick<Standing, 'source' | 'target'>, b: Pick<Standing, 'source' | 'target'>): boolean => a.source === b.source && a.target === b.target;

/** How far each resource is from the centre along the relationships as they read (`forward`) or against them, at most `steps`: a sweep, which never changes direction. A relationship with no sense is crossed from either end. */
function distances(world: World, centre: string, steps: number, forward: boolean): Map<string, number> {
  const found = new Map<string, number>([[centre, 0]]);
  let level = [centre];
  for (let step = 1; step <= steps; step += 1) {
    const next: string[] = [];
    for (const here of level) {
      for (const standing of world.edges) {
        const crossings = [forward ? ([standing.source, standing.target] as const) : ([standing.target, standing.source] as const)];
        if (standing.sense === 'symmetric') {
          crossings.push([crossings[0]?.[1] ?? '', crossings[0]?.[0] ?? '']);
        }

        for (const [from, to] of crossings) {
          if (from === here && !found.has(to)) {
            found.set(to, step);
            next.push(to);
          }
        }
      }
    }

    level = next;
  }

  return found;
}

/**
 * The neighbourhood that the host gives of the world: the resources that the sweep down and the sweep up reach, at the nearer of the two distances when both do and down when they are equal, and the relationships that one of the sweeps reached both ends of.
 */
function freshRead(world: World, centre: string, steps: number): GraphNeighbourhood {
  const down = distances(world, centre, steps, true);
  const up = distances(world, centre, steps, false);
  const depths_ = new Map<string, number>();
  for (const key of new Set([...down.keys(), ...up.keys()])) {
    const below = down.get(key);
    const above = up.get(key);
    depths_.set(key, below !== undefined && (above === undefined || below <= above) ? below : -(above ?? 0));
  }

  const keys = [centre, ...[...depths_.keys()].filter((key) => key !== centre).sort()];
  const nodes: GraphNode[] = keys.map((key) => ({ resource: world.resources.get(key) ?? W, depth: depths_.get(key) ?? 0, state: 'live', unresolved: false }));
  const edges: GraphEdge[] = world.edges.flatMap((standing): GraphEdge[] => {
    const source = keys.indexOf(standing.source);
    const target = keys.indexOf(standing.target);
    const reached = (sweep: Map<string, number>): boolean => sweep.has(standing.source) && sweep.has(standing.target);
    return source < 0 || target < 0 || !(reached(down) || reached(up)) ? [] : [{ source, target, type: 'owns', label: '', from: '1', to: '', sense: standing.sense }];
  });
  return { ...neighbourhood(nodes, edges) };
}

/** What a graph is, as words that two graphs that say the same say alike: each resource with its depth, and each relationship. */
const wordOf = (held: GraphNeighbourhood): { readonly nodes: readonly string[]; readonly edges: readonly string[] } => ({ nodes: depths(held), edges: links(held) });

describe('a graph that changes are applied to is the graph that a read gives', () => {
  const rounds = 40;
  const SEEDS = Array.from({ length: 120 }, (_, seed) => seed + 1);
  const totals = { applied: 0, again: 0 };

  it.each(SEEDS)('for the changes of seed %i, however they come', (seed) => {
    const random = generator(seed);
    const below = (limit: number): number => Math.floor(random() * limit);
    const steps = 1 + below(3);
    const world: World = { resources: new Map(), edges: [] };
    const born = (id: string): GraphResource => {
      const made = resource('sprockets', id);
      world.resources.set(keyOf(made), made);
      return made;
    };

    const centre = keyOf(born('r0'));
    let counter = 1;
    for (let index = 0; index < 8; index += 1) {
      born(`r${String(counter)}`);
      counter += 1;
    }

    const keys = (): string[] => [...world.resources.keys()];
    const link = (from: string, to: string, sense: Standing['sense'] = random() < 0.15 ? 'symmetric' : 'forward'): Standing | undefined => {
      if (from === to || world.edges.some((standing) => sameEdge(standing, { source: from, target: to }))) {
        return undefined;
      }

      const standing = { source: from, target: to, sense };
      world.edges.push(standing);
      return standing;
    };

    for (let index = 0; index < 10; index += 1) {
      link(keys()[below(keys().length)] ?? centre, keys()[below(keys().length)] ?? centre);
    }

    let held = freshRead(world, centre, steps);
    let watermark = 1_000_000n;
    let clock = 1_000_000;
    let applied = 0;
    let again = 0;
    for (let round = 0; round < rounds; round += 1) {
      clock += 10;
      const when = String(clock);
      const nodes: NodeChange[] = [];
      const edges: EdgeChange[] = [];
      const resourceOf = (key: string): GraphResource => world.resources.get(key) ?? W;
      const told = (standing: Standing, kind: 'added' | 'removed'): EdgeChange => joined(when, resourceOf(standing.source), resourceOf(standing.target), kind, standing.sense);
      for (let count = 1 + below(2); count > 0; count -= 1) {
        const choice = below(7);
        const others = keys().filter((key) => key !== centre);
        const pick = (): string => keys()[below(keys().length)] ?? centre;
        if (choice === 0) {
          const arrived = born(`r${String(counter)}`);
          counter += 1;
          nodes.push(came(when, arrived));
          for (let more = below(3); more > 0; more -= 1) {
            const other = pick();
            const [from, to] = random() < 0.5 ? [other, keyOf(arrived)] : [keyOf(arrived), other];
            const standing = link(from, to);
            if (standing !== undefined) {
              edges.push(told(standing, 'added'));
            }
          }
        } else if (choice === 1 && others.length > 0) {
          const gone = others[below(others.length)] ?? centre;
          const standing = world.edges.filter((entry) => entry.source === gone || entry.target === gone);
          nodes.push(went(when, resourceOf(gone)));
          if (random() < 0.7) {
            edges.push(...standing.map((entry) => told(entry, 'removed')));
          }

          world.edges = world.edges.filter((entry) => entry.source !== gone && entry.target !== gone);
          world.resources.delete(gone);
        } else if (choice === 2) {
          const standing = link(pick(), pick());
          if (standing !== undefined) {
            edges.push(told(standing, 'added'));
          }
        } else if (choice === 3 && world.edges.length > 0) {
          const [standing] = world.edges.splice(below(world.edges.length), 1);
          if (standing !== undefined) {
            edges.push(told(standing, 'removed'));
          }
        } else if (choice === 4 && others.length > 0) {
          const again_ = resourceOf(others[below(others.length)] ?? centre);
          const next = { ...again_, reference: { ...again_.reference, incarnation: `i${String(round)}` } };
          nodes.push(went(when, again_), came(when, next));
          world.resources.set(keyOf(next), next);
        } else if (choice === 5 && others.length > 0) {
          nodes.push({ kind: 'modified', at: when, resource: resourceOf(others[below(others.length)] ?? centre) });
        }
      }

      const done = applyChanges(held, [page(nodes, edges, when)], { after: watermark, steps, most: 500 });
      const expected = freshRead(world, centre, steps);
      if (done.kind === 'again') {
        again += 1;
        held = expected;
      } else {
        applied += 1;
        expect(wordOf(done.read), `round ${String(round)}: ${JSON.stringify([...nodes.map((change) => `${change.kind} ${change.resource.reference.address.id} ${change.resource.reference.incarnation ?? ''}`), ...edges.map((change) => `${change.kind} ${change.source.reference.address.id}>${change.target.reference.address.id}`)])} steps ${String(steps)}`).toEqual(wordOf(expected));
        held = done.read;
      }

      watermark = BigInt(clock);
    }

    expect(applied + again).toBe(rounds);
    totals.applied += applied;
    totals.again += again;
  });

  it('applies a good share of what it is told, so that what the seeds check is the applying and not the reading again', () => {
    expect(totals.applied + totals.again).toBe(SEEDS.length * rounds);
    expect(totals.applied).toBeGreaterThan((SEEDS.length * rounds) / 5);
  });
});
