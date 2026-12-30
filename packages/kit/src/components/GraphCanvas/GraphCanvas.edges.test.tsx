import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { VisualSourceProvider, type VisualSource } from '../ResourceGlyph';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { EDGE_SLOP } from './hit';
import * as layouts from './layout';
import { buildModel } from './model';
import { pathData, pathPoint } from './path';
import type { CanvasEdge, CanvasNode, GraphSlot } from './types';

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

/** An application with one connection to its settings, and one to a credential. */
const small = (): { readonly nodes: CanvasNode[]; readonly edges: CanvasEdge[] } => ({
  nodes: [
    {
      id: 'app',
      kind: 'application',
      label: 'checkout-api',
      step: 0,
      state: 'present',
      live: true,
    },
    {
      id: 'cfg',
      kind: 'settings',
      label: 'checkout-api-config',
      step: 1,
      state: 'present',
      live: true,
    },
    {
      id: 'key',
      kind: 'credential',
      label: 'checkout-api-db',
      step: 1,
      state: 'present',
      live: true,
    },
  ],
  edges: [
    { id: 'e1', from: 'app', to: 'cfg', label: 'uses', role: 'reference', state: 'present' },
    { id: 'e2', from: 'app', to: 'key', label: 'uses', role: 'reference', state: 'present' },
  ],
});

const ready = () => ({
  state: 'ready' as const,
  label: 'Graph',
  ...small(),
  kinds: SAMPLE_KINDS,
  nouns: SAMPLE_NOUNS,
  centreId: 'app',
  onSelect: vi.fn(),
});

const canvasOf = (container: HTMLElement): HTMLElement =>
  container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
const cameraOf = (container: HTMLElement): HTMLElement =>
  container.querySelector<HTMLElement>('[data-ov-camera]')!;

/** Project through the painted CSS matrix shared by the SVG lines and HTML cards. */
function screenOfWorld(
  container: HTMLElement,
  x: number,
  y: number,
): { readonly clientX: number; readonly clientY: number } {
  const { left, top } = canvasOf(container).getBoundingClientRect();
  const [a, b, c, d, tx, ty] = /^matrix\((.+)\)$/
    .exec(cameraOf(container).style.transform)!
    .at(1)!
    .split(',');
  return {
    clientX: left + Number(tx) + Number(a) * x + Number(c) * y,
    clientY: top + Number(ty) + Number(b) * x + Number(d) * y,
  };
}

const press = (
  element: HTMLElement,
  point: { readonly clientX: number; readonly clientY: number },
) => {
  fireEvent.pointerDown(element, { ...point, pointerId: 1, pointerType: 'mouse', button: 0 });
  fireEvent.pointerUp(element, { ...point, pointerId: 1, pointerType: 'mouse', button: 0 });
};

const middleOf = (edgeId: string) => {
  const { nodes, edges } = small();
  const layout = layouts.layoutGraph(buildModel(nodes, edges, 'app'), 'rings', 2);
  return layout.edges.find((edge) => edge.id === edgeId)!.route.labelAt;
};

describe('GraphCanvas connections', () => {
  it('selects the connection that is clicked, on its line or its word, and asks for the node selection to be cleared', () => {
    const props = ready();
    const onSelectEdge = vi.fn();
    const { container } = render(
      <GraphCanvas {...props} selectedId="app" onSelectEdge={onSelectEdge} />,
    );
    const at = middleOf('e1');
    press(canvasOf(container), screenOfWorld(container, at.x, at.y));
    expect(onSelectEdge).toHaveBeenLastCalledWith('e1');
    expect(props.onSelect).toHaveBeenLastCalledWith(undefined);
    press(canvasOf(container), screenOfWorld(container, at.x, at.y + 4));
    expect(onSelectEdge).toHaveBeenCalledTimes(2);
  });

  it('picks a word on a routed reference away from the intervening node, but not when zoom hides it', () => {
    const props = ready();
    const nodes = props.nodes.map((node, tier): CanvasNode => ({ ...node, label: node.id, tier }));
    const lanes = nodes.map(({ label }, tier) => ({ tier, label }));
    const edges: CanvasEdge[] = [
      { ...props.edges.at(0)!, label: undefined, role: 'flow' },
      { ...props.edges.at(1)!, label: 'depends on', role: 'reference' },
      { id: 'e3', from: 'cfg', to: 'key', role: 'flow', state: 'present' },
    ];
    const options = { direction: 'down' as const, groups: [], lanes };
    const input = {
      ...props,
      nodes,
      edges,
      centreId: undefined,
      layout: 'flow' as const,
      ...options,
      onSelectEdge: vi.fn(),
    };
    const layout = layouts.layoutGraph(
      buildModel(nodes, edges, undefined, false),
      'flow',
      2,
      undefined,
      { ...options, aspect: 1.6 },
    );
    const path = layout.edges.find(({ id }) => id === 'e2')!.route.path;
    const blocker = layout.byId.get('cfg')!.box;
    const { container, rerender } = render(
      <GraphCanvas {...input} viewport={{ x: 100, y: 50, k: 0.6 }} />,
    );
    const group = canvasOf(container);
    expect(cameraOf(container).dataset.ovZoom).toBe('full');
    expect(container.querySelector('svg g[data-ov-id="e2"] path')?.getAttribute('d')).toBe(
      pathData(path),
    );
    expect(container.querySelector('svg text[data-ov-id="e2"]')).toBeNull();
    const point = pathPoint(path, 0.25);
    fireEvent.pointerMove(group, {
      ...screenOfWorld(container, point.x, point.y),
      pointerType: 'mouse',
    });
    const word = container.querySelector('svg text[data-ov-id="e2"]')!;
    expect(word.textContent).toBe('depends on');
    const centre = Number(word.getAttribute('x'));
    const y = Number(word.getAttribute('y'));
    // Use the outer tip of the word, outside the line's hit slop even when zoomed out.
    const x = centre + (centre < (blocker.x0 + blocker.x1) / 2 ? -30 : 30);
    expect(x < blocker.x0 || x > blocker.x1 || y < blocker.y0 || y > blocker.y1).toBe(true);
    press(group, screenOfWorld(container, x, y));
    expect(input.onSelectEdge).toHaveBeenCalledExactlyOnceWith('e2');

    // Full detail holds down to 0.55. From compact it takes 0.65 to reveal the word again.
    const zoomTo = (k: number) => {
      rerender(<GraphCanvas {...input} selectedEdgeId="e2" viewport={{ x: 100, y: 50, k }} />);
    };

    zoomTo(0.55);
    expect(container.querySelector('svg text[data-ov-id="e2"]')?.textContent).toBe('depends on');
    zoomTo(0.54);
    expect(cameraOf(container).dataset.ovZoom).toBe('compact');
    expect(container.querySelector('svg text[data-ov-id="e2"]')).toBeNull();
    press(group, screenOfWorld(container, x, y));
    expect(input.onSelectEdge.mock.calls).toEqual([['e2'], [undefined]]);
    zoomTo(0.64);
    expect(container.querySelector('svg text[data-ov-id="e2"]')).toBeNull();
    zoomTo(0.65);
    expect(container.querySelector('svg text[data-ov-id="e2"]')?.textContent).toBe('depends on');
    press(group, screenOfWorld(container, x, y));
    expect(input.onSelectEdge.mock.calls).toEqual([['e2'], [undefined], ['e2']]);
  });

  it('keeps panel paths selectable without hover or selection words and preserves the complete list label', () => {
    const props = ready();
    const nodes = props.nodes.slice(0, 2);
    const edges: CanvasEdge[] = [
      { ...props.edges.at(0)!, label: 'uses configuration', role: 'flow' },
    ];
    const input = {
      ...props,
      nodes,
      edges,
      layout: 'flow',
      presentation: 'panel',
      viewport: { x: 100, y: 50, k: 1 },
      onSelectEdge: vi.fn(),
      onViewChange: vi.fn(),
    } as const;
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const group = canvasOf(container);
    const middle = layouts
      .layoutGraph(buildModel(nodes, edges, 'app', false), 'flow', 2)
      .edges.at(0)!.route.labelAt;
    const point = screenOfWorld(container, middle.x, middle.y);
    fireEvent.pointerMove(group, { ...point, pointerType: 'mouse' });
    expect(container.querySelector('svg text[data-ov-id="e1"]')).toBeNull();
    press(group, point);
    expect(input.onSelectEdge).toHaveBeenCalledWith('e1');
    rerender(<GraphCanvas {...input} selectedEdgeId="e1" />);
    expect(container.querySelector('svg text[data-ov-id="e1"]')).toBeNull();
    rerender(<GraphCanvas {...input} selectedEdgeId="e1" view="list" />);
    expect(within(container).getByRole('button', { name: /^Uses configuration /u })).toBeTruthy();
  });

  it('shows and picks a flow word only on line selection or hover, not when its endpoint is selected', () => {
    const props = ready();
    const nodes = props.nodes.slice(0, 2);
    const edges: CanvasEdge[] = [
      { ...props.edges.at(0)!, label: 'uses configuration', role: 'flow' },
    ];
    const input = {
      ...props,
      nodes,
      edges,
      layout: 'flow' as const,
      viewport: { x: 100, y: 50, k: 1 },
      onSelectEdge: vi.fn(),
    };
    const middle = layouts
      .layoutGraph(buildModel(nodes, edges, 'app', false), 'flow', 2)
      .edges.at(0)!.route.labelAt;
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const group = canvasOf(container);
    const word = screenOfWorld(container, middle.x, middle.y + EDGE_SLOP + 1);
    fireEvent.keyDown(group, { key: 'c' });
    expect(container.querySelector('svg text[data-ov-id="e1"]')).toBeNull();
    press(group, word);
    for (const node of nodes) {
      rerender(<GraphCanvas {...input} selectedId={node.id} />);
      expect(container.querySelector('svg text[data-ov-id="e1"]')).toBeNull();
      press(group, word);
    }

    expect(input.onSelectEdge).not.toHaveBeenCalled();

    rerender(<GraphCanvas {...input} selectedEdgeId="e1" />);
    expect(container.querySelector('svg text[data-ov-id="e1"]')?.textContent).toBe(
      'uses configuration',
    );
    press(group, word);
    rerender(<GraphCanvas {...input} />);
    fireEvent.pointerMove(group, {
      ...screenOfWorld(container, middle.x, middle.y),
      pointerType: 'mouse',
    });
    fireEvent.pointerMove(group, { ...word, pointerType: 'mouse' });
    expect(container.querySelector('svg text[data-ov-id="e1"]')?.textContent).toBe(
      'uses configuration',
    );
    press(group, word);
    expect(input.onSelectEdge.mock.calls).toEqual([['e1'], ['e1']]);
  });

  it.each([
    { zoom: 'full', k: 1 },
    { zoom: 'compact', k: 0.45 },
    { zoom: 'overview', k: 0.2 },
  ])(
    'keeps weak and strong lines between the same ends distinct and independently selectable at $zoom zoom',
    ({ zoom, k }) => {
      const props = ready();
      const route = { ...props.edges.at(0)!, role: 'flow' as const };
      const edges: CanvasEdge[] = [
        { ...route, id: 'reads', label: 'reads', strength: 'weak' },
        { ...route, id: 'writes', label: 'writes' },
      ];
      const onSelectEdge = vi.fn();
      const { container } = render(
        <GraphCanvas
          {...props}
          nodes={props.nodes.slice(0, 2)}
          edges={edges}
          layout="flow"
          viewport={{ x: 100, y: 50, k }}
          onSelectEdge={onSelectEdge}
        />,
      );
      const group = canvasOf(container);
      expect(cameraOf(container).dataset.ovZoom).toBe(zoom);
      expect(
        group.querySelector('svg g[data-ov-id="reads"]')?.getAttribute('data-ov-strength'),
      ).toBe('weak');
      expect(
        group.querySelector('svg g[data-ov-id="writes"]')?.hasAttribute('data-ov-strength'),
      ).toBe(false);
      expect(within(group).queryByText('×2')).toBeNull();
      expect(screen.queryByRole('button', { name: '1 connection merged' })).toBeNull();

      fireEvent.keyDown(group, { key: 'c' });
      fireEvent.keyDown(group, { key: 'Enter' });
      fireEvent.keyDown(group, { key: 'c' });
      fireEvent.keyDown(group, { key: ' ' });
      expect(onSelectEdge.mock.calls).toEqual([['reads'], ['writes']]);
    },
  );

  it('opens a counted line before selecting, returns focus, and remembers the original instead of its representative', () => {
    const props = ready();
    const nodes = props.nodes.slice(0, 2);
    const edges: CanvasEdge[] = [
      { ...props.edges.at(0)!, id: 'z', label: 'reads', strength: 'strong' },
      { ...props.edges.at(0)!, id: 'a', label: 'writes', role: 'flow' },
    ];
    const input = { ...props, nodes, edges, layout: 'flow' as const, onSelectEdge: vi.fn() };
    const { container, rerender } = render(<GraphCanvas {...input} selectedId="app" />);
    const group = canvasOf(container);
    expect(cameraOf(container).dataset.ovZoom).toBe('full');
    expect(group.querySelector('svg g[data-ov-id="z"]')).toBeNull();
    const count = within(group).getByText('×2', { selector: 'svg text[data-ov-id="a"]' });
    const x = Number(count.getAttribute('x'));
    const y = Number(count.getAttribute('y'));
    press(group, screenOfWorld(container, x, y));
    const choices = screen.getByRole('group', { name: /2 merged/ });
    const buttons = within(choices).getAllByRole('button');
    expect(buttons).toHaveLength(2);
    const first = buttons.at(0)!;
    const second = buttons.at(1)!;
    expect(document.activeElement).toBe(first);
    expect(first.textContent).toMatch(/checkout-api.*writes.*checkout-api-config.*strong/i);
    expect(second.textContent).toMatch(/checkout-api.*reads.*checkout-api-config.*strong/i);
    expect(input.onSelectEdge).not.toHaveBeenCalled();
    expect(input.onSelect).not.toHaveBeenCalled();
    fireEvent.keyDown(first, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(second);
    fireEvent.click(second);
    expect(input.onSelectEdge).toHaveBeenCalledExactlyOnceWith('z');
    expect(input.onSelect).toHaveBeenCalledExactlyOnceWith(undefined);
    expect(document.activeElement).toBe(group);

    rerender(<GraphCanvas {...input} selectedEdgeId="z" />);
    const picked = group.querySelectorAll('svg g[data-ov-picked="true"]');
    expect(picked).toHaveLength(1);
    expect(picked.item(0).getAttribute('data-ov-id')).toBe('a');
    fireEvent.keyDown(group, { key: 'Enter' });
    const selected = screen.getByRole('button', { name: /reads/i, pressed: true });
    expect(document.activeElement).toBe(selected);
    fireEvent.keyDown(selected, { key: 'Escape' });
    expect(document.activeElement).toBe(group);
    expect(screen.queryByRole('group', { name: /2 merged/ })).toBeNull();
    expect(input.onSelectEdge).toHaveBeenCalledTimes(1);

    // Zoom the fitted pair from 1 to 0.512. The count disappears, but the line still opens its originals.
    const zoomOut = screen.getByRole('button', { name: 'Zoom out' });
    fireEvent.click(zoomOut);
    fireEvent.click(zoomOut);
    expect(container.querySelector('svg text[data-ov-id="a"]')?.textContent).toContain('×2');
    fireEvent.click(zoomOut);
    expect(cameraOf(container).dataset.ovZoom).toBe('compact');
    expect(container.querySelector('svg text[data-ov-id="a"]')).toBeNull();
    press(group, screenOfWorld(container, x, y));
    const reopened = screen.getByRole('button', { name: /reads/i, pressed: true });
    expect(document.activeElement).toBe(reopened);
    fireEvent.keyDown(reopened, { key: 'Escape' });
    expect(document.activeElement).toBe(group);
    expect(input.onSelectEdge).toHaveBeenCalledTimes(1);
    fireEvent.keyDown(group, { key: 'l' });
    expect(
      container.querySelectorAll('li[data-ov-edge="z"] button[aria-pressed="true"]'),
    ).toHaveLength(2);
    expect(
      container.querySelectorAll('li[data-ov-edge="a"] button[aria-pressed="false"]'),
    ).toHaveLength(2);
  });

  it('hits a loop on its curve and visits it as a connection, without adding a keyboard neighbour', () => {
    const props = ready();
    const nodes = props.nodes.slice(0, 1);
    const edges: CanvasEdge[] = [
      { id: 'loop', from: 'app', to: 'app', role: 'flow', label: 'retries', state: 'present' },
    ];
    const input = {
      ...props,
      nodes,
      edges,
      layout: 'flow' as const,
      viewport: { x: 100, y: 50, k: 1 },
      onSelectEdge: vi.fn(),
    };
    const { container } = render(<GraphCanvas {...input} />);
    const group = canvasOf(container);
    const { path } = layouts
      .layoutGraph(buildModel(nodes, edges, 'app', false), 'flow', 2)
      .edges.at(0)!.route;
    expect(path.kind).toBe('curve');
    expect(container.querySelector('svg g[data-ov-id="loop"] path')?.getAttribute('d')).toBe(
      pathData(path),
    );
    const at = pathPoint(path, 0.5);
    press(group, screenOfWorld(container, at.x, at.y));
    expect(input.onSelectEdge).toHaveBeenCalledExactlyOnceWith('loop');
    fireEvent.keyDown(group, { key: 'Home' });
    fireEvent.keyDown(group, { key: 'c' });
    expect(screen.getAllByRole('status').at(0)?.textContent).toMatch(/retries.*checkout-api/i);
    fireEvent.keyDown(group, { key: 'n' });
    fireEvent.keyDown(group, { key: 'Enter' });
    expect(input.onSelectEdge.mock.calls).toEqual([['loop'], ['loop']]);
    expect(input.onSelect).not.toHaveBeenCalled();
  });

  it('raises the incident lines and spine to the centre on hover and selection without another placement', () => {
    const props = ready();
    const nodes = [...props.nodes, { ...props.nodes.at(1)!, id: 'other', label: 'other' }];
    const edges: CanvasEdge[] = [
      { id: 'start', from: 'app', to: 'cfg', role: 'flow', state: 'present' },
      { id: 'end', from: 'cfg', to: 'key', role: 'flow', state: 'present' },
      { id: 'side', from: 'app', to: 'other', role: 'hierarchy', state: 'present' },
    ];
    const input = {
      ...props,
      nodes,
      edges,
      layout: 'flow' as const,
      viewport: { x: 100, y: 50, k: 1 },
      onSelectEdge: vi.fn(),
    };
    const placed = layouts.layoutGraph(
      buildModel(nodes, edges, 'app', false),
      'flow',
      2,
      undefined,
      { direction: 'right', groups: [], aspect: 1.6 },
    );
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const group = canvasOf(container);
    const start = container.querySelector('svg g[data-ov-id="start"]')!;
    const end = container.querySelector('svg g[data-ov-id="end"]')!;
    const side = container.querySelector('svg g[data-ov-id="side"]')!;
    const card = (id: string) =>
      container.querySelector<HTMLElement>(`[data-ov-form="card"][data-ov-id="${id}"]`)!;
    const other = card('other');
    const key = placed.byId.get('key')!;
    const placement = vi.spyOn(layouts, 'layoutGraph');
    try {
      const point = screenOfWorld(container, key.x, key.y);
      fireEvent.pointerMove(group, { ...point, pointerType: 'mouse' });
      expect(card('key').getAttribute('data-ov-hovered')).toBe('true');
      expect(start.getAttribute('data-ov-selected')).toBe('true');
      expect(end.getAttribute('data-ov-selected')).toBe('true');
      expect(side.getAttribute('data-ov-muted')).toBe('true');
      expect(other.getAttribute('data-ov-muted')).toBe('true');
      fireEvent.pointerLeave(group);
      expect(side.hasAttribute('data-ov-muted')).toBe(false);
      expect(start.hasAttribute('data-ov-selected')).toBe(false);

      rerender(<GraphCanvas {...input} selectedId="key" />);
      expect(start.getAttribute('data-ov-selected')).toBe('true');
      expect(side.getAttribute('data-ov-muted')).toBe('true');
      rerender(<GraphCanvas {...input} selectedEdgeId="end" />);
      expect(start.getAttribute('data-ov-muted')).toBe('true');
      expect(end.getAttribute('data-ov-picked')).toBe('true');
      expect(card('app').getAttribute('data-ov-muted')).toBe('true');
      for (const id of ['cfg', 'key']) {
        expect(card(id).hasAttribute('data-ov-muted')).toBe(false);
      }

      press(card('key'), point);
      expect(input.onSelect).toHaveBeenCalledExactlyOnceWith('key');
      expect(input.onSelectEdge).toHaveBeenCalledExactlyOnceWith(undefined);
      expect(placement).not.toHaveBeenCalled();
    } finally {
      placement.mockRestore();
    }
  });

  it('reveals a read-only flow word on hover without taking a click meant for the background', () => {
    const props = ready();
    const nodes = props.nodes.slice(0, 2);
    const edges: CanvasEdge[] = [{ ...props.edges.at(0)!, role: 'flow' }];
    const { container } = render(
      <GraphCanvas
        {...props}
        nodes={nodes}
        edges={edges}
        layout="flow"
        viewport={{ x: 100, y: 50, k: 1 }}
      />,
    );
    const { labelAt } = layouts
      .layoutGraph(buildModel(nodes, edges, 'app', false), 'flow', 2)
      .edges.at(0)!.route;
    const group = canvasOf(container);
    const point = screenOfWorld(container, labelAt.x, labelAt.y);
    fireEvent.pointerMove(group, { ...point, pointerType: 'mouse' });
    expect(container.querySelector('svg text[data-ov-id="e1"]')?.textContent).toBe('uses');
    press(group, point);
    expect(props.onSelect).toHaveBeenCalledExactlyOnceWith(undefined);
  });

  it('passes the line by when the caller cannot take a selected connection', () => {
    const props = ready();
    const { container } = render(<GraphCanvas {...props} />);
    const at = middleOf('e1');
    press(canvasOf(container), screenOfWorld(container, at.x, at.y));
    expect(props.onSelect).toHaveBeenLastCalledWith(undefined);
  });

  it('draws the line of an equivalent pair double, along the same route as a single line, and no other line', () => {
    const props = ready();
    // A reference to a leaf would dock on its owner: a flow line and an equivalent pair stay lines.
    const edges = [
      { ...props.edges.at(0)!, directed: false, equivalent: true },
      { ...props.edges.at(1)!, role: 'flow' as const },
    ];
    const { container } = render(<GraphCanvas {...props} layout="flow" edges={edges} />);
    const double = container.querySelector('svg g[data-ov-id="e1"]')!;
    const [line, core] = double.querySelectorAll('path');
    expect(double.getAttribute('data-ov-equivalent')).toBe('true');
    expect(double.querySelectorAll('path')).toHaveLength(2);
    expect(core?.getAttribute('d')).toBe(line?.getAttribute('d'));
    const single = container.querySelector('svg g[data-ov-id="e2"]')!;
    expect(single.hasAttribute('data-ov-equivalent')).toBe(false);
    expect(single.querySelectorAll('path')).toHaveLength(1);
  });

  it('draws the selected connection in the accent', () => {
    const { container } = render(
      <GraphCanvas {...ready()} selectedEdgeId="e2" onSelectEdge={vi.fn()} />,
    );
    expect(container.querySelector('svg g[data-ov-id="e2"]')?.getAttribute('data-ov-picked')).toBe(
      'true',
    );
    expect(
      container.querySelector('svg g[data-ov-id="e1"]')?.getAttribute('data-ov-picked'),
    ).toBeNull();
  });

  it("moves the keyboard along the focused node's connections on C, says each, and selects on Enter", () => {
    const onSelectEdge = vi.fn();
    const { container, rerender } = render(
      <GraphCanvas {...ready()} onSelectEdge={onSelectEdge} />,
    );
    const group = canvasOf(container);
    fireEvent.keyDown(group, { key: 'c' });
    const first = screen.getAllByRole('status')[0]?.textContent ?? '';
    expect(first).toMatch(/checkout-api-(config|db)/);
    fireEvent.keyDown(group, { key: 'c' });
    expect(screen.getAllByRole('status')[0]?.textContent).not.toBe(first);
    fireEvent.keyDown(group, { key: 'C', shiftKey: true });
    expect(screen.getAllByRole('status')[0]?.textContent).toBe(first);
    fireEvent.keyDown(group, { key: 'Enter' });
    expect(onSelectEdge).toHaveBeenCalledTimes(1);
    rerender(
      <GraphCanvas
        {...ready()}
        selectedEdgeId={onSelectEdge.mock.calls[0]?.[0]}
        onSelectEdge={onSelectEdge}
      />,
    );
    fireEvent.keyDown(group, { key: 'Escape' });
    expect(onSelectEdge).toHaveBeenLastCalledWith(undefined);
  });

  it('lets Enter pin an already selected node unless it can open, and Escape clear it', () => {
    const input = { ...ready(), selectedId: 'cfg' };
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const group = canvasOf(container);
    fireEvent.keyDown(group, { key: 'Enter' });
    expect(input.onSelect).toHaveBeenCalledExactlyOnceWith('cfg');

    const onActivate = vi.fn();
    rerender(
      <GraphCanvas
        {...input}
        nodes={input.nodes.map((node) => ({ ...node, live: false }))}
        onActivate={onActivate}
      />,
    );
    fireEvent.keyDown(group, { key: 'Enter' });
    expect(onActivate).not.toHaveBeenCalled();
    expect(input.onSelect.mock.calls).toEqual([['cfg'], ['cfg']]);

    rerender(<GraphCanvas {...input} onActivate={onActivate} />);
    fireEvent.keyDown(group, { key: 'Enter' });
    expect(onActivate).toHaveBeenCalledExactlyOnceWith('cfg');
    expect(input.onSelect).toHaveBeenCalledTimes(2);
    fireEvent.keyDown(group, { key: 'Escape' });
    expect(input.onSelect).toHaveBeenLastCalledWith(undefined);
  });

  it('does not take C when connections cannot be selected', () => {
    const { container } = render(<GraphCanvas {...ready()} />);
    expect(fireEvent.keyDown(canvasOf(container), { key: 'c' })).toBe(true);
  });

  it('announces the connection Enter will select after returning from another node’s list row', () => {
    const props = { ...ready(), selectedId: 'key', onSelectEdge: vi.fn() };
    const { container, rerender } = render(<GraphCanvas {...props} view="list" />);
    fireEvent.click(container.querySelector('li[data-ov-edge="e1"] button')!);
    rerender(<GraphCanvas {...props} selectedId={undefined} selectedEdgeId="e1" />);
    const group = canvasOf(container);
    act(() => {
      group.focus();
    });
    const spoken = screen.getAllByRole('status')[0]?.textContent;
    expect(spoken).toContain('checkout-api-config');
    expect(spoken).not.toContain('checkout-api-db');
    fireEvent.keyDown(group, { key: 'Enter' });
    expect(props.onSelectEdge.mock.calls).toEqual([['e1'], ['e1']]);
  });

  it('puts every connection in the list as a button that selects it, pressed while it is selected', () => {
    const onSelectEdge = vi.fn();
    const { container } = render(
      <GraphCanvas {...ready()} view="list" selectedEdgeId="e1" onSelectEdge={onSelectEdge} />,
    );
    const buttons = [...container.querySelectorAll<HTMLElement>('li[data-ov-edge] button')];
    expect(buttons.length).toBe(4);
    expect(buttons.filter((button) => button.getAttribute('aria-pressed') === 'true').length).toBe(
      2,
    );
    fireEvent.click(buttons.at(0)!);
    expect(onSelectEdge).toHaveBeenCalledTimes(1);
  });
});

describe('GraphCanvas slots', () => {
  const slots: GraphSlot[] = [{ id: 'none', nodeId: 'app', side: 'below', label: 'No dependants' }];

  it('draws the pill beside its node, notes it in the list, and says it when the keyboard reaches the node', () => {
    const { container, rerender } = render(<GraphCanvas {...ready()} slots={slots} />);
    expect(container.querySelector('svg g[data-ov-slot="none"]')?.textContent).toBe(
      'No dependants',
    );
    fireEvent.keyDown(canvasOf(container), { key: 'Home' });
    expect(screen.getAllByRole('status')[0]?.textContent).toContain('No dependants');
    rerender(<GraphCanvas {...ready()} slots={slots} view="list" />);
    expect(container.querySelector('li[data-ov-slot]')?.textContent).toBe('No dependants');
  });
});

describe('GraphCanvas key', () => {
  const few = {
    title: 'Key',
    defaultOpen: true,
    entries: [{ kind: 'node' as const, state: 'removed' as const, label: 'Removed' }],
  };
  const many = {
    title: 'Key',
    defaultOpen: true,
    entries: Array.from({ length: 12 }, () => ({
      kind: 'node' as const,
      state: 'removed' as const,
      label: 'x'.repeat(100),
    })),
  };

  it('opens by itself where it covers no node of the fitted graph', () => {
    render(<GraphCanvas {...ready()} legend={few} />);
    expect(screen.getByRole('group', { name: 'Key' })).toBeTruthy();
  });

  it('stays closed where it would cover a node, and opens when asked', () => {
    render(<GraphCanvas {...ready()} legend={many} />);
    expect(screen.queryByRole('group', { name: 'Key' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Key' }));
    expect(screen.getByRole('group', { name: 'Key' })).toBeTruthy();
  });
});

describe('GraphCanvas icons', () => {
  const visuals: Record<
    string,
    { readonly icon?: string; readonly src?: string; readonly tone?: 'orange' | 'purple' }
  > = {
    'res:own': { icon: 'server', tone: 'orange' },
    'type:history': { icon: 'history', tone: 'purple' },
    'res:picture': { src: '/pictures/own.png' },
  };
  const source: VisualSource = { get: (key) => visuals[key], subscribe: () => () => undefined };
  const nodes: CanvasNode[] = [
    {
      id: 'app',
      kind: 'application',
      label: 'own',
      step: 0,
      state: 'present',
      visual: { visual: 'res:own', type: 'type:history' },
    },
    {
      id: 'typed',
      kind: 'settings',
      label: 'typed',
      step: 1,
      state: 'present',
      visual: { visual: 'res:none', type: 'type:history' },
    },
    { id: 'plain', kind: 'credential', label: 'plain', step: 1, state: 'present' },
    {
      id: 'picture',
      kind: 'host',
      label: 'picture',
      step: 1,
      state: 'present',
      visual: { visual: 'res:picture', fallback: 'box' },
    },
  ];
  const edges: CanvasEdge[] = nodes
    .slice(1)
    .map((node) => ({
      id: `e-${node.id}`,
      from: 'app',
      to: node.id,
      label: undefined,
      state: 'present',
    }));
  const glyphOf = (container: HTMLElement, id: string) =>
    container.querySelector(`svg g[data-ov-hue][data-ov-id="${id}"] [data-ov-glyph]`);

  it("draws a node's own visual, then its type's, then the glyph of its kind", () => {
    const { container } = render(
      <VisualSourceProvider source={source}>
        <GraphCanvas {...ready()} nodes={nodes} edges={edges} />
      </VisualSourceProvider>,
    );
    expect(glyphOf(container, 'app')?.getAttribute('data-ov-glyph')).toBe('server');
    expect(glyphOf(container, 'app')?.getAttribute('data-ov-tone')).toBe('orange');
    expect(glyphOf(container, 'typed')?.getAttribute('data-ov-glyph')).toBe('history');
    expect(glyphOf(container, 'typed')?.getAttribute('data-ov-tone')).toBe('purple');
    expect(glyphOf(container, 'plain')?.getAttribute('data-ov-glyph')).toBe(
      SAMPLE_KINDS.credential?.glyph,
    );
  });

  it('draws a visual the source gained after the first draw and before anything listened, which no listener was told of', () => {
    let gained: { readonly icon: 'history'; readonly tone: 'purple' } | undefined;
    const late: VisualSource = {
      get: (key) => (key === 'type:history' ? gained : undefined),
      // The window's defaults arrive after the first draw: here, as the canvas begins to listen, and no listener is told.
      subscribe: () => {
        gained = { icon: 'history', tone: 'purple' };
        return () => undefined;
      },
    };
    const { container } = render(
      <VisualSourceProvider source={late}>
        <GraphCanvas
          {...ready()}
          nodes={[
            {
              id: 'typed',
              kind: 'settings',
              label: 'typed',
              step: 0,
              state: 'present',
              visual: { type: 'type:history' },
            },
          ]}
          edges={[]}
        />
      </VisualSourceProvider>,
    );
    expect(glyphOf(container, 'typed')?.getAttribute('data-ov-glyph')).toBe('history');
    expect(glyphOf(container, 'typed')?.getAttribute('data-ov-tone')).toBe('purple');
  });

  it('draws the glyph of its kind where the window has no visual source at all', () => {
    const { container } = render(<GraphCanvas {...ready()} nodes={nodes} edges={edges} />);
    expect(glyphOf(container, 'app')?.getAttribute('data-ov-glyph')).toBe(
      SAMPLE_KINDS.application?.glyph,
    );
  });

  it('draws a picture, and the fallback glyph from then on when the picture cannot be loaded', () => {
    const { container } = render(
      <VisualSourceProvider source={source}>
        <GraphCanvas {...ready()} nodes={nodes} edges={edges} />
      </VisualSourceProvider>,
    );
    const picture = container.querySelector(
      'svg g[data-ov-id="picture"] image[data-ov-picture="image"]',
    );
    expect(picture?.getAttribute('href')).toBe('/pictures/own.png');
    expect(glyphOf(container, 'picture')).toBeNull();
    act(() => {
      fireEvent.error(picture!);
    });
    expect(container.querySelector('svg g[data-ov-id="picture"] image')).toBeNull();
    expect(glyphOf(container, 'picture')?.getAttribute('data-ov-glyph')).toBe('box');
  });
});
