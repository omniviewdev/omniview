import { describe, expect, it } from 'vitest';
import { worstStatusRole, type StatusRole } from '../Status';
import { buildModel } from './model';
import { shapeGraph } from './shape';
import { edgeStatus, graphStatus, nodeStatus } from './status';
import type { CanvasEdge, CanvasNode } from './types';

const node = (id: string, props: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  label: id,
  kind: 'item',
  state: 'present',
  step: 1,
  ...props,
});
const observed = (id: string, role: StatusRole, props: Partial<CanvasNode> = {}): CanvasNode =>
  node(id, { status: { role, label: `Observed ${id}` }, ...props });
const line = (from: string, to: string, props: Partial<CanvasEdge> = {}): CanvasEdge => ({
  id: `${from}:${to}`,
  from,
  to,
  state: 'present',
  role: 'hierarchy',
  ...props,
});
const model = (nodes: readonly CanvasNode[], edges: readonly CanvasEdge[] = []) =>
  buildModel(nodes, edges, undefined, false);

const roles: readonly StatusRole[] = [
  'error',
  'attention',
  'progress',
  'stopped',
  'info',
  'running',
  'healthy',
];

describe('status observations', () => {
  it('orders all seven verdicts independently of encounter order and leaves an empty observation empty', () => {
    expect(worstStatusRole([])).toBeUndefined();
    for (const [i, role] of roles.entries()) {
      const remaining = roles.slice(i);
      expect(worstStatusRole(remaining)).toBe(role);
      expect(worstStatusRole(new Set(remaining.reverse()))).toBe(role);
    }
  });

  it('does not infer a role from words, activity or stale observations', () => {
    const bare = node('bare', { activity: 'error', stateLabel: 'Error' });
    const old = (['unknown', 'last-seen', 'unavailable', 'removed', 'group'] as const).map(
      (state) => observed(state, 'error', { state }),
    );
    const edges = old.map(({ id }) => line('bare', id, { status: { role: 'error' } }));
    const originals = model([bare, ...old], edges);
    expect(graphStatus(originals)).toBeUndefined();
    expect(nodeStatus(bare)).toBeUndefined();
    for (const stale of old) {
      expect(nodeStatus(stale)).toBeUndefined();
    }

    for (const edge of edges) {
      expect(edgeStatus(edge, originals.byId)).toBeUndefined();
    }

    const word = node('word', { status: { label: 'Error' }, groupId: 'g' });
    const nodes = [bare, word];
    const shape = shapeGraph({
      nodes,
      edges: [],
      groups: [{ id: 'g', label: 'Group', collapsed: true }],
    });
    const status = graphStatus(model(nodes), shape)!;
    expect(nodeStatus(word)).toEqual({ label: 'Error' });
    expect(status.rollups.size).toBe(0);
    expect(status.failures.size).toBe(0);
  });

  it.each(roles)(
    'names a known %s verdict, counts it as affected only if it is a problem, and never counts an unknown as a verdict',
    (role) => {
      const nodes = [
        observed('a', role, { groupId: 'g' }),
        node('b', { groupId: 'g' }),
        observed('c', 'error', { groupId: 'g', state: 'last-seen' }),
      ];
      const shape = shapeGraph({
        nodes,
        edges: [],
        groups: [{ id: 'g', label: 'Group', collapsed: true }],
      });
      expect(graphStatus(model(nodes), shape)?.rollups.get(shape.holder.get('a')!)).toEqual({
        ...(role === 'progress' || role === 'attention' || role === 'error' ? { role } : undefined),
        affected: role === 'attention' || role === 'error' ? 1 : 0,
        ...(role === 'progress' ? { moving: 1 } : undefined),
        observed: 2,
        total: 3,
      });
    },
  );

  it('says nothing of a fold where some members have no verdict and the others no problem, and claims healthy only when every one has that verdict', () => {
    const member = { groupId: 'g' };
    const nodes = [
      observed('app', 'healthy', member),
      node('s1', member),
      node('s2', member),
      node('s3', member),
      node('job', { ...member, status: { label: 'Pending' } }),
    ];
    const shape = shapeGraph({
      nodes,
      edges: [],
      groups: [{ id: 'g', label: 'Group', collapsed: true }],
    });
    const of = (items: readonly CanvasNode[]) =>
      graphStatus(model(items), shape)!.rollups.get(shape.holder.get('app')!);
    expect(of(nodes)).toBeUndefined();
    // A problem is said whatever is known of the others.
    expect(
      of(nodes.map((item) => (item.id === 's1' ? observed('s1', 'error', member) : item))),
    ).toEqual({ role: 'error', affected: 1, observed: 5, total: 5 });
    const whole = nodes.map((item) => observed(item.id, 'healthy', member));
    expect(graphStatus(model(whole), shape)!.rollups.get(shape.holder.get('app')!)).toEqual({
      role: 'healthy',
      affected: 0,
      observed: 5,
      total: 5,
    });
  });

  it('says that a fold was only partly observed where a member has a status word, and says nothing of a fold without any status', () => {
    const states = (i: number) => (i < 4 ? 'present' : i < 8 ? 'removed' : 'last-seen');
    const nodes = Array.from({ length: 12 }, (_, i) =>
      node(`m${String(i).padStart(2, '0')}`, { groupId: 'g', state: states(i) }),
    );
    const shape = shapeGraph({
      nodes,
      edges: [],
      groups: [{ id: 'g', label: 'Group', collapsed: true }],
    });
    expect(graphStatus(model(nodes), shape)).toBeUndefined();
    // Another part of the graph having a status says nothing of this fold.
    const beside = [...nodes, observed('other', 'error')];
    const shaped = shapeGraph({
      nodes: beside,
      edges: [],
      groups: [{ id: 'g', label: 'Group', collapsed: true }],
    });
    expect(graphStatus(model(beside), shaped)!.rollups.size).toBe(0);
    const worded = nodes.map((item, i) =>
      i === 0 ? { ...item, status: { label: 'Waiting' } } : item,
    );
    expect(graphStatus(model(worded), shape)?.rollups.get(shape.holder.get('m00')!)).toEqual({
      affected: 0,
      observed: 4,
      total: 12,
    });
  });

  it('counts only siblings in a stack, all originals in a closed frame and reads replacements through the same fold', () => {
    const member = { groupId: 'batch' };
    const nodes = [
      node('root'),
      observed('a', 'healthy', member),
      observed('b', 'running', member),
      observed('c', 'progress', member),
      node('d', { ...member, status: { label: 'Waiting' } }),
      observed('leaf', 'error', member),
    ];
    const edges = ['a', 'b', 'c', 'd'].map((id) => line('root', id));
    edges.push(line('a', 'leaf', { role: 'reference' }));
    const group = { id: 'batch', label: 'Batch' };
    const open = shapeGraph({ nodes, edges, groups: [group] });
    const stack = open.holder.get('a')!;
    const before = graphStatus(model(nodes, edges), open)!;
    expect(before.rollups.get(stack), 'a running and a starting member are not failures').toEqual({
      role: 'progress',
      affected: 0,
      moving: 1,
      observed: 4,
      total: 4,
    });
    expect(before.failures.size).toBe(0);

    const next = nodes.map((item) => (item.id === 'd' ? observed('d', 'attention', member) : item));
    const after = graphStatus(model(next, edges), open, undefined, true)!;
    expect(after.rollups.get(stack)).toEqual({
      role: 'attention',
      affected: 1,
      observed: 4,
      total: 4,
    });
    expect(after.failures.get('root')).toEqual({ role: 'attention', count: 1 });
    expect(after.failures.has(stack)).toBe(false);
    expect([...after.originalEdges.keys()]).toEqual(['root:d']);
    expect(after.edges.get('root:a')).toEqual({ role: 'attention' });
    expect(before.rollups.get(stack)?.role).toBe('progress');

    const closed = shapeGraph({ nodes, edges, groups: [{ ...group, collapsed: true }] });
    const summary = closed.holder.get('leaf')!;
    const folded = graphStatus(model(nodes, edges), closed)!;
    expect(folded.rollups.get(summary)).toEqual({
      role: 'error',
      affected: 1,
      observed: 5,
      total: 5,
    });
    expect(folded.failures.size).toBe(0);
  });

  it('keeps explicit original verdicts distinct from the worst on a merged line', () => {
    const nodes = [node('a'), node('b')];
    const edges = [
      line('a', 'b', { id: 'first', status: { role: 'healthy' } }),
      line('a', 'b', { id: 'second', role: 'flow', status: { role: 'error' } }),
      line('b', 'a', { id: 'gone', state: 'removed', status: { role: 'attention' } }),
    ];
    const status = graphStatus(model(nodes, edges), shapeGraph({ nodes, edges }))!;
    expect(Object.fromEntries(status.originalEdges)).toEqual({
      first: { role: 'healthy' },
      second: { role: 'error' },
    });
    expect(Object.fromEntries(status.edges)).toEqual({ first: { role: 'error' } });
    expect(status.failures.size).toBe(0);
  });
});

describe('failure pips and optional strong paths', () => {
  it('counts each failing descendant at every ancestor, inking only one shortest path and its shared trunk', () => {
    const nodes = [
      node('a'),
      node('b'),
      node('far'),
      node('via'),
      observed('x', 'attention'),
      node('y'),
      observed('bad', 'error'),
      observed('warning', 'attention'),
      observed('good', 'healthy'),
    ];
    const edges = [
      line('a', 'x'),
      line('a', 'y'),
      line('b', 'y'),
      line('far', 'via'),
      line('via', 'x'),
      line('x', 'bad'),
      line('x', 'bad', { id: 'z-parallel' }),
      line('y', 'bad'),
      line('x', 'warning', { role: 'flow' }),
      line('x', 'good'),
    ];
    const quiet = graphStatus(model(nodes, edges))!;
    expect(quiet.edges.size).toBe(0);
    expect(Object.fromEntries(quiet.failures)).toEqual({
      a: { count: 3, role: 'error' },
      b: { count: 1, role: 'error' },
      far: { count: 3, role: 'error' },
      via: { count: 3, role: 'error' },
      x: { count: 2, role: 'error' },
      y: { count: 1, role: 'error' },
    });
    const ink = graphStatus(model(nodes, edges), undefined, undefined, true)!;
    expect(Object.fromEntries(ink.edges)).toEqual({
      'a:x': { role: 'error' },
      'x:bad': { role: 'error' },
      'x:warning': { role: 'attention' },
    });
    expect(
      graphStatus(model(nodes.reverse(), edges.reverse()), undefined, undefined, true),
    ).toEqual(ink);
  });

  it('uses the configured roles, not words, and does not start a partial path behind a broken link', () => {
    const nodes = [
      node('root'),
      node('tail'),
      node('place'),
      node('old', { state: 'unavailable' }),
      observed('bad', 'attention'),
    ];
    const edges = [
      line('root', 'tail', { strength: 'weak' }),
      line('tail', 'bad'),
      line('place', 'bad', { role: 'placement' }),
      line('root', 'bad', { id: 'undirected', directed: false }),
      line('root', 'bad', { id: 'stale', state: 'last-seen' }),
      line('root', 'bad', { id: 'side', label: 'owns', role: 'reference' }),
      line('root', 'old'),
      line('old', 'bad'),
    ];
    const originals = model(nodes, edges);
    const normal = graphStatus(originals, undefined, undefined, true)!;
    expect(Object.fromEntries(normal.failures)).toEqual({ tail: { role: 'attention', count: 1 } });
    expect(normal.edges.size).toBe(0);
    const custom = graphStatus(originals, undefined, ['placement'], true)!;
    expect(Object.fromEntries(custom.failures)).toEqual({ place: { role: 'attention', count: 1 } });
    expect(Object.fromEntries(custom.edges)).toEqual({ 'place:bad': { role: 'attention' } });
    expect(graphStatus(originals, undefined, [], true)?.failures.size).toBe(0);
  });

  it('does not turn a summary into a connection between unrelated originals or count its own failures again', () => {
    const member = { groupId: 'g' };
    const nodes = [
      node('left'),
      node('right'),
      node('a', member),
      observed('b', 'error', member),
      node('c', member),
      observed('outside', 'attention'),
    ];
    const edges = [
      line('left', 'a'),
      line('right', 'b'),
      line('right', 'c'),
      line('b', 'outside', { id: 'z' }),
      line('c', 'outside', { id: 'first' }),
    ];
    const shape = shapeGraph({
      nodes,
      edges,
      groups: [{ id: 'g', label: 'Group', collapsed: true }],
    });
    const status = graphStatus(model(nodes, edges), shape, undefined, true)!;
    const summary = shape.holder.get('a')!;
    expect(status.rollups.get(summary)).toEqual({
      role: 'error',
      affected: 1,
      observed: 3,
      total: 3,
    });
    expect(status.failures.get(summary)).toEqual({ role: 'attention', count: 1 });
    expect(status.failures.has('left')).toBe(false);
    expect(status.failures.get('right')).toEqual({ role: 'error', count: 2 });
    expect(Object.fromEntries(status.originalEdges)).toEqual({
      'right:b': { role: 'error' },
      z: { role: 'attention' },
    });
    expect(Object.fromEntries(status.edges)).toEqual({
      'right:b': { role: 'error' },
      first: { role: 'attention' },
    });
  });

  it('does not leak an unrepresented source back into the drawing', () => {
    const nodes = [node('root'), observed('outside', 'error')];
    const edges = [line('root', 'outside')];
    const shape = shapeGraph({ nodes, edges, centreId: 'root', budget: 1 });
    expect(shape.overflow).toEqual(['outside']);
    const status = graphStatus(model(nodes, edges), shape, undefined, true)!;
    expect(status.failures.size).toBe(0);
    expect(status.edges.size).toBe(0);
  });

  it('excludes self from cycle counts and never invents a root or inks a back edge', () => {
    const nodes = [
      observed('a', 'error'),
      observed('b', 'attention'),
      node('root'),
      node('x'),
      observed('y', 'error'),
    ];
    const edges = [
      line('a', 'a'),
      line('a', 'b'),
      line('b', 'a'),
      line('root', 'x'),
      line('x', 'y'),
      line('y', 'x'),
    ];
    const status = graphStatus(model(nodes, edges), undefined, undefined, true)!;
    expect(Object.fromEntries(status.failures)).toEqual({
      a: { count: 1, role: 'attention' },
      b: { count: 1, role: 'error' },
      root: { count: 1, role: 'error' },
      x: { count: 1, role: 'error' },
    });
    expect(Object.fromEntries(status.edges)).toEqual({
      'root:x': { role: 'error' },
      'x:y': { role: 'error' },
    });
  });

  it('deduplicates shared descendants across multiple words, including the high bit', () => {
    const nodes = [node('root'), node('a'), node('b'), node('other')];
    const edges = [line('root', 'a'), line('root', 'b')];
    for (let i = 0; i < 70; i += 1) {
      const id = String(i).padStart(2, '0');
      nodes.push(observed(id, i === 31 ? 'error' : 'attention'));
      edges.push(line('a', id), line('b', id));
      if (i >= 64) {
        edges.push(line('other', id));
      }
    }

    const status = graphStatus(model(nodes, edges))!;
    expect(status.failures.get('root')).toEqual({ count: 70, role: 'error' });
    expect(status.failures.get('other')).toEqual({ count: 6, role: 'attention' });
  });

  it('counts a long chain of failures without recursion or counting the node itself', () => {
    const length = 12_000;
    const nodes = Array.from({ length }, (_, i) =>
      observed(String(i), i === 0 ? 'error' : 'attention'),
    );
    const edges = Array.from({ length: length - 1 }, (_, i) => line(String(i + 1), String(i)));
    const status = graphStatus(model(nodes, edges), undefined, undefined, true)!;
    expect(status.failures.get(String(length - 1))).toEqual({ count: length - 1, role: 'error' });
    expect(status.failures.get('1')).toEqual({ count: 1, role: 'error' });
    expect(status.failures.has('0')).toBe(false);
    expect(status.edges.get(`${length - 1}:${length - 2}`)).toEqual({ role: 'error' });
  });
});
