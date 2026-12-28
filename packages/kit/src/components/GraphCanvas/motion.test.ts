import { describe, expect, it } from 'vitest';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import { coalesceIntent, planMotion, type MotionScene } from './motion';
import { buildScene } from './scene';
import { shapeGraph } from './shape';
import { graphStatus } from './status';
import { card, line } from './steadyFixtures';
import type { CanvasEdge, CanvasNode, GraphFlowDirection, GraphGroup } from './types';

const on = { enabled: true };
const healthy = { role: 'healthy', label: 'Ready' } as const;
const error = { role: 'error', label: 'Failed' } as const;

/** Project through the real fold, layout, routing and status paths. Only the motion seam sees frame identity. */
function project(
  nodes: readonly CanvasNode[],
  edges: readonly CanvasEdge[] = [],
  groups: readonly GraphGroup[] = [],
  direction: GraphFlowDirection = 'right',
): MotionScene {
  const originals = buildModel(nodes, edges, undefined, false);
  const shape = shapeGraph({ nodes, edges, groups });
  const model = buildModel(shape.nodes, shape.edges, undefined, false);
  const layout = layoutGraph(model, 'flow', 0, undefined, {
    groups: shape.groups,
    direction,
    docked: shape.docked,
    groupForSummary: shape.groupForSummary,
    aspect: 1.6,
  });
  const scene = buildScene(
    model,
    layout,
    {},
    new Map(),
    () => '',
    [],
    shape,
    originals.byId,
    graphStatus(originals, shape),
  );
  const placement = new Map<string, string>();
  for (const node of nodes) {
    if (
      node.groupId !== undefined &&
      groups.some((group) => group.id === node.groupId && group.kind === 'placement')
    ) {
      placement.set(node.id, node.groupId);
    }
  }

  return { scene, groupForSummary: shape.groupForSummary, placement };
}

function batch(id: string, failed: boolean, direction: GraphFlowDirection) {
  const nodes = [card('first', { status: failed ? error : healthy }), card('second'), card(id)];
  return project(nodes, [line('first', 'second'), line('second', id)], [], direction);
}

describe('motion limits', () => {
  it.each([
    [0, 'instant'],
    [1, 'full'],
    [60, 'full'],
    [61, 'fade'],
    [150, 'fade'],
    [151, 'instant'],
  ] as const)('changes %i visible cards in %s mode, in both directions', (count, mode) => {
    const ids = Array.from({ length: count }, (_, i) => `n${String(i).padStart(3, '0')}`);
    const before = project([card('kept')]);
    const after = project([card('kept'), ...ids.map((id) => card(id))]);
    for (const entering of [true, false]) {
      const plan = entering
        ? planMotion(before, after, 'live', on)
        : planMotion(after, before, 'live', on);
      expect(plan.mode).toBe(mode);
      expect(plan.moving).toBe(mode === 'full' ? count : 0);
      expect(plan.effects.map((effect) => effect.id)).toEqual(mode === 'instant' ? [] : ids);
      if (mode === 'instant') {
        expect(plan.duration).toBe(0);
        expect(plan.overLimit).toBe(count > 150 ? true : undefined);
      } else {
        const kind =
          mode === 'fade' ? (entering ? 'fade-in' : 'fade-out') : entering ? 'enter' : 'exit';
        const scale = mode === 'fade' ? 1 : 0.96;
        const duration = mode === 'fade' || entering ? 150 : 120;
        for (const effect of plan.effects) {
          expect(effect).toMatchObject({ kind, scaleX: scale, scaleY: scale, delay: 0, duration });
        }
      }
    }
  });

  it('counts both moving pictures when a line changes ends and never moves just a prefix', () => {
    const tails = Array.from({ length: 31 }, (_, i) => card(`tail-${String(i)}`, { form: 'card' }));
    const nodes = [card('a'), card('b'), ...tails];
    const from = (id: string, count: number) =>
      project(
        nodes,
        tails.slice(0, count).map((tail) => line(id, tail.id, { id: tail.id })),
      );
    const limit = planMotion(from('a', 30), from('b', 30), 'live', on);
    expect(limit.moving).toBe(60);
    expect(limit.effects.filter((effect) => effect.kind === 'exit')).toHaveLength(30);
    expect(limit.effects.filter((effect) => effect.kind === 'draw')).toHaveLength(30);
    const over = planMotion(from('a', 31), from('b', 31), 'live', on);
    expect(over).toMatchObject({ mode: 'fade', moving: 0, duration: 150 });
    expect(over.effects.filter((effect) => effect.kind === 'fade-in')).toHaveLength(31);
    expect(over.effects.filter((effect) => effect.kind === 'fade-out')).toHaveLength(31);
  });

  it('counts one status change per card and drops all pulses together', () => {
    const cards = (count: number, bad: boolean) =>
      project(
        Array.from({ length: count }, (_, i) => card(String(i), { status: bad ? error : healthy })),
      );
    const full = planMotion(cards(60, false), cards(60, true), 'live', on);
    expect(full.effects.filter((effect) => effect.kind === 'pulse')).toHaveLength(60);
    const faded = planMotion(cards(61, false), cards(61, true), 'live', on);
    expect(faded.mode).toBe('fade');
    expect(new Set(faded.effects.map((effect) => effect.kind))).toEqual(
      new Set(['fade-out', 'fade-in']),
    );
  });

  it.each([{ enabled: false }, { ...on, reduced: true }, { ...on, budgetMs: 0 }])(
    'makes every stage instant for %o',
    (options) => {
      const plan = planMotion(
        batch('old', false, 'right'),
        batch('new', true, 'down'),
        'rearrange',
        options,
      );
      expect(plan).toMatchObject({ duration: 0, effects: [], moving: 0 });
    },
  );
});

describe('batch clock', () => {
  it('never moves survivors on a watch delta; exit, reveal and ink use only their occupied stages', () => {
    const before = batch('old', false, 'right');
    const after = batch('new', true, 'down');
    const plan = planMotion(before, after, 'live', on);
    expect(plan.duration).toBe(600);
    expect(
      plan.effects.map(({ kind, id, delay, duration }) => [kind, id, delay, duration]),
    ).toEqual([
      ['exit', 'old', 0, 120],
      ['exit', 'second>old', 0, 120],
      ['enter', 'new', 120, 150],
      ['draw', 'second>new', 120, 150],
      ['status', 'first', 270, 150],
      ['pulse', 'first', 0, 600],
    ]);
    const reversed = {
      scene: {
        ...after.scene,
        nodes: [...after.scene.nodes].reverse(),
        edges: [...after.scene.edges].reverse(),
      },
    };
    expect(planMotion(before, reversed, 'live', on)).toEqual(plan);
    expect(planMotion(after, before, 'live', on).duration).toBe(420);
  });

  it.each([600, 103, 17.5])(
    'compresses all four stages into %i ms including a concurrent pulse',
    (budgetMs) => {
      const plan = planMotion(batch('old', false, 'right'), batch('new', true, 'down'), 'tidy', {
        ...on,
        budgetMs,
      });
      expect(plan.duration).toBe(budgetMs);
      expect(plan.effects.filter((effect) => effect.kind === 'pulse')).toMatchObject([
        { delay: 0, duration: budgetMs },
      ]);
      let end = 0;
      for (const stage of ['exit', 'move', 'enter', 'status']) {
        const effects = plan.effects.filter(
          (effect) => effect.stage === stage && effect.kind !== 'pulse',
        );
        expect(effects.length).toBeGreaterThan(0);
        for (const effect of effects) {
          expect(effect.delay).toBeCloseTo(end);
          expect(effect.duration).toBeGreaterThan(0);
          expect(effect.delay + effect.duration).toBeLessThanOrEqual(budgetMs);
        }

        end = Math.max(...effects.map((effect) => effect.delay + effect.duration));
      }

      expect(end).toBeCloseTo(budgetMs);
    },
  );

  it('retains the latest intentional reflow through rapid updates, using distance rather than the order of events', () => {
    const nodes = ['a', 'b', 'c', 'd', 'e'].map((id) => card(id));
    const edges = [line('a', 'b'), line('b', 'c'), line('c', 'd'), line('d', 'e')];
    const before = project(nodes, edges);
    const after = project(nodes, edges, [], 'down');
    const command = coalesceIntent(coalesceIntent(undefined, 'tidy'), 'rearrange');
    const plan = planMotion(before, after, coalesceIntent(command, 'live'), on);
    const moves = [...plan.effects].sort((a, b) => Math.hypot(a.dx, a.dy) - Math.hypot(b.dx, b.dy));
    expect(moves.length).toBeGreaterThan(1);
    expect(moves.at(0)!.duration).toBeLessThan(moves.at(-1)!.duration);
    expect(moves.at(-1)!.duration).toBe(300);
    for (const move of moves) {
      const old = before.scene.nodes.find((item) => item.id === move.id)!;
      const next = after.scene.nodes.find((item) => item.id === move.id)!;
      expect(move).toMatchObject({
        kind: 'move',
        delay: 0,
        dx: old.x - next.x,
        dy: old.y - next.y,
      });
      expect(move.duration).toBeGreaterThanOrEqual(200);
    }
  });

  it('draws neither a transient member nor a transient error when the pending observations cancel out', () => {
    const settled = batch('kept', false, 'right');
    const transient = batch('temporary', true, 'right');
    const final = batch('kept', false, 'right');
    expect(
      planMotion(settled, transient, 'live', on).effects.some((effect) => effect.kind === 'pulse'),
    ).toBe(true);
    const intent = coalesceIntent(coalesceIntent(undefined, 'live'), 'live');
    expect(planMotion(settled, final, intent, on)).toMatchObject({ duration: 0, effects: [] });
  });
});

describe('original identity and painted facts', () => {
  it('travels only between known placement frames, even when names are identical', () => {
    const groups: GraphGroup[] = ['west', 'east'].map((id) => ({
      id,
      label: 'Same',
      kind: 'placement',
    }));
    const at = (id: string, groupId: string) =>
      project(
        [
          card('a', { groupId: 'west' }),
          card('b', { groupId: 'east' }),
          card(id, { label: 'Same', groupId }),
        ],
        [],
        groups,
      );
    const before = at('original', 'west');
    const after = at('original', 'east');
    const old = before.scene.nodes.find((node) => node.id === 'original')!;
    const start = before.scene.groups!.find((group) => group.id === 'west')!.box;
    const end = after.scene.groups!.find((group) => group.id === 'east')!.box;
    const plan = planMotion(before, after, 'live', on);
    expect(plan.effects).toMatchObject([
      {
        kind: 'ghost',
        id: old.id,
        duration: 300,
        fromX: (start.x0 + start.x1) / 2 - old.x,
        fromY: (start.y0 + start.y1) / 2 - old.y,
        dx: (end.x0 + end.x1) / 2 - old.x,
        dy: (end.y0 + end.y1) / 2 - old.y,
      },
    ]);
    const steady = planMotion(before, { ...before, placement: after.placement }, 'live', on);
    expect(steady.effects).toMatchObject([{ kind: 'ghost', id: old.id, duration: 300 }]);
    expect(planMotion(before, { scene: after.scene }, 'live', on).effects).toEqual([]);
    expect(
      planMotion(before, { ...after, placement: new Map([['original', 'unknown']]) }, 'live', on)
        .effects,
    ).toEqual([]);
    const replacement = at('replacement', 'east');
    expect(
      planMotion(before, replacement, 'live', on).effects.map((effect) => effect.kind),
    ).toEqual(['exit', 'enter']);
    const mapped = planMotion(
      before,
      { ...replacement, replacements: new Map([['original', 'replacement']]) },
      'live',
      on,
    );
    expect(mapped.effects.map(({ kind, id }) => [kind, id])).toEqual([
      ['exit', 'original'],
      ['ghost', 'original'],
      ['enter', 'replacement'],
    ]);
  });

  it('resizes between a real frame and its mapped summary and fades only the folded members', () => {
    const nodes = [
      card('unrelated'),
      card('left', { groupId: 'f' }),
      card('right', { groupId: 'f' }),
    ];
    const group = { id: 'f', label: 'Frame' };
    const open = project(nodes, [], [group]);
    const closed = project(nodes, [], [{ ...group, collapsed: true }]);
    const frame = open.scene.groups!.find((item) => item.id === 'f')!.box;
    const summary = closed.scene.nodes.find((node) => node.form === 'summary')!;
    const factor = (frame.y1 - frame.y0) / (summary.box!.y1 - summary.box!.y0);
    const collapse = planMotion(open, closed, 'collapse', on);
    expect(
      collapse.effects.filter((effect) => effect.kind === 'fade-out').map((effect) => effect.id),
    ).toEqual(['left', 'right']);
    expect(collapse.effects).toContainEqual(
      expect.objectContaining({ kind: 'move', target: 'node', id: summary.id, scaleY: factor }),
    );
    const expand = planMotion(closed, open, coalesceIntent('collapse', 'expand'), on);
    expect(
      expand.effects.filter((effect) => effect.kind === 'fade-in').map((effect) => effect.id),
    ).toEqual(['left', 'right']);
    const groupMove = expand.effects.find(
      (effect) => effect.target === 'group' && effect.id === 'f',
    )!;
    expect(groupMove.kind).toBe('move');
    expect(groupMove.scaleY).toBeCloseTo(1 / factor);
  });

  it('grows out of and slides into the actual stack, changing the count but never moving its surviving owner', () => {
    const ids = ['a', 'b', 'c', 'd', 'e'];
    const edges = ids.map((id) => line('root', id));
    const stacked = project([card('root'), ...ids.map((id) => card(id))], edges);
    const exposed = project(
      [
        card('root'),
        ...ids.map((id) =>
          id === 'a' ? card(id, { activity: 'error', status: error }) : card(id),
        ),
      ],
      edges,
    );
    const stack = stacked.scene.nodes.find((node) => node.form === 'stack')!;
    const member = exposed.scene.nodes.find((node) => node.id === 'a')!;
    const from = planMotion(stacked, exposed, 'live', on);
    expect(from.effects).toContainEqual(
      expect.objectContaining({
        id: 'a',
        kind: 'leave',
        dx: stack.x - member.x,
        dy: stack.y - member.y,
      }),
    );
    expect(from.effects.filter((effect) => effect.id === stack.id)).toMatchObject([
      { kind: 'status' },
    ]);
    const to = planMotion(exposed, stacked, 'live', on);
    expect(to.effects).toContainEqual(
      expect.objectContaining({
        id: 'a',
        kind: 'join',
        dx: stack.x - member.x,
        dy: stack.y - member.y,
      }),
    );
  });

  it('pulses once on a fresh failure, never for a changed word, ancestor count, activity or unchanged role', () => {
    const chain = (status: CanvasNode['status']) =>
      project(
        [card('root'), card('leaf', status === undefined ? {} : { status })],
        [line('root', 'leaf')],
      );
    const warning = chain({ role: 'attention', label: 'Look' });
    const failed = chain(error);
    const plan = planMotion(warning, failed, 'live', on);
    expect(plan.effects.filter((effect) => effect.kind === 'pulse')).toMatchObject([
      { id: 'leaf', duration: 600 },
    ]);
    expect(
      plan.effects.filter((effect) => effect.kind === 'status').map((effect) => effect.id),
    ).toEqual(['leaf', 'root']);
    expect(
      planMotion(failed, chain({ ...error, label: 'Again' }), 'live', on).effects,
    ).toMatchObject([{ kind: 'status', id: 'leaf' }]);
    expect(
      planMotion(chain(undefined), chain({ label: 'Error' }), 'live', on).effects,
    ).toMatchObject([{ kind: 'status', id: 'leaf' }]);
    expect(
      planMotion(project([card('x')]), project([card('x', { activity: 'error' })]), 'live', on)
        .effects,
    ).toEqual([]);
  });

  it('never replays a stale card or a hidden change beneath an unchanged aggregate', () => {
    const stale = project([card('a', { state: 'last-seen', status: error })]);
    expect(
      planMotion(project([card('a', { status: healthy })]), stale, 'live', on).effects,
    ).toEqual([]);
    const closed = (role: 'info' | 'running') =>
      project(
        [
          card('a', { groupId: 'f', status: error }),
          card('b', { groupId: 'f', status: { role, label: role } }),
        ],
        [],
        [{ id: 'f', label: 'Frame', collapsed: true }],
      );
    expect(planMotion(closed('info'), closed('running'), 'live', on).effects).toEqual([]);
  });

  it('rejects stale, weak and non-failure line ink and ignores docked leaves behind the overflow count', () => {
    const edges = (failed: boolean) => {
      const status = { role: failed ? ('error' as const) : ('healthy' as const) };
      return project(
        ['root', 'strong', 'weak', 'stale', 'quiet'].map((id) => card(id, { form: 'card' })),
        [
          line('root', 'strong', { status }),
          line('root', 'weak', { status, strength: 'weak' }),
          line('root', 'stale', { status, state: 'last-seen' }),
          line('root', 'quiet', { status: { role: failed ? 'info' : 'progress' } }),
        ],
      );
    };

    expect(planMotion(edges(false), edges(true), 'live', on).effects).toMatchObject([
      { target: 'edge', id: 'root>strong', kind: 'status' },
    ]);
    const dock = (failed: boolean) => {
      const leaves = ['a', 'b', 'c', 'd'].map((id) =>
        card(id, { status: failed ? error : healthy, state: id === 'c' ? 'last-seen' : 'present' }),
      );
      return project(
        [card('root'), ...leaves],
        leaves.map(({ id }) => line('root', id, { role: 'reference' })),
      );
    };

    const painted = planMotion(dock(false), dock(true), 'live', on).effects;
    expect(painted.map(({ id, kind }) => [id, kind])).toEqual([
      ['a', 'status'],
      ['a', 'pulse'],
      ['b', 'status'],
      ['b', 'pulse'],
    ]);
  });
});
