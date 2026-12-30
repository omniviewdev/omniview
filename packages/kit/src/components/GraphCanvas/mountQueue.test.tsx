import { act, fireEvent, render, renderHook } from '@testing-library/react';
import { Profiler, type ReactNode } from 'react';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { FLOW_KINDS, SAMPLE_NOUNS, graphScenarios } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import {
  FIRST_SLICE,
  MIN_SLICE,
  MountSchedulerContext,
  UPDATE_SLICE,
  useMounted,
  type MountCard,
  type MountScheduler,
} from './mountQueue';
import type { CanvasEdge, CanvasNode } from './types';

/** Slices run only when the test says so; the clock moves `cost` per reading. A slice reads it twice for its commit and twice for the browser's layout, so it costs twice that. */
function scheduler(cost = 1) {
  const tasks = new Map<() => void, boolean>();
  let clock = 0;
  const value: MountScheduler = {
    task: (work, soon) => {
      tasks.set(work, soon);
      return () => {
        tasks.delete(work);
      };
    },
    now: () => {
      clock += cost;
      return clock;
    },
    settle: () => undefined,
  };
  /** Runs the one task that waits. */
  const next = () => {
    expect(tasks.size).toBe(1);
    const [work] = tasks.keys();
    tasks.delete(work!);
    act(() => {
      work!();
    });
  };

  /** Runs a whole slice: its commit, and unless that was the last one, the browser's layout of it. */
  const slice = () => {
    next();
    if (tasks.size > 0) {
      next();
    }
  };

  const wrapper = ({ children }: { readonly children: ReactNode }) => (
    <MountSchedulerContext.Provider value={value}>{children}</MountSchedulerContext.Provider>
  );
  /** Whether the task that waits is to run before the next frame. */
  const soon = () => [...tasks.values()];
  return { tasks, next, slice, soon, wrapper };
}

/** A row of cards 10 apart on x, from 0. */
const row = (count: number, prefix = 'n'): MountCard[] =>
  Array.from({ length: count }, (_, i) => ({
    id: `${prefix}${String(i)}`,
    x: i * 10,
    y: 0,
    box: { x0: i * 10 - 4, y0: -4, x1: i * 10 + 4, y1: 4 },
  }));

const ids = (mounted: ReadonlySet<string> | undefined) =>
  [...(mounted ?? [])].sort((a, b) => Number(a.slice(1)) - Number(b.slice(1)));
const range = (from: number, to: number) =>
  Array.from({ length: to - from }, (_, i) => `n${String(from + i)}`);
const NONE: readonly string[] = [];
const row1000 = row(1000);
const FRAMES = ['f0', 'f1', 'f2', 'f3'];

describe('the cards a drawing mounts per task', () => {
  it('mounts the slice nearest the middle of the screen first, with the pinned card, then slices sized by what the last one cost', () => {
    const { tasks, slice, wrapper } = scheduler(1);
    const cards = row(200);
    const { result } = renderHook(
      () => useMounted(cards, NONE, { x: 1000, y: 0 }, ['n0', undefined], false),
      { wrapper },
    );
    // 16 nearest x = 1000 (n92 to n107, n100 the middle) and the pinned n0.
    expect(ids(result.current.cards)).toEqual(['n0', ...range(92, 108)]);

    // Each slice takes 2 ms of the 6 ms budget, so the next is three times as large, up to the 64 of one frame: 16, 48, 64, then the last 55 of 200.
    for (const mounted of [33, 81, 145]) {
      slice();
      expect(result.current.cards?.size).toBe(mounted);
    }

    slice();
    expect(result.current.cards).toBeUndefined();
    expect(tasks.size).toBe(0);
  });

  it('mounts fewer cards in each task of a slow page, and goes on', () => {
    const { slice, wrapper } = scheduler(12);
    const cards = row(40);
    const { result } = renderHook(() => useMounted(cards, NONE, { x: 0, y: 0 }, [], false), {
      wrapper,
    });
    slice();
    expect(result.current.cards?.size).toBe(FIRST_SLICE * 2);
    slice();
    expect(result.current.cards?.size).toBe(FIRST_SLICE * 2 + MIN_SLICE);
    slice();
    expect(result.current.cards).toBeUndefined();
  });

  it.each([
    // 6 ms each: a third one would take the frame over its 12 ms.
    ['its time', 3],
    // 3 ms each: 16 and 32 cards, and 64 more would be over the 64 of a frame.
    ['its cards', 1.5],
  ])(
    'runs short slices one after the other before a frame, and waits for the frame once they have used %s',
    (_, cost) => {
      const { slice, soon, wrapper } = scheduler(cost);
      const { result } = renderHook(() => useMounted(row1000, NONE, { x: 0, y: 0 }, [], false), {
        wrapper,
      });
      // The first commit is painted before anything is added to it.
      expect(soon()).toEqual([false]);
      slice();
      expect(soon()).toEqual([true]);
      slice();
      expect(soon()).toEqual([false]);
      slice();
      expect(soon()).toEqual([cost === 3]);
      expect(result.current.cards).toBeDefined();
    },
  );

  it('mounts the frames of a sliced first drawing between its first cards and the others, and never takes one back', () => {
    const { tasks, slice, next, wrapper } = scheduler(3);
    const first = row(60);
    const { result, rerender } = renderHook(
      ({ cards, frames }) => useMounted(cards, frames, { x: 0, y: 0 }, [], false),
      { wrapper, initialProps: { cards: first, frames: FRAMES } },
    );
    expect([...result.current.frames!]).toEqual([]);
    slice();
    expect([...result.current.frames!]).toEqual(['f0']);
    expect(result.current.cards?.size).toBe(FIRST_SLICE);

    // An update between a slice's commit and its layout keeps what is mounted, and the slice goes on alone.
    next();
    rerender({ cards: [...first, ...row(2, 'm')], frames: ['e', ...FRAMES] });
    expect([...result.current.frames!]).toEqual(['f0', 'f1']);
    expect(tasks.size).toBe(1);
    next();
    for (let turn = 0; turn < 20 && tasks.size > 0; turn += 1) {
      slice();
    }

    expect(result.current).toEqual({ cards: undefined, frames: undefined });

    // A later drawing with many new cards slices those, not the frames it already has.
    rerender({ cards: [...first, ...row(UPDATE_SLICE + 1, 'o')], frames: FRAMES });
    expect(result.current.cards).toBeDefined();
    expect(result.current.frames).toBeUndefined();
  });

  it('draws a small first drawing whole, with its frames', () => {
    const { tasks, wrapper } = scheduler();
    const { result } = renderHook(
      () => useMounted(row(FIRST_SLICE), FRAMES, { x: 0, y: 0 }, [], false),
      { wrapper },
    );
    expect(result.current).toEqual({ cards: undefined, frames: undefined });
    expect(tasks.size).toBe(0);
  });

  it('keeps every mounted card through an update, and mounts a few new ones with it at once', () => {
    const { tasks, slice, wrapper } = scheduler();
    const first = row(100);
    const { result, rerender } = renderHook(
      ({ cards }) => useMounted(cards, NONE, { x: 0, y: 0 }, [], false),
      { wrapper, initialProps: { cards: first } },
    );
    expect(ids(result.current.cards)).toEqual(range(0, FIRST_SLICE));

    // An update while the drawing still mounts: what is mounted stays, the rest keeps waiting.
    rerender({ cards: [...first] });
    expect(ids(result.current.cards)).toEqual(range(0, FIRST_SLICE));
    while (tasks.size > 0) {
      slice();
    }

    expect(result.current.cards).toBeUndefined();
    rerender({ cards: [...first.slice(10), ...row(UPDATE_SLICE, 'm')] });
    expect(result.current.cards).toBeUndefined();
    expect(tasks.size).toBe(0);

    // One more than that is a first slice again, beside what is there.
    rerender({
      cards: [...first.slice(10), ...row(UPDATE_SLICE, 'm'), ...row(UPDATE_SLICE + 1, 'o')],
    });
    expect(result.current.cards?.size).toBe(first.length - 10 + UPDATE_SLICE + FIRST_SLICE);
  });

  it('mounts a whole change that animates at once, but still slices a first drawing', () => {
    const { tasks, next, wrapper } = scheduler();
    const { result, rerender } = renderHook(
      ({ cards, all }) => useMounted(cards, FRAMES, { x: 0, y: 0 }, [], all),
      { wrapper, initialProps: { cards: row(100), all: true } },
    );
    expect(result.current.cards?.size).toBe(FIRST_SLICE);
    // Also between the commit of a slice and its layout.
    next();
    rerender({ cards: row(150), all: true });
    expect(result.current).toEqual({ cards: undefined, frames: undefined });
    expect(tasks.size).toBe(0);
    // The queue it cut short works again for the next drawing that needs one.
    rerender({ cards: [...row(150), ...row(100, 'm')], all: false });
    expect(tasks.size).toBe(1);
  });

  it('still mounts every card when a commit with the same cards comes before each task', () => {
    const { tasks, wrapper } = scheduler();
    const first = row(200);
    const { result, rerender } = renderHook(
      ({ cards }) => useMounted(cards, NONE, { x: 0, y: 0 }, [], false),
      { wrapper, initialProps: { cards: first } },
    );
    for (let frame = 0; frame < 20 && result.current.cards !== undefined; frame += 1) {
      // The task asked for before this frame's commit is the one the browser runs.
      const [work] = tasks.keys();
      rerender({ cards: [...first] });
      expect(tasks.size).toBe(1);
      if (tasks.has(work!)) {
        tasks.delete(work!);
        act(() => {
          work!();
        });
      }
    }

    expect(result.current.cards).toBeUndefined();
  });

  it('mounts each slice nearest the middle of the screen as it is when the slice runs', () => {
    const { slice, wrapper } = scheduler(3);
    const cards = row(100);
    const { result, rerender } = renderHook(
      ({ centre }) => useMounted(cards, NONE, centre, [], false),
      { wrapper, initialProps: { centre: { x: 0, y: 0 } } },
    );
    expect(ids(result.current.cards)).toEqual(range(0, FIRST_SLICE));
    rerender({ centre: { x: 990, y: 0 } });
    slice();
    expect(ids(result.current.cards)).toEqual([
      ...range(0, FIRST_SLICE),
      ...range(100 - FIRST_SLICE, 100),
    ]);
  });

  it.each([0, 1])('asks for no task once it is gone, %s tasks into a slice', (done) => {
    const { tasks, next, wrapper } = scheduler();
    const { unmount } = renderHook(() => useMounted(row1000, NONE, { x: 0, y: 0 }, [], false), {
      wrapper,
    });
    for (let i = 0; i < done; i += 1) {
      next();
    }

    expect(tasks.size).toBe(1);
    unmount();
    expect(tasks.size).toBe(0);
  });
});

describe('a large flow drawn over several tasks', () => {
  beforeAll(() => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1200);
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(800);
  });

  afterAll(() => {
    vi.restoreAllMocks();
  });

  const cluster = graphScenarios.cluster60();
  const nodes = cluster.nodes.map((node) => ({ ...node, form: 'card' as const }));
  const canvasOf = (container: HTMLElement) =>
    container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
  const cardIds = (container: HTMLElement) =>
    Array.from(
      container.querySelectorAll('[data-ov-camera] [data-ov-form="card"][data-ov-id]'),
      (card) => card.getAttribute('data-ov-id')!,
    );
  const announced = (container: HTMLElement) =>
    Array.from(container.querySelectorAll('[role="status"]'), (region) => region.textContent);
  const lineIds = (container: HTMLElement) =>
    Array.from(
      container.querySelectorAll('[data-ov-camera] [data-ov-layer="edge"] > [data-ov-id]'),
      (line) => line.getAttribute('data-ov-id')!,
    );
  const lines = (container: HTMLElement) => lineIds(container).length;
  const frames = (container: HTMLElement) =>
    container.querySelectorAll('[data-ov-camera] [data-ov-part="group"]').length;
  /** The lines drawn to a card that is not. */
  const loose = (container: HTMLElement) => {
    const mounted = new Set(cardIds(container));
    const ends = new Map(cluster.edges.map(({ id, from, to }) => [id, [from, to]]));
    return lineIds(container).filter(
      (id) => ends.get(id)?.every((end) => mounted.has(end)) !== true,
    );
  };

  it("mounts the selection with the first slice, keeps the keyboard's card mounted, says nothing per slice and pans without a commit", () => {
    const { tasks, next, wrapper: Wrapper } = scheduler();
    const selected = nodes.at(-1)!.id;
    const committed = vi.fn();
    const { container } = render(
      <Wrapper>
        <Profiler id="canvas" onRender={committed}>
          <GraphCanvas
            state="ready"
            layout="flow"
            label="Cluster"
            nodes={nodes}
            edges={cluster.edges}
            groups={cluster.groups}
            kinds={FLOW_KINDS}
            nouns={SAMPLE_NOUNS}
            selectedId={selected}
            onSelect={() => undefined}
          />
        </Profiler>
      </Wrapper>,
    );
    const drawn = cardIds(container);
    expect(drawn.length).toBeGreaterThan(FIRST_SLICE);
    expect(drawn.length).toBeLessThan(nodes.length);
    expect(drawn).toContain(selected);
    expect(tasks.size).toBe(1);
    // A line waits for both of its cards.
    const firstLines = lines(container);
    expect(firstLines).toBeGreaterThan(0);

    // Every arrow lands on a card that is drawn, mounted or not before it.
    const graph = canvasOf(container);
    act(() => {
      graph.focus();
    });
    for (const key of ['ArrowRight', 'ArrowDown', 'ArrowRight', 'ArrowDown', 'ArrowRight']) {
      fireEvent.keyDown(graph, { key });
      const ring = container.querySelectorAll('[data-ov-camera] [data-ov-focused="true"]');
      expect(ring).toHaveLength(1);
    }

    // A drag moves the camera alone while cards still wait: the slice is a task of its own.
    committed.mockClear();
    const pointer = { pointerId: 1, pointerType: 'mouse', button: 0 };
    fireEvent.pointerDown(graph, { ...pointer, clientX: 5, clientY: 5 });
    fireEvent.pointerMove(graph, { ...pointer, clientX: 45, clientY: 25 });
    expect(committed).not.toHaveBeenCalled();
    fireEvent.pointerUp(graph, { ...pointer, clientX: 45, clientY: 25 });

    const said = announced(container);
    expect(frames(container)).toBe(0);
    const focused = container
      .querySelector('[data-ov-camera] [data-ov-focused="true"]')
      ?.getAttribute('data-ov-id');
    while (tasks.size > 0) {
      next();
      expect(loose(container)).toEqual([]);
      expect(
        container
          .querySelector('[data-ov-camera] [data-ov-focused="true"]')
          ?.getAttribute('data-ov-id'),
      ).toBe(focused);
    }

    expect(focused).toBeDefined();
    expect(frames(container)).toBeGreaterThan(1);

    const all = cardIds(container);
    expect(all).toHaveLength(new Set(all).size);
    expect(all).toEqual(expect.arrayContaining(drawn));
    expect(all.length).toBeGreaterThan(drawn.length);
    expect(lines(container)).toBeGreaterThan(firstLines);
    expect(announced(container)).toEqual(said);
  });

  it('shows the count of a merged line with the line, and the commands of the frames with the last frame', () => {
    const { tasks, next, wrapper: Wrapper } = scheduler();
    const ends = Array.from({ length: 40 }, (_, i) => `end-${String(i)}`);
    const card = (id: string, groupId: string): CanvasNode => ({
      id,
      label: id,
      kind: `kind-${id}`,
      step: 1,
      state: 'present',
      form: 'card',
      groupId,
      fold: { stackAt: 100 },
    });
    const input = {
      nodes: [card('hub', 'g0'), ...ends.map((id, i) => card(id, `g${String(i % 4)}`))],
      edges: ends.flatMap((to) =>
        ['1', '2'].map((n): CanvasEdge => ({
          id: `${to}/${n}`,
          from: 'hub',
          to,
          role: 'flow',
          state: 'present',
        })),
      ),
      groups: ['g0', 'g1', 'g2', 'g3'].map((id) => ({ id, label: id })),
    };
    const { container } = render(
      <Wrapper>
        <GraphCanvas
          state="ready"
          layout="flow"
          label="Merged"
          {...input}
          viewport={{ x: 0, y: 0, k: 1 }}
          kinds={FLOW_KINDS}
          nouns={SAMPLE_NOUNS}
          onSelect={() => undefined}
          onCollapse={() => undefined}
        />
      </Wrapper>,
    );
    const words = () =>
      Array.from(
        container.querySelectorAll('[data-ov-layer="edge-label"] > [data-ov-id]'),
        (word) => word.getAttribute('data-ov-id'),
      );
    const commands = () => container.querySelectorAll('[data-ov-part="frame-toggle"]').length;
    expect(words().length).toBeGreaterThan(0);
    const early = words().length;
    while (tasks.size > 0) {
      expect(words()).toEqual(lineIds(container));
      expect(commands()).toBe(frames(container) < 4 ? 0 : 4);
      next();
    }

    expect(words().length).toBeGreaterThan(early);
    expect(words()).toEqual(lineIds(container));
    expect(commands()).toBe(4);
  });
});
