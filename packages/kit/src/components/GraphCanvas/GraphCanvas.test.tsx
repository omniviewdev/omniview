import { act, fireEvent, render, screen } from '@testing-library/react';
import { Profiler } from 'react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import type { GraphEngine, GraphEngineFrame, GraphEngineReport } from './engine';
import {
  SAMPLE_KINDS,
  SAMPLE_NOUNS,
  basicGraph,
  generatedGraph,
  neighbourhoodGraph,
  reachGraph,
  type SampleGraph,
} from './exampleGraphs';
import { CHAR_WIDTH, flowBox } from './geometry';
import { GraphCanvas } from './GraphCanvas';
import { layoutGraph } from './layout';
import * as layouts from './layout';
import { buildModel } from './model';
import { pathData, pathPoint } from './path';
import { graphRows } from './rows';
import { buildScene } from './scene';
import { fitContent, fitViewport, toScreen } from './viewport';
import type { CanvasEdge, CanvasNode, GraphViewport } from './types';

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
    configurable: true,
    get: () => 800,
  });
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get: () => 500,
  });
  vi.stubGlobal(
    'ResizeObserver',
    class {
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
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: false,
    media: query,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
  }));
  if (typeof window.PointerEvent === 'undefined') {
    vi.stubGlobal(
      'PointerEvent',
      class extends MouseEvent {
        readonly pointerId: number;
        readonly pointerType: string;
        constructor(type: string, init: PointerEventInit = {}) {
          super(type, init);
          this.pointerId = init.pointerId ?? 1;
          this.pointerType = init.pointerType ?? 'mouse';
        }
      },
    );
  }
});

afterEach(() => {
  vi.useRealTimers();
});

const graph = neighbourhoodGraph();
const ready = () => ({
  state: 'ready' as const,
  label: 'Graph, around checkout-api',
  nodes: graph.nodes,
  edges: graph.edges,
  kinds: SAMPLE_KINDS,
  nouns: SAMPLE_NOUNS,
  centreId: 'app',
  onSelect: vi.fn(),
});

/** An application with one connection to its settings, and three connections left out of the application. */
const small = (
  role: CanvasEdge['role'] = 'reference',
): { readonly nodes: CanvasNode[]; readonly edges: CanvasEdge[] } => ({
  nodes: [
    {
      id: 'app',
      kind: 'application',
      label: 'checkout-api',
      step: 0,
      state: 'present',
      live: true,
      hiddenConnections: 3,
    },
    {
      id: 'cfg',
      kind: 'settings',
      label: 'checkout-api-config',
      step: 1,
      state: 'present',
      live: true,
    },
  ],
  edges: [{ id: 'e1', from: 'app', to: 'cfg', label: 'uses', role, state: 'present' }],
});

const canvasOf = (container: HTMLElement): HTMLElement =>
  container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
const cameraLayer = (container: HTMLElement) =>
  canvasOf(container).querySelector<HTMLElement>('[data-ov-camera]')!;
const sceneOf = (container: HTMLElement) =>
  cameraLayer(container).querySelector<SVGSVGElement>('svg[data-ov-time]')!;
const NODE_SHAPE = ':is(g[data-ov-hue], [data-ov-form])';
const drawnIds = (container: HTMLElement): string[] =>
  [...container.querySelectorAll(`${NODE_SHAPE}[data-ov-id]`)]
    .map((shape) => shape.getAttribute('data-ov-id') ?? '')
    .sort();

/** Both the preview and the settled pose are absolute, with one uniform scale for both layers. */
function cameraOf(container: HTMLElement): GraphViewport {
  const matrix = /^matrix\(([^,]+),\s*0,\s*0,\s*\1,\s*([^,]+),\s*([^)]+)\)$/.exec(
    cameraLayer(container).style.transform,
  )!;
  return { x: Number(matrix[2]), y: Number(matrix[3]), k: Number(matrix[1]) };
}

type ScreenPoint = { readonly clientX: number; readonly clientY: number };

/** jsdom has no layout. Read the drawn dot's origin or the centre of the HTML form's box, then apply the camera. */
function screenOf(container: HTMLElement, id: string): ScreenPoint {
  const shape = cameraLayer(container).querySelector<SVGElement | HTMLElement>(
    `${NODE_SHAPE}[data-ov-id="${id}"]`,
  )!;
  let x: number;
  let y: number;
  if (shape instanceof SVGElement) {
    const own = /translate\(([^ ]+) ([^)]+)\)/.exec(shape.getAttribute('transform')!)!;
    x = Number(own[1]);
    y = Number(own[2]);
  } else {
    const px = (property: string) => Number.parseFloat(shape.style.getPropertyValue(property));
    x = px('--_x') + px('--_width') / 2;
    y = px('--_y') + px('--_height') / 2;
  }

  const { x: tx, y: ty, k } = cameraOf(container);
  return { clientX: tx + k * x, clientY: ty + k * y };
}

const press = (element: HTMLElement, point: ScreenPoint) => {
  fireEvent.pointerDown(element, { ...point, pointerId: 1, pointerType: 'mouse', button: 0 });
  fireEvent.pointerUp(element, { ...point, pointerId: 1, pointerType: 'mouse', button: 0 });
};

const zoomedAbout = (
  pose: GraphViewport,
  factor: number,
  { clientX, clientY }: ScreenPoint,
): GraphViewport => ({
  x: clientX + (pose.x - clientX) * factor,
  y: clientY + (pose.y - clientY) * factor,
  k: pose.k * factor,
});

// CSS serializes the matrix to six significant digits. Allow for rounding against raw poses, but compare retained matrices exactly.
const nearPose = ({ x, y, k }: GraphViewport) => ({
  x: expect.closeTo(x, 2),
  y: expect.closeTo(y, 2),
  k: expect.closeTo(k, 5),
});

function fakeViewportTime() {
  vi.useFakeTimers({
    toFake: ['setTimeout', 'clearTimeout', 'requestAnimationFrame', 'cancelAnimationFrame'],
  });
}

function advanceFrame() {
  act(() => {
    vi.advanceTimersToNextFrame();
  });
}

function advanceTime(ms: number) {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
}

describe('GraphCanvas', () => {
  it('draws a shape for each node in a group that is one Tab stop, named by the caller, with the drawing hidden from assistive technology', () => {
    const { container } = render(<GraphCanvas {...ready()} />);
    const group = screen.getByRole('group', { name: 'Graph, around checkout-api' });
    expect(group.getAttribute('tabindex')).toBe('0');
    expect(drawnIds(container)).toEqual(graph.nodes.map((node) => node.id).sort());
    expect(sceneOf(container).getAttribute('aria-hidden')).toBe('true');
  });

  it('holds exactly the nodes of the picture in its list, in the same order as the reading order of the layout, and every connection from both ends', () => {
    const { container, rerender } = render(<GraphCanvas {...ready()} />);
    const drawn = drawnIds(container);
    rerender(<GraphCanvas {...ready()} view="list" />);
    const rows = [...container.querySelectorAll('tbody tr')].map(
      (row) => row.getAttribute('data-ov-id') ?? '',
    );
    expect([...rows].sort()).toEqual(drawn);
    const model = buildModel(graph.nodes, graph.edges, 'app');
    expect(rows).toEqual(layoutGraph(model, 'rings', 2).nodes.map((node) => node.id));
    expect(rows).toEqual(
      graphRows({
        nodes: graph.nodes,
        edges: graph.edges,
        kinds: SAMPLE_KINDS,
        centreId: 'app',
      }).map((row) => row.node.id),
    );
    expect(container.querySelectorAll('li[data-ov-direction="out"]').length).toBe(
      graph.edges.length,
    );
    expect(container.querySelectorAll('li[data-ov-direction="in"]').length).toBe(
      graph.edges.length,
    );
  });

  it('names the things in the caller’s nouns: the list says how many there are and heads its columns with them, and the connections left out are counted in them, in the singular for one', () => {
    const nouns = {
      node: { noun: 'service', plural: 'services' },
      edge: { noun: 'dependency', plural: 'dependencies' },
    };
    const { nodes, edges } = small();
    const { container, rerender } = render(
      <GraphCanvas {...ready()} nodes={nodes} edges={edges} nouns={nouns} view="list" />,
    );
    expect(screen.getByText('2 services and 1 dependency')).toBeTruthy();
    expect(
      [...container.querySelectorAll('thead th')].map((heading) => heading.textContent),
    ).toEqual(['Service', 'Kind', 'State', 'Dependencies']);
    expect(container.querySelector('tbody tr[data-ov-id="app"]')?.textContent).toContain(
      '3 more dependencies',
    );
    rerender(
      <GraphCanvas
        {...ready()}
        nodes={nodes.map((node) => (node.id === 'app' ? { ...node, hiddenConnections: 1 } : node))}
        edges={edges}
        nouns={nouns}
        view="list"
      />,
    );
    expect(container.querySelector('tbody tr[data-ov-id="app"]')?.textContent).toContain(
      '1 more dependency',
    );
    expect(container.querySelector('tbody tr[data-ov-id="app"]')?.textContent).not.toContain(
      '1 more dependencies',
    );
    rerender(<GraphCanvas {...ready()} nodes={nodes} edges={edges} nouns={nouns} />);
    fireEvent.keyDown(canvasOf(container), { key: 'Home' });
    expect(screen.getAllByRole('status')[0]?.textContent).toContain('3 more dependencies');
  });

  it('starts the keyboard on the node read first in a flow that names no centre, and goes back to it on Home', () => {
    const { nodes, edges } = small('flow');
    const props = ready();
    const { container } = render(
      <GraphCanvas {...props} nodes={nodes} edges={edges} layout="flow" centreId={undefined} />,
    );
    const first = layoutGraph(buildModel(nodes, edges, undefined, false), 'flow', 2).nodes[0]?.id;
    expect(first).toBe('app');
    const group = canvasOf(container);
    fireEvent.keyDown(group, { key: 'Enter' });
    expect(props.onSelect).toHaveBeenCalledWith(first);
    fireEvent.keyDown(group, { key: 'Home' });
    fireEvent.keyDown(group, { key: ' ' });
    expect(props.onSelect).toHaveBeenLastCalledWith(first);
  });

  it('moves the focus with the arrow keys and says where it is in words', () => {
    const { nodes, edges } = small();
    const { container } = render(<GraphCanvas {...ready()} nodes={nodes} edges={edges} />);
    const group = canvasOf(container);
    const layout = layoutGraph(buildModel(nodes, edges, 'app'), 'rings', 2);
    const [from, to] = [layout.byId.get('app')!, layout.byId.get('cfg')!];
    const arrow =
      Math.abs(to.x - from.x) >= Math.abs(to.y - from.y)
        ? to.x > from.x
          ? 'ArrowRight'
          : 'ArrowLeft'
        : to.y > from.y
          ? 'ArrowDown'
          : 'ArrowUp';
    fireEvent.keyDown(group, { key: 'Home' });
    expect(screen.getAllByRole('status')[0]?.textContent).toContain('checkout-api');
    expect(screen.getAllByRole('status')[0]?.textContent).toContain('centre');
    fireEvent.keyDown(group, { key: arrow });
    expect(screen.getAllByRole('status')[0]?.textContent).toContain('checkout-api-config');
  });

  it('cycles the same node’s connections through an incoming edge after picking a different node’s line in List', () => {
    const { nodes, edges } = small();
    const props = {
      ...ready(),
      nodes: [
        ...nodes,
        {
          id: 'defaults',
          kind: 'settings',
          label: 'defaults',
          step: 2,
          state: 'present',
        } satisfies CanvasNode,
      ],
      edges: [
        ...edges,
        {
          id: 'e2',
          from: 'cfg',
          to: 'defaults',
          role: 'reference',
          label: 'extends',
          state: 'present',
        } satisfies CanvasEdge,
      ],
      onSelectEdge: vi.fn(),
    };
    const { container, rerender } = render(<GraphCanvas {...props} />);
    fireEvent.keyDown(canvasOf(container), { key: 'Home' });
    rerender(<GraphCanvas {...props} view="list" />);
    fireEvent.click(
      container.querySelector('li[data-ov-edge="e2"][data-ov-direction="out"] button')!,
    );
    expect(props.onSelectEdge).toHaveBeenCalledExactlyOnceWith('e2');

    rerender(<GraphCanvas {...props} selectedEdgeId="e2" />);
    const group = canvasOf(container);
    // The list moved focus from app to cfg. Following app → cfg must not move it back.
    fireEvent.keyDown(group, { key: 'c' });
    fireEvent.keyDown(group, { key: 'Enter' });
    fireEvent.keyDown(group, { key: 'c' });
    fireEvent.keyDown(group, { key: 'Enter' });
    expect(props.onSelectEdge.mock.calls).toEqual([['e2'], ['e1'], ['e2']]);
  });

  it('selects on Enter, opens on a second Enter, clears on Escape, and asks for the other view on L', () => {
    const { nodes, edges } = small();
    const props = ready();
    const onActivate = vi.fn();
    const onViewChange = vi.fn();
    const { container, rerender } = render(
      <GraphCanvas
        {...props}
        nodes={nodes}
        edges={edges}
        onActivate={onActivate}
        onViewChange={onViewChange}
      />,
    );
    const group = canvasOf(container);
    fireEvent.keyDown(group, { key: 'Enter' });
    expect(props.onSelect).toHaveBeenLastCalledWith('app');
    expect(onActivate).not.toHaveBeenCalled();
    rerender(
      <GraphCanvas
        {...props}
        nodes={nodes}
        edges={edges}
        selectedId="app"
        onActivate={onActivate}
        onViewChange={onViewChange}
      />,
    );
    fireEvent.keyDown(group, { key: 'Enter' });
    expect(onActivate).toHaveBeenCalledExactlyOnceWith('app');
    fireEvent.keyDown(group, { key: 'Escape' });
    expect(props.onSelect).toHaveBeenLastCalledWith(undefined);
    fireEvent.keyDown(group, { key: 'l' });
    expect(onViewChange).toHaveBeenCalledExactlyOnceWith('list');
  });

  it('offers Graph and List on the canvas by default when the caller controls the view', () => {
    const props = { ...ready(), ...small(), onViewChange: vi.fn() };
    const { rerender } = render(<GraphCanvas {...props} view="graph" />);
    fireEvent.click(screen.getByRole('radio', { name: 'List' }));
    expect(props.onViewChange).toHaveBeenCalledExactlyOnceWith('list');
    rerender(<GraphCanvas {...props} view="list" />);
    fireEvent.click(screen.getByRole('radio', { name: 'Graph' }));
    expect(props.onViewChange.mock.calls).toEqual([['list'], ['graph']]);
  });

  it('keeps the other tools and L in both directions when the caller places the view toggle elsewhere', () => {
    const props = {
      ...ready(),
      ...small(),
      onViewChange: vi.fn(),
      onDirectionChange: vi.fn(),
      layout: 'flow' as const,
      viewToggle: 'external' as const,
    };
    const { container, rerender } = render(<GraphCanvas {...props} view="graph" />);
    expect(screen.queryByRole('radio', { name: 'List' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Fit' })).toBeTruthy();
    fireEvent.click(screen.getByRole('radio', { name: 'Down' }));
    expect(props.onDirectionChange).toHaveBeenCalledExactlyOnceWith('down');

    fireEvent.keyDown(canvasOf(container), { key: 'l' });
    expect(props.onViewChange).toHaveBeenCalledExactlyOnceWith('list');
    rerender(<GraphCanvas {...props} view="list" />);
    expect(screen.queryByRole('radio', { name: 'Graph' })).toBeNull();
    const member = screen.getByRole('table').querySelector('tr[data-ov-id="app"] button')!;
    expect(document.activeElement).toBe(member);
    fireEvent.keyDown(member, { key: 'L' });
    expect(props.onViewChange.mock.calls).toEqual([['list'], ['graph']]);
    rerender(<GraphCanvas {...props} view="graph" />);
    expect(document.activeElement).toBe(canvasOf(container));
  });

  it('keeps a way back from the list when a flow owns its view', () => {
    const { container } = render(
      <GraphCanvas {...ready()} {...small()} layout="flow" viewToggle="external" />,
    );
    fireEvent.keyDown(canvasOf(container), { key: 'l' });
    expect(screen.getByRole('table')).toBeTruthy();
    fireEvent.click(screen.getByRole('radio', { name: 'Graph' }));
    expect(document.activeElement).toBe(canvasOf(container));
  });

  it.each([
    { from: 'graph', to: 'list' },
    { from: 'list', to: 'graph' },
  ] as const)(
    'leaves the focus where the person went when the host answers an L from $from late',
    ({ from, to }) => {
      const props = { ...ready(), ...small(), onViewChange: vi.fn() };
      const page = (view: 'graph' | 'list') => (
        <>
          <GraphCanvas {...props} view={view} />
          <button type="button">Elsewhere</button>
        </>
      );
      const { container, rerender } = render(page(from));
      const asking =
        from === 'graph' ? canvasOf(container) : screen.getByRole('table').querySelector('button')!;
      act(() => {
        asking.focus();
      });
      fireEvent.keyDown(asking, { key: 'l' });
      expect(props.onViewChange).toHaveBeenCalledExactlyOnceWith(to);

      const elsewhere = screen.getByRole('button', { name: 'Elsewhere' });
      act(() => {
        elsewhere.focus();
      });
      rerender(page(to));
      expect(screen.queryByRole('table') !== null).toBe(to === 'list');
      expect(document.activeElement).toBe(elsewhere);
    },
  );

  it('does not take Escape when nothing is selected, so a dialog round it can close', () => {
    const { nodes, edges } = small();
    const props = ready();
    const { container } = render(<GraphCanvas {...props} nodes={nodes} edges={edges} />);
    const proceeded = fireEvent.keyDown(canvasOf(container), { key: 'Escape' });
    expect(proceeded).toBe(true);
    expect(props.onSelect).not.toHaveBeenCalled();
  });

  it('asks for the connections left out of the focused node on +', () => {
    const { nodes, edges } = small();
    const onExpand = vi.fn();
    const { container } = render(
      <GraphCanvas {...ready()} nodes={nodes} edges={edges} onExpand={onExpand} />,
    );
    fireEvent.keyDown(canvasOf(container), { key: '+' });
    expect(onExpand).toHaveBeenCalledExactlyOnceWith('app');
  });

  it('selects the node that is clicked, opens one that is live on a double click, and clears the selection on the background', () => {
    const props = ready();
    const onActivate = vi.fn();
    const { container } = render(<GraphCanvas {...props} onActivate={onActivate} />);
    const group = canvasOf(container);
    press(group, screenOf(container, 'app'));
    expect(props.onSelect).toHaveBeenLastCalledWith('app');
    fireEvent.doubleClick(group, screenOf(container, 'app'));
    expect(onActivate).toHaveBeenCalledExactlyOnceWith('app');
    press(group, { clientX: 1, clientY: 1 });
    expect(props.onSelect).toHaveBeenLastCalledWith(undefined);
  });

  it('does not select when the pointer moved: that was a pan', () => {
    const props = ready();
    const { container } = render(<GraphCanvas {...props} />);
    const group = canvasOf(container);
    const at = screenOf(container, 'app');
    fireEvent.pointerDown(group, { ...at, pointerId: 1, pointerType: 'mouse', button: 0 });
    fireEvent.pointerMove(group, {
      clientX: at.clientX + 40,
      clientY: at.clientY + 10,
      pointerId: 1,
      pointerType: 'mouse',
    });
    fireEvent.pointerUp(group, {
      clientX: at.clientX + 40,
      clientY: at.clientY + 10,
      pointerId: 1,
      pointerType: 'mouse',
      button: 0,
    });
    expect(props.onSelect).not.toHaveBeenCalled();
  });

  it('coalesces a drag to one transform per frame without React commits or layouts, then keeps the final hit target', () => {
    const props = ready();
    const onViewportChange = vi.fn();
    const committed = vi.fn();
    const layout = vi.spyOn(layouts, 'layoutGraph');
    const frames = new Map<number, FrameRequestCallback>();
    const raf = vi.spyOn(window, 'requestAnimationFrame').mockImplementation((callback) => {
      frames.set(frames.size + 1, callback);
      return frames.size;
    });
    const cancel = vi.spyOn(window, 'cancelAnimationFrame').mockImplementation((id) => {
      frames.delete(id);
    });
    try {
      const { container } = render(
        <Profiler id="canvas" onRender={committed}>
          <GraphCanvas {...props} onViewportChange={onViewportChange} />
        </Profiler>,
      );
      const group = canvasOf(container);
      const at = screenOf(container, 'app');
      const pointer = { pointerId: 1, pointerType: 'mouse', button: 0 };
      fireEvent.pointerDown(group, { ...pointer, ...at });
      committed.mockClear();
      expect(layout).toHaveBeenCalled();
      layout.mockClear();
      const observer = new MutationObserver(vi.fn());
      observer.observe(group, {
        subtree: true,
        attributes: true,
        attributeFilter: ['transform', 'style'],
      });
      for (const dx of [20, 40, 60]) {
        for (const x of [dx - 4, dx]) {
          fireEvent.pointerMove(group, {
            ...pointer,
            clientX: at.clientX + x,
            clientY: at.clientY,
          });
        }

        expect(frames.size).toBe(1);
        act(() => {
          frames.get(1)!(dx);
          frames.clear();
        });
        expect(observer.takeRecords()).toHaveLength(1);
        expect(screenOf(container, 'app').clientX).toBeCloseTo(at.clientX + dx);
      }

      observer.disconnect();
      expect(committed).not.toHaveBeenCalled();
      expect(layout).not.toHaveBeenCalled();
      expect(onViewportChange).not.toHaveBeenCalled();
      fireEvent.pointerMove(group, { ...pointer, clientX: at.clientX + 80, clientY: at.clientY });
      fireEvent.pointerUp(group, pointer);
      expect(frames.size).toBe(0);
      expect(props.onSelect).not.toHaveBeenCalled();
      expect(onViewportChange).toHaveBeenCalledTimes(1);
      expect(screenOf(container, 'app').clientX).toBeCloseTo(at.clientX + 80);
      press(group, { clientX: at.clientX + 80, clientY: at.clientY });
      expect(props.onSelect).toHaveBeenCalledExactlyOnceWith('app');
    } finally {
      layout.mockRestore();
      raf.mockRestore();
      cancel.mockRestore();
    }
  });

  it('coalesces wheel bursts to one transform per frame without committing in a detail band, then cancels stale settlement on Fit', () => {
    fakeViewportTime();
    const onViewportChange = vi.fn();
    const committed = vi.fn();
    const { container } = render(
      <Profiler id="canvas" onRender={committed}>
        <GraphCanvas {...ready()} {...small()} onViewportChange={onViewportChange} />
      </Profiler>,
    );
    const group = canvasOf(container);
    const original = cameraOf(container);
    const observer = new MutationObserver(() => undefined);
    observer.observe(group, {
      subtree: true,
      attributes: true,
      attributeFilter: ['transform', 'style'],
    });
    committed.mockClear();
    let expected = original;
    try {
      for (const anchor of [
        { clientX: 300, clientY: 240 },
        { clientX: 560, clientY: 150 },
      ]) {
        for (let i = 0; i < 3; i += 1) {
          fireEvent.wheel(group, { deltaY: -25, ...anchor });
        }

        expect(observer.takeRecords()).toHaveLength(0);
        advanceFrame();
        expect(observer.takeRecords()).toHaveLength(1);
        expected = zoomedAbout(expected, 2 ** 0.15, anchor);
        expect(cameraOf(container)).toEqual(nearPose(expected));
      }
    } finally {
      observer.disconnect();
    }

    expect(committed).not.toHaveBeenCalled();
    expect(onViewportChange).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Fit and tidy' }));
    advanceTime(200);
    expect(onViewportChange).toHaveBeenCalledTimes(1);
    expect(scaleOf(container)).toBeCloseTo(original.k, 6);
  });

  it.each([
    { band: 'below', secondDelta: -50, factor: 2 ** -0.9, word: null },
    { band: 'above', secondDelta: -200, factor: 2 ** -0.6, word: 'uses' },
  ])(
    'paints and picks at the final pose when batched wheels finish $band the edge-label threshold',
    ({ secondDelta, factor, word }) => {
      fakeViewportTime();
      const props = { ...ready(), ...small(), onViewportChange: vi.fn() };
      const { container } = render(<GraphCanvas {...props} />);
      const group = canvasOf(container);
      const anchor = { clientX: 80, clientY: 60 };
      const expected = zoomedAbout(cameraOf(container), factor, anchor);
      const label = () =>
        sceneOf(container).querySelector('text[data-ov-id="e1"]')?.textContent ?? null;
      expect(label()).toBe('uses');

      act(() => {
        fireEvent.wheel(group, { deltaY: 500, ...anchor });
        fireEvent.wheel(group, { deltaY: secondDelta, ...anchor });
      });
      advanceFrame();

      // A gesture changes visibility on the camera without remounting the ring labels.
      expect(cameraLayer(container).dataset.ovHideEdgeLabels).toBe(
        word === null ? 'true' : undefined,
      );
      expect(label()).toBe('uses');
      expect(cameraOf(container)).toEqual(nearPose(expected));
      press(group, screenOf(container, 'cfg'));
      expect(props.onSelect).toHaveBeenCalledExactlyOnceWith('cfg');
      expect(props.onViewportChange).not.toHaveBeenCalled();
      advanceTime(200);
      expect(props.onViewportChange).toHaveBeenCalledExactlyOnceWith(nearPose(expected));
      expect(cameraLayer(container).dataset.ovHideEdgeLabels).toBeUndefined();
      expect(label()).toBe(word);
    },
  );

  it('keeps an unsettled zoom through the list and updates labels when a scale crosses a detail threshold', () => {
    fakeViewportTime();
    const props = { ...ready(), ...small(), onViewportChange: vi.fn() };
    const { container, rerender } = render(<GraphCanvas {...props} />);
    const group = canvasOf(container);
    const anchor = { clientX: 200, clientY: 125 };
    fireEvent.wheel(group, { deltaY: 500, ...anchor });
    advanceFrame();
    expect(cameraLayer(container).dataset.ovHideEdgeLabels).toBe('true');
    fireEvent.wheel(group, { deltaY: -200, ...anchor });
    advanceFrame();
    expect(cameraLayer(container).dataset.ovHideEdgeLabels).toBeUndefined();
    expect(sceneOf(container).querySelector('text[data-ov-id="e1"]')?.textContent).toBe('uses');
    const zoomed = zoomedAbout(cameraOf(container), 2 ** 0.01, anchor);
    fireEvent.wheel(group, { deltaY: -5, ...anchor });
    advanceFrame();
    const preview = cameraOf(container);
    expect(preview).toEqual(nearPose(zoomed));
    expect(props.onViewportChange).not.toHaveBeenCalled();

    rerender(<GraphCanvas {...props} view="list" />);
    advanceTime(200);
    expect(props.onViewportChange).toHaveBeenCalledExactlyOnceWith(nearPose(zoomed));
    rerender(<GraphCanvas {...props} view="graph" />);
    expect(cameraOf(container)).toEqual(preview);
    advanceTime(200);
    expect(props.onViewportChange).toHaveBeenCalledTimes(1);
  });

  it.each([
    { when: 'before the preview frame', deltaY: -25, factor: 2 ** 0.05, detailChange: false },
    { when: 'after a change of detail', deltaY: 500, factor: 0.5, detailChange: true },
  ])(
    'reports and retains a wheel zoom when switching to List $when',
    ({ deltaY, factor, detailChange }) => {
      fakeViewportTime();
      const props = { ...ready(), ...small(), onViewportChange: vi.fn() };
      const { container, rerender } = render(<GraphCanvas {...props} />);
      const anchor = { clientX: 200, clientY: 125 };
      const expected = zoomedAbout(cameraOf(container), factor, anchor);
      fireEvent.wheel(canvasOf(container), { deltaY, ...anchor });
      if (detailChange) {
        advanceFrame();
        expect(cameraLayer(container).dataset.ovHideEdgeLabels).toBe('true');
      }

      expect(props.onViewportChange).not.toHaveBeenCalled();
      rerender(<GraphCanvas {...props} view="list" />);
      advanceTime(200);
      expect(props.onViewportChange).toHaveBeenCalledExactlyOnceWith(nearPose(expected));
      rerender(<GraphCanvas {...props} view="graph" />);
      expect(cameraOf(container)).toEqual(nearPose(expected));
      expect(cameraLayer(container).dataset.ovHideEdgeLabels).toBeUndefined();
      expect(sceneOf(container).querySelector('text[data-ov-id="e1"]')?.textContent ?? null).toBe(
        detailChange ? null : 'uses',
      );
      advanceTime(200);
      expect(props.onViewportChange).toHaveBeenCalledTimes(1);
    },
  );

  it.each([
    { owner: 'canvas', fit: 'before', viewport: undefined },
    { owner: 'new fit', fit: 'after', viewport: undefined },
    { owner: 'caller', fit: 'before', viewport: { x: 30, y: 40, k: 2 } },
  ])(
    'reports an interrupted toolbar glide only when List retains the pose (owner: $owner)',
    ({ owner, fit, viewport }) => {
      fakeViewportTime();
      const props = { ...ready(), ...small(), animate: true, onViewportChange: vi.fn() };
      const { container, rerender } = render(<GraphCanvas {...props} fit="before" />);
      const fitted = cameraOf(container);
      fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
      advanceFrame();
      advanceFrame();
      const midway = cameraOf(container);
      expect(midway.k).toBeGreaterThan(fitted.k);
      expect(midway.k).toBeLessThan(fitted.k * 1.25);
      expect(props.onViewportChange).not.toHaveBeenCalled();

      rerender(<GraphCanvas {...props} view="list" fit={fit} viewport={viewport} />);
      if (owner === 'canvas') {
        expect(props.onViewportChange).toHaveBeenCalledExactlyOnceWith(nearPose(midway));
      }

      advanceTime(250);
      rerender(<GraphCanvas {...props} fit={fit} viewport={viewport} />);
      advanceTime(250);
      expect(cameraOf(container)).toEqual(owner === 'canvas' ? midway : (viewport ?? fitted));
      expect(props.onViewportChange).toHaveBeenCalledTimes(owner === 'canvas' ? 1 : 0);
    },
  );

  it('zooms from the wheel preview when another wheel cancels a toolbar glide before its first frame', () => {
    fakeViewportTime();
    const props = { ...ready(), ...small(), animate: true, onViewportChange: vi.fn() };
    const { container } = render(<GraphCanvas {...props} />);
    const group = canvasOf(container);
    const first = { clientX: 200, clientY: 125 };
    const second = { clientX: 360, clientY: 210 };
    const preview = zoomedAbout(cameraOf(container), 2, first);
    fireEvent.wheel(group, { ...first, deltaY: -500 });
    advanceFrame();
    expect(cameraOf(container)).toEqual(nearPose(preview));

    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    fireEvent.wheel(group, { ...second, deltaY: 500 });
    advanceFrame();
    const expected = zoomedAbout(preview, 0.5, second);
    expect(cameraOf(container)).toEqual(nearPose(expected));
    expect(props.onViewportChange).not.toHaveBeenCalled();
    advanceTime(250);
    expect(cameraOf(container)).toEqual(expected);
    expect(props.onViewportChange).toHaveBeenCalledExactlyOnceWith(expected);
  });

  it.each([
    { command: 'toolbar', animate: false },
    { command: 'keyboard', animate: true },
  ])('keeps the $command Fit after the old drag moves and releases', ({ command, animate }) => {
    fakeViewportTime();
    const props = { ...ready(), ...small(), onViewportChange: vi.fn() };
    const { container } = render(<GraphCanvas {...props} animate={animate} />);
    const group = canvasOf(container);
    const fitted = cameraOf(container);
    const at = screenOf(container, 'app');
    const pointer = { ...at, pointerId: 1, pointerType: 'mouse', button: 0 };
    fireEvent.pointerDown(group, pointer);
    fireEvent.pointerMove(group, { ...pointer, clientX: at.clientX + 72 });
    advanceFrame();
    expect(screenOf(container, 'app').clientX).toBeCloseTo(at.clientX + 72);
    fireEvent.pointerMove(group, { ...pointer, clientX: at.clientX + 90 });

    if (command === 'toolbar') {
      fireEvent.click(screen.getByRole('button', { name: 'Fit and tidy' }));
    } else {
      fireEvent.keyDown(group, { key: '0', ctrlKey: true });
    }

    expect(group.hasAttribute('data-ov-dragging')).toBe(false);
    const late = { ...pointer, clientX: at.clientX + 140 };
    fireEvent.pointerMove(group, late);
    fireEvent.pointerUp(group, late);
    advanceTime(250);
    expect(cameraOf(container)).toEqual(nearPose(fitted));
    expect(props.onViewportChange).toHaveBeenCalledExactlyOnceWith(nearPose(fitted));
    expect(props.onSelect).not.toHaveBeenCalled();
    press(group, at);
    expect(props.onSelect).toHaveBeenCalledExactlyOnceWith('app');
  });

  it('starts a two-finger pinch at the live pan and clears the drag on cancellation', () => {
    const onViewportChange = vi.fn();
    const { container } = render(<GraphCanvas {...ready()} onViewportChange={onViewportChange} />);
    const group = canvasOf(container);
    const at = screenOf(container, 'app');
    const touch = { pointerId: 1, pointerType: 'touch', clientX: 100, clientY: 100 };
    fireEvent.pointerDown(group, touch);
    fireEvent.pointerMove(group, { ...touch, clientX: 130 });
    fireEvent.pointerDown(group, { ...touch, pointerId: 2, clientX: 230 });
    fireEvent.pointerMove(group, { ...touch, pointerId: 2, clientX: 230 });
    fireEvent.pointerCancel(group, { ...touch, pointerId: 2 });
    expect(group.hasAttribute('data-ov-dragging')).toBe(false);
    expect(screenOf(container, 'app').clientX).toBeCloseTo(at.clientX + 30);
    expect(onViewportChange).toHaveBeenCalledTimes(1);
  });

  it('drops a pending camera and old pointer when a new fit key takes ownership', () => {
    fakeViewportTime();
    const props = { ...ready(), onViewportChange: vi.fn() };
    const { container, rerender } = render(<GraphCanvas {...props} fit="before" />);
    const group = canvasOf(container);
    const at = screenOf(container, 'app');
    const point = { pointerId: 1, pointerType: 'mouse', button: 0, clientX: 100, clientY: 100 };
    fireEvent.pointerDown(group, point);
    fireEvent.pointerMove(group, { ...point, clientX: 174 });
    rerender(<GraphCanvas {...props} fit="after" />);
    fireEvent.pointerUp(group, point);
    advanceFrame();
    expect(group.hasAttribute('data-ov-dragging')).toBe(false);
    expect(screenOf(container, 'app')).toEqual(at);
    expect(props.onViewportChange).not.toHaveBeenCalled();
  });

  it('ignores the rest of a WebKit pinch after a fit key reset but accepts a fresh pinch', () => {
    fakeViewportTime();
    const props = { ...ready(), ...small(), onViewportChange: vi.fn() };
    const { container, rerender } = render(<GraphCanvas {...props} fit="before" />);
    const anchor = { clientX: 280, clientY: 170 };
    const pinch = (type: 'gesturestart' | 'gesturechange' | 'gestureend', scale: number) => {
      fireEvent(
        canvasOf(container),
        Object.assign(new MouseEvent(type, { bubbles: true, cancelable: true, ...anchor }), {
          scale,
        }),
      );
    };

    const fitted = cameraOf(container);
    pinch('gesturestart', 1);
    pinch('gesturechange', 1.4);
    advanceFrame();
    expect(cameraOf(container)).toEqual(nearPose(zoomedAbout(fitted, 1.4, anchor)));
    expect(props.onViewportChange).not.toHaveBeenCalled();

    rerender(<GraphCanvas {...props} fit="after" />);
    pinch('gesturechange', 1.8);
    advanceFrame();
    expect(cameraOf(container)).toEqual(fitted);
    pinch('gestureend', 1.8);
    advanceTime(200);
    expect(cameraOf(container)).toEqual(fitted);
    expect(props.onViewportChange).not.toHaveBeenCalled();

    pinch('gesturestart', 1);
    pinch('gesturechange', 1.25);
    advanceFrame();
    const expected = zoomedAbout(fitted, 1.25, anchor);
    expect(cameraOf(container)).toEqual(nearPose(expected));
    pinch('gestureend', 1.25);
    advanceTime(200);
    expect(props.onViewportChange).toHaveBeenCalledExactlyOnceWith(nearPose(expected));
  });

  it('reports the viewport on every change when the caller keeps it, zooming about the pointer', () => {
    const onViewportChange = vi.fn();
    const { container } = render(
      <GraphCanvas
        {...ready()}
        viewport={{ x: 0, y: 0, k: 1 }}
        onViewportChange={onViewportChange}
      />,
    );
    fireEvent.wheel(canvasOf(container), { deltaY: -100, clientX: 400, clientY: 250 });
    expect(onViewportChange).toHaveBeenCalledTimes(1);
    expect(onViewportChange.mock.calls[0]?.[0].k).toBeGreaterThan(1);
  });

  it('leaves the wheel to the page it stands in, and zooms by a pinch or with Command', () => {
    fakeViewportTime();
    const onViewportChange = vi.fn();
    const { container } = render(
      <GraphCanvas {...ready()} wheel="page" onViewportChange={onViewportChange} />,
    );
    const group = canvasOf(container);
    const turn = { deltaY: -100, clientX: 400, clientY: 250 };
    // What a listener does not cancel, the page scrolls by.
    expect(fireEvent.wheel(group, turn)).toBe(true);
    advanceTime(150);
    expect(onViewportChange).not.toHaveBeenCalled();
    for (const held of [{ metaKey: true }, { ctrlKey: true }]) {
      expect(fireEvent.wheel(group, { ...turn, ...held })).toBe(false);
      advanceTime(150);
    }

    expect(onViewportChange).toHaveBeenCalledTimes(2);
  });

  it('reports a wheel zoom once, after the wheel has been still', () => {
    fakeViewportTime();
    const onViewportChange = vi.fn();
    const { container } = render(<GraphCanvas {...ready()} onViewportChange={onViewportChange} />);
    const group = canvasOf(container);
    fireEvent.wheel(group, { deltaY: -100, clientX: 400, clientY: 250 });
    fireEvent.wheel(group, { deltaY: -100, clientX: 400, clientY: 250 });
    expect(onViewportChange).not.toHaveBeenCalled();
    advanceTime(150);
    expect(onViewportChange).toHaveBeenCalledTimes(1);
  });

  it('moves the viewport at once when reduced motion is asked for, and over frames otherwise', () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const frames: FrameRequestCallback[] = [];
    vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) =>
      frames.push(callback),
    );
    vi.stubGlobal('cancelAnimationFrame', () => undefined);
    const onViewportChange = vi.fn();
    const { rerender } = render(
      <GraphCanvas {...ready()} animate onViewportChange={onViewportChange} />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    expect(onViewportChange).not.toHaveBeenCalled();
    act(() => {
      frames.shift()?.(0);
    });
    act(() => {
      frames.shift()?.(1000);
    });
    expect(onViewportChange).not.toHaveBeenCalled();
    advanceTime(0);
    expect(onViewportChange).toHaveBeenCalledTimes(1);
    vi.stubGlobal('matchMedia', (query: string) => ({
      matches: true,
      media: query,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
    rerender(<GraphCanvas {...ready()} animate onViewportChange={onViewportChange} />);
    fireEvent.click(screen.getByRole('button', { name: 'Zoom out' }));
    expect(onViewportChange).toHaveBeenCalledTimes(2);
    vi.unstubAllGlobals();
  });

  it('lets the window override the system motion preference in either direction when zooming', () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const root = document.documentElement;
    const previous = root.dataset.ovMotion;
    const frames: FrameRequestCallback[] = [];
    const onViewportChange = vi.fn();
    vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) =>
      frames.push(callback),
    );
    vi.stubGlobal('cancelAnimationFrame', () => undefined);
    try {
      root.dataset.ovMotion = 'reduced';
      vi.stubGlobal('matchMedia', () => ({ matches: false }));
      render(<GraphCanvas {...ready()} animate onViewportChange={onViewportChange} />);
      fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
      expect(onViewportChange).toHaveBeenCalledTimes(1);

      root.dataset.ovMotion = 'normal';
      vi.stubGlobal('matchMedia', () => ({ matches: true }));
      fireEvent.click(screen.getByRole('button', { name: 'Zoom out' }));
      expect(onViewportChange).toHaveBeenCalledTimes(1);
      act(() => {
        frames.shift()?.(0);
        frames.shift()?.(1000);
      });
      expect(onViewportChange).toHaveBeenCalledTimes(1);
      advanceTime(0);
      expect(onViewportChange).toHaveBeenCalledTimes(2);
    } finally {
      if (previous === undefined) {
        delete root.dataset.ovMotion;
      } else {
        root.dataset.ovMotion = previous;
      }

      vi.unstubAllGlobals();
    }
  });

  it.each([
    { handover: 'the list', change: { view: 'list' } },
    {
      handover: 'an engine',
      change: {
        engine: {
          name: 'test',
          input: 'engine',
          mount: () => ({ render: () => undefined, destroy: () => undefined }),
        } satisfies GraphEngine,
      },
    },
  ] as const)(
    'reports once a glide that arrived and was handed to $handover before it settled',
    ({ change }) => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
      const frames: FrameRequestCallback[] = [];
      vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) =>
        frames.push(callback),
      );
      vi.stubGlobal('cancelAnimationFrame', () => undefined);
      const props = { ...ready(), ...small(), animate: true, onViewportChange: vi.fn() };
      try {
        const { rerender } = render(<GraphCanvas {...props} />);
        fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
        act(() => {
          frames.shift()?.(0);
        });
        act(() => {
          frames.shift()?.(1000);
        });
        expect(props.onViewportChange).not.toHaveBeenCalled();

        rerender(<GraphCanvas {...props} {...change} />);
        expect(props.onViewportChange).toHaveBeenCalledTimes(1);
        advanceTime(0);
        expect(props.onViewportChange).toHaveBeenCalledTimes(1);
      } finally {
        vi.unstubAllGlobals();
      }
    },
  );

  it('shows the key from a button and the banners the caller passes', () => {
    render(
      <GraphCanvas
        {...ready()}
        legend={{ title: 'Key', entries: [{ kind: 'node', state: 'removed', label: 'Removed' }] }}
        overlay={<p>Showing 24 Oct</p>}
        overlayAt="bottom"
      />,
    );
    expect(screen.queryByText('Removed')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Key' }));
    expect(screen.getByText('Removed')).toBeTruthy();
    expect(screen.getByText('Showing 24 Oct').parentElement?.getAttribute('data-ov-at')).toBe(
      'bottom',
    );
  });

  it('is busy while loading and draws the grey shapes only after a quarter of a second', () => {
    vi.useFakeTimers();
    const { container } = render(<GraphCanvas state="loading" label="Graph, loading" />);
    expect(screen.getByRole('group', { name: 'Graph, loading' }).getAttribute('aria-busy')).toBe(
      'true',
    );
    const before = container.querySelectorAll('svg').length;
    act(() => {
      vi.advanceTimersByTime(250);
    });
    expect(container.querySelectorAll('svg').length).toBe(before + 1);
  });

  it('replaces the canvas with the error, and retries on the button', () => {
    const onRetry = vi.fn();
    render(
      <GraphCanvas
        state="failed"
        label="Graph"
        message="The service did not answer."
        onRetry={onRetry}
      />,
    );
    expect(screen.getByRole('alert').textContent).toContain('The service did not answer.');
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it('says the part has nothing to show only when it is told it is empty', () => {
    render(
      <GraphCanvas
        state="empty"
        label="Graph"
        title="Nothing is connected yet"
        hint="Nothing is connected."
      />,
    );
    expect(screen.getByText('Nothing is connected yet')).toBeTruthy();
  });

  it('is a glyph, a title and one action when it has no sentence', () => {
    const onSelect = vi.fn();
    render(
      <GraphCanvas
        state="empty"
        label="Graph"
        icon="history"
        title="History starts Dec 4"
        action={{ label: 'Go to start', onSelect }}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Go to start' }));
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(screen.getByText('History starts Dec 4')).toBeTruthy();
  });

  it('takes no className or style, and passes data attributes through', () => {
    // @ts-expect-error the props are closed: there is no className
    render(<GraphCanvas {...ready()} className="x" />);
    const { container } = render(<GraphCanvas {...ready()} data-testid="canvas" />);
    expect(container.querySelector('[data-testid="canvas"]')).not.toBeNull();
  });
});

describe('GraphCanvas with a drawing engine', () => {
  const frames: GraphEngineFrame[] = [];
  let report: GraphEngineReport | undefined;
  const destroyed = vi.fn();
  const engine = (input?: 'part' | 'engine'): GraphEngine => ({
    name: 'test',
    input,
    mount: (host) => {
      report = host.report;
      return {
        render: (frame) => {
          frames.push(frame);
        },
        destroy: destroyed,
      };
    },
  });

  it('gives the engine the scene and the theme, and draws no shapes itself while it works', () => {
    frames.length = 0;
    const { container, unmount } = render(<GraphCanvas {...ready()} engine={engine()} />);
    expect(frames.at(-1)?.scene.nodes.length).toBe(graph.nodes.length);
    const lines = frames.at(-1)!.scene.edges;
    expect(lines).toHaveLength(graph.edges.length);
    for (const { path } of lines) {
      expect(path.kind).toBe('straight');
      expect(path.points).toHaveLength(2);
    }

    expect(frames.at(-1)?.palette).toBeDefined();
    expect(drawnIds(container)).toEqual([]);
    expect(container.querySelector('[data-ov-camera]')).toBeNull();
    unmount();
    expect(destroyed).toHaveBeenCalledTimes(1);
  });

  it('draws and picks the engine’s flow path in SVG, revealing its label on hover or selection', () => {
    const props = { ...ready(), ...small('flow'), layout: 'flow' as const, onSelectEdge: vi.fn() };
    const { container, rerender } = render(<GraphCanvas {...props} engine={engine()} />);
    const line = frames.at(-1)!.scene.edges.at(0)!;
    expect(line.path.kind).toBe('elbow');
    expect(line.labelled).toBe(false);

    rerender(<GraphCanvas {...props} />);
    const group = canvasOf(container);
    const label = () => sceneOf(container).querySelector('text[data-ov-id="e1"]');
    expect(drawnIds(container)).toEqual(['app', 'cfg']);
    expect(sceneOf(container).querySelector('g[data-ov-id="e1"] path')?.getAttribute('d')).toBe(
      pathData(line.path),
    );
    expect(label()).toBeNull();
    const { x, y } = toScreen(cameraOf(container), pathPoint(line.path, 0.5));
    const point = { clientX: x, clientY: y };
    fireEvent.pointerMove(group, { ...point, pointerId: 1, pointerType: 'mouse' });
    expect(label()?.textContent).toBe('uses');
    press(group, point);
    expect(props.onSelectEdge).toHaveBeenCalledExactlyOnceWith('e1');
    fireEvent.pointerLeave(group, { pointerType: 'mouse' });
    expect(label()).toBeNull();
    rerender(<GraphCanvas {...props} selectedId="app" />);
    expect(group.querySelector('svg g[data-ov-id="e1"]')?.getAttribute('data-ov-selected')).toBe(
      'true',
    );
    expect(label()).toBeNull();
    rerender(<GraphCanvas {...props} selectedEdgeId="e1" />);
    expect(label()?.textContent).toBe('uses');
  });

  it('updates the count on the engine path as parallel flow connections join and leave', () => {
    const props = { ...ready(), ...small('flow'), layout: 'flow' as const, engine: engine() };
    const { container, rerender } = render(<GraphCanvas {...props} />);
    const before = frames.at(-1)!.scene.edges.at(0)!;
    const edges = [...props.edges, { ...props.edges.at(0)!, id: 'e2' }];
    rerender(<GraphCanvas {...props} edges={edges} />);
    const merged = frames.at(-1)!.scene.edges;
    expect(merged).toHaveLength(1);
    const line = merged.at(0)!;
    expect(line.path.count).toBe(2);
    expect(before.path.count ?? 1).toBe(1);

    // At full detail the count stands alone until hover reveals the relationship.
    rerender(
      <GraphCanvas {...props} engine={undefined} edges={edges} viewport={{ x: 0, y: 0, k: 1 }} />,
    );
    const label = () => sceneOf(container).querySelector(`text[data-ov-id="${line.id}"]`);
    expect(label()?.textContent).toBe('×2');
    expect(screen.queryByText(/^uses/)).toBeNull();
    const { x, y } = pathPoint(line.path, 0.5);
    fireEvent.pointerMove(canvasOf(container), {
      clientX: x,
      clientY: y,
      pointerId: 1,
      pointerType: 'mouse',
    });
    expect(label()?.textContent).toBe('uses ×2');

    // The same fold with new words: the word stays only while it is true of both.
    const worded = (word: string) =>
      edges.map((edge) => (edge.id === 'e2' ? { ...edge, label: word } : edge));
    rerender(
      <GraphCanvas
        {...props}
        engine={undefined}
        edges={worded('owns')}
        viewport={{ x: 0, y: 0, k: 1 }}
      />,
    );
    expect(label()?.textContent).toBe('×2');
    rerender(
      <GraphCanvas
        {...props}
        engine={undefined}
        edges={worded('uses')}
        viewport={{ x: 0, y: 0, k: 1 }}
      />,
    );
    expect(label()?.textContent).toBe('uses ×2');

    // Compact flow leaves one unlabelled line and still reports the reduction.
    rerender(
      <GraphCanvas {...props} engine={undefined} edges={edges} viewport={{ x: 0, y: 0, k: 0.5 }} />,
    );
    const paths = sceneOf(container).querySelectorAll('g[data-ov-id] path');
    expect(paths).toHaveLength(1);
    expect(paths[0]?.getAttribute('d')).toBe(pathData(line.path));
    expect(label()).toBeNull();
    expect(screen.queryByText(/^uses/)).toBeNull();
    expect(container.querySelector('[data-ov-part="reductions"]')?.textContent).toContain(
      '1 connection merged',
    );

    rerender(<GraphCanvas {...props} />);
    expect(frames.at(-1)!.scene.edges.at(0)!.path.count ?? 1).toBe(1);
    expect(line.path.count).toBe(2);
  });

  it('still renders intermediate drag frames for a host engine using canvas input', () => {
    fakeViewportTime();
    const { container } = render(<GraphCanvas {...ready()} engine={engine('part')} />);
    const group = canvasOf(container);
    const start = frames.at(-1)!.viewport;
    const point = { pointerId: 1, pointerType: 'mouse', button: 0, clientX: 100, clientY: 100 };
    fireEvent.pointerDown(group, point);
    fireEvent.pointerMove(group, { ...point, clientY: 130 });
    advanceFrame();
    expect(frames.at(-1)!.viewport).toEqual({ ...start, y: start.y + 30 });
    fireEvent.pointerCancel(group, point);
  });

  it('keeps earlier engine frames intact as different nodes change and overlays are replaced', () => {
    const { nodes, edges } = small();
    const input = { ...ready(), edges, engine: engine() };
    const { rerender } = render(<GraphCanvas {...input} nodes={nodes} />);
    const before = frames.at(-1)!.scene;
    const working: CanvasNode = { ...nodes.at(1)!, activity: 'progress' };
    rerender(<GraphCanvas {...input} nodes={[nodes.at(0)!, working]} edges={[...edges]} />);
    const during = frames.at(-1)!.scene;
    expect(during.nodes.find((node) => node.id === 'cfg')?.activity).toBe('progress');

    const done: CanvasNode = { ...nodes.at(0)!, activity: 'healthy', mark: 'added', dimmed: true };
    rerender(<GraphCanvas {...input} nodes={[done, working]} selectedId="cfg" />);
    expect(frames.at(-1)?.selectedId).toBe('cfg');
    expect(frames.at(-1)?.scene.nodes.find((node) => node.id === 'app')).toMatchObject({
      activity: 'healthy',
      mark: 'added',
      dimmed: true,
    });
    expect(during.nodes.find((node) => node.id === 'app')?.activity).toBeUndefined();
    expect(before.nodes.find((node) => node.id === 'cfg')?.activity).toBeUndefined();

    rerender(
      <GraphCanvas
        {...input}
        nodes={[done, working]}
        slots={[{ id: 'empty', nodeId: 'cfg', side: 'right', label: 'No output' }]}
        ringLabels={{ 1: 'Nearby' }}
      />,
    );
    const after = frames.at(-1)!.scene;
    expect(after.slots[0]?.label).toBe('No output');
    expect(after.rings[0]?.label).toBe('Nearby');
    expect(after.nodes.find((node) => node.id === 'cfg')?.activity).toBe('progress');
  });

  it('paints an open engine with the graph roles when its theme is revised', async () => {
    const root = document.documentElement;
    const previousRevision = root.dataset.ovThemeRevision;
    const sheet = document.createElement('style');
    const publish = (edge: string) => {
      sheet.textContent = `
        [data-ov-engine="test"] {
          --ov-graph-canvas: #14202b;
          --ov-graph-canvas-past: #212639;
          --ov-graph-edge: ${edge};
          --ov-graph-edge-weak: #62778d;
          --ov-graph-ring: #eaba7b;
          --ov-graph-selected: #f2aad7;
          --ov-status-healthy: #87d5a2;
          --ov-status-healthy-tint: #183529;
          --ov-status-error: #ff91a4;
          --ov-status-error-tint: #3b2329;
          --ov-status-attention: #ffd182;
          --ov-status-attention-tint: #382d19;
          --ov-data-blue: #73beff;
          --ov-data-green: #58db99;
          --ov-data-amber: #f6ca61;
          --ov-data-red: #f17988;
          --ov-data-purple: #bc9cf5;
          --ov-data-cyan: #66d6df;
          --ov-data-gray: #aebdc9;
          --ov-tint-blue: #25374b;
        }
      `;
    };

    publish('#8eacc8');
    document.head.append(sheet);
    try {
      frames.length = 0;
      const props = { ...ready(), engine: engine() };
      const { container, rerender, unmount } = render(<GraphCanvas {...props} />);
      expect(frames.at(-1)?.palette).toMatchObject({
        background: '#14202b',
        edge: '#8eacc8',
        edgeWeak: '#62778d',
        ring: '#eaba7b',
        accent: '#f2aad7',
        success: '#87d5a2',
        successFill: '#183529',
        error: '#ff91a4',
        errorFill: '#3b2329',
        warning: '#ffd182',
        warningFill: '#382d19',
        hues: {
          blue: { ink: '#73beff', tint: '#25374b' },
          green: { ink: '#58db99' },
          amber: { ink: '#f6ca61' },
          red: { ink: '#f17988' },
          purple: { ink: '#bc9cf5' },
          cyan: { ink: '#66d6df' },
          gray: { ink: '#aebdc9' },
        },
      });

      const box = container.querySelector('[data-ov-engine="test"]');
      await act(async () => {
        publish('#6a91af');
        root.dataset.ovThemeRevision = previousRevision === '1' ? '2' : '1';
      });
      expect(frames.at(-1)?.palette.edge).toBe('#6a91af');
      expect(container.querySelector('[data-ov-engine="test"]')).toBe(box);

      const beforePast = frames.length;
      rerender(<GraphCanvas {...props} time="past" />);
      expect(new Set(frames.slice(beforePast).map(({ palette }) => palette.background))).toEqual(
        new Set(['#212639']),
      );
      unmount();
    } finally {
      sheet.remove();
      if (previousRevision === undefined) {
        delete root.dataset.ovThemeRevision;
      } else {
        root.dataset.ovThemeRevision = previousRevision;
      }
    }
  });

  it('draws the graph itself, and says why once, when the engine cannot start', () => {
    const onEngineFailure = vi.fn();
    const broken: GraphEngine = {
      name: 'broken',
      mount: () => {
        throw new Error('no context');
      },
    };
    const { container } = render(
      <GraphCanvas {...ready()} engine={broken} onEngineFailure={onEngineFailure} />,
    );
    expect(onEngineFailure).toHaveBeenCalledExactlyOnceWith('no context');
    expect(drawnIds(container)).toEqual(graph.nodes.map((node) => node.id).sort());
  });

  it('draws the graph itself when the engine fails on a frame', () => {
    const onEngineFailure = vi.fn();
    const failing: GraphEngine = {
      name: 'failing',
      mount: () => ({
        render: () => {
          throw new Error('lost');
        },
        destroy: () => undefined,
      }),
    };
    const { container } = render(
      <GraphCanvas {...ready()} engine={failing} onEngineFailure={onEngineFailure} />,
    );
    expect(onEngineFailure).toHaveBeenCalledExactlyOnceWith('lost');
    expect(drawnIds(container)).toEqual(graph.nodes.map((node) => node.id).sort());
  });

  it.each(['report', 'render'] as const)(
    'continues a canvas-owned drag in SVG after an engine failure during %s',
    (failure) => {
      fakeViewportTime();
      const props = { ...ready(), ...small(), onEngineFailure: vi.fn(), onViewportChange: vi.fn() };
      let failOnRender = false;
      let reportFailure: GraphEngineReport['fail'] | undefined;
      let painted: GraphViewport | undefined;
      const drawing: GraphEngine = {
        name: 'failing',
        input: 'part',
        mount(host) {
          reportFailure = host.report.fail;
          return {
            render(frame) {
              if (failOnRender) {
                throw new Error('lost mid-drag');
              }

              painted = frame.viewport;
            },
            destroy: () => undefined,
          };
        },
      };

      const { container, rerender } = render(<GraphCanvas {...props} engine={drawing} />);
      const group = canvasOf(container);
      const start = painted!;
      const pointer = { pointerId: 1, pointerType: 'mouse', button: 0, clientX: 100, clientY: 100 };
      const midway = { ...start, x: start.x + 36 };
      fireEvent.pointerDown(group, pointer);
      fireEvent.pointerMove(group, { ...pointer, clientX: 136 });
      advanceFrame();
      expect(painted).toEqual(midway);

      if (failure === 'render') {
        failOnRender = true;
        rerender(<GraphCanvas {...props} engine={drawing} time="past" />);
      } else {
        act(() => {
          reportFailure!('lost mid-drag');
        });
      }

      expect(drawnIds(container)).toEqual(['app', 'cfg']);
      expect(cameraOf(container)).toEqual(nearPose(midway));
      expect(group.hasAttribute('data-ov-dragging')).toBe(true);
      const end = { ...pointer, clientX: 181, clientY: 124 };
      const expected = { ...start, x: start.x + 81, y: start.y + 24 };
      fireEvent.pointerMove(group, end);
      advanceFrame();
      expect(cameraOf(container)).toEqual(nearPose(expected));
      expect(props.onViewportChange).not.toHaveBeenCalled();
      fireEvent.pointerUp(group, end);
      expect(props.onViewportChange).toHaveBeenCalledExactlyOnceWith(expected);
      expect(group.hasAttribute('data-ov-dragging')).toBe(false);
      expect(props.onEngineFailure).toHaveBeenCalledExactlyOnceWith('lost mid-drag');
      expect(props.onSelect).not.toHaveBeenCalled();
      press(group, screenOf(container, 'app'));
      expect(props.onSelect).toHaveBeenCalledExactlyOnceWith('app');
    },
  );

  it.each([
    { release: 'pointerUp', when: 'before' },
    { release: 'pointerCancel', when: 'after' },
  ] as const)(
    'drops a drag when $release arrives $when the canvas regains engine input',
    ({ release, when }) => {
      fakeViewportTime();
      const props = { ...ready(), ...small(), onViewportChange: vi.fn() };
      const canvasInput = engine('part');
      const engineInput = engine('engine');
      const { container, rerender } = render(<GraphCanvas {...props} engine={canvasInput} />);
      const start = frames.at(-1)!.viewport;
      const pointer = { pointerId: 1, pointerType: 'mouse', button: 0, clientX: 100, clientY: 100 };
      fireEvent.pointerDown(canvasOf(container), pointer);
      fireEvent.pointerMove(canvasOf(container), { ...pointer, clientX: 140 });
      advanceFrame();
      const handedOff = { ...start, x: start.x + 40 };
      expect(frames.at(-1)?.viewport).toEqual(handedOff);

      rerender(<GraphCanvas {...props} engine={engineInput} />);
      const late = { ...pointer, clientX: 184 };
      expect(canvasOf(container).hasAttribute('data-ov-dragging')).toBe(false);
      fireEvent.pointerMove(canvasOf(container), late);
      expect(fireEvent.wheel(canvasOf(container), { ...late, deltaY: -25 })).toBe(true);
      if (when === 'before') {
        fireEvent[release](canvasOf(container), late);
      }

      rerender(<GraphCanvas {...props} engine={canvasInput} />);
      const group = canvasOf(container);
      if (when === 'after') {
        fireEvent[release](group, late);
      }

      advanceTime(200);
      expect(frames.at(-1)?.viewport).toEqual(handedOff);
      expect(props.onViewportChange).not.toHaveBeenCalled();
      expect(props.onSelect).not.toHaveBeenCalled();

      const fresh = { ...pointer, pointerId: 2 };
      const end = { ...fresh, clientY: 132 };
      fireEvent.pointerDown(group, fresh);
      fireEvent.pointerMove(group, end);
      fireEvent.pointerUp(group, end);
      expect(props.onViewportChange).toHaveBeenCalledExactlyOnceWith({
        ...handedOff,
        y: handedOff.y + 32,
      });
    },
  );

  it.each([
    { when: 'before the preview', preview: false, glide: false, fit: 'before' },
    { when: 'after the preview', preview: true, glide: false, fit: 'before' },
    {
      when: 'before the first frame of a toolbar zoom from the preview',
      preview: true,
      glide: true,
      fit: 'before',
    },
    { when: 'with a new fit', preview: true, glide: false, fit: 'after' },
  ])(
    'reports only a retained wheel pose when an engine takes input $when',
    ({ preview, glide, fit }) => {
      fakeViewportTime();
      const props = { ...ready(), ...small(), animate: glide, onViewportChange: vi.fn() };
      const { container, rerender } = render(<GraphCanvas {...props} fit="before" />);
      const fitted = cameraOf(container);
      const anchor = { clientX: 200, clientY: 125 };
      const zoomed = zoomedAbout(fitted, 2, anchor);
      fireEvent.wheel(canvasOf(container), { ...anchor, deltaY: -500 });
      if (preview) {
        advanceFrame();
        expect(cameraOf(container)).toEqual(nearPose(zoomed));
      }

      if (glide) {
        fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
      }

      expect(props.onViewportChange).not.toHaveBeenCalled();
      rerender(<GraphCanvas {...props} fit={fit} engine={engine('engine')} />);
      const retained = fit === 'before';
      expect(frames.at(-1)?.viewport).toEqual(retained ? zoomed : fitted);
      if (retained) {
        expect(props.onViewportChange).toHaveBeenCalledExactlyOnceWith(zoomed);
      }

      advanceTime(250);
      rerender(<GraphCanvas {...props} fit={fit} />);
      advanceTime(250);
      expect(cameraOf(container)).toEqual(retained ? zoomed : fitted);
      expect(props.onViewportChange).toHaveBeenCalledTimes(retained ? 1 : 0);
    },
  );

  it('leaves the pointer to an engine that handles it, and still takes its reports and the keyboard', () => {
    const props = ready();
    const { container } = render(<GraphCanvas {...props} engine={engine('engine')} />);
    press(canvasOf(container), { clientX: 1, clientY: 1 });
    expect(props.onSelect).not.toHaveBeenCalled();
    act(() => {
      report?.select('cfg');
    });
    expect(props.onSelect).toHaveBeenLastCalledWith('cfg');
    fireEvent.keyDown(canvasOf(container), { key: 'Home' });
    fireEvent.keyDown(canvasOf(container), { key: 'Enter' });
    expect(props.onSelect).toHaveBeenLastCalledWith('app');
  });
});

const scaleOf = (container: HTMLElement): number => cameraOf(container).k;

const withGraph = (graph: SampleGraph) => ({ ...ready(), nodes: graph.nodes, edges: graph.edges });

/** The box of these tests is 800 by 500 (see `beforeAll`); a test that needs another sets the width for its own run. */
const BOX = { width: 800, height: 500 };

describe('GraphCanvas: fitting the graph to its box', () => {
  it('fits what is drawn, not the empty rings round it, and draws the words of the connections at three steps', () => {
    const graph = reachGraph();
    const { container } = render(<GraphCanvas {...withGraph(graph)} steps={4} />);
    const layout = layoutGraph(buildModel(graph.nodes, graph.edges, 'app'), 'rings', 4);
    expect(scaleOf(container)).toBeGreaterThan(fitViewport(layout.bounds, BOX).k);
    expect(scaleOf(container)).toBeGreaterThanOrEqual(0.6);
    expect(screen.getAllByText('runs on').length).toBeGreaterThan(0);
  });

  it('does not shrink a graph that is drawn with its words below the smallest readable scale, and fits a crowded one whole', () => {
    const width = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientWidth')!;
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
      configurable: true,
      get: () => 400,
    });
    try {
      const labelled = render(<GraphCanvas {...withGraph(reachGraph())} steps={3} />);
      expect(scaleOf(labelled.container)).toBeCloseTo(0.5, 5);
      fireEvent.click(screen.getByRole('button', { name: 'Fit and tidy' }));
      expect(scaleOf(labelled.container)).toBeLessThan(0.5);
      labelled.unmount();
      const crowded = generatedGraph(160);
      const whole = render(<GraphCanvas {...withGraph(crowded)} centreId="n0" steps={2} />);
      expect(scaleOf(whole.container)).toBeLessThan(0.5);
    } finally {
      Object.defineProperty(HTMLElement.prototype, 'clientWidth', width);
    }
  });

  it('fits again when its key changes, and when its nodes change until the person has moved it', () => {
    fakeViewportTime();
    const small = basicGraph();
    const large = reachGraph();
    const { container, rerender } = render(
      <GraphCanvas {...withGraph(small)} steps={1} fit="now" />,
    );
    const first = scaleOf(container);
    rerender(<GraphCanvas {...withGraph(large)} steps={3} fit="now" />);
    const second = scaleOf(container);
    expect(second).toBeCloseTo(
      fitContent(
        layoutGraph(buildModel(large.nodes, large.edges, 'app'), 'rings', 3).content,
        BOX,
        true,
      ).k,
      5,
    );
    expect(second).not.toBeCloseTo(first, 3);
    fireEvent.wheel(canvasOf(container), { deltaY: -100, clientX: 400, clientY: 250 });
    advanceFrame();
    const moved = scaleOf(container);
    expect(moved).toBeGreaterThan(second);
    rerender(<GraphCanvas {...withGraph(small)} steps={1} fit="now" />);
    expect(scaleOf(container)).toBeCloseTo(moved, 5);
    rerender(<GraphCanvas {...withGraph(small)} steps={1} fit="later" />);
    expect(scaleOf(container)).toBeCloseTo(first, 5);
  });

  it('keeps the flow camera through live label changes, with or without a wheel preview', () => {
    fakeViewportTime();
    const ids = ['A', 'B', 'C', 'D', 'E', 'F'];
    const edges = ids
      .slice(1)
      .map((id, i): CanvasEdge => ({
        id,
        from: ids.at(i)!,
        to: id,
        role: 'flow',
        state: 'present',
      }));
    const show = (sublabel: string) => {
      // A dot reserves room for its text. A card has a fixed width.
      const nodes = ids.map((id, step): CanvasNode => ({
        id,
        label: id,
        step,
        kind: 'application',
        form: 'dot',
        state: 'present',
        sublabel,
      }));
      return (
        <GraphCanvas
          {...ready()}
          layout="flow"
          centreId={undefined}
          nodes={nodes}
          edges={edges}
          selectedId="F"
        />
      );
    };

    const { container, rerender } = render(show('Queued'));
    const initial = cameraOf(container);
    const tail = screenOf(container, 'F');
    rerender(show('Passed · 0:01'));
    expect(cameraOf(container)).toEqual(initial);
    expect(screenOf(container, 'F')).toEqual(tail);
    const anchor = { clientX: 400, clientY: 250 };
    fireEvent.wheel(canvasOf(container), { ...anchor, deltaY: -100 });
    advanceFrame();
    const preview = cameraOf(container);
    expect(preview).toEqual(nearPose(zoomedAbout(initial, 2 ** 0.2, anchor)));
    rerender(show('Queued'));
    expect(cameraOf(container)).toEqual(preview);
  });

  it('reports a flow Fit interrupted by List once and keeps that pose through a live change', () => {
    fakeViewportTime();
    const smallFlow = small('flow');
    const nodes = smallFlow.nodes.map((node) => ({ ...node, form: 'dot' as const }));
    const props = {
      ...ready(),
      nodes,
      edges: smallFlow.edges,
      layout: 'flow' as const,
      animate: true,
      onViewportChange: vi.fn(),
    };
    const wider = nodes.map((node) => ({ ...node, sublabel: 'Checking the incoming delivery' }));
    const { container, rerender } = render(<GraphCanvas {...props} />);
    const fitted = cameraOf(container);

    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    advanceTime(250);
    const zoomed = cameraOf(container);
    expect(props.onViewportChange).toHaveBeenCalledExactlyOnceWith(nearPose(zoomed));
    props.onViewportChange.mockClear();

    fireEvent.click(screen.getByRole('button', { name: 'Fit' }));
    advanceFrame();
    advanceFrame();
    const midway = cameraOf(container);
    expect(midway.k).toBeGreaterThan(fitted.k);
    expect(midway.k).toBeLessThan(zoomed.k);
    expect(props.onViewportChange).not.toHaveBeenCalled();

    rerender(<GraphCanvas {...props} view="list" />);
    expect(props.onViewportChange).toHaveBeenCalledExactlyOnceWith(nearPose(midway));
    advanceTime(250);
    rerender(<GraphCanvas {...props} />);
    expect(cameraOf(container)).toEqual(midway);
    rerender(<GraphCanvas {...props} nodes={wider} />);
    advanceTime(250);
    expect(cameraOf(container)).toEqual(midway);
    expect(props.onViewportChange).toHaveBeenCalledTimes(1);
  });

  it('counts a fit made with the tool as not moved: the graph then follows its nodes again', () => {
    const { container, rerender } = render(<GraphCanvas {...withGraph(basicGraph())} steps={1} />);
    fireEvent.wheel(canvasOf(container), { deltaY: -100, clientX: 400, clientY: 250 });
    fireEvent.click(screen.getByRole('button', { name: 'Fit and tidy' }));
    rerender(<GraphCanvas {...withGraph(reachGraph())} steps={3} />);
    const layout = layoutGraph(
      buildModel(reachGraph().nodes, reachGraph().edges, 'app'),
      'rings',
      3,
    );
    expect(scaleOf(container)).toBeCloseTo(fitContent(layout.content, BOX, true).k, 5);
  });
});

describe('GraphCanvas: activity', () => {
  const app: CanvasNode = {
    id: 'app',
    kind: 'application',
    label: 'checkout-api',
    step: 0,
    state: 'present',
    activity: 'progress',
    live: false,
    mark: 'changed',
    hiddenConnections: 3,
  };
  const cfg: CanvasNode = {
    id: 'cfg',
    kind: 'settings',
    label: 'settings',
    step: 1,
    state: 'present',
    live: true,
  };
  const props = () => ({ ...ready(), edges: small('flow').edges, nodes: [app, cfg] });
  const arc = (root: HTMLElement) => root.querySelector('[data-ov-part="activity-arc"]');
  const pulse = (root: HTMLElement) => root.querySelector('[data-ov-part="activity-change"]');

  it('distinguishes work from permission to open, retaining the comparison, selection and expansion controls', () => {
    const input = { ...props(), selectedId: 'app', onActivate: vi.fn() };
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const working = container.querySelector(
      'g[data-ov-id="app"][data-ov-selected="true"][data-ov-mark="changed"]',
    );
    expect(
      working?.querySelector('[data-ov-part="activity-arc"]')?.getAttribute('data-ov-spin'),
    ).toBe('true');
    expect(working?.querySelector('path[data-ov-mark="changed"]')).not.toBeNull();
    expect(working?.textContent).toContain('+3');
    expect(container.querySelector('g[data-ov-id="cfg"] [data-ov-part="activity-arc"]')).toBeNull();
    fireEvent.keyDown(canvasOf(container), { key: 'Enter' });
    expect(input.onActivate).not.toHaveBeenCalled();
    fireEvent.keyDown(canvasOf(container), { key: 'Home' });
    expect(screen.getAllByRole('status')[0]?.textContent).toContain('centre, in progress, changed');

    rerender(<GraphCanvas {...input} view="list" />);
    expect(
      screen
        .getByRole('cell', { name: 'In progress · Changed' })
        .querySelector('[data-ov-icon-motion="spin"]'),
    ).not.toBeNull();
    expect(screen.queryByRole('button', { name: 'Open checkout-api' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Open settings' }));
    expect(input.onActivate).toHaveBeenCalledExactlyOnceWith('cfg');
  });

  it('reads a changed neighbour from either end and uses its current permission to open', () => {
    const input = { ...props(), onActivate: vi.fn() };
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const group = canvasOf(container);
    fireEvent.keyDown(group, { key: 'Home' });
    const working: CanvasNode = {
      ...cfg,
      activity: 'progress',
      stateLabel: 'Checking input',
      live: false,
    };
    rerender(<GraphCanvas {...input} nodes={[app, working]} edges={[...input.edges]} />);
    fireEvent.keyDown(group, { key: 'Home' });
    expect(screen.getAllByRole('status')[0]?.textContent).toContain('settings, checking input');
    fireEvent.doubleClick(group, screenOf(container, 'cfg'));
    expect(input.onActivate).not.toHaveBeenCalled();

    const updated: CanvasNode = { ...working, stateLabel: 'Checking output', live: true };
    rerender(<GraphCanvas {...input} nodes={[app, updated]} />);
    fireEvent.keyDown(group, { key: 'n' });
    expect(screen.getAllByRole('status')[0]?.textContent).toContain('settings, checking output');
    fireEvent.doubleClick(group, screenOf(container, 'cfg'));
    expect(input.onActivate).toHaveBeenCalledExactlyOnceWith('cfg');
    rerender(<GraphCanvas {...input} nodes={[app, updated]} view="list" />);
    expect(screen.getByRole('cell', { name: 'Checking output' })).toBeDefined();
    expect(screen.getByRole('button', { name: 'Open settings' })).toBeDefined();
  });

  it('repaints a second line without moving its neighbour, even when the line grows', () => {
    const input = { ...props(), layout: 'flow' as const, viewport: { x: 0, y: 0, k: 1 } };
    const show = (sublabel: string, kinds = input.kinds) => (
      <GraphCanvas {...input} kinds={kinds} nodes={[{ ...app, form: 'dot', sublabel }, cfg]} />
    );
    const { container, rerender } = render(show(''));
    const drawing = sceneOf(container);
    const singleLine = screenOf(container, 'cfg');
    rerender(show('Ready'));
    const before = screenOf(container, 'cfg');
    // Both lines fit beside the dot without increasing its height or its name's width.
    expect(drawing.contains(screen.getByText('Ready'))).toBe(true);
    expect(before).toEqual(singleLine);
    rerender(show('Waiting'));
    expect(screen.queryByText('Ready')).toBeNull();
    expect(drawing.contains(screen.getByText('Waiting'))).toBe(true);
    expect(screenOf(container, 'cfg')).toEqual(before);
    rerender(show('Waiting', { ...input.kinds }));
    expect(drawing.contains(screen.getByText('Waiting'))).toBe(true);
    rerender(show('Transferring a larger package'));
    expect(drawing.contains(screen.getByText('Transferring a larger package'))).toBe(true);
    expect(screenOf(container, 'cfg')).toEqual(before);
    rerender(show(''));
    expect(screen.queryByText('Transferring a larger package')).toBeNull();
    expect(screenOf(container, 'cfg')).toEqual(singleLine);
  });

  it('makes room for a wider second line on Re-arrange and picks the node where it moved', () => {
    const dot: CanvasNode = { ...app, form: 'dot' };
    const input = {
      ...props(),
      nodes: [dot, cfg],
      layout: 'flow' as const,
      viewport: { x: 0, y: 0, k: 1 },
    };
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const before = screenOf(container, 'cfg');
    const wider: CanvasNode = { ...dot, sublabel: 'Checking the incoming delivery' };
    rerender(<GraphCanvas {...input} nodes={[wider, cfg]} />);
    expect(sceneOf(container).contains(screen.getByText(wider.sublabel!))).toBe(true);
    expect(screenOf(container, 'cfg')).toEqual(before);

    fireEvent.click(screen.getByRole('button', { name: 'Re-arrange' }));
    const after = screenOf(container, 'cfg');
    expect(after.clientX).toBeGreaterThan(before.clientX);
    const gap =
      after.clientX + flowBox(cfg).x0 - (screenOf(container, 'app').clientX + flowBox(wider).x1);
    expect(gap).toBeGreaterThan(0);
    press(canvasOf(container), after);
    expect(input.onSelect).toHaveBeenCalledExactlyOnceWith('cfg');

    rerender(<GraphCanvas {...input} />);
    expect(screen.queryByText(wider.sublabel!)).toBeNull();
    expect(screenOf(container, 'cfg')).toEqual(after);
    fireEvent.click(screen.getByRole('button', { name: 'Re-arrange' }));
    expect(screenOf(container, 'cfg')).toEqual(before);
  });

  it('keeps a running neighbour mounted through selection and shows a verdict arriving with deselection', () => {
    const worker: CanvasNode = { ...cfg, activity: 'progress', sublabel: 'Verifying' };
    const centre = { ...app, activity: undefined };
    const input = { ...props(), nodes: [centre, worker] };
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const spinner = arc(container);
    expect(spinner?.getAttribute('data-ov-spin')).toBe('true');
    rerender(<GraphCanvas {...input} selectedId="cfg" />);
    expect(arc(container)).toBe(spinner);
    expect(screen.getByText('Verifying')).toBeDefined();
    expect(container.querySelector('g[data-ov-id="e1"]')?.getAttribute('data-ov-selected')).toBe(
      'true',
    );

    const failed: CanvasNode = { ...worker, activity: 'error', sublabel: 'Check failed' };
    rerender(<GraphCanvas {...input} nodes={[centre, failed]} />);
    expect(arc(container)).toBeNull();
    expect(pulse(container)?.parentElement?.getAttribute('data-ov-id')).toBe('cfg');
    expect(screen.getByText('Check failed')).toBeDefined();
    expect(container.querySelector('g[data-ov-id="e1"]')?.hasAttribute('data-ov-selected')).toBe(
      false,
    );
    rerender(<GraphCanvas {...input} nodes={[centre, failed]} selectedId="cfg" />);
    expect(pulse(container)).not.toBeNull();
  });

  it.each(['dot', 'card'] as const)(
    'draws every live progress indicator of a flow still, and turns only the first three in the list in reading order (%s)',
    (form) => {
      const nodes = Array.from({ length: 6 }, (_, index): CanvasNode => ({
        ...cfg,
        form,
        id: String(index),
        label: `Task ${String(index)}`,
        activity: 'progress',
        state: index === 0 ? 'last-seen' : 'present',
      }));
      const input = { ...props(), layout: 'flow' as const, centreId: undefined, nodes, edges: [] };
      const { container, rerender } = render(<GraphCanvas {...input} />);
      const indicator =
        form === 'dot'
          ? '[data-ov-form="dot"] [data-ov-part="activity-arc"]'
          : '[data-ov-form="card"] [data-ov-role="progress"] [data-ov-status-glyph]';
      const spin = form === 'dot' ? '[data-ov-spin="true"]' : '[data-ov-icon-motion="spin"]';
      const turning = () =>
        [...cameraLayer(container).querySelectorAll(`${indicator}${spin}`)]
          .map((icon) => icon.closest('[data-ov-id]')?.getAttribute('data-ov-id'))
          .sort();
      // A flow turns nothing by itself, and nothing at all at rest. Asked to animate, it turns what is in view for a while after its last change (`GraphCanvas.motion.test.tsx`).
      expect(cameraLayer(container).querySelectorAll(indicator)).toHaveLength(6);
      expect(turning()).toEqual([]);
      rerender(<GraphCanvas {...input} selectedId="5" />);
      expect(turning()).toEqual([]);
      expect(pulse(container)).toBeNull();

      const next = nodes.map((node) =>
        node.id === '2' ? { ...node, activity: 'healthy' as const } : node,
      );
      rerender(<GraphCanvas {...input} nodes={next} />);
      expect(turning()).toEqual([]);
      rerender(<GraphCanvas {...input} nodes={next} view="list" />);
      expect(screen.getAllByRole('cell', { name: /In progress/ })).toHaveLength(5);
      expect(
        [...container.querySelectorAll('[data-ov-icon-motion="spin"]')].map((icon) =>
          icon.closest('tr')?.getAttribute('data-ov-id'),
        ),
      ).toEqual(['1', '3', '4']);
      rerender(<GraphCanvas {...input} nodes={next} view="list" time="past" />);
      expect(container.querySelector('[data-ov-icon-motion="spin"]')).toBeNull();
    },
  );

  it('emphasises only a new verdict on an existing node, not first paint, selection, or a refreshed layout', () => {
    const input = props();
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const before = screenOf(container, 'app');
    expect(pulse(container)).toBeNull();
    rerender(
      <GraphCanvas
        {...input}
        selectedId="cfg"
        nodes={[{ ...app }, { ...cfg, activity: 'attention' }]}
      />,
    );
    expect(pulse(container)).toBeNull();

    const done: CanvasNode = { ...app, activity: 'healthy', stateLabel: 'Serving traffic' };
    rerender(<GraphCanvas {...input} selectedId="cfg" nodes={[done, cfg]} />);
    expect(arc(container)).toBeNull();
    expect(screenOf(container, 'app')).toEqual(before);
    expect(container.querySelector('g[data-ov-id="app"] [data-ov-fill="success"]')).not.toBeNull();
    const emphasis = pulse(container)!;
    expect(emphasis).not.toBeNull();
    rerender(<GraphCanvas {...input} nodes={[{ ...done }, cfg]} selectedId="app" />);
    expect(pulse(container)).toBe(emphasis);
    // React listens for the prefixed event in DOMs that expose WebkitAnimation but not AnimationEvent.
    const prefixed =
      !('AnimationEvent' in window) && 'WebkitAnimation' in document.documentElement.style;
    fireEvent(
      emphasis,
      new Event(prefixed ? 'webkitAnimationEnd' : 'animationend', { bubbles: true }),
    );
    rerender(<GraphCanvas {...input} nodes={[{ ...done }, cfg]} steps={1} />);
    expect(pulse(container)).toBeNull();
    fireEvent.keyDown(canvasOf(container), { key: 'Home' });
    expect(screen.getAllByRole('status')[0]?.textContent).toContain(
      'centre, serving traffic, changed',
    );
    rerender(<GraphCanvas {...input} view="list" nodes={[done, cfg]} />);
    expect(screen.getByRole('cell', { name: 'Serving traffic · Changed' })).toBeDefined();
  });

  it.each([
    ['past', 'present'],
    ['gap', 'present'],
    ['live', 'last-seen'],
    ['live', 'removed'],
  ] as const)('keeps %s / %s still, including when returning to now', (time, state) => {
    const input = { ...props(), time };
    const recorded: CanvasNode = { ...app, state, mark: undefined };
    const { container, rerender } = render(<GraphCanvas {...input} nodes={[recorded]} />);
    expect(arc(container)?.hasAttribute('data-ov-spin')).toBe(false);
    if (state === 'last-seen') {
      expect(container.querySelector('g[data-ov-id="app"] circle[fill^="url("]')).not.toBeNull();
    }

    rerender(<GraphCanvas {...input} nodes={[{ ...recorded, activity: 'error' }]} />);
    expect(container.querySelector('g[data-ov-id="app"] [data-ov-fill="error"]')).not.toBeNull();
    expect(pulse(container)).toBeNull();
    rerender(<GraphCanvas {...input} nodes={[app]} time="live" />);
    expect(arc(container)?.hasAttribute('data-ov-spin')).toBe(true);
    expect(pulse(container)).toBeNull();
    rerender(<GraphCanvas {...input} nodes={[recorded]} view="list" />);
    const cell = screen.getByRole('cell', { name: /In progress/ });
    expect(cell.querySelector('[data-ov-icon-motion="spin"]')).toBeNull();
    if (state === 'last-seen') {
      expect(cell.textContent).toContain('Last seen');
    }
  });
});

describe('GraphCanvas: what a fit shows', () => {
  it('holds the label of each ring, which is drawn on its ellipse, so that a label at the edge is not cut', () => {
    const nodes: CanvasNode[] = [
      {
        id: 'app',
        kind: 'application',
        label: 'checkout-api',
        sublabel: 'checkout',
        step: 0,
        state: 'present',
      },
      {
        id: 'rel',
        kind: 'release',
        label: 'checkout-api-bf88945f4',
        sublabel: 'checkout',
        step: 1,
        state: 'present',
      },
      {
        id: 'i1',
        kind: 'instance',
        label: 'checkout-api-bf88…f4-b5xfn',
        sublabel: 'checkout',
        step: 2,
        state: 'present',
      },
      {
        id: 'i2',
        kind: 'instance',
        label: 'checkout-api-bf88…f4-rxd97',
        sublabel: 'checkout',
        step: 2,
        state: 'present',
      },
    ];
    const edges: CanvasEdge[] = [
      { id: 'e1', from: 'app', to: 'rel', role: 'hierarchy', label: 'owns', state: 'present' },
      { id: 'e2', from: 'rel', to: 'i1', role: 'hierarchy', label: 'owns', state: 'present' },
      { id: 'e3', from: 'rel', to: 'i2', role: 'hierarchy', label: 'owns', state: 'present' },
    ];
    const model = buildModel(nodes, edges, 'app');
    const layout = layoutGraph(model, 'rings', 2);
    const scene = buildScene(
      model,
      layout,
      SAMPLE_KINDS,
      new Map(),
      (step) => `${String(step)} steps`,
    );
    expect(scene.rings).toHaveLength(2);
    for (const ring of scene.rings) {
      const half = (ring.label.length * CHAR_WIDTH) / 2;
      expect(scene.content.x0).toBeLessThanOrEqual(ring.labelAt.x - half);
      expect(scene.content.x1).toBeGreaterThanOrEqual(ring.labelAt.x + half);
      expect(scene.content.y0).toBeLessThanOrEqual(ring.labelAt.y - 8);
      expect(scene.content.y1).toBeGreaterThanOrEqual(ring.labelAt.y + 8);
    }
  });

  it('does not hold the label of a ring with no node on it, which would pull the nodes off the middle of the box', () => {
    const nodes: CanvasNode[] = [
      {
        id: 'app',
        kind: 'application',
        label: 'checkout-api',
        sublabel: 'checkout',
        step: 0,
        state: 'present',
      },
    ];
    const model = buildModel(nodes, [], 'app');
    const layout = layoutGraph(model, 'rings', 3);
    const scene = buildScene(
      model,
      layout,
      SAMPLE_KINDS,
      new Map(),
      (step) => `${String(step)} steps`,
    );
    expect(scene.rings).toHaveLength(3);
    expect(layout.rings.every((ring) => !ring.populated)).toBe(true);
    expect(scene.content).toEqual(layout.content);
  });
});

describe('GraphCanvas: the largest a fit makes a graph', () => {
  it('draws a single node at its own size, not as a poster', () => {
    const { container } = render(
      <GraphCanvas
        {...ready()}
        nodes={[
          { id: 'app', kind: 'application', label: 'checkout-api', step: 0, state: 'present' },
        ]}
        edges={[]}
      />,
    );
    expect(scaleOf(container)).toBe(1);
  });
});
