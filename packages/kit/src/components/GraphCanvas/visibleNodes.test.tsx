import { act, fireEvent, render, renderHook, screen } from '@testing-library/react';
import { Profiler, useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { GraphRect, GraphSceneNode } from './engine';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import type { CanvasNode, GraphViewport } from './types';
import { useVisibleNodes } from './useVisibleNodes';

const node = (id: string, rest: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  label: id,
  kind: 'host',
  state: 'present',
  step: 1,
  ...rest,
});
const flow = {
  state: 'ready',
  label: 'Graph',
  layout: 'flow',
  nouns: SAMPLE_NOUNS,
  kinds: SAMPLE_KINDS,
  nodes: [node('root', { form: 'card' })],
  edges: [],
  centreId: 'root',
} as const;
const listener = () => vi.fn<(ids: readonly string[]) => void>();

function card(id: string, box: GraphRect): GraphSceneNode {
  return {
    id,
    label: id,
    form: 'card',
    box,
    x: (box.x0 + box.x1) / 2,
    y: (box.y0 + box.y1) / 2,
    radius: 0,
    centre: false,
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

type Seen = Pick<
  IntersectionObserverEntry,
  'isIntersecting' | 'intersectionRatio' | 'boundingClientRect' | 'intersectionRect'
>;

const rect = (left: number, top: number, right: number, bottom: number): DOMRectReadOnly => ({
  x: left,
  y: top,
  left,
  top,
  right,
  bottom,
  width: right - left,
  height: bottom - top,
  toJSON: () => ({}),
});

/** What the browser says of the canvas: how much of it is on screen, and where. */
const seen = (ratio: number, bounds = rect(0, 0, 100, 80), visible = bounds): Seen => ({
  isIntersecting: ratio > 0,
  intersectionRatio: ratio,
  boundingClientRect: bounds,
  intersectionRect: visible,
});

/** The browser decides when a canvas is on screen; the test says so. */
function stubExposure() {
  const disconnect = vi.fn();
  const watchers: IntersectionObserverCallback[] = [];
  vi.stubGlobal(
    'IntersectionObserver',
    class {
      observe = vi.fn();
      disconnect = disconnect;

      constructor(change: IntersectionObserverCallback) {
        watchers.push(change);
      }
    },
  );
  return {
    disconnect,
    say(entry: Seen) {
      act(() => {
        for (const change of watchers) {
          change([entry as IntersectionObserverEntry], {} as IntersectionObserver);
        }
      });
    },
  };
}

// A host that keeps what it hears. Its handler is a new function whenever that state changes, as an inline handler is.
function Host({ heard }: { readonly heard: (ids: readonly string[]) => void }) {
  const [ids, setIds] = useState<readonly string[]>([]);
  return (
    <>
      <output aria-label="Visible">{ids.join()}</output>
      <GraphCanvas
        {...flow}
        onSelect={vi.fn()}
        onVisibleNodes={(next) => {
          heard(next);
          if (next.join() !== ids.join()) {
            setIds(next);
          }
        }}
      />
    </>
  );
}

beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(500);
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('visible flow cards', () => {
  it('intersects the painted rectangles, not their centres, the settled pose or the overscan, and reports at once', () => {
    vi.useFakeTimers();
    const nodes = [
      card('z', { x0: 0, y0: 0, x1: 11, y1: 11 }),
      card('outside', { x0: 20, y0: 0, x1: 30, y1: 10 }),
      card('edge', { x0: 60, y0: 20, x1: 70, y1: 30 }),
      card('a', { x0: 59, y0: 49, x1: 75, y1: 70 }),
    ];
    const size = { width: 100, height: 80 };
    const viewport = { x: -20, y: -20, k: 2 };
    const painted = { current: viewport };
    const box = { current: document.createElement('div') };
    const send = listener();
    const { result, rerender } = renderHook(
      ({ rows, width }) => useVisibleNodes(rows, { ...size, width }, painted, viewport, send, box),
      { initialProps: { rows: nodes, width: size.width } },
    );
    expect(send).toHaveBeenCalledExactlyOnceWith(['a', 'z']);
    rerender({ rows: [...nodes].reverse(), width: size.width });
    painted.current = { ...viewport, x: -19 };
    act(() => {
      result.current();
    });
    expect(send.mock.calls).toEqual([[['a', 'z']]]);
    painted.current = { ...viewport, x: -22 };
    act(() => {
      result.current();
    });
    expect(send).toHaveBeenLastCalledWith(['a', 'edge']);
    rerender({ rows: nodes, width: 0 });
    expect(send).toHaveBeenLastCalledWith([]);
    rerender({ rows: nodes, width: 98 });
    expect(send).toHaveBeenLastCalledWith(['a']);
    expect(send).toHaveBeenCalledTimes(4);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('excludes stacks, summaries, docked leaves and non-present cards, retaining the actual owner', () => {
    const peers = ['one', 'two', 'three', 'four'].map((id) => node(id));
    const members = ['inside', 'other'].map((id) => node(id, { groupId: 'closed' }));
    const nodes = [
      ...flow.nodes,
      ...peers,
      ...members,
      node('leaf'),
      node('point', { form: 'dot' }),
      node('small', { form: 'pill' }),
      ...(['unavailable', 'unknown', 'last-seen', 'removed'] as const).map((state) =>
        node(state, { state, form: 'card' }),
      ),
    ];
    const edges = [...peers, ...members, node('leaf')].map(({ id }) => ({
      id,
      from: 'root',
      to: id,
      state: 'present' as const,
      role: id === 'leaf' ? ('reference' as const) : ('hierarchy' as const),
    }));
    const send = listener();
    const { container } = render(
      <GraphCanvas
        {...flow}
        nodes={nodes}
        edges={edges}
        groups={[{ id: 'closed', label: 'Closed', collapsed: true }]}
        onSelect={vi.fn()}
        onVisibleNodes={send}
      />,
    );
    expect(container.querySelector('[data-ov-form="stack"]')).not.toBeNull();
    expect(container.querySelector('[data-ov-form="summary"]')).not.toBeNull();
    expect(send).toHaveBeenCalledExactlyOnceWith(['root']);
  });

  it('follows a drag on the painted frame without committing React or waiting for settlement', () => {
    vi.useFakeTimers();
    const send = listener();
    const committed = vi.fn();
    const { container } = render(
      <Profiler id="graph" onRender={committed}>
        <GraphCanvas {...flow} onSelect={vi.fn()} onVisibleNodes={send} />
      </Profiler>,
    );
    const graph = container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
    const pointer = { pointerId: 1, button: 0, pointerType: 'mouse', clientY: 10 };
    fireEvent.pointerDown(graph, { ...pointer, clientX: 0 });
    committed.mockClear();
    fireEvent.pointerMove(graph, { ...pointer, clientX: 750 });
    expect(send).toHaveBeenCalledExactlyOnceWith(['root']);
    act(() => {
      vi.advanceTimersToNextFrame();
    });
    expect(send).toHaveBeenLastCalledWith([]);
    fireEvent.pointerMove(graph, { ...pointer, clientX: 10 });
    act(() => {
      vi.advanceTimersToNextFrame();
    });
    expect(send.mock.calls).toEqual([[['root']], [[]], [['root']]]);
    expect(committed).not.toHaveBeenCalled();
    fireEvent.pointerUp(graph, { ...pointer, clientX: 10 });
    expect(send).toHaveBeenCalledTimes(3);
  });

  it('registers late, releases on hide, list, history and disable, and replays on return', () => {
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
    const send = listener();
    const props = { ...flow, onSelect: vi.fn() };
    const { rerender, unmount } = render(<GraphCanvas {...props} />);
    rerender(<GraphCanvas {...props} onVisibleNodes={send} />);
    expect(send.mock.calls).toEqual([[['root']]]);
    hidden.mockReturnValue(true);
    fireEvent(document, new Event('visibilitychange'));
    expect(send.mock.calls).toEqual([[['root']], [[]]]);
    hidden.mockReturnValue(false);
    fireEvent(document, new Event('visibilitychange'));
    expect(send).toHaveBeenLastCalledWith(['root']);
    rerender(<GraphCanvas {...props} onVisibleNodes={send} view="list" />);
    expect(send).toHaveBeenLastCalledWith([]);
    rerender(<GraphCanvas {...props} onVisibleNodes={send} />);
    expect(send).toHaveBeenLastCalledWith(['root']);
    rerender(<GraphCanvas {...props} onVisibleNodes={send} time="past" />);
    expect(send).toHaveBeenLastCalledWith([]);
    rerender(<GraphCanvas {...props} onVisibleNodes={send} />);
    expect(send).toHaveBeenLastCalledWith(['root']);
    rerender(<GraphCanvas {...props} />);
    expect(send).toHaveBeenLastCalledWith([]);
    rerender(<GraphCanvas {...props} onVisibleNodes={send} />);
    expect(send).toHaveBeenLastCalledWith(['root']);
    unmount();
    expect(send).toHaveBeenLastCalledWith([]);
    expect(send).toHaveBeenCalledTimes(10);
  });

  it('names no card below full detail, where no chip is drawn, and names them again when the zoom comes back', () => {
    const send = listener();
    const props = { ...flow, onSelect: vi.fn(), onVisibleNodes: send };
    const at = (k: number): GraphViewport => ({ x: 300, y: 200, k });
    const { rerender } = render(<GraphCanvas {...props} viewport={at(1)} />);
    expect(send).toHaveBeenLastCalledWith(['root']);
    // The card is as much in view as before; the drawing at this level has no chip to read a signal for.
    rerender(<GraphCanvas {...props} viewport={at(0.4)} />);
    expect(send).toHaveBeenLastCalledWith([]);
    rerender(<GraphCanvas {...props} viewport={at(0.2)} />);
    expect(send).toHaveBeenCalledTimes(2);
    rerender(<GraphCanvas {...props} viewport={at(1)} />);
    expect(send).toHaveBeenLastCalledWith(['root']);
    expect(send).toHaveBeenCalledTimes(3);
  });

  it('draws no demand for rings, which have no cards', () => {
    const send = listener();
    render(<GraphCanvas {...flow} layout="rings" onSelect={vi.fn()} onVisibleNodes={send} />);
    expect(send).not.toHaveBeenCalled();
  });

  it('keeps one consumer through new callback functions: no release, no replay and no render loop', () => {
    const heard = listener();
    render(<Host heard={heard} />);
    expect(screen.getByLabelText('Visible').textContent).toBe('root');
    expect(heard).toHaveBeenCalledExactlyOnceWith(['root']);
  });

  it('stays silent while the browser says the canvas is off screen, as in a hidden page, and releases when it leaves', () => {
    const browser = stubExposure();
    const send = listener();
    render(<GraphCanvas {...flow} onSelect={vi.fn()} onVisibleNodes={send} />);
    expect(send).not.toHaveBeenCalled();
    browser.say(seen(1));
    expect(send).toHaveBeenCalledExactlyOnceWith(['root']);
    browser.say(seen(0));
    expect(send).toHaveBeenLastCalledWith([]);
    expect(send).toHaveBeenCalledTimes(2);
  });

  it('withholds an inactive viewport with a retained size, then samples the latest camera on exposure', () => {
    vi.useFakeTimers();
    const browser = stubExposure();
    const send = listener();
    const viewport: GraphViewport = { x: 0, y: 0, k: 1 };
    const painted = { current: viewport };
    const nodes = [
      card('first', { x0: 0, y0: 0, x1: 10, y1: 10 }),
      card('next', { x0: 100, y0: 0, x1: 110, y1: 10 }),
    ];
    const box = { current: document.createElement('div') };
    const { result, unmount } = renderHook(() =>
      useVisibleNodes(nodes, { width: 100, height: 80 }, painted, viewport, send, box),
    );
    expect(send).not.toHaveBeenCalled();
    browser.say(seen(1));
    browser.say(seen(0));
    painted.current = { x: -100, y: 0, k: 1 };
    act(() => {
      result.current();
    });
    expect(send.mock.calls).toEqual([[['first']], [[]]]);
    browser.say(seen(1));
    expect(send).toHaveBeenLastCalledWith(['next']);
    unmount();
    expect(browser.disconnect).toHaveBeenCalledOnce();
    expect(send).toHaveBeenCalledTimes(4);
    browser.say(seen(1));
    expect(send).toHaveBeenCalledTimes(4);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('reports only the share of a clipped canvas that the browser says is on screen, and follows it', () => {
    const browser = stubExposure();
    const send = listener();
    const viewport: GraphViewport = { x: 0, y: 0, k: 1 };
    const painted = { current: viewport };
    const nodes = [
      card('left', { x0: 0, y0: 0, x1: 10, y1: 10 }),
      card('middle', { x0: 40, y0: 0, x1: 50, y1: 10 }),
      card('right', { x0: 80, y0: 0, x1: 90, y1: 10 }),
    ];
    const box = { current: document.createElement('div') };
    renderHook(() =>
      useVisibleNodes(nodes, { width: 100, height: 80 }, painted, viewport, send, box),
    );
    // The canvas sits at 100 to 200 on the page, and a scroller shows half of it at a time.
    const bounds = rect(100, 0, 200, 80);
    browser.say(seen(0.5, bounds, rect(100, 0, 150, 80)));
    expect(send).toHaveBeenLastCalledWith(['left', 'middle']);
    browser.say(seen(0.5, bounds, rect(150, 0, 200, 80)));
    expect(send).toHaveBeenLastCalledWith(['right']);
    browser.say(seen(1, bounds));
    expect(send).toHaveBeenLastCalledWith(['left', 'middle', 'right']);
    // A canvas that only touches the screen shows nothing.
    browser.say({ ...seen(0, bounds, rect(100, 0, 100, 80)), isIntersecting: true });
    expect(send).toHaveBeenLastCalledWith([]);
    expect(send).toHaveBeenCalledTimes(4);
  });
});
