import { describe, expect, it } from 'vitest';
import { reserveCorridors } from './flow';
import { layoutGraph, type FlowOptions } from './layout';
import { buildModel } from './model';
import type { CanvasEdge, CanvasNode } from './types';

const node = (id: string, fields: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  label: id,
  kind: 'host',
  groupId: 'frame',
  state: 'present',
  step: 1,
  ...fields,
});
const line = (from: string, to: string): CanvasEdge => ({
  id: `${from}>${to}`,
  from,
  to,
  role: 'hierarchy',
  state: 'present',
});

describe.each(['right', 'down'] as const)('spare room flowing %s', (direction) => {
  const down = direction === 'down';
  const cross = down ? 'x' : 'y';
  const main = down ? 'y' : 'x';
  const low = down ? 'x0' : 'y0';
  const high = down ? 'x1' : 'y1';
  const start = down ? 'y0' : 'x0';
  const end = down ? 'y1' : 'x1';
  const options: FlowOptions = {
    direction,
    groups: [{ id: 'frame', label: 'Frame' }],
    aspect: down ? 20 : 0.05,
  };

  it('reserves real pitches between families and inside the trailing frame edge, without centring on empty places', () => {
    const nodes = ['p', 'a', 'b', 'q', 'c', 'd'].map((id) => node(id));
    const edges = [line('p', 'a'), line('p', 'b'), line('q', 'c'), line('q', 'd')];
    const model = buildModel(nodes, edges, undefined, false);
    const compact = layoutGraph(model, 'flow', 0, undefined, { ...options, spareSlots: 0 });
    const pitch = compact.byId.get('b')![cross] - compact.byId.get('a')![cross];
    const margin = compact.groups!.at(0)!.box[high] - compact.byId.get('d')!.box[high];
    expect(compact.byId.get('c')![cross] - compact.byId.get('b')![cross]).toBe(pitch);

    for (const count of [1, 2] as const) {
      const layout = layoutGraph(
        model,
        'flow',
        0,
        undefined,
        count === 1 ? options : { ...options, spareSlots: count },
      );
      const at = (id: string) => layout.byId.get(id)![cross];
      expect(at('b') - at('a')).toBe(pitch);
      expect(at('d') - at('c')).toBe(pitch);
      expect(at('c') - at('b')).toBe((count + 1) * pitch);
      expect(layout.groups!.at(0)!.box[high] - layout.byId.get('d')!.box[high]).toBe(
        margin + count * pitch,
      );
      expect(at('p')).toBe((at('a') + at('b')) / 2);
      expect(at('q')).toBe((at('c') + at('d')) / 2);
      expect(layout.nodes.map(({ id }) => id)).toEqual(['p', 'q', 'a', 'b', 'c', 'd']);
      expect(layout.flow!.parent).toEqual(compact.flow!.parent);
      expect(layout.flow!.rank).toEqual(compact.flow!.rank);
      const shuffled = buildModel([...nodes].reverse(), [...edges].reverse(), undefined, false);
      expect(
        layoutGraph(shuffled, 'flow', 0, undefined, { ...options, spareSlots: count }).nodes,
      ).toEqual(layout.nodes);
    }
  });

  it('wraps the runs inside neighbouring branches before folding their parents onto each other', () => {
    const nodes = ['p', 'q', 'a', 'b', 'c', 'd', 'i', 'j', 'k', 'l'].map((id) => node(id));
    const edges = [
      line('p', 'a'),
      line('p', 'c'),
      line('q', 'b'),
      line('q', 'd'),
      line('a', 'i'),
      line('b', 'j'),
      line('c', 'k'),
      line('d', 'l'),
    ];
    const model = buildModel(nodes, edges, undefined, false);
    const flat = layoutGraph(model, 'flow', 0, undefined, { ...options, spareSlots: 2 }).groups!.at(
      0,
    )!.box;
    // Five times the viewport aspect: wrapping is necessary, even with only two roots.
    const aspect = (flat[high] - flat[low]) / (5 * (flat[end] - flat[start]));
    const layout = layoutGraph(model, 'flow', 0, undefined, {
      ...options,
      spareSlots: 2,
      aspect: down ? aspect : 1 / aspect,
    });
    const at = (id: string) => layout.byId.get(id)!;
    expect(at('p')[main]).toBe(at('q')[main]);
    expect(at('a')[main]).toBeLessThan(at('c')[main]);
    expect(Math.max(at('a')[cross], at('c')[cross])).toBeLessThan(
      Math.min(at('b')[cross], at('d')[cross]),
    );
    expect(Math.max(at('i')[cross], at('k')[cross])).toBeLessThan(
      Math.min(at('j')[cross], at('l')[cross]),
    );
    expect(at('p')[cross]).toBe((at('a')[cross] + at('c')[cross]) / 2);
    expect(at('q')[cross]).toBe((at('b')[cross] + at('d')[cross]) / 2);
  });

  it('keeps a full sibling footprint beside the last short leaf when the run wraps', () => {
    // Three siblings never fold, so two more stand before them.
    const nodes = [
      node('p'),
      node('0', { form: 'pill' }),
      node('1', { form: 'pill' }),
      node('a', { form: 'dot', label: 'A moderately long label' }),
      node('b', { form: 'pill' }),
    ];
    const model = buildModel(
      nodes,
      [line('p', '0'), line('p', '1'), line('p', 'a'), line('p', 'b')],
      undefined,
      false,
    );
    const layout = layoutGraph(model, 'flow', 0, undefined, {
      ...options,
      aspect: down ? 0.01 : 100,
    });
    const a = layout.byId.get('a')!;
    const b = layout.byId.get('b')!;
    const frame = layout.groups!.at(0)!.box;
    expect(b.box[start]).toBeGreaterThan(a.box[end]);
    expect(frame[high] - b.box[high]).toBeGreaterThan(a.box[high] - a.box[low]);
    expect(layout.flow!.bands.at(-1)!.end - b[main]).toBeCloseTo((a.box[end] - a.box[start]) / 2);
    expect(a[cross]).toBe(layout.byId.get('p')![cross]);
    expect(b[cross]).toBe(a[cross]);
  });

  it('keeps separate tails across rank pins and frame cuts without changing lane conflicts', () => {
    const nodes = [
      node('p'),
      node('a', { tier: 0 }),
      node('b', { tier: 3 }),
      node('c', { groupId: 'other', tier: 1 }),
    ];
    const model = buildModel(
      nodes,
      [line('p', 'a'), line('p', 'b'), line('p', 'c')],
      undefined,
      false,
    );
    const groups = [
      { id: 'frame', label: 'Frame', arrange: 'aligned' },
      { id: 'other', label: 'Other' },
    ] as const;
    const layout = layoutGraph(model, 'flow', 0, undefined, {
      ...options,
      groups,
      lanes: [{ tier: 3, label: 'Last' }],
    });
    expect(layout.flow!.conflicts).toEqual(['a']);
    expect(layout.byId.get('a')![main]).toBe(layout.byId.get('c')![main]);
    for (const id of ['a', 'b', 'c']) {
      const box = layout.byId.get(id)!.box;
      const frame = layout.groups!.find((group) => group.id === model.byId.get(id)!.groupId)!.box;
      expect(frame[high] - box[high], id).toBeGreaterThan(box[high] - box[low]);
    }

    const track = layout.flow!.corridors.get('p>b')!;
    expect(
      track.every((point) =>
        layout.groups!.every(({ box }) => point[cross] < box[low] || point[cross] > box[high]),
      ),
    ).toBe(true);
  });

  it('does not reserve room for roots, folded nodes or a branch continuing in another frame', () => {
    const nodes = [
      node('p'),
      node('a'),
      node('b', { form: 'summary', groupId: 'other' }),
      node('c', { form: 'stack' }),
      node('d'),
    ];
    const model = buildModel(
      nodes,
      [line('p', 'a'), line('a', 'b'), line('p', 'c')],
      undefined,
      false,
    );
    const groups = [...options.groups, { id: 'other', label: 'Other' }];
    const compact = layoutGraph(model, 'flow', 0, undefined, { ...options, groups, spareSlots: 0 });
    const roomy = layoutGraph(model, 'flow', 0, undefined, { ...options, groups, spareSlots: 2 });
    expect(roomy.groups).toEqual(compact.groups);
    expect(roomy.nodes).toEqual(compact.nodes);
  });

  it('keeps crossings outside a grown negative envelope and skips unplaced endpoints', () => {
    const positions = new Map([
      ['a', { x: -350, y: -350 }],
      ['b', { x: -320, y: -320 }],
      ['c', { x: -20, y: -20 }],
      ['d', { x: -10, y: -10 }],
    ]);
    const rank = new Map([
      ['a', 0],
      ['b', 2],
      ['c', 0],
      ['d', 2],
      ['waiting', 3],
    ]);
    const bands = [0, 1, 2].map((tier) => ({
      rank: tier,
      start: 100 * tier,
      end: 100 * tier + 50,
    }));
    const spineEdges = [line('a', 'b'), line('a', 'waiting'), line('c', 'd')];
    const tracks = reserveCorridors(
      { rank, spineEdges },
      { positions, bands, low: -400, width: 50 },
      down,
    );
    expect([...tracks.keys()]).toEqual(['a>b', 'c>d']);
    expect(tracks.get('a>b')!.at(0)![cross]).toBeLessThan(-400);
    expect(tracks.get('c>d')!.at(0)![cross]).toBeGreaterThan(50);
  });
});
