import { describe, expect, it } from 'vitest';
import type { GraphScene, GraphSceneEdge, GraphSceneNode, GraphScenePath } from './engine';
import { flowDockBoxes, flowPillBox } from './geometry';
import { graphZoom, previewViewport, visibleScene } from './levels';
import { toWorld, zoomAt } from './viewport';

const size = { width: 100, height: 60 };
const identity = { x: 0, y: 0, k: 1 };

describe('flow detail', () => {
  it('uses the exact nominal breaks on the first draw', () => {
    expect(graphZoom(0.2999)).toBe('overview');
    expect(graphZoom(0.3)).toBe('compact');
    expect(graphZoom(0.5999)).toBe('compact');
    expect(graphZoom(0.6)).toBe('full');
  });

  it('keeps the previous detail through small reversals at both breaks', () => {
    let level = graphZoom(1);
    const trace = [0.55, 0.5499, 0.61, 0.25, 0.2499, 0.31, 0.35, 0.6499, 0.65].map((scale) => {
      level = graphZoom(scale, level);
      return level;
    });
    expect(trace).toEqual([
      'full',
      'compact',
      'compact',
      'compact',
      'overview',
      'overview',
      'compact',
      'compact',
      'full',
    ]);
  });

  it('crosses either or both hysteresis bands in one jump', () => {
    expect(graphZoom(0.25, 'full')).toBe('compact');
    expect(graphZoom(0.2499, 'full')).toBe('overview');
    expect(graphZoom(0.6499, 'overview')).toBe('compact');
    expect(graphZoom(0.65, 'overview')).toBe('full');
  });
});

describe('gesture preview', () => {
  const settled = { x: 30, y: -20, k: 2 };

  it('moves freely inside the mounted area, stopping each pan axis at one screen', () => {
    const live = { x: 130, y: -80, k: 2 };
    expect(previewViewport(settled, live, size)).toBe(live);
    expect(previewViewport(settled, { x: 800, y: -35, k: 2 }, size)).toEqual({
      x: 130,
      y: -35,
      k: 2,
    });
    expect(previewViewport(settled, { x: -800, y: 750, k: 2 }, size)).toEqual({
      x: -70,
      y: 40,
      k: 2,
    });
  });

  it('keeps the wheel anchor fixed and stops when the first mounted side reaches the viewport', () => {
    const corner = { x: 0, y: size.height };
    const nearby = zoomAt(settled, 0.75, corner);
    expect(previewViewport(settled, nearby, size)).toBe(nearby);
    const live = zoomAt(settled, 0.125, corner);
    const preview = previewViewport(settled, live, size);
    expect(preview.k).toBeCloseTo(1);
    expect(toWorld(preview, corner)).toEqual(toWorld(settled, corner));
    expect(live.k).toBe(0.25);

    const centre = { x: size.width / 2, y: size.height / 2 };
    const wide = previewViewport(settled, zoomAt(settled, 0.125, centre), size);
    expect(wide.k).toBeCloseTo(settled.k / 3);
    const origin = toWorld(wide, { x: 0, y: 0 });
    expect(origin.x).toBeCloseTo(-65);
    expect(origin.y).toBeCloseTo(-20);
  });
});

function card(id: string, x: number, y: number): GraphSceneNode {
  return {
    id,
    x,
    y,
    form: 'card',
    box: { x0: x - 92, y0: y - 22, x1: x + 92, y1: y + 22 },
    radius: 15,
    centre: false,
    label: id,
    sublabel: undefined,
    labelSide: 'below',
    labelled: true,
    hue: 'gray',
    state: 'present',
    mark: undefined,
    dimmed: false,
    hiddenConnections: 0,
    icon: { glyph: 'box', src: undefined, mode: undefined, tone: undefined },
  };
}

function line(id: string, to: string, path: GraphScenePath): GraphSceneEdge {
  return {
    id,
    from: 'a',
    to,
    path,
    spine: path.kind === 'elbow',
    arrow: undefined,
    label: undefined,
    labelAt: path.points.at(0)!,
    labelled: false,
    state: 'present',
    mark: undefined,
    dimmed: false,
    weak: false,
  };
}

function scene(
  nodes: readonly GraphSceneNode[],
  edges: readonly GraphSceneEdge[] = [],
): GraphScene {
  const bounds = { x0: -600, y0: -300, x1: 600, y1: 300 };
  return { nodes, edges, bounds, content: bounds, rings: [], slots: [], centreId: undefined };
}

describe('mounted flow scene', () => {
  it('measures one screen in each direction from the settled camera and clips boxes, not centres', () => {
    // In graph units the mounted rectangle is [-65, 85] × [-20, 70].
    const left = card('a', -157, 0);
    const right = card('b', 177, 0);
    const top = card('c', 0, -42);
    const bottom = card('d', 0, 92);
    const input = scene([
      left,
      card('e', -157.1, 0),
      right,
      card('f', 177.1, 0),
      top,
      card('g', 0, -42.1),
      bottom,
      card('h', 0, 92.1),
    ]);
    const slice = visibleScene(input, { x: 30, y: -20, k: 2 }, size);
    expect(slice.nodes).toEqual([left, right, top, bottom]);
    expect(slice.nodes.at(1)).toBe(right);
    expect(slice.edges).toBe(input.edges);
    expect(slice.bounds).toBe(input.bounds);
  });

  it('keeps a connection of a partially mounted card even when its port is outside', () => {
    const edge = line('leaves', 'b', {
      kind: 'straight',
      points: [
        { x: -267, y: 0 },
        { x: -400, y: 0 },
      ],
    });
    const input = scene([card('a', -175, 0), card('b', -492, 0)], [edge]);
    const slice = visibleScene(input, identity, size);
    expect(slice.nodes.map((node) => node.id)).toEqual(['a']);
    expect(slice.edges).toBe(input.edges);
  });

  it('retains crossing paths without either card, not just intersecting control boxes or chords', () => {
    // No vertex or control point lies in the mounted rectangle [-100, 200] × [-60, 120].
    const a = { x: -300, y: -200 };
    const b = { x: 400, y: -200 };
    const c = { x: 400, y: 260 };
    const diagonal = line('diagonal', 'c', { kind: 'straight', points: [a, c] });
    const around = line('around', 'c', { kind: 'elbow', points: [a, b, c] });
    const elbow = line('rail', 'b', {
      kind: 'elbow',
      points: [a, { x: -300, y: 20 }, { x: 400, y: 20 }, b],
    });
    const above = line('above', 'b', {
      kind: 'curve',
      points: [a, { x: -300, y: -40 }, { x: 400, y: -40 }, b],
    });
    const curve = line('bow', 'b', {
      kind: 'curve',
      points: [a, { x: -300, y: 100 }, { x: 400, y: 100 }, b],
    });
    const miss = line('miss', 'd', { kind: 'straight', points: [a, { x: 400, y: -50 }] });
    const nodes = [
      card('a', -392, -200),
      card('b', 492, -200),
      card('c', 492, 260),
      card('d', 492, -50),
    ];
    const input = scene(nodes, [diagonal, around, elbow, above, curve, miss]);
    const slice = visibleScene(input, identity, size);
    expect(slice.nodes).toEqual([]);
    expect(slice.edges).toEqual([diagonal, elbow, curve]);
    expect(slice.edges.at(2)).toBe(curve);
  });

  it('leaves the graph mounted until measured, but still applies overview detail', () => {
    const unmeasured = { width: 0, height: 0 };
    const points = [
      { x: 292, y: 200 },
      { x: 408, y: 200 },
    ];
    const spine = line('spine', 'b', { kind: 'elbow', points });
    const input = scene(
      [card('a', 200, 200), card('b', 500, 200)],
      [spine, line('other', 'b', { kind: 'straight', points })],
    );
    expect(visibleScene(input, identity, unmeasured)).toBe(input);
    const overview = visibleScene(input, identity, unmeasured, 'overview');
    expect(overview.nodes).toBe(input.nodes);
    expect(overview.edges).toEqual([spine]);
  });

  it('shares a fully mounted scene and thins only the lines at overview', () => {
    const points = [
      { x: 22, y: 0 },
      { x: 38, y: 0 },
    ];
    const spine = line('spine', 'b', { kind: 'elbow', points });
    const other = line('other', 'b', { kind: 'straight', points });
    const input = scene([card('a', -70, 0), card('b', 130, 0)], [spine, other]);
    expect(visibleScene(input, identity, size)).toBe(input);
    expect(visibleScene(input, identity, size, 'compact')).toBe(input);
    const overview = visibleScene(input, identity, size, 'overview');
    expect(overview.nodes).toBe(input.nodes);
    expect(overview.edges).toEqual([spine]);
    expect(input.edges).toEqual([spine, other]);
  });

  it('keeps a card whose docked row or count pill is mounted while its body is not', () => {
    // The body ends at y = -61, above the mounted rectangle [-60, 120]. Its controls reach 8 and 14 units past it.
    const docked = card('docked', 0, -83);
    const counted = { ...card('counted', 0, -83), hiddenConnections: 9 };
    const gone = card('gone', 0, -84);
    const input = scene([
      { ...docked, docked: [], dockedBoxes: flowDockBoxes(docked.box!, 1) },
      counted,
      gone,
    ]);
    expect(flowPillBox(counted.box!, 9, false).y1).toBeGreaterThanOrEqual(-60);
    expect(visibleScene(input, identity, size).nodes.map((node) => node.id)).toEqual([
      'docked',
      'counted',
    ]);
  });
});
