import { act, fireEvent, render, screen } from '@testing-library/react';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { VisualSourceProvider, type VisualSource } from '../ResourceGlyph';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import type { CanvasEdge, CanvasNode, GraphSlot } from './types';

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
    { id: 'app', kind: 'application', label: 'checkout-api', step: 0, state: 'present', live: true },
    { id: 'cfg', kind: 'settings', label: 'checkout-api-config', step: 1, state: 'present', live: true },
    { id: 'key', kind: 'credential', label: 'checkout-api-db', step: 1, state: 'present', live: true },
  ],
  edges: [
    { id: 'e1', from: 'app', to: 'cfg', label: 'uses', role: 'reference', state: 'present' },
    { id: 'e2', from: 'app', to: 'key', label: 'uses', role: 'reference', state: 'present' },
  ],
});

const ready = () => ({ state: 'ready' as const, label: 'Graph', ...small(), kinds: SAMPLE_KINDS, nouns: SAMPLE_NOUNS, centreId: 'app', onSelect: vi.fn() });

const canvasOf = (container: HTMLElement): HTMLElement => container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;

/** Where a point of the graph is on the screen: the pan and zoom of the group the shapes are in. */
function screenOfWorld(container: HTMLElement, x: number, y: number): { readonly clientX: number; readonly clientY: number } {
  const shape = container.querySelector('svg g[data-ov-hue]')!;
  const outer = /translate\(([^ ]+) ([^)]+)\) scale\(([^)]+)\)/.exec(shape.parentElement!.parentElement!.getAttribute('transform') ?? '')!;
  return { clientX: Number(outer[1]) + Number(outer[3]) * x, clientY: Number(outer[2]) + Number(outer[3]) * y };
}

const press = (element: HTMLElement, point: { readonly clientX: number; readonly clientY: number }) => {
  fireEvent.pointerDown(element, { ...point, pointerId: 1, pointerType: 'mouse', button: 0 });
  fireEvent.pointerUp(element, { ...point, pointerId: 1, pointerType: 'mouse', button: 0 });
};

const middleOf = (edgeId: string) => {
  const { nodes, edges } = small();
  const layout = layoutGraph(buildModel(nodes, edges, 'app'), 'rings', 2);
  return layout.edges.find((edge) => edge.id === edgeId)!.route.labelAt;
};

describe('GraphCanvas connections', () => {
  it('selects the connection that is clicked, on its line or its word, and asks for the node selection to be cleared', () => {
    const props = ready();
    const onSelectEdge = vi.fn();
    const { container } = render(<GraphCanvas {...props} selectedId="app" onSelectEdge={onSelectEdge} />);
    const at = middleOf('e1');
    press(canvasOf(container), screenOfWorld(container, at.x, at.y));
    expect(onSelectEdge).toHaveBeenLastCalledWith('e1');
    expect(props.onSelect).toHaveBeenLastCalledWith(undefined);
    press(canvasOf(container), screenOfWorld(container, at.x, at.y + 4));
    expect(onSelectEdge).toHaveBeenCalledTimes(2);
  });

  it('picks the drawn word away from its blocked midpoint, but not when zoom hides it', () => {
    const props = ready();
    // The vertical connection from the first tier to the last must move its word past the middle node.
    const nodes = props.nodes.map((node, tier): CanvasNode => ({ ...node, label: node.id, tier }));
    const lanes = nodes.map(({ label }, tier) => ({ tier, label }));
    const edges: CanvasEdge[] = [
      { ...props.edges.at(0)!, label: undefined, role: 'flow' },
      // The reference crosses the chain without changing the last node's spine parent.
      { ...props.edges.at(1)!, label: 'depends on', role: 'reference' },
      { id: 'e3', from: 'cfg', to: 'key', role: 'flow', state: 'present' },
    ];
    const options = { direction: 'down' as const, groups: [], lanes };
    const input = { ...props, nodes, edges, centreId: undefined, layout: 'flow' as const, ...options, onSelectEdge: vi.fn() };
    const layout = layoutGraph(buildModel(nodes, edges, undefined, false), 'flow', 2, undefined, options);
    const middle = layout.edges.find(({ id }) => id === 'e2')!.route.labelAt;
    const blocker = layout.byId.get('cfg')!.box;
    expect(middle.x).toBeGreaterThan(blocker.x0);
    expect(middle.x).toBeLessThan(blocker.x1);
    expect(middle.y).toBeGreaterThan(blocker.y0);
    expect(middle.y).toBeLessThan(blocker.y1);
    const { container, rerender } = render(<GraphCanvas {...input} viewport={{ x: 100, y: 50, k: 1 }} />);
    const group = canvasOf(container);
    const word = container.querySelector('svg text[data-ov-id="e2"]')!;
    // The left end of the word is outside both the line and the middle node's hit area.
    const x = Number(word.getAttribute('x')) - 30;
    const y = Number(word.getAttribute('y'));
    expect(y < blocker.y0 || y > blocker.y1).toBe(true);
    press(group, screenOfWorld(container, x, middle.y));
    expect(props.onSelect).toHaveBeenCalledExactlyOnceWith(undefined);
    press(group, screenOfWorld(container, x, y));
    expect(input.onSelectEdge).toHaveBeenCalledExactlyOnceWith('e2');

    rerender(<GraphCanvas {...input} selectedEdgeId="e2" viewport={{ x: 100, y: 50, k: 0.5 }} />);
    expect(container.querySelector('svg text[data-ov-id="e2"]')).toBeNull();
    press(group, screenOfWorld(container, x, y));
    expect(input.onSelectEdge).toHaveBeenLastCalledWith(undefined);
  });

  it('picks a crowded word only while its connection is picked, hovered or touches the selected node', () => {
    const props = ready();
    const nodes = props.nodes.slice(0, 2);
    const edges: CanvasEdge[] = [{ ...props.edges.at(0)!, label: 'uses configuration', role: 'flow' }];
    const input = { ...props, nodes, edges, layout: 'flow' as const, viewport: { x: 100, y: 50, k: 1 }, onSelectEdge: vi.fn() };
    const middle = layoutGraph(buildModel(nodes, edges, 'app'), 'flow', 2).edges.at(0)!.route.labelAt;
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const group = canvasOf(container);
    const word = screenOfWorld(container, middle.x, middle.y + 8);
    fireEvent.keyDown(group, { key: 'c' });
    expect(container.querySelector('svg text[data-ov-id="e1"]')).toBeNull();
    press(group, word);
    expect(input.onSelectEdge).not.toHaveBeenCalled();

    rerender(<GraphCanvas {...input} selectedId="cfg" />);
    press(group, word);
    rerender(<GraphCanvas {...input} selectedEdgeId="e1" />);
    press(group, word);
    rerender(<GraphCanvas {...input} />);
    fireEvent.pointerMove(group, { ...screenOfWorld(container, middle.x, middle.y), pointerType: 'mouse' });
    fireEvent.pointerMove(group, { ...word, pointerType: 'mouse' });
    expect(container.querySelector('svg text[data-ov-id="e1"]')?.textContent).toBe('uses configuration');
    press(group, word);
    expect(input.onSelectEdge.mock.calls).toEqual([['e1'], ['e1'], ['e1']]);
  });

  it('passes the line by when the caller cannot take a selected connection', () => {
    const props = ready();
    const { container } = render(<GraphCanvas {...props} />);
    const at = middleOf('e1');
    press(canvasOf(container), screenOfWorld(container, at.x, at.y));
    expect(props.onSelect).toHaveBeenLastCalledWith(undefined);
  });

  it('draws the selected connection in the accent', () => {
    const { container } = render(<GraphCanvas {...ready()} selectedEdgeId="e2" onSelectEdge={vi.fn()} />);
    expect(container.querySelector('svg g[data-ov-id="e2"]')?.getAttribute('data-ov-picked')).toBe('true');
    expect(container.querySelector('svg g[data-ov-id="e1"]')?.getAttribute('data-ov-picked')).toBeNull();
  });

  it('moves the keyboard along the focused node\'s connections on C, says each, and selects on Enter', () => {
    const onSelectEdge = vi.fn();
    const { container, rerender } = render(<GraphCanvas {...ready()} onSelectEdge={onSelectEdge} />);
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
    rerender(<GraphCanvas {...ready()} selectedEdgeId={onSelectEdge.mock.calls[0]?.[0]} onSelectEdge={onSelectEdge} />);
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
    rerender(<GraphCanvas {...input} nodes={input.nodes.map((node) => ({ ...node, live: false }))} onActivate={onActivate} />);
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
    const { container } = render(<GraphCanvas {...ready()} view="list" selectedEdgeId="e1" onSelectEdge={onSelectEdge} />);
    const buttons = [...container.querySelectorAll<HTMLElement>('li[data-ov-edge] button')];
    expect(buttons.length).toBe(4);
    expect(buttons.filter((button) => button.getAttribute('aria-pressed') === 'true').length).toBe(2);
    fireEvent.click(buttons.at(0)!);
    expect(onSelectEdge).toHaveBeenCalledTimes(1);
  });
});

describe('GraphCanvas slots', () => {
  const slots: GraphSlot[] = [{ id: 'none', nodeId: 'app', side: 'below', label: 'No dependants' }];

  it('draws the pill beside its node, notes it in the list, and says it when the keyboard reaches the node', () => {
    const { container, rerender } = render(<GraphCanvas {...ready()} slots={slots} />);
    expect(container.querySelector('svg g[data-ov-slot="none"]')?.textContent).toBe('No dependants');
    fireEvent.keyDown(canvasOf(container), { key: 'Home' });
    expect(screen.getAllByRole('status')[0]?.textContent).toContain('No dependants');
    rerender(<GraphCanvas {...ready()} slots={slots} view="list" />);
    expect(container.querySelector('li[data-ov-slot]')?.textContent).toBe('No dependants');
  });
});

describe('GraphCanvas key', () => {
  const few = { title: 'Key', defaultOpen: true, entries: [{ kind: 'node' as const, state: 'removed' as const, label: 'Removed' }] };
  const many = { title: 'Key', defaultOpen: true, entries: Array.from({ length: 12 }, () => ({ kind: 'node' as const, state: 'removed' as const, label: 'x'.repeat(100) })) };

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
  const visuals: Record<string, { readonly icon?: string; readonly src?: string; readonly tone?: 'orange' | 'purple' }> = {
    'res:own': { icon: 'server', tone: 'orange' },
    'type:history': { icon: 'history', tone: 'purple' },
    'res:picture': { src: '/pictures/own.png' },
  };
  const source: VisualSource = { get: (key) => visuals[key], subscribe: () => () => undefined };
  const nodes: CanvasNode[] = [
    { id: 'app', kind: 'application', label: 'own', step: 0, state: 'present', visual: { visual: 'res:own', type: 'type:history' } },
    { id: 'typed', kind: 'settings', label: 'typed', step: 1, state: 'present', visual: { visual: 'res:none', type: 'type:history' } },
    { id: 'plain', kind: 'credential', label: 'plain', step: 1, state: 'present' },
    { id: 'picture', kind: 'host', label: 'picture', step: 1, state: 'present', visual: { visual: 'res:picture', fallback: 'box' } },
  ];
  const edges: CanvasEdge[] = nodes.slice(1).map((node) => ({ id: `e-${node.id}`, from: 'app', to: node.id, label: undefined, state: 'present' }));
  const glyphOf = (container: HTMLElement, id: string) => container.querySelector(`svg g[data-ov-hue][data-ov-id="${id}"] [data-ov-glyph]`);

  it('draws a node\'s own visual, then its type\'s, then the glyph of its kind', () => {
    const { container } = render(
      <VisualSourceProvider source={source}>
        <GraphCanvas {...ready()} nodes={nodes} edges={edges} />
      </VisualSourceProvider>,
    );
    expect(glyphOf(container, 'app')?.getAttribute('data-ov-glyph')).toBe('server');
    expect(glyphOf(container, 'app')?.getAttribute('data-ov-tone')).toBe('orange');
    expect(glyphOf(container, 'typed')?.getAttribute('data-ov-glyph')).toBe('history');
    expect(glyphOf(container, 'typed')?.getAttribute('data-ov-tone')).toBe('purple');
    expect(glyphOf(container, 'plain')?.getAttribute('data-ov-glyph')).toBe(SAMPLE_KINDS.credential?.glyph);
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
        <GraphCanvas {...ready()} nodes={[{ id: 'typed', kind: 'settings', label: 'typed', step: 0, state: 'present', visual: { type: 'type:history' } }]} edges={[]} />
      </VisualSourceProvider>,
    );
    expect(glyphOf(container, 'typed')?.getAttribute('data-ov-glyph')).toBe('history');
    expect(glyphOf(container, 'typed')?.getAttribute('data-ov-tone')).toBe('purple');
  });

  it('draws the glyph of its kind where the window has no visual source at all', () => {
    const { container } = render(<GraphCanvas {...ready()} nodes={nodes} edges={edges} />);
    expect(glyphOf(container, 'app')?.getAttribute('data-ov-glyph')).toBe(SAMPLE_KINDS.application?.glyph);
  });

  it('draws a picture, and the fallback glyph from then on when the picture cannot be loaded', () => {
    const { container } = render(
      <VisualSourceProvider source={source}>
        <GraphCanvas {...ready()} nodes={nodes} edges={edges} />
      </VisualSourceProvider>,
    );
    const picture = container.querySelector('svg g[data-ov-id="picture"] image[data-ov-picture="image"]');
    expect(picture?.getAttribute('href')).toBe('/pictures/own.png');
    expect(glyphOf(container, 'picture')).toBeNull();
    act(() => {
      fireEvent.error(picture!);
    });
    expect(container.querySelector('svg g[data-ov-id="picture"] image')).toBeNull();
    expect(glyphOf(container, 'picture')?.getAttribute('data-ov-glyph')).toBe('box');
  });
});
