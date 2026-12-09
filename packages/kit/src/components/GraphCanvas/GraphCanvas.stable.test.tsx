import { fireEvent, render, screen } from '@testing-library/react';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { SAMPLE_KINDS, SAMPLE_NOUNS, hubGraph, withoutNodes, type SampleGraph } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import type { GraphCanvasProps } from './types';

// A graph that changes while it is drawn: the nodes that stay keep their places and the view stays where it is, whatever comes and goes, until the person asks for a tidy with the fit tool. The picture is the SVG the part draws: each node is a group with its
// own translation, and one group above them holds the pan and zoom.

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 800 });
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: () => 500 });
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
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: false, media: query, addEventListener: () => undefined, removeEventListener: () => undefined }));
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

/** Where each node is drawn, and the pan and zoom of the drawing. */
function pictureOf(container: HTMLElement): { readonly places: Record<string, string>; readonly view: string } {
  const places: Record<string, string> = {};
  for (const shape of container.querySelectorAll('svg g[data-ov-hue]')) {
    places[shape.getAttribute('data-ov-id') ?? ''] = shape.getAttribute('transform') ?? '';
  }

  const view = container.querySelector('svg g[data-ov-hue]')?.parentElement?.parentElement?.getAttribute('transform') ?? '';
  return { places, view };
}

const canvasOf = (container: HTMLElement): HTMLElement => container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
const fitTool = (): HTMLElement => screen.getByRole('button', { name: 'Fit and tidy' });

describe('GraphCanvas: a graph that changes', () => {
  it('keeps every node that stays where it is drawn, and the pan and zoom, when nodes come and when they go', () => {
    const start = hubGraph(4, 3);
    const { container, rerender } = render(<GraphCanvas {...props(start)} />);
    const before = pictureOf(container);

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

  it('keeps what is selected and what is hovered, and the node the keyboard is on, through a change', () => {
    const start = hubGraph(4, 3);
    const { container, rerender } = render(<GraphCanvas {...props(start, { selectedId: 's1' })} />);
    const raised = (): string[] => [...(container.querySelector('svg g[data-ov-hue]')?.parentElement?.parentElement?.lastElementChild?.querySelectorAll('g[data-ov-hue]') ?? [])].map((shape) => shape.getAttribute('data-ov-id') ?? '');
    const at = (id: string): { readonly clientX: number; readonly clientY: number } => {
      const own = /translate\(([^ ]+) ([^)]+)\)/.exec(pictureOf(container).places[id] ?? '')!;
      const outer = /translate\(([^ ]+) ([^)]+)\) scale\(([^)]+)\)/.exec(pictureOf(container).view)!;
      return { clientX: Number(outer[1]) + Number(outer[3]) * Number(own[1]), clientY: Number(outer[2]) + Number(outer[3]) * Number(own[2]) };
    };

    fireEvent.pointerMove(canvasOf(container), { ...at('s2l1'), pointerId: 1, pointerType: 'mouse' });
    expect(raised()).toContain('s2l1');

    rerender(<GraphCanvas {...props(hubGraph(5, 3, [[3, 6, 3]]), { selectedId: 's1' })} />);
    expect(raised()).toContain('s2l1');
    expect(container.querySelector('svg g[data-ov-id="s1"]')?.getAttribute('data-ov-selected')).toBe('true');
  });

  it('is laid out whole again when its centre changes, and when its key changes, and the view is fitted again', () => {
    const start = hubGraph(4, 3);
    const grown = hubGraph(4, 3, [[0, 6, 3]]);
    const { container, rerender } = render(<GraphCanvas {...props(start)} />);
    rerender(<GraphCanvas {...props(grown)} />);
    const incremental = pictureOf(container);
    const whole = layoutGraph(buildModel(grown.nodes, grown.edges, 'c'), 'rings', 2);
    expect(incremental.places.s0l4).not.toBe(`translate(${String(whole.byId.get('s0l4')?.x)} ${String(whole.byId.get('s0l4')?.y)})`);

    rerender(<GraphCanvas {...props(grown, { fit: '3' })} />);
    for (const node of whole.nodes) {
      expect(pictureOf(container).places[node.id], node.id).toBe(`translate(${String(node.x)} ${String(node.y)})`);
    }

    const other = layoutGraph(buildModel(grown.nodes, grown.edges, 's1'), 'rings', 2);
    rerender(<GraphCanvas {...props(grown, { fit: '3', centreId: 's1' })} />);
    for (const node of other.nodes) {
      expect(pictureOf(container).places[node.id], node.id).toBe(`translate(${String(node.x)} ${String(node.y)})`);
    }
  });

  it('is tidied by the fit tool: laid out whole again and fitted, and by nothing else', () => {
    const start = hubGraph(4, 3);
    const grown = hubGraph(4, 3, [[0, 6, 3]]);
    const { container, rerender } = render(<GraphCanvas {...props(start)} />);
    rerender(<GraphCanvas {...props(grown)} />);
    const before = pictureOf(container);
    const whole = layoutGraph(buildModel(grown.nodes, grown.edges, 'c'), 'rings', 2);
    expect(before.places.s0l4).not.toBe(`translate(${String(whole.byId.get('s0l4')?.x)} ${String(whole.byId.get('s0l4')?.y)})`);

    fireEvent.click(fitTool());
    const after = pictureOf(container);
    for (const node of whole.nodes) {
      expect(after.places[node.id], node.id).toBe(`translate(${String(node.x)} ${String(node.y)})`);
    }

    // The next change is made from the tidy layout, and moves nothing.
    rerender(<GraphCanvas {...props(hubGraph(4, 3, [[0, 7, 3]]))} />);
    for (const [id, place] of Object.entries(after.places)) {
      expect(pictureOf(container).places[id], id).toBe(place);
    }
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

  it('is laid out whole each time, and fitted again while it has not been moved, when it is layered', () => {
    const start = hubGraph(4, 3);
    const grown = hubGraph(4, 3, [[0, 12, 3]]);
    const { container, rerender } = render(<GraphCanvas {...props(start, { layout: 'layers' })} />);
    const before = pictureOf(container);
    rerender(<GraphCanvas {...props(grown, { layout: 'layers' })} />);
    expect(pictureOf(container).view).not.toBe(before.view);
    expect(fitTool().getAttribute('data-ov-offered')).toBeNull();
  });
});
