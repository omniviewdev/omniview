import { describe, expect, it } from 'vitest';
import { layoutGraph, tidyGraph, type FlowOptions, type GraphLayout } from './layout';
import { createLayoutEngine, type LayoutWorker } from './layoutClient';
import {
  serveLayouts,
  wordsFound,
  wordsOfJob,
  type FromWorker,
  type LayoutJob,
  type ToWorker,
} from './layoutJob';
import { buildModel } from './model';
import { buildScene } from './scene';
import { shapeGraph, type ShapedGraph } from './shape';
import type { CanvasEdge, CanvasNode } from './types';

const node = (id: string): CanvasNode => ({
  id,
  label: id,
  kind: 'item',
  state: 'present',
  step: 1,
});
const link = (from: string, to: string): CanvasEdge => ({
  id: `${from}>${to}`,
  from,
  to,
  role: 'hierarchy',
  state: 'present',
});
const flow: FlowOptions = { direction: 'right', groups: [] };
const first = buildModel(
  ['a', 'b', 'c'].map(node),
  [link('a', 'b'), link('a', 'c')],
  undefined,
  false,
);
const second = buildModel(
  ['a', 'b', 'c', 'd'].map(node),
  [link('a', 'b'), link('a', 'c'), link('c', 'd')],
  undefined,
  false,
);
const layoutOf = (model = first, seed?: GraphLayout): LayoutJob => ({
  op: 'layout',
  model,
  steps: 0,
  flow,
  seed,
});

/** What the page gets: the routing state stays in the worker. */
const onPage = ({ routing: _, ...layout }: GraphLayout): GraphLayout => layout;

/** A worker that answers when the test says, through the real worker protocol and a structured clone each way. */
function fakeWorker() {
  const inbox: ToWorker[] = [];
  const posted: ToWorker[] = [];
  const worker: LayoutWorker = {
    postMessage(message) {
      posted.push(message);
      inbox.push(structuredClone(message));
    },
    terminate() {
      inbox.length = 0;
    },
    onmessage: null,
    onerror: null,
    onmessageerror: null,
  };
  const serve = serveLayouts((answer: FromWorker) => {
    worker.onmessage?.({ data: structuredClone(answer) });
  });
  /** Runs what the worker was sent, up to and including the next job. */
  const step = () => {
    while (inbox.length > 0) {
      const message = inbox.shift()!;
      serve(message);
      if (message.type === 'run') {
        return;
      }
    }

    throw new Error('the worker was sent no job');
  };

  return {
    worker,
    posted,
    step,
    runs: () => posted.flatMap((message) => (message.type === 'run' ? [message] : [])),
  };
}

/** An engine that does each step at once, on a clock that stands still. */
const engineOf = (worker: LayoutWorker) =>
  createLayoutEngine(
    () => worker,
    (work) => {
      work();
    },
    () => 0,
  );

function answers() {
  const done: GraphLayout[] = [];
  const failed: Error[] = [];
  return {
    done,
    failed,
    answer: {
      done: (layout: GraphLayout) => done.push(layout),
      fail: (error: Error) => failed.push(error),
    },
  };
}

describe('the layout worker', () => {
  it('forgets the parts of a shaping that is dropped', () => {
    const posted: FromWorker[] = [];
    const serve = serveLayouts((message) => posted.push(message));
    serve({ type: 'part', id: 7, part: { nodes: JSON.stringify([node('a')]), exact: [] } });
    serve({ type: 'drop', tokens: [7] });
    serve({ type: 'run', id: 7, job: { op: 'shape', rest: {} } });
    expect(posted).toMatchObject([{ type: 'shaped', shaped: { nodes: { made: [] } } }]);
    expect(posted[0]!.type === 'shaped' && posted[0]!.shaped.nodes.from).toHaveLength(0);
  });
});

describe('the layout client', () => {
  it('answers with the layout the page would make, and sends a seed it made only as its token', () => {
    const fake = fakeWorker();
    const channel = engineOf(fake.worker).open();
    const got = answers();
    const local = layoutGraph(first, 'flow', 0, undefined, flow);
    channel.request(layoutOf(), got.answer);
    fake.step();
    expect(got.done).toEqual([onPage(layoutGraph(first, 'flow', 0, undefined, flow))]);

    channel.request(layoutOf(second, got.done[0]), got.answer);
    const [made, seeded] = fake.runs();
    expect(seeded?.job.op === 'layout' ? seeded.job.seed : undefined).toEqual({ token: made?.id });
    fake.step();
    expect(got.done[1]).toEqual(onPage(layoutGraph(second, 'flow', 0, local, flow)));
  });

  it('sends a seed the worker never saw whole, once, and tidies from it', () => {
    const fake = fakeWorker();
    const channel = engineOf(fake.worker).open();
    const local = layoutGraph(first, 'flow', 0, undefined, flow);
    const got = answers();
    channel.request({ op: 'tidy', model: first, flow, previous: local }, got.answer);
    fake.step();
    channel.request(layoutOf(second, local), got.answer);
    fake.step();
    const [tidy, layout] = fake.runs();
    const previous = tidy?.job.op === 'tidy' ? tidy.job.previous : undefined;
    expect(previous).toMatchObject({ layout: local });
    expect(layout?.job.op === 'layout' ? layout.job.seed : undefined).toEqual({
      token: previous?.token,
    });
    expect(got.done).toEqual(
      [tidyGraph(first, local, flow), layoutGraph(second, 'flow', 0, local, flow)].map(onPage),
    );
  });

  it("gives back the cards and lines of the seed that did not change as the page's own objects", () => {
    const fake = fakeWorker();
    const channel = engineOf(fake.worker).open();
    const got = answers();
    channel.request(layoutOf(), got.answer);
    fake.step();
    channel.request(layoutOf(second, got.done[0]), got.answer);
    fake.step();
    const [before, after] = got.done;
    const local = layoutGraph(first, 'flow', 0, undefined, flow);
    const next = layoutGraph(second, 'flow', 0, local, flow);
    expect(after!.nodes.map((item) => before!.nodes.includes(item))).toEqual(
      next.nodes.map((item) => local.nodes.includes(item)),
    );
    expect(after!.edges.map((item) => before!.edges.includes(item))).toEqual(
      next.edges.map((item) => local.edges.includes(item)),
    );
    expect(after!.nodes.some((item) => before!.nodes.includes(item))).toBe(true);
    expect(after!.edges.some((item) => before!.edges.includes(item))).toBe(true);
    for (const item of after!.nodes) {
      expect(after!.byId.get(item.id)).toBe(item);
    }
  });

  it('seeds from a layout relabelled on the page as the page would, from the routes the worker holds', () => {
    const fake = fakeWorker();
    const channel = engineOf(fake.worker).open();
    const got = answers();
    const local = layoutGraph(first, 'flow', 0, undefined, flow);
    const relabel = (layout: GraphLayout): GraphLayout => {
      const nodes = layout.nodes.map((item) => (item.id === 'b' ? { ...item, hidden: 3 } : item));
      return { ...layout, nodes, byId: new Map(nodes.map((item) => [item.id, item])) };
    };

    channel.request(layoutOf(), got.answer);
    fake.step();
    const relabelled = relabel(got.done[0]!);
    channel.request(layoutOf(second, relabelled), got.answer);
    fake.step();
    const next = layoutGraph(second, 'flow', 0, relabel(local), flow);
    expect(got.done[1]).toEqual(onPage(next));
    // The worker still knows which lines it kept: it did not route the drawing afresh.
    expect(got.done[1]!.edges.map((item) => relabelled.edges.includes(item))).toEqual(
      next.edges.map((item) => local.edges.includes(item)),
    );
    channel.request({ op: 'tidy', model: first, flow, previous: relabelled }, got.answer);
    const runs = fake.runs();
    const tidy = runs.at(-1)!.job;
    const seeded = runs[1]!.job;
    expect(tidy.op === 'tidy' ? tidy.previous : undefined).toEqual({
      token: seeded.op === 'layout' ? seeded.seed?.token : undefined,
    });
  });

  it('keeps one job in the worker and only the newest waiting', () => {
    const fake = fakeWorker();
    const channel = engineOf(fake.worker).open();
    const a = answers();
    const b = answers();
    const c = answers();
    channel.request(layoutOf(first), a.answer);
    channel.request(layoutOf(second), b.answer);
    channel.request(layoutOf(second), c.answer);
    expect(fake.runs()).toHaveLength(1);
    fake.step();
    expect(fake.runs()).toHaveLength(2);
    fake.step();
    expect([a.done.length, b.done.length, c.done.length]).toEqual([1, 0, 1]);
  });

  it('drops the answer of a cancelled job and releases its layout, then sends the newest', () => {
    const fake = fakeWorker();
    const channel = engineOf(fake.worker).open();
    const stale = answers();
    const fresh = answers();
    const cancel = channel.request(layoutOf(first), stale.answer);
    cancel();
    const cancelWaiting = channel.request(layoutOf(second), answers().answer);
    cancelWaiting();
    channel.request(layoutOf(second), fresh.answer);
    fake.step();
    const [run] = fake.runs();
    expect(stale.done).toEqual([]);
    expect(fake.posted).toContainEqual({ type: 'drop', tokens: [run?.id] });
    expect(fake.runs()).toHaveLength(2);
    fake.step();
    expect(fresh.done).toHaveLength(1);
  });

  it('lets one channel go on while another waits', () => {
    const fake = fakeWorker();
    const engine = engineOf(fake.worker);
    const live = answers();
    const command = answers();
    engine.open().request(layoutOf(first), live.answer);
    engine.open().request(layoutOf(second), command.answer);
    expect(fake.runs()).toHaveLength(2);
  });

  it('reports a layout that throws', () => {
    const fake = fakeWorker();
    const channel = engineOf(fake.worker).open();
    const got = answers();
    // A seed that is not a layout: the steady placer throws on it in the worker.
    const broken = { nodes: undefined } as unknown as GraphLayout;
    channel.request(layoutOf(first, broken), got.answer);
    fake.step();
    expect(got.failed).toHaveLength(1);
    expect(got.failed[0]!.name).toBe('TypeError');
    expect(got.failed[0]!.stack).toContain('TypeError');
  });

  it('makes the layouts on the page when the worker fails to load, the one in flight and every one after', () => {
    const fake = fakeWorker();
    const channel = engineOf(fake.worker).open();
    const got = answers();
    channel.request(layoutOf(first), got.answer);
    channel.request(layoutOf(second), got.answer);
    fake.worker.onerror?.(new Event('error'));
    const local = layoutGraph(first, 'flow', 0, undefined, flow);
    expect(got.done).toEqual([local, layoutGraph(second, 'flow', 0, undefined, flow)]);
    channel.request(layoutOf(second, got.done[0]), got.answer);
    expect(got.done[2]).toEqual(layoutGraph(second, 'flow', 0, local, flow));
    expect(fake.runs()).toHaveLength(1);
  });

  it('moves no card when the worker fails after it made the seed', () => {
    const fake = fakeWorker();
    const channel = engineOf(fake.worker).open();
    const got = answers();
    channel.request(layoutOf(), got.answer);
    fake.step();
    fake.worker.onerror?.(new Event('error'));
    channel.request(layoutOf(second, got.done[0]), got.answer);
    const local = layoutGraph(
      second,
      'flow',
      0,
      layoutGraph(first, 'flow', 0, undefined, flow),
      flow,
    );
    expect(got.done[1]!.nodes).toEqual(local.nodes);
    expect(got.done[1]!.edges).toEqual(local.edges);
  });

  it('makes the layouts on the page when the worker cannot be created', () => {
    const channel = createLayoutEngine(() => {
      throw new DOMException('refused by the content security policy', 'SecurityError');
    }).open();
    const got = answers();
    channel.request(layoutOf(first), got.answer);
    expect(got.done).toEqual([layoutGraph(first, 'flow', 0, undefined, flow)]);
  });

  it.each([Infinity, -Infinity, NaN, -0])(
    'shapes nodes whose numbers are %s as the page does',
    (value) => {
      const fake = fakeWorker();
      const channel = engineOf(fake.worker).open();
      const family = (name: string, over: (index: number) => Partial<CanvasNode>) =>
        Array.from({ length: 4 }, (_, i) => ({ ...node(`${name}-${i}`), kind: name, ...over(i) }));
      const leaves = [
        ...family('fold', () => ({ fold: { stackAt: value } })),
        ...family('tier', () => ({ tier: value, fold: { stackAt: 2 } })),
        ...family('mixed', (i) => ({ tier: i < 2 ? value : 0, fold: { stackAt: 2 } })),
        ...family('step', () => ({ step: value, fold: { stackAt: 2 } })),
        ...family('hidden', () => ({ hiddenConnections: value, fold: { stackAt: 2 } })),
        ...family('findings', () => ({
          findings: { count: value, severity: 'warning' as const },
          fold: { stackAt: 2 },
        })),
      ];
      const input = {
        nodes: [node('root'), ...leaves],
        edges: leaves.map(({ id }) => link('root', id)),
      };
      const shaped: ShapedGraph[] = [];
      channel.request(
        { op: 'shape', input },
        {
          done: (result) => shaped.push(result),
          fail: (error) => {
            throw error;
          },
        },
      );
      fake.step();
      expect(shaped).toEqual([shapeGraph(input)]);
    },
  );

  it("shapes in the worker and gives back the caller's own nodes, lines and frames, with the shaper's stacks as made", () => {
    const fake = fakeWorker();
    const channel = engineOf(fake.worker).open();
    const leaves = Array.from({ length: 6 }, (_, i) => node(`leaf-${i}`));
    const groups = [{ id: 'g', label: 'Frame' }];
    const input = {
      nodes: [{ ...node('root'), groupId: 'g' }, ...leaves],
      edges: leaves.map(({ id }) => link('root', id)),
      groups,
    };
    const shaped: ShapedGraph[] = [];
    channel.request(
      { op: 'shape', input },
      {
        done: (result) => shaped.push(result),
        fail: (error) => {
          throw error;
        },
      },
    );
    fake.step();
    const [got] = shaped;
    const local = shapeGraph(input);
    expect(got).toEqual(local);
    const inputs = new Set<unknown>([...input.nodes, ...input.edges, ...groups]);
    for (const [index, item] of [...got!.nodes, ...got!.edges, ...got!.groups].entries()) {
      const mine = [...local.nodes, ...local.edges, ...local.groups][index]!;
      expect(inputs.has(item), JSON.stringify(item)).toBe(inputs.has(mine));
    }

    expect(local.nodes.some((item) => !inputs.has(item))).toBe(true);
    expect(got!.nodes.some((item) => inputs.has(item))).toBe(true);
  });

  it('keeps nothing of the job beside the places of the words: the layout before would keep the one before that, and so on', () => {
    const seed = layoutGraph(first, 'flow', 0, undefined, flow);
    const seen = new Set<unknown>();
    const visit = (value: unknown) => {
      if (typeof value !== 'object' || value === null || seen.has(value)) {
        return;
      }

      seen.add(value);
      for (const item of value instanceof Map
        ? [...value.entries()].flat()
        : value instanceof Set
          ? value
          : Object.values(value)) {
        visit(item);
      }
    };

    for (const job of [
      layoutOf(second, seed),
      { op: 'tidy', model: second, flow, previous: seed } satisfies LayoutJob,
    ]) {
      seen.clear();
      visit(wordsOfJob(job, new Float64Array(4)));
      expect(seen.has(second)).toBe(true);
      expect(seen.has(seed)).toBe(false);
      expect(seen.has(job)).toBe(false);
    }
  });

  describe('one step in each task', () => {
    /** Steps wait until the test runs them; the clock moves `cost` per reading. */
    function stepped(worker: LayoutWorker, cost: number) {
      const tasks: Array<() => void> = [];
      let clock = 0;
      const engine = createLayoutEngine(
        () => worker,
        (work) => tasks.push(work),
        () => {
          clock += cost;
          return clock;
        },
      );
      const next = () => {
        tasks.shift()!();
      };

      return { channel: engine.open(), tasks, next };
    }

    const leaves = Array.from({ length: 700 }, (_, i) => ({
      ...node(`leaf-${i}`),
      ...(i % 300 === 299 ? { fold: { stackAt: Infinity } } : undefined),
    }));
    const input = {
      nodes: [node('root'), ...leaves],
      edges: leaves.map(({ id }) => link('root', id)),
      groups: [],
    };
    const shapes = () => {
      const shaped: ShapedGraph[] = [];
      return {
        shaped,
        answer: {
          done: (result: ShapedGraph) => shaped.push(result),
          fail: (error: Error) => {
            throw error;
          },
        },
      };
    };

    it('writes many originals over several tasks, as long as each has time, and the worker shapes them as one graph', () => {
      const fake = fakeWorker();
      const { channel, tasks, next } = stepped(fake.worker, 10);
      const { shaped, answer } = shapes();
      channel.request({ op: 'shape', input }, answer);
      expect(fake.runs()).toEqual([]);
      let written = 1;
      while (tasks.length > 0) {
        next();
        written += 1;
      }

      expect(written).toBeGreaterThan(3);
      expect(fake.runs()).toHaveLength(1);
      fake.step();
      expect(shaped).toEqual([]);
      next();
      expect(shaped).toEqual([shapeGraph(input)]);
    });

    it('stops writing for a cancelled request, has the worker forget it, and sends the one that waits', () => {
      const fake = fakeWorker();
      const { channel, tasks, next } = stepped(fake.worker, 10);
      const stale = shapes();
      const fresh = shapes();
      const cancel = channel.request({ op: 'shape', input }, stale.answer);
      const small = { nodes: [node('root'), node('a')], edges: [link('root', 'a')] };
      cancel();
      channel.request({ op: 'shape', input: small }, fresh.answer);
      const [part] = fake.posted;
      while (tasks.length > 0) {
        next();
      }

      expect(fake.runs()).toHaveLength(1);
      expect(fake.posted).toContainEqual({
        type: 'drop',
        tokens: [part!.type === 'part' ? part!.id : undefined],
      });
      fake.step();
      next();
      expect(stale.shaped).toEqual([]);
      expect(fresh.shaped).toEqual([shapeGraph(small)]);
    });

    it('answers once, on the page, when the worker fails while the originals are being written', () => {
      const fake = fakeWorker();
      const { channel, tasks, next } = stepped(fake.worker, 10);
      const { shaped, answer } = shapes();
      channel.request({ op: 'shape', input }, answer);
      fake.worker.onerror?.(new Event('error'));
      // The writing that was under way stops.
      next();
      expect(tasks).toEqual([]);
      expect(shaped).toEqual([shapeGraph(input)]);
      expect(fake.runs()).toEqual([]);
    });

    it('gives an answer that has arrived once, in the task after its message, also when the worker fails or the request is cancelled in between', () => {
      const fake = fakeWorker();
      const { channel, next } = stepped(fake.worker, 0);
      const got = answers();
      channel.request(layoutOf(), got.answer);
      fake.step();
      expect(got.done).toEqual([]);
      fake.worker.onerror?.(new Event('error'));
      next();
      expect(got.done).toEqual([onPage(layoutGraph(first, 'flow', 0, undefined, flow))]);

      const other = fakeWorker();
      const second = stepped(other.worker, 0);
      const late = answers();
      const cancel = second.channel.request(layoutOf(), late.answer);
      other.step();
      cancel();
      second.next();
      expect(late.done).toEqual([]);
      expect(other.posted).toContainEqual({ type: 'drop', tokens: [other.runs()[0]!.id] });
    });
  });

  it('finds the places of the words with the layout, as the page would, for the same slots only', () => {
    const fake = fakeWorker();
    const channel = engineOf(fake.worker).open();
    const got = answers();
    const worded = buildModel(
      ['a', 'b', 'c'].map(node),
      [
        { ...link('a', 'b'), label: 'owns' },
        { ...link('a', 'c'), label: 'a longer word for a line' },
      ],
      undefined,
      false,
    );
    const slots = [
      { id: 'slot', nodeId: 'a', side: 'right' as const, label: 'No dependants here' },
    ];
    channel.request({ ...layoutOf(worded), slots }, got.answer);
    fake.step();
    const [layout] = got.done;
    const words = wordsFound(layout!, worded, undefined, slots);
    expect(words).toBeDefined();
    const sceneOf = (places?: typeof words) =>
      buildScene(
        worded,
        layout!,
        {},
        new Map(),
        String,
        slots,
        undefined,
        undefined,
        undefined,
        places,
      );
    expect(sceneOf(words)).toEqual(sceneOf());
    expect(words!.some(Number.isFinite)).toBe(true);
    expect(wordsFound(layout!, worded, undefined, undefined)).toBeUndefined();
    expect(wordsFound(layout!, first, undefined, slots)).toBeUndefined();
    expect(wordsFound(layout!, worded, new Map([['a', ['leaf']]]), slots)).toBeUndefined();
  });
});
