import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import {
  SAMPLE_KINDS,
  SAMPLE_NOUNS,
  hubGraph,
  withoutNodes,
  type SampleGraph,
} from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import type { CanvasNode, GraphCanvasProps } from './types';

beforeAll(() => {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(500);
});

afterAll(() => {
  vi.restoreAllMocks();
});

type ReadyCanvas = Extract<GraphCanvasProps, { readonly state: 'ready' }>;

const props = (graph: SampleGraph, over: Partial<ReadyCanvas> = {}): ReadyCanvas => ({
  state: 'ready',
  label: 'Graph, around checkout-api',
  nodes: graph.nodes,
  edges: graph.edges,
  kinds: SAMPLE_KINDS,
  nouns: SAMPLE_NOUNS,
  centreId: 'c',
  steps: 2,
  fit: '2',
  onSelect: vi.fn(),
  ...over,
});

/** Where each ring node is drawn in world units, and the CSS camera that shows it. */
function pictureOf(container: HTMLElement): {
  readonly places: Partial<Record<string, string>>;
  readonly view: string;
} {
  const camera = container.querySelector<HTMLElement>('[data-ov-camera]')!;
  const places = Object.fromEntries(
    Array.from(
      camera.querySelectorAll('svg g[data-ov-id][data-ov-hue]'),
      (node) => [node.getAttribute('data-ov-id')!, node.getAttribute('transform')!] as const,
    ),
  );
  return { places, view: camera.style.transform };
}

const canvasOf = (container: HTMLElement): HTMLElement =>
  container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
const fitTool = (): HTMLElement => screen.getByRole('button', { name: 'Fit and tidy' });

describe('GraphCanvas: a graph that changes', () => {
  it('keeps every node that stays where it is drawn, and the pan and zoom, when nodes come and when they go', () => {
    const start = hubGraph(4, 3);
    const { container, rerender } = render(<GraphCanvas {...props(start)} />);
    const graph = canvasOf(container);
    const fitted = pictureOf(container).view;
    fireEvent.keyDown(graph, { key: 'ArrowRight', shiftKey: true });
    fireEvent.keyDown(graph, { key: '+', ctrlKey: true });
    const before = pictureOf(container);
    expect(before.view).not.toBe(fitted);

    const grown = hubGraph(5, 3, [[1, 4, 3]]);
    rerender(<GraphCanvas {...props(grown)} />);
    const after = pictureOf(container);
    expect(Object.keys(after.places)).toHaveLength(grown.nodes.length);
    for (const [id, place] of Object.entries(before.places)) {
      expect(after.places[id], id).toBe(place);
    }

    expect(after.view).toBe(before.view);

    const gone = ['s1l0', 's2l1', 's3'];
    rerender(<GraphCanvas {...props(withoutNodes(grown, gone))} />);
    const last = pictureOf(container);
    expect(Object.keys(last.places)).not.toContain('s1l0');
    for (const [id, place] of Object.entries(after.places)) {
      if (!gone.includes(id)) {
        expect(last.places[id], id).toBe(place);
      }
    }

    expect(last.view).toBe(before.view);
  });

  it('puts a node that comes back where it was', () => {
    const start = hubGraph(4, 3);
    const { container, rerender } = render(<GraphCanvas {...props(start)} />);
    const before = pictureOf(container);
    rerender(<GraphCanvas {...props(withoutNodes(start, ['s2l1']))} />);
    expect(pictureOf(container).places).not.toHaveProperty('s2l1');
    rerender(<GraphCanvas {...props(start)} />);
    expect(pictureOf(container).places.s2l1).toBe(before.places.s2l1);
  });

  it('keeps selection, the hovered label and keyboard focus through a live change', () => {
    const viewport = { x: 400, y: 250, k: 0.45 };
    const onSelect = vi.fn<ReadyCanvas['onSelect']>();
    const options = { selectedId: 's1', viewport, onSelect };
    const { container, rerender } = render(<GraphCanvas {...props(hubGraph(4, 3), options)} />);
    const graph = canvasOf(container);
    act(() => {
      graph.focus();
    });
    fireEvent.keyDown(graph, { key: 'p' });
    fireEvent.keyDown(graph, { key: 'Enter' });
    const keyboardId = onSelect.mock.lastCall?.[0];
    expect(keyboardId).toMatch(/^s1l\d$/);
    onSelect.mockClear();

    // At this zoom the ordinary label is hidden, so its presence proves hover survived.
    expect(within(graph).queryByText('instance-2-1')).toBeNull();
    const [, x, y] = /translate\(([^ ]+) ([^)]+)\)/.exec(pictureOf(container).places.s2l1!)!;
    fireEvent.pointerMove(graph, {
      clientX: viewport.x + viewport.k * Number(x),
      clientY: viewport.y + viewport.k * Number(y),
      pointerId: 1,
      pointerType: 'mouse',
    });
    expect(within(graph).getByText('instance-2-1')).toBeTruthy();

    rerender(<GraphCanvas {...props(hubGraph(5, 3, [[3, 6, 3]]), options)} />);
    expect(within(graph).getByText('instance-2-1')).toBeTruthy();
    expect(graph.querySelector('[data-ov-id="s1"]')?.getAttribute('data-ov-selected')).toBe('true');
    expect(document.activeElement).toBe(graph);
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(onSelect).toHaveBeenCalledExactlyOnceWith(keyboardId);
  });

  it('is laid out whole again when its centre changes, and when its key changes, and the view is fitted again', () => {
    const start = hubGraph(4, 3);
    const grown = hubGraph(4, 3, [[0, 6, 3]]);
    const { container, rerender } = render(<GraphCanvas {...props(start)} />);
    rerender(<GraphCanvas {...props(grown)} />);
    const incremental = pictureOf(container);
    const whole = layoutGraph(buildModel(grown.nodes, grown.edges, 'c'), 'rings', 2);
    expect(incremental.places.s0l4).not.toBe(
      `translate(${String(whole.byId.get('s0l4')?.x)} ${String(whole.byId.get('s0l4')?.y)})`,
    );

    rerender(<GraphCanvas {...props(grown, { fit: '3' })} />);
    const refitted = pictureOf(container);
    for (const node of whole.nodes) {
      expect(refitted.places[node.id], node.id).toBe(
        `translate(${String(node.x)} ${String(node.y)})`,
      );
    }

    const other = layoutGraph(buildModel(grown.nodes, grown.edges, 's1'), 'rings', 2);
    rerender(<GraphCanvas {...props(grown, { fit: '3', centreId: 's1' })} />);
    const recentered = pictureOf(container);
    for (const node of other.nodes) {
      expect(recentered.places[node.id], node.id).toBe(
        `translate(${String(node.x)} ${String(node.y)})`,
      );
    }
  });

  it('tidies and fits on the keyboard without losing the focused node', () => {
    const start = hubGraph(4, 3);
    const grown = hubGraph(4, 3, [[0, 6, 3]]);
    const onSelect = vi.fn<ReadyCanvas['onSelect']>();
    const { container, rerender } = render(<GraphCanvas {...props(start, { onSelect })} />);
    rerender(<GraphCanvas {...props(grown, { onSelect })} />);
    const graph = canvasOf(container);
    act(() => {
      graph.focus();
    });
    fireEvent.keyDown(graph, { key: 'p' });
    fireEvent.keyDown(graph, { key: 'Enter' });
    const keyboardId = onSelect.mock.lastCall?.[0];
    expect(keyboardId).toMatch(/^s\d$/);
    onSelect.mockClear();
    fireEvent.keyDown(graph, { key: 'ArrowRight', shiftKey: true });

    const before = pictureOf(container);
    const whole = layoutGraph(buildModel(grown.nodes, grown.edges, 'c'), 'rings', 2);
    expect(before.places.s0l4).not.toBe(
      `translate(${String(whole.byId.get('s0l4')?.x)} ${String(whole.byId.get('s0l4')?.y)})`,
    );

    fireEvent.keyDown(graph, { key: '0', ctrlKey: true });
    const after = pictureOf(container);
    expect(after.view).not.toBe(before.view);
    expect(document.activeElement).toBe(graph);
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(onSelect).toHaveBeenCalledExactlyOnceWith(keyboardId);
    for (const node of whole.nodes) {
      expect(after.places[node.id], node.id).toBe(`translate(${String(node.x)} ${String(node.y)})`);
    }

    // The next change is made from the tidy layout, and moves nothing.
    rerender(<GraphCanvas {...props(hubGraph(4, 3, [[0, 7, 3]]), { onSelect })} />);
    const grownAgain = pictureOf(container);
    for (const [id, place] of Object.entries(after.places)) {
      expect(grownAgain.places[id], id).toBe(place);
    }
  });

  it('carries unselected original edge focus through a dense fallback page and back to a mixed bundle', () => {
    const start = hubGraph(1, 0);
    const nodes = [start.nodes.at(0)!, { ...start.nodes.at(1)!, activity: 'attention' as const }];
    const flow = {
      ...start.edges.at(0)!,
      id: 'flow',
      label: 'Carries requests',
      role: 'flow',
    } as const;
    const original = {
      ...flow,
      id: 'reference',
      label: 'Reads metadata',
      role: 'reference',
    } as const;
    const onSelectEdge = vi.fn();
    const ready = props(
      { nodes, edges: [flow, original] },
      { layout: 'flow', viewport: { x: 200, y: 180, k: 0.5 }, onSelectEdge },
    );
    const { container, rerender } = render(<GraphCanvas {...ready} />);

    fireEvent.click(screen.getByRole('button', { name: '1 connection merged' }));
    const button = within(screen.getByRole('table')).getByRole('button', {
      name: /^Reads metadata\b.*one of 2 merged$/i,
    });
    act(() => {
      button.focus();
    });
    fireEvent.click(button);
    fireEvent.keyDown(button, { key: 'l' });
    expect(document.activeElement).toBe(canvasOf(container));

    // Keep the focused original past the first connection page when protected nodes force the fallback.
    const faults = Array.from({ length: 249 }, (_, index): CanvasNode => ({
      id: `fault-${String(index)}`,
      label: `Fault ${String(index)}`,
      kind: 'host',
      step: 1,
      state: 'present',
      activity: 'error',
    }));
    const parallel = Array.from({ length: 200 }, (_, index) => ({
      ...flow,
      id: `parallel-${String(index)}`,
      label: 'Forwards requests',
    }));
    rerender(
      <GraphCanvas
        {...ready}
        nodes={[...nodes, ...faults]}
        edges={[flow, ...parallel, original]}
      />,
    );
    const page = within(screen.getByRole('table'));
    const continued = page.getByRole('button', { name: /^Reads metadata\b/i, pressed: false });
    expect(page.queryByRole('button', { name: /^Carries requests\b/i })).toBeNull();
    expect(continued.closest('li')?.getAttribute('data-ov-edge')).toBe(original.id);
    expect(document.activeElement).toBe(continued);

    rerender(<GraphCanvas {...ready} edges={[original, { ...flow, id: 'restored-flow' }]} />);
    const surface = canvasOf(container);
    expect(document.activeElement).toBe(surface);
    fireEvent.keyDown(surface, { key: 'Enter' });
    expect(onSelectEdge.mock.calls).toEqual([[original.id], [original.id]]);
  });

  it('offers the fit tool, as the call to action, once more than a dozen nodes came one by one, and not before; the tool answers it', () => {
    const { container, rerender } = render(<GraphCanvas {...props(hubGraph(4, 2))} />);
    expect(fitTool().getAttribute('data-ov-offered')).toBeNull();
    expect(fitTool().getAttribute('data-ov-variant')).toBe('secondary');

    rerender(<GraphCanvas {...props(hubGraph(4, 2, [[0, 3, 2]]))} />);
    expect(fitTool().getAttribute('data-ov-offered')).toBeNull();

    rerender(<GraphCanvas {...props(hubGraph(4, 2, [[0, 16, 2]]))} />);
    expect(fitTool().getAttribute('data-ov-offered')).toBe('true');
    expect(fitTool().getAttribute('data-ov-variant')).toBe('primary');
    expect(canvasOf(container).getAttribute('aria-label')).toContain('Graph');

    fireEvent.click(fitTool());
    expect(fitTool().getAttribute('data-ov-offered')).toBeNull();
    expect(fitTool().getAttribute('data-ov-variant')).toBe('secondary');
  });

  it('offers the fit tool when a node is out of the view, as it is when the person has panned away, and withdraws the offer when the view is fitted', () => {
    const { container } = render(<GraphCanvas {...props(hubGraph(4, 2))} />);
    expect(fitTool().getAttribute('data-ov-offered')).toBeNull();
    for (let press = 0; press < 30; press += 1) {
      fireEvent.keyDown(canvasOf(container), { key: 'ArrowRight', shiftKey: true });
    }

    expect(fitTool().getAttribute('data-ov-offered')).toBe('true');
    fireEvent.click(fitTool());
    expect(fitTool().getAttribute('data-ov-offered')).toBeNull();
  });
});
