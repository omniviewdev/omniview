import { act, fireEvent, render, renderHook } from '@testing-library/react';
import { Profiler, type ReactNode } from 'react';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { FLOW_KINDS, SAMPLE_NOUNS, graphScenarios } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { FIRST_SLICE, MountSchedulerContext, UPDATE_SLICE, useMountedCards, type MountCard, type MountScheduler } from './mountQueue';

/** Slices run only when the test says so; the clock moves `cost` per reading, so each slice measures that cost. */
function scheduler(cost = 2) {
  const tasks = new Set<() => void>();
  let clock = 0;
  const value: MountScheduler = {
    task: (slice) => {
      tasks.add(slice);
      return () => {
        tasks.delete(slice);
      };
    },
    now: () => {
      clock += cost;
      return clock;
    },
    settle: () => undefined,
  };
  const next = () => {
    const [slice] = tasks;
    expect(slice).toBeDefined();
    tasks.delete(slice!);
    act(() => {
      slice!();
    });
  };

  const wrapper = ({ children }: { readonly children: ReactNode }) => <MountSchedulerContext.Provider value={value}>{children}</MountSchedulerContext.Provider>;
  return { tasks, next, wrapper };
}

/** A row of cards 10 apart on x, from 0. */
const row = (count: number, prefix = 'n'): MountCard[] => Array.from({ length: count }, (_, i) => ({ id: `${prefix}${String(i)}`, x: i * 10, y: 0, box: { x0: i * 10 - 4, y0: -4, x1: i * 10 + 4, y1: 4 } }));

const ids = (mounted: ReadonlySet<string> | undefined) => [...(mounted ?? [])].sort((a, b) => Number(a.slice(1)) - Number(b.slice(1)));
const range = (from: number, to: number) => Array.from({ length: to - from }, (_, i) => `n${String(from + i)}`);

describe('the cards a drawing mounts per task', () => {
  it('mounts the slice nearest the middle of the screen first, with the pinned card, then slices sized by what the last one cost', () => {
    const { tasks, next, wrapper } = scheduler(2);
    const cards = row(200);
    const { result } = renderHook(() => useMountedCards(cards, { x: 1000, y: 0 }, ['n0', undefined], false), { wrapper });
    // 16 nearest x = 1000 (n92 to n107, n100 the middle) and the pinned n0.
    expect(ids(result.current)).toEqual(['n0', ...range(92, 108)]);
    expect(tasks.size).toBe(1);

    // Each slice takes 2 ms of the 5 ms budget, so the next is two and a half times as large: 16, 40, 100, then the last 27 of 200.
    for (const mounted of [33, 73, 173]) {
      next();
      expect(result.current?.size).toBe(mounted);
    }

    next();
    expect(result.current).toBeUndefined();
    expect(tasks.size).toBe(0);
  });

  it('keeps every mounted card through an update, and mounts a few new ones with it at once', () => {
    const { tasks, next, wrapper } = scheduler();
    const first = row(100);
    const { result, rerender } = renderHook(({ cards }) => useMountedCards(cards, { x: 0, y: 0 }, [], false), { wrapper, initialProps: { cards: first } });
    expect(ids(result.current)).toEqual(range(0, FIRST_SLICE));

    // An update while the drawing still mounts: what is mounted stays, the rest keeps waiting.
    rerender({ cards: [...first] });
    expect(ids(result.current)).toEqual(range(0, FIRST_SLICE));
    while (tasks.size > 0) {
      next();
    }

    expect(result.current).toBeUndefined();
    rerender({ cards: [...first.slice(10), ...row(UPDATE_SLICE, 'm')] });
    expect(result.current).toBeUndefined();
    expect(tasks.size).toBe(0);

    // One more than that is a first slice again, beside what is there.
    rerender({ cards: [...first.slice(10), ...row(UPDATE_SLICE, 'm'), ...row(UPDATE_SLICE + 1, 'o')] });
    expect(result.current?.size).toBe(first.length - 10 + UPDATE_SLICE + FIRST_SLICE);
  });

  it('mounts a whole change that animates at once, but still slices a first drawing', () => {
    const { tasks, wrapper } = scheduler();
    const { result, rerender } = renderHook(({ cards }) => useMountedCards(cards, { x: 0, y: 0 }, [], true), { wrapper, initialProps: { cards: row(100) } });
    expect(result.current?.size).toBe(FIRST_SLICE);
    rerender({ cards: row(150) });
    expect(result.current).toBeUndefined();
    expect(tasks.size).toBe(0);
  });

  it('still mounts every card when a commit with the same cards comes before each slice', () => {
    const { tasks, wrapper } = scheduler();
    const first = row(200);
    const { result, rerender } = renderHook(({ cards }) => useMountedCards(cards, { x: 0, y: 0 }, [], false), { wrapper, initialProps: { cards: first } });
    for (let frame = 0; frame < 20 && result.current !== undefined; frame += 1) {
      // The slice asked for before this frame's commit is the one the browser runs.
      const [slice] = tasks;
      rerender({ cards: [...first] });
      expect(tasks.size).toBe(1);
      if (tasks.has(slice!)) {
        tasks.delete(slice!);
        act(() => {
          slice!();
        });
      }
    }

    expect(result.current).toBeUndefined();
  });

  it('mounts each slice nearest the middle of the screen as it is when the slice runs', () => {
    const { next, wrapper } = scheduler(5);
    const cards = row(100);
    const { result, rerender } = renderHook(({ centre }) => useMountedCards(cards, centre, [], false), { wrapper, initialProps: { centre: { x: 0, y: 0 } } });
    expect(ids(result.current)).toEqual(range(0, FIRST_SLICE));
    rerender({ centre: { x: 990, y: 0 } });
    next();
    expect(ids(result.current)).toEqual([...range(0, FIRST_SLICE), ...range(100 - FIRST_SLICE, 100)]);
  });

  it('asks for no task once it is gone', () => {
    const { tasks, wrapper } = scheduler();
    const { unmount } = renderHook(() => useMountedCards(row(100), { x: 0, y: 0 }, [], false), { wrapper });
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
  const canvasOf = (container: HTMLElement) => container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
  const cardIds = (container: HTMLElement) => Array.from(container.querySelectorAll('[data-ov-camera] [data-ov-form="card"][data-ov-id]'), (card) => card.getAttribute('data-ov-id')!);
  const announced = (container: HTMLElement) => Array.from(container.querySelectorAll('[role="status"]'), (region) => region.textContent);
  const lines = (container: HTMLElement) => container.querySelectorAll('[data-ov-camera] [data-ov-layer="edge"] > [data-ov-id]').length;

  it('mounts the selection with the first slice, keeps the keyboard\'s card mounted, says nothing per slice and pans without a commit', () => {
    const { tasks, next, wrapper: Wrapper } = scheduler();
    const selected = nodes.at(-1)!.id;
    const committed = vi.fn();
    const { container } = render(
      <Wrapper>
        <Profiler id="canvas" onRender={committed}>
          <GraphCanvas state="ready" layout="flow" label="Cluster" nodes={nodes} edges={cluster.edges} groups={cluster.groups} kinds={FLOW_KINDS} nouns={SAMPLE_NOUNS} selectedId={selected} onSelect={() => undefined} />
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
    while (tasks.size > 0) {
      next();
    }

    const all = cardIds(container);
    expect(all).toHaveLength(new Set(all).size);
    expect(all).toEqual(expect.arrayContaining(drawn));
    expect(all.length).toBeGreaterThan(drawn.length);
    expect(lines(container)).toBeGreaterThan(firstLines);
    expect(announced(container)).toEqual(said);
  });
});
