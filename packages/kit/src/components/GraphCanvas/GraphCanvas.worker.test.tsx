import { act, fireEvent, render, screen } from '@testing-library/react';
import { useEffect } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { GraphEngineFrame } from './engine';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import type { LayoutAnswer } from './layoutClient';
import { runJob, type EngineJob } from './layoutJob';
import { FIRST_SLICE } from './mountQueue';
import * as scenes from './scene';
import type { CanvasEdge, CanvasNode, GraphCanvasProps } from './types';

// A layout engine that answers when the test says, in any order, including an answer that arrives after its request was cancelled.
const requests = vi.hoisted(
  () =>
    [] as Array<{
      readonly job: EngineJob;
      readonly answer: LayoutAnswer;
      cancelled: boolean;
      answered: boolean;
    }>,
);
vi.mock('./layoutClient', () => ({
  layoutEngine: () => ({
    open: () => ({
      request(job: EngineJob, answer: LayoutAnswer) {
        const entry = { job, answer, cancelled: false, answered: false };
        requests.push(entry);
        return () => {
          entry.cancelled = true;
        };
      },
    }),
  }),
}));

beforeEach(() => {
  requests.length = 0;
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(500);
});

afterEach(() => {
  vi.restoreAllMocks();
});

type ReadyCanvas = Extract<GraphCanvasProps, { readonly state: 'ready' }>;
const LABEL = 'Worker graph';
const node = (id: string, over: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  label: id,
  kind: 'application',
  step: 1,
  state: 'present',
  form: 'card',
  ...over,
});
const link = (from: string, to: string): CanvasEdge => ({
  id: `${from}>${to}`,
  from,
  to,
  role: 'flow',
  state: 'present',
});
const props = (ids: readonly string[], over: Partial<ReadyCanvas> = {}): ReadyCanvas => ({
  state: 'ready',
  label: LABEL,
  layout: 'flow',
  kinds: SAMPLE_KINDS,
  nouns: SAMPLE_NOUNS,
  onSelect: vi.fn(),
  nodes: ids.map((id) => node(id)),
  edges: ids.slice(1).map((id) => link(ids[0]!, id)),
  centreId: ids[0],
  ...over,
});

const camera = (root: HTMLElement) => root.querySelector<HTMLElement>('[data-ov-camera]');
const drawn = (root: HTMLElement) =>
  Array.from(
    camera(root)?.querySelectorAll<HTMLElement>('[data-ov-form][data-ov-id]') ?? [],
    (element) => element.dataset.ovId,
  ).sort();
const boxOf = (root: HTMLElement, id: string) =>
  camera(root)!.querySelector<HTMLElement>(`[data-ov-form][data-ov-id="${id}"]`)!.style.cssText;

/** Answers a request as the worker would: with the same pure function. */
function answer(entry: (typeof requests)[number]) {
  entry.answered = true;
  act(() => {
    entry.answer.done(runJob(entry.job));
  });
}

/** Answers every live request, and the ones those answers lead to, in order: a shaping, then its layout. */
function settle() {
  for (
    let entry = requests.find((item) => !item.answered && !item.cancelled);
    entry !== undefined;
    entry = requests.find((item) => !item.answered && !item.cancelled)
  ) {
    answer(entry);
  }
}

const ops = () => requests.map(({ job }) => job.op);
const last = () => requests.at(-1)!;

describe('GraphCanvas: a flow shaped and laid out in a worker', () => {
  it('draws nothing until the answers arrive, then keeps the drawing on screen until the next one does', () => {
    const { container, rerender } = render(<GraphCanvas {...props(['hub', 'a', 'b'])} />);
    expect(drawn(container)).toEqual([]);
    expect(ops()).toEqual(['shape']);
    settle();
    expect(ops()).toEqual(['shape', 'layout']);
    expect(drawn(container)).toEqual(['a', 'b', 'hub']);
    const a = boxOf(container, 'a');

    rerender(<GraphCanvas {...props(['hub', 'a', 'b', 'c'])} />);
    expect(drawn(container)).toEqual(['a', 'b', 'hub']);
    answer(last());
    expect(drawn(container)).toEqual(['a', 'b', 'hub']);
    const update = last().job;
    expect(update.op === 'layout' && update.seed !== undefined).toBe(true);
    answer(last());
    expect(drawn(container)).toEqual(['a', 'b', 'c', 'hub']);
    expect(boxOf(container, 'a')).toBe(a);
  });

  it('draws through a feed that changes faster than a round trip, then draws the latest', () => {
    const ids = (n: number) => ['hub', ...Array.from({ length: n }, (_, i) => `n${i}`)];
    const { container, rerender } = render(<GraphCanvas {...props(ids(1))} />);
    // Each answer arrives only after the next change: by then every answer is for inputs the canvas no longer has.
    for (let n = 2; n <= 8; n += 1) {
      rerender(<GraphCanvas {...props(ids(n))} />);
      const oldest = requests.find((item) => !item.answered);
      if (oldest !== undefined) {
        answer(oldest);
      }
    }

    expect(drawn(container).length).toBeGreaterThan(0);
    expect(requests.some(({ cancelled }) => cancelled)).toBe(false);
    settle();
    expect(drawn(container)).toEqual(ids(8).sort());
  });

  it('asks with data that reaches the layout before and none before that, so that a live feed keeps only what it can still draw from', () => {
    const ids = (n: number) => ['hub', ...Array.from({ length: n }, (_, i) => `n${i}`)];
    const { rerender } = render(<GraphCanvas {...props(ids(1))} />);
    const made: unknown[] = [];
    for (let n = 2; n <= 6; n += 1) {
      rerender(<GraphCanvas {...props(ids(n))} />);
      for (
        let entry = requests.find((item) => !item.answered);
        entry !== undefined;
        entry = requests.find((item) => !item.answered)
      ) {
        const { job, answer: asked } = entry;
        entry.answered = true;
        const result = runJob(job);
        if (job.op === 'layout') {
          made.push(result);
        }

        act(() => {
          asked.done(result);
        });
      }
    }

    const reached = new Set<unknown>();
    const visit = (value: unknown) => {
      if (
        (typeof value !== 'object' && typeof value !== 'function') ||
        value === null ||
        reached.has(value)
      ) {
        return;
      }

      reached.add(value);
      for (const item of value instanceof Map
        ? [...value.entries()].flat()
        : value instanceof Set
          ? value
          : Object.values(value)) {
        visit(item);
      }
    };

    visit(requests.findLast(({ job }) => job.op === 'layout')!.job);
    expect(made.length).toBeGreaterThan(3);
    expect(made.map((layout) => reached.has(layout))).toEqual(
      made.map((_, i) => i === made.length - 2),
    );
    // A function would keep what it reads out of sight of this test.
    expect([...reached].filter((value) => typeof value === 'function')).toEqual([]);
  });

  it('cancels a sent request when the canvas no longer needs one', () => {
    const input = props(['hub', 'a']);
    const { rerender } = render(<GraphCanvas {...input} />);
    const sent = last();
    rerender(<GraphCanvas {...input} layout="rings" />);
    expect(sent.cancelled).toBe(true);
  });

  it('makes the scene of a layout in the task its answer arrives in, and draws it without making it again', () => {
    const built = vi.spyOn(scenes, 'buildScene');
    const { container } = render(<GraphCanvas {...props(['hub', 'a', 'b'])} />);
    answer(requests[0]!);
    const layout = last();
    expect(layout.job.op).toBe('layout');
    built.mockClear();
    layout.answered = true;
    let before = -1;
    act(() => {
      layout.answer.done(runJob(layout.job));
      before = built.mock.calls.length;
    });
    expect(before).toBe(1);
    expect(built).toHaveBeenCalledTimes(1);
    expect(drawn(container)).toEqual(['a', 'b', 'hub']);
  });

  it('makes the scene of a drawing with docked cards once too', () => {
    const built = vi.spyOn(scenes, 'buildScene');
    const leaves = ['d1', 'd2'];
    const input = props(['hub', 'a', ...leaves]);
    const nodes = input.nodes.map((item) =>
      leaves.includes(item.id) ? { ...item, form: 'pill' as const } : item,
    );
    const { container } = render(
      <GraphCanvas
        {...input}
        nodes={nodes}
        edges={input.edges.map((edge) => ({
          ...edge,
          role: leaves.includes(edge.to) ? ('reference' as const) : ('flow' as const),
        }))}
      />,
    );
    built.mockClear();
    settle();
    expect(camera(container)!.querySelectorAll('[data-ov-docked="hub"]')).toHaveLength(2);
    expect(built).toHaveBeenCalledTimes(1);
  });

  it('gives an update the cards and lines that did not change as they were, so that only the others are drawn again', () => {
    const frames: GraphEngineFrame[] = [];
    const engine = {
      name: 'probe',
      mount: () => ({
        render: (frame: GraphEngineFrame) => frames.push(frame),
        destroy: () => undefined,
      }),
    };
    const { rerender } = render(<GraphCanvas {...props(['hub', 'a', 'b'])} engine={engine} />);
    settle();
    const before = frames.at(-1)!.scene;
    rerender(<GraphCanvas {...props(['hub', 'a', 'b', 'c'])} engine={engine} />);
    settle();
    const after = frames.at(-1)!.scene;
    expect(after.nodes).toHaveLength(4);
    for (const old of before.nodes) {
      expect(after.nodes.find(({ id }) => id === old.id)).toBe(old);
    }

    expect(before.edges.some((old) => after.edges.includes(old))).toBe(true);
  });

  it('repaints a status without a request', () => {
    const input = props(['hub', 'a']);
    const { container, rerender } = render(<GraphCanvas {...input} />);
    settle();
    const asked = requests.length;
    rerender(
      <GraphCanvas
        {...input}
        nodes={input.nodes.map((item) =>
          item.id === 'a' ? { ...item, status: { role: 'error', label: 'Failing' } } : item,
        )}
      />,
    );
    expect(requests).toHaveLength(asked);
    expect(drawn(container)).toEqual(['a', 'hub']);
  });

  it('keeps keyboard focus on a card while the next drawing is on its way', () => {
    const { container, rerender } = render(<GraphCanvas {...props(['hub', 'a', 'b'])} />);
    settle();
    const graph = screen.getByRole('group', { name: LABEL });
    act(() => {
      graph.focus();
    });
    fireEvent.keyDown(graph, { key: 'ArrowRight' });
    const focused = () =>
      camera(container)!.querySelector<HTMLElement>('[data-ov-focused="true"]')?.dataset.ovId;
    const before = focused();
    expect(before).toBeDefined();
    rerender(<GraphCanvas {...props(['hub', 'a', 'b', 'c'])} />);
    expect(focused()).toBe(before);
    settle();
    expect(focused()).toBe(before);
  });

  it('keeps a Tidy pressed while a drawing is on its way, and tidies the drawing that arrives', () => {
    const input = props(['hub', 'a', 'b', 'c', 'd', 'e']);
    const without = (gone: readonly string[]) => ({
      nodes: input.nodes.filter(({ id }) => !gone.includes(id)),
      edges: input.edges.filter(({ to }) => !gone.includes(to)),
    });
    const { container, rerender } = render(<GraphCanvas {...input} />);
    settle();
    rerender(<GraphCanvas {...input} {...without(['b'])} />);
    settle();
    rerender(<GraphCanvas {...input} {...without(['b', 'd'])} />);
    const holed = boxOf(container, 'e');
    fireEvent.click(screen.getByRole('button', { name: 'Tidy' }));
    expect(ops()).not.toContain('tidy');
    settle();
    const tidy = requests.find(({ job }) => job.op === 'tidy')!.job;
    expect(tidy.op === 'tidy' && tidy.model.byId.has('d')).toBe(false);
    expect(tidy.op).toBe('tidy');
    expect(boxOf(container, 'e')).not.toBe(holed);
  });

  it('keeps a closed frame on screen while a drawing without one of its members is on its way', () => {
    const groups = (label: string) => [{ id: 'frame', label, collapsed: true }];
    const inFrame = (ids: readonly string[]) =>
      ['hub', ...ids].map((id) => node(id, id === 'hub' ? {} : { groupId: 'frame' }));
    const { container, rerender } = render(
      <GraphCanvas
        {...props(['hub', 'a', 'b', 'c'])}
        nodes={inFrame(['a', 'b', 'c'])}
        groups={groups('Closed')}
        onCollapse={vi.fn()}
      />,
    );
    settle();
    const summary = () =>
      camera(container)!.querySelector('[data-ov-form="summary"]')?.getAttribute('aria-label');
    const before = summary();
    expect(before).toContain('3 members');
    rerender(
      <GraphCanvas
        {...props(['hub', 'a', 'b'])}
        nodes={inFrame(['a', 'b'])}
        groups={groups('Closed')}
        onCollapse={vi.fn()}
      />,
    );
    expect(summary()).toBe(before);
    settle();
    expect(summary()).toContain('2 members');
  });

  const removals = [
    ['a plain card', [{ id: 'frame', label: 'Frame', collapsed: false }]],
    ['a member of a closed frame', [{ id: 'frame', label: 'Frame', collapsed: true }]],
  ] as const;
  /** `hub` and `a` joined by two lines that are drawn as one, and a frame of `x`, `y` and `z`. */
  const joined = (
    members: readonly string[],
    groups: ReadyCanvas['groups'],
    over: Partial<ReadyCanvas>,
  ) => {
    const base = props(['hub', 'a', ...members], {
      onCollapse: vi.fn(),
      onSelectEdge: vi.fn(),
      groups,
      ...over,
    });
    return {
      ...base,
      nodes: base.nodes.map((item) =>
        members.includes(item.id) ? { ...item, groupId: 'frame' } : item,
      ),
      edges: [...base.edges, { ...link('hub', 'a'), id: 'hub>a/2' }],
    };
  };

  it.each(removals)(
    'lists what the drawing was made from until the answer for a graph without %s arrives',
    (_, groups) => {
      const listed = () =>
        Array.from(
          document.querySelectorAll<HTMLElement>('tbody tr[data-ov-id]'),
          (row) => row.dataset.ovId,
        ).sort();
      const over = { onViewChange: vi.fn() };
      const { rerender } = render(<GraphCanvas {...joined(['x', 'y', 'z'], groups, over)} />);
      settle();
      rerender(<GraphCanvas {...joined(['x', 'y', 'z'], groups, over)} view="list" />);
      settle();
      expect(listed()).toEqual(['a', 'hub', 'x', 'y', 'z']);
      rerender(<GraphCanvas {...joined(['x', 'y'], groups, over)} view="list" />);
      expect(listed()).toEqual(['a', 'hub', 'x', 'y', 'z']);
      settle();
      expect(listed()).toEqual(['a', 'hub', 'x', 'y']);
    },
  );

  it.each(removals)(
    'keeps the chooser of a merged line open while a graph without %s is on its way',
    (_, groups) => {
      const { rerender } = render(<GraphCanvas {...joined(['x', 'y', 'z'], groups, {})} />);
      settle();
      const graph = screen.getByRole('group', { name: LABEL });
      act(() => {
        graph.focus();
      });
      const words = () =>
        screen.queryAllByRole('button', { name: /^[12]\. / }).map((button) => button.textContent);
      for (let step = 0; step < 6 && words().length === 0; step += 1) {
        fireEvent.keyDown(graph, { key: 'c' });
        fireEvent.keyDown(graph, { key: 'Enter' });
      }

      const before = words();
      expect(before).toHaveLength(2);
      rerender(<GraphCanvas {...joined(['x', 'y'], groups, {})} />);
      expect(words()).toEqual(before);
      settle();
      expect(words()).toEqual(before);
    },
  );

  it('tidies through a request and draws its answer', () => {
    const input = props(['hub', 'a', 'b', 'c', 'd']);
    const reduced = {
      nodes: input.nodes.filter(({ id }) => id !== 'b'),
      edges: input.edges.filter(({ to }) => to !== 'b'),
    };
    const { container, rerender } = render(<GraphCanvas {...input} />);
    settle();
    rerender(<GraphCanvas {...input} {...reduced} />);
    settle();
    const holed = boxOf(container, 'c');
    fireEvent.click(screen.getByRole('button', { name: 'Tidy' }));
    expect(last().job.op).toBe('tidy');
    expect(boxOf(container, 'c')).toBe(holed);
    settle();
    expect(boxOf(container, 'c')).not.toBe(holed);
    const settled = requests.length;
    rerender(<GraphCanvas {...input} {...reduced} />);
    expect(requests).toHaveLength(settled);
  });
});

describe('GraphCanvas: the mount of a flow that waits for its worker', () => {
  let width = 800;
  let read = 0;
  const reports = new Set<() => void>();
  /** The first report of the size, which a browser makes after it laid the page out. */
  const report = () => {
    act(() => {
      for (const notify of reports) {
        notify();
      }
    });
  };

  beforeEach(() => {
    width = 800;
    read = 0;
    reports.clear();
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => {
      read += 1;
      return width;
    });
    vi.stubGlobal('ResizeObserver', function ResizeObserver(notify: () => void) {
      reports.add(notify);
      return {
        observe: () => undefined,
        disconnect: () => {
          reports.delete(notify);
        },
      };
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("asks for the shape with the mount, reads no size in it, and lays out from the observer's first report", () => {
    const { container } = render(<GraphCanvas {...props(['hub', 'a', 'b'])} />);
    expect(read).toBe(0);
    expect(ops()).toEqual(['shape']);
    answer(last());
    expect(ops()).toEqual(['shape']);
    report();
    expect(ops()).toEqual(['shape', 'layout']);
    settle();
    expect(drawn(container)).toEqual(['a', 'b', 'hub']);
    expect(ops()).toEqual(['shape', 'layout']);
  });

  it.each([
    [800, true],
    [380, false],
  ])('mounts its tools once, in the form that fits %s pixels', (pixels, wide) => {
    width = pixels;
    render(<GraphCanvas {...props(['hub', 'a'])} />);
    expect(screen.queryByRole('toolbar')).toBeNull();
    report();
    expect(screen.queryByRole('button', { name: 'Zoom in' }) !== null).toBe(wide);
    const toolbar = screen.getByRole('toolbar');
    settle();
    expect(screen.getByRole('toolbar')).toBe(toolbar);
    expect(screen.queryByRole('button', { name: 'Zoom in' }) !== null).toBe(wide);
  });

  it('shows the tools of a list at once: a list has no size to wait for', () => {
    const input = props(['hub', 'a'], { onViewChange: vi.fn() });
    const { rerender } = render(<GraphCanvas {...input} view="list" />);
    expect(screen.getByRole('radio', { name: 'Graph' })).not.toBeNull();
    rerender(<GraphCanvas {...input} view="graph" />);
    report();
    expect(screen.getByRole('radio', { name: 'List' })).not.toBeNull();
  });

  it('keeps the keyboard on the canvas that had it before its first drawing', () => {
    render(<GraphCanvas {...props(['hub', 'a'])} />);
    const graph = screen.getByRole('group', { name: LABEL });
    act(() => {
      graph.focus();
    });
    report();
    settle();
    expect(document.activeElement).toBe(graph);
    fireEvent.keyDown(graph, { key: 'ArrowRight' });
    expect(graph.querySelector<HTMLElement>('[data-ov-focused="true"]')?.dataset.ovId).toBe('a');
  });

  it('mounts a first drawing in slices when it animates too: there is nothing to animate from', () => {
    const many = ['hub', ...Array.from({ length: 80 }, (_, i) => `n${String(i)}`)];
    const { container } = render(
      <GraphCanvas
        {...props(many)}
        nodes={many.map((id) => node(id, { fold: { stackAt: 50 }, kind: `kind-${id}` }))}
        animate
      />,
    );
    report();
    settle();
    expect(drawn(container)).toHaveLength(FIRST_SLICE);
  });
});

describe('GraphCanvas: the first draw from a worker', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it.each([
    ['', 500, 440, 'compact'],
    [' when that is another level of detail', 545, 460, 'compact'],
  ])(
    'is fitted to the box that is left once the footer has arrived%s',
    (_, whole, left, detail) => {
      vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockImplementation(function (
        this: HTMLElement,
      ) {
        const footer =
          this.getAttribute('aria-roledescription') === 'graph' &&
          this.closest('[data-ov-part="graph-canvas"]')?.querySelector(
            '[data-ov-part="reductions"]',
          );
        return footer ? left : whole;
      });
      const observers: Array<() => void> = [];
      vi.stubGlobal(
        'ResizeObserver',
        class {
          constructor(callback: () => void) {
            observers.push(callback);
          }

          observe() {
            return undefined;
          }

          unobserve() {
            return undefined;
          }

          disconnect() {
            return undefined;
          }
        },
      );
      // Seven leaves of one router are a stack, so the footer has a count to show; the chain below makes the height decide the fit.
      const ids = ['hub', ...Array.from({ length: 5 }, (_, i) => `a${i}`)];
      const leaves = Array.from({ length: 24 }, (_, i) =>
        node(`leaf-${i}`, { step: 2, fold: { stackAt: 100 } }),
      );
      const stacked = Array.from({ length: 7 }, (_, i) =>
        node(`s${i}`, { kind: 'host', form: undefined }),
      );
      const all = [...props(ids).nodes, ...leaves, ...stacked];
      const edges = [
        ...props(ids).edges,
        ...[...leaves, ...stacked].map(({ id }) => link('hub', id)),
      ];
      const frames = new Set<() => void>();
      vi.stubGlobal('requestAnimationFrame', (frame: () => void) => {
        frames.add(frame);
        return frame;
      });
      vi.stubGlobal('cancelAnimationFrame', (frame: () => void) => {
        frames.delete(frame);
      });
      const { container } = render(<GraphCanvas {...props(ids)} nodes={all} edges={edges} />);
      const observe = () => {
        act(() => {
          for (const notify of observers) {
            notify();
          }
        });
      };

      observe();
      settle();
      expect(container.querySelector('[data-ov-part="reductions"]')).not.toBeNull();
      // The browser runs the callbacks of the frame that shows the drawing before it paints: what they leave on the camera is what is seen first.
      expect(camera(container)!.dataset.ovZoom).toBe(whole === 500 ? 'compact' : 'full');
      let shown: string | undefined;
      let level: string | undefined;
      act(() => {
        for (const frame of [...frames]) {
          frame();
        }

        shown = camera(container)!.style.transform;
        level = camera(container)!.dataset.ovZoom;
      });
      expect(level).toBe(detail);
      observe();
      fireEvent.click(screen.getByRole('button', { name: 'Fit' }));
      expect(shown).toBe(camera(container)!.style.transform);
    },
  );
});

describe('GraphCanvas: a Tidy and a newer graph answered together', () => {
  it('draws the newer graph, and tidies that one', () => {
    const { container, rerender } = render(<GraphCanvas {...props(['hub', 'a', 'b', 'c'])} />);
    settle();
    fireEvent.click(screen.getByRole('button', { name: 'Tidy' }));
    const tidy = last();
    expect(tidy.job.op).toBe('tidy');
    const newer = props(['hub', 'a', 'b', 'd']);
    rerender(<GraphCanvas {...newer} />);
    answer(last());
    const layout = last();
    expect(layout.job.op).toBe('layout');
    act(() => {
      for (const entry of [tidy, layout]) {
        entry.answered = true;
        entry.answer.done(runJob(entry.job));
      }
    });
    expect(drawn(container)).toEqual(['a', 'b', 'd', 'hub']);
    settle();
    const tidied = requests.flatMap(({ job }) =>
      job.op === 'tidy' ? [job.model.byId.has('d')] : [],
    );
    expect(tidied).toEqual([false, true]);
    rerender(
      <GraphCanvas
        {...newer}
        nodes={newer.nodes.map((item) => ({ ...item, sublabel: 'relabelled' }))}
      />,
    );
    settle();
    expect(drawn(container)).toEqual(['a', 'b', 'd', 'hub']);
  });
});

describe('GraphCanvas: what a drawing is made again from', () => {
  it('gives a card that kept its place the hue of its kind when the kinds change with the graph', () => {
    const input = props(['hub', 'a']);
    const { container, rerender } = render(<GraphCanvas {...input} />);
    settle();
    const hue = () =>
      camera(container)!
        .querySelector('[data-ov-id="a"][data-ov-form]')
        ?.getAttribute('data-ov-hue');
    const other = hue() === 'red' ? 'green' : 'red';
    const added = props(['hub', 'a', 'b']);
    rerender(
      <GraphCanvas
        {...input}
        nodes={[...input.nodes, added.nodes[2]!]}
        edges={[...input.edges, added.edges[1]!]}
        kinds={{ ...SAMPLE_KINDS, application: { ...SAMPLE_KINDS.application!, hue: other } }}
      />,
    );
    settle();
    expect(drawn(container)).toEqual(['a', 'b', 'hub']);
    expect(hue()).toBe(other);
  });
});

describe('GraphCanvas: the banner of a flow that waits for its worker', () => {
  it.each(['top', 'bottom'] as const)(
    'mounts once at the %s, with the canvas, and keeps its state and the focus',
    (at) => {
      const mounted = vi.fn();
      function Banner() {
        useEffect(() => {
          mounted();
        }, []);
        return <input aria-label="Filter" defaultValue="" />;
      }

      const { container } = render(
        <GraphCanvas {...props(['hub', 'a'])} overlay={<Banner />} overlayAt={at} />,
      );
      const field = screen.getByRole<HTMLInputElement>('textbox', { name: 'Filter' });
      expect(field.closest('[data-ov-at]')?.getAttribute('data-ov-at')).toBe(at);
      act(() => {
        field.focus();
      });
      fireEvent.change(field, { target: { value: 'orders' } });
      settle();
      expect(drawn(container)).toEqual(['a', 'hub']);
      expect(screen.getByRole('textbox', { name: 'Filter' })).toBe(field);
      expect(field.value).toBe('orders');
      expect(document.activeElement).toBe(field);
      expect(mounted).toHaveBeenCalledTimes(1);
    },
  );
});

describe('GraphCanvas: opening a stack with a failing member while the worker has not answered', () => {
  const LEAVES = Array.from({ length: 14 }, (_, index) => `unit-${String(index).padStart(2, '0')}`);
  const failing: ReadyCanvas = props(['hub'], {
    nodes: [
      node('hub'),
      ...LEAVES.map((id, index) =>
        node(id, {
          form: undefined,
          status:
            index === 13
              ? { role: 'error', label: 'Cannot start' }
              : { role: 'healthy', label: 'Ready' },
        }),
      ),
    ],
    edges: LEAVES.map((id) => link('hub', id)),
  });
  const view = (root: HTMLElement) => camera(root)!.style.transform;
  const spoken = () =>
    screen
      .getAllByRole('status')
      .map((status) => status.textContent)
      .join(' ');

  function open() {
    const rendered = render(<GraphCanvas {...failing} />);
    settle();
    const graph = screen.getByRole('group', { name: LABEL });
    fireEvent.keyDown(graph, { key: 'n' });
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(drawn(rendered.container)).not.toContain('unit-13');
    return { ...rendered, graph };
  }

  async function arrive() {
    settle();
    await act(async () => {
      await Promise.resolve();
    });
  }

  it('moves to the failing member and says it once, when nothing else happened meanwhile', async () => {
    const { container, graph } = open();
    const before = view(container);
    expect(spoken()).not.toContain('unit-13');
    await arrive();
    expect(drawn(container)).toContain('unit-13');
    expect(view(container)).not.toBe(before);
    expect(spoken().match(/unit-13/g)).toHaveLength(1);
    expect(graph).toBeTruthy();
  });

  it.each([
    ['Home', { key: 'Home' }],
    ['a pan', { key: 'ArrowLeft', shiftKey: true }],
    ['a zoom', { key: '=', ctrlKey: true }],
    ['Fit', { key: '0', ctrlKey: true }],
  ])('leaves the camera where %s put it', async (_name, event) => {
    const { container, graph } = open();
    fireEvent.keyDown(graph, event);
    const chosen = view(container);
    await arrive();
    // The stack is drawn open, with its failing member out of the view.
    expect(drawn(container)).toContain('unit-00');
    expect(view(container)).toBe(chosen);
    expect(spoken()).not.toContain('unit-13');
  });

  it('drops the move when the keyboard leaves the drawing for a field outside it', async () => {
    const { container, graph } = open();
    const field = document.body.appendChild(document.createElement('input'));
    act(() => {
      graph.focus();
    });
    const chosen = view(container);
    act(() => {
      field.focus();
    });
    await arrive();
    expect(view(container)).toBe(chosen);
    expect(spoken()).not.toContain('unit-13');
    // The stack did open.
    expect(drawn(container).length).toBeGreaterThan(2);
    field.remove();
  });

  it('still moves to the failing member when a glide that was under way settles first', async () => {
    vi.useFakeTimers({
      toFake: [
        'Date',
        'performance',
        'setTimeout',
        'clearTimeout',
        'requestAnimationFrame',
        'cancelAnimationFrame',
      ],
    });
    const { container } = render(<GraphCanvas {...failing} animate />);
    settle();
    const graph = screen.getByRole('group', { name: LABEL });
    fireEvent.keyDown(graph, { key: 'n' });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    fireEvent.keyDown(graph, { key: '=', ctrlKey: true });
    fireEvent.keyDown(graph, { key: 'Enter' });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    await arrive();
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(drawn(container)).toContain('unit-13');
    expect(spoken()).toContain('unit-13');
    vi.useRealTimers();
  });
});
