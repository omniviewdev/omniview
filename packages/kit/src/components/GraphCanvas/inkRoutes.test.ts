import { describe, expect, it } from 'vitest';
import type { GraphPoint } from './engine';
import { layoutGraph, type GraphLayout } from './layout';
import { inkOf } from './lineTone';
import { buildModel } from './model';
import type { CanvasEdge, CanvasNode, GraphFlowDirection } from './types';

// Two lines that say different things by their ink share no stretch and no head, or the one drawn last would speak for both.

const node = (id: string): CanvasNode => ({
  id,
  kind: 'host',
  label: id,
  state: 'present',
  step: 1,
});
const MEANINGS = {
  orange: 'Weighted',
  teal: 'Latency',
  red: 'Failover',
  blue: 'Nearest',
  green: 'Multivalue',
  purple: 'By address',
  pink: 'By place',
} as const;
type Ink = keyof typeof MEANINGS | undefined;
const edge = (from: string, to: string, tone?: Ink): CanvasEdge => ({
  id: `${from}:${to}`,
  from,
  to,
  role: 'flow',
  state: 'present',
  ...(tone === undefined ? {} : { tone, meaning: MEANINGS[tone] }),
});

type Edges = readonly CanvasEdge[];
function draw(edges: Edges, direction: GraphFlowDirection, previous?: GraphLayout): GraphLayout {
  const ids = [...new Set(edges.flatMap(({ from, to }) => [from, to]))].sort();
  const model = buildModel(ids.map(node), [...edges], undefined, false);
  return layoutGraph(model, 'flow', 2, previous, { direction, groups: [] });
}

type Stretch = { readonly ink: string | undefined; readonly a: GraphPoint; readonly b: GraphPoint };
const INKLESS = 'plain';

/** What is painted: every straight stretch, and the tip of every head, each with the ink that it has. */
function painted(layout: GraphLayout, edges: Edges) {
  const stretches: Stretch[] = [];
  const heads = new Map<string, Set<string>>();
  for (const { id, route } of layout.edges) {
    const own = inkOf(edges.find((line) => line.id === id)!) ?? INKLESS;
    const { points, split } = route.path;
    const add = (ink: string, line: readonly GraphPoint[]) => {
      for (let i = 1; i < line.length; i += 1) {
        stretches.push({ ink, a: line.at(i - 1)!, b: line.at(i)! });
      }
    };
    add(own, split?.own ?? points);
    add(INKLESS, split?.shared ?? []);
    const [tip] = route.arrow;
    const at = `${String(tip.x)},${String(tip.y)}`;
    heads.set(at, (heads.get(at) ?? new Set()).add(split?.head === true ? INKLESS : own));
  }

  return { stretches, heads };
}

/** The places where two lines of different inks lie on each other. */
function clashes(layout: GraphLayout, edges: Edges): string[] {
  const { stretches, heads } = painted(layout, edges);
  const found = [...heads].filter(([, inks]) => inks.size > 1).map(([at]) => `head at ${at}`);
  stretches.forEach((one, index) => {
    for (const other of stretches.slice(index + 1)) {
      if (one.ink === other.ink) {
        continue;
      }

      for (const [axis, along] of [
        ['x', 'y'],
        ['y', 'x'],
      ] as const) {
        const level = [one.a, one.b, other.a, other.b].every(
          (point) => Math.abs(point[axis] - one.a[axis]) < 0.5,
        );
        const start = Math.max(
          Math.min(one.a[along], one.b[along]),
          Math.min(other.a[along], other.b[along]),
        );
        const end = Math.min(
          Math.max(one.a[along], one.b[along]),
          Math.max(other.a[along], other.b[along]),
        );
        // A round corner takes the first units of a leg.
        if (level && end - start > 8) {
          found.push(`${one.ink ?? ''} on ${other.ink ?? ''} at ${axis} ${String(one.a[axis])}`);
        }
      }
    }
  });
  return found;
}

const tips = (layout: GraphLayout) =>
  new Set(
    layout.edges.map(({ route }) => route.arrow.map(({ x, y }) => `${String(x)},${String(y)}`)[0]),
  );
const splits = (layout: GraphLayout) =>
  layout.edges.filter(({ route }) => route.path.split !== undefined).map(({ id }) => id);

/** Several lines into one card, from one column. */
const into = (...inks: readonly Ink[]) =>
  inks.map((ink, index) => edge(`record-${String(index)}`, 'balancer', ink));

describe.each(['right', 'down'] as const)(
  'lines of different inks at one card (%s)',
  (direction) => {
    it.each([
      ['two tones', into('orange', 'red'), 2],
      ['a tone and none', into('orange', undefined), 2],
      ['a tone among plain lines', into(undefined, 'orange', undefined, undefined), 2],
      ['five records of three policies', into('orange', 'orange', 'red', 'red', 'teal'), 3],
      ['three policies, one in between', into('orange', 'teal', 'orange', 'red', 'teal'), 3],
    ])('each have a head and a way of their own: %s', (_, edges, heads) => {
      const layout = draw(edges, direction);
      expect(clashes(layout, edges)).toEqual([]);
      expect(tips(layout).size).toBe(heads);
      expect(splits(layout)).toEqual([]);
    });

    it('each have their own where they come from different columns', () => {
      const edges = [
        edge('zone', 'far', 'orange'),
        edge('zone', 'near'),
        edge('near', 'middle'),
        edge('middle', 'balancer', 'red'),
        edge('middle-2', 'balancer', 'teal'),
        edge('far', 'balancer', 'orange'),
        edge('near', 'balancer', 'teal'),
      ];
      const layout = draw(edges, direction);
      expect(clashes(layout, edges)).toEqual([]);
      expect(splits(layout)).toEqual([]);
    });

    it('each have their own at the card that they leave', () => {
      const inks: readonly Ink[] = ['orange', 'orange', undefined, 'red', 'red'];
      const edges = inks.map((ink, index) => edge('record', `end-${String(index)}`, ink));
      const layout = draw(edges, direction);
      const starts = layout.edges.map(({ route }) => {
        const { x, y } = route.path.points.at(0)!;
        return `${String(x)},${String(y)}`;
      });
      expect(clashes(layout, edges)).toEqual([]);
      expect(new Set(starts).size).toBe(3);
    });

    it('run together in the plain ink where the card has no room for all, and in their own before that', () => {
      const inks = Object.keys(MEANINGS) as Array<keyof typeof MEANINGS>;
      // The top of a card has more room than its side.
      const many = [...inks, ...inks, undefined].map((ink, index) => ({
        ...edge(`record-${String(index).padStart(2, '0')}`, 'balancer', ink),
        ...(ink === undefined ? {} : { meaning: `Meaning ${String(index)}` }),
      }));
      const edges =
        direction === 'right'
          ? many.slice(8)
          : [
              ...many,
              ...many
                .slice(0, 14)
                .map((line) => ({
                  ...line,
                  id: `b${line.id}`,
                  from: `b${line.from}`,
                  meaning: `B ${line.meaning ?? ''}`,
                })),
            ];
      const layout = draw(edges, direction);
      expect(clashes(layout, edges)).toEqual([]);
      expect(tips(layout).size).toBe(1);
      const toned = edges.filter(({ tone }) => tone !== undefined).map(({ id }) => id);
      expect(splits(layout).sort()).toEqual(toned.sort());
      for (const { route } of layout.edges) {
        const { points, split } = route.path;
        if (split !== undefined) {
          expect(split.head).toBe(true);
          expect(split.own.at(0)).toEqual(points.at(0));
          expect(split.shared.at(-1)).toEqual(points.at(-1));
          expect(split.own.length).toBeGreaterThan(1);
        }
      }
    });

    it('share as before while all say the same, or nothing', () => {
      const routes = (edges: Edges) =>
        draw(edges, direction).edges.map(({ id, route }) => ({ id, route }));
      const plain = into(undefined, undefined, undefined, undefined);
      expect(routes(into('orange', 'orange', 'orange', 'orange'))).toEqual(routes(plain));
      expect(tips(draw(plain, direction)).size).toBe(1);
    });

    it('part when one of them changes its tone, and no card moves', () => {
      const plain = into('orange', 'orange', 'orange', 'orange');
      const before = draw(plain, direction);
      const edges = into('orange', 'orange', 'red', undefined);
      const after = draw(edges, direction, before);
      expect(after.nodes.map(({ id, box }) => ({ id, box }))).toEqual(
        before.nodes.map(({ id, box }) => ({ id, box })),
      );
      expect(tips(after).size).toBe(3);
      expect(clashes(after, edges)).toEqual([]);
      expect(tips(draw(plain, direction, after)).size).toBe(1);
    });
  },
);
