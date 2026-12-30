import { fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { GraphEngine } from './engine';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import * as layouts from './layout';
import { shapeGraph } from './shape';
import type { CanvasEdge, CanvasNode } from './types';

const LABEL = 'Routing graph';
const HUB: CanvasNode = { id: '0-hub', kind: 'host', label: 'Hub', state: 'present', step: 0 };
const RELAY: CanvasNode = { ...HUB, id: 'relay', label: 'Relay', step: 1 };
const READY = {
  state: 'ready',
  label: LABEL,
  centreId: HUB.id,
  kinds: SAMPLE_KINDS,
  nouns: SAMPLE_NOUNS,
} as const;
const FLOW = { ...READY, layout: 'flow' } as const;
const LAYOUTS = ['rings', 'flow'] as const;

// Draw a scene summary instead of mounting thousands of nodes and lines at the input limits.
const SUMMARY_ENGINE: GraphEngine = {
  name: 'Scene summary',
  input: 'engine',
  mount: ({ element }) => ({
    render: ({ scene }) => {
      element.textContent = `Nodes: ${String(scene.nodes.length)}; connections: ${String(scene.edges.length)}`;
    },
    destroy: () => {
      element.replaceChildren();
    },
  }),
};

function endpoint(index: number): CanvasNode {
  const number = String(index).padStart(4, '0');
  return { ...RELAY, id: `endpoint-${number}`, label: `Endpoint ${number}` };
}

function route(from: CanvasNode, to: CanvasNode): CanvasEdge {
  return { id: `${from.id}:${to.id}`, from: from.id, to: to.id, state: 'present', role: 'flow' };
}

const graph = () => screen.getByRole('group', { name: LABEL });
const table = () => within(screen.getByRole('table'));
const statusText = () => screen.getAllByRole('status').map((status) => status.textContent);
const LIMIT_PREFIX = 'Showing the list instead of the graph:';

function expectFallback(reason: string) {
  expect(
    screen
      .queryAllByRole('group', { name: LABEL })
      .some((group) => group.getAttribute('aria-roledescription') === 'graph'),
  ).toBe(false);
  expect(statusText()).toEqual(
    expect.arrayContaining([expect.stringContaining(`${LIMIT_PREFIX} ${reason}`)]),
  );
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('GraphCanvas drawing limits', () => {
  it('pages every protected original and restores the graph when it fits', () => {
    const layoutGraph = vi.spyOn(layouts, 'layoutGraph');
    const protectedNodes = Array.from({ length: 250 }, (_, index): CanvasNode => ({
      ...endpoint(index),
      activity: 'error',
    }));
    const selected = protectedNodes.at(-1)!;
    const nodes = [HUB, ...protectedNodes];
    const props = { ...FLOW, edges: [], selectedId: selected.id, onSelect: vi.fn() };
    const { rerender } = render(<GraphCanvas {...props} nodes={nodes} />);

    expectFallback('251 resources exceed the drawing limit of 250');
    expect(layoutGraph).not.toHaveBeenCalled();
    fireEvent.click(table().getByRole('button', { name: selected.label, pressed: true }));
    expect(props.onSelect).toHaveBeenCalledExactlyOnceWith(selected.id);

    const pageLabel = /^Page (\d+) of \d+$/;
    const initialPage = Number(pageLabel.exec(screen.getByText(pageLabel).textContent ?? '')?.[1]);
    const labels: string[] = [];
    for (let page = initialPage; page >= 1; page -= 1) {
      const rows = table().getAllByRole('rowheader');
      expect(rows.length).toBeLessThanOrEqual(50);
      labels.push(...rows.map((row) => within(row).getByRole('button').textContent ?? ''));
      if (page > 1) {
        fireEvent.click(screen.getByRole('button', { name: 'Previous page' }));
      }
    }

    expect(labels.sort()).toEqual(nodes.map(({ label }) => label).sort());

    rerender(<GraphCanvas {...props} nodes={[HUB, selected]} />);
    expect(screen.queryByRole('table')).toBeNull();
    expect(statusText()).not.toEqual(
      expect.arrayContaining([expect.stringContaining(LIMIT_PREFIX)]),
    );
    expect(layoutGraph).toHaveBeenCalled();
    fireEvent.keyDown(graph(), { key: 'Enter' });
    expect(props.onSelect.mock.calls).toEqual([[selected.id], [selected.id]]);
  });

  it('keeps the host command to open the graph elsewhere in the fallback list, with no way back to the graph', () => {
    const onOpen = vi.fn();
    const protectedNodes = Array.from({ length: 250 }, (_, index): CanvasNode => ({
      ...endpoint(index),
      activity: 'error',
    }));
    render(
      <GraphCanvas
        {...FLOW}
        edges={[]}
        nodes={[HUB, ...protectedNodes]}
        openElsewhere={{ label: 'Open in the graph page', onOpen }}
        onViewChange={vi.fn()}
        onSelect={vi.fn()}
      />,
    );

    expectFallback('251 resources exceed the drawing limit of 250');
    expect(screen.queryByRole('radio', { name: 'Graph' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Open in the graph page' }));
    expect(onOpen).toHaveBeenCalledTimes(1);
  });

  it.each(LAYOUTS)('accepts 4,096 originals and rejects one more before %s layout', (layout) => {
    const layoutGraph = vi.spyOn(layouts, 'layoutGraph');
    const pool = { id: 'pool', label: 'Relay pool', collapsed: true };
    const relay = { ...RELAY, groupId: pool.id };
    const members = Array.from({ length: 4094 }, (_, index) => ({
      ...endpoint(index),
      groupId: pool.id,
      step: 2,
    }));
    const nodes = [HUB, relay, ...members];
    const edges = [route(HUB, relay), ...members.map((member) => route(relay, member))];
    const last = { ...endpoint(4094), groupId: pool.id, step: 2 };
    const props = {
      ...READY,
      layout,
      groups: [pool],
      edges,
      engine: SUMMARY_ENGINE,
      onSelect: vi.fn(),
    };
    const { rerender } = render(<GraphCanvas {...props} nodes={nodes} />);
    expect(
      within(graph()).getByText(
        layout === 'flow' ? 'Nodes: 2; connections: 1' : 'Nodes: 4096; connections: 4095',
      ),
    ).toBeTruthy();

    layoutGraph.mockClear();
    rerender(<GraphCanvas {...props} nodes={[...nodes, last]} selectedId={last.id} />);
    expectFallback('4,097 resources exceed the drawing limit of 4,096');
    expect(layoutGraph).not.toHaveBeenCalled();
    fireEvent.click(table().getByRole('button', { name: last.label, pressed: true }));
    expect(props.onSelect).toHaveBeenCalledExactlyOnceWith(last.id);
  });

  it.each(LAYOUTS)(
    'accepts 16,384 connections and pages a high-degree original above the %s limit',
    (layout) => {
      const layoutGraph = vi.spyOn(layouts, 'layoutGraph');
      const base = route(HUB, RELAY);
      const edges = Array.from({ length: 16384 }, (_, index) => ({
        ...base,
        id: `route-${String(index).padStart(5, '0')}`,
      }));
      const last = { ...base, id: 'route-16384', label: 'final route' };
      const props = {
        ...READY,
        layout,
        nodes: [HUB, RELAY],
        engine: SUMMARY_ENGINE,
        onSelect: vi.fn(),
        onSelectEdge: vi.fn(),
      };
      const { rerender } = render(<GraphCanvas {...props} edges={edges} />);
      expect(
        within(graph()).getByText(
          layout === 'flow' ? 'Nodes: 2; connections: 1' : 'Nodes: 2; connections: 16384',
        ),
      ).toBeTruthy();

      layoutGraph.mockClear();
      rerender(<GraphCanvas {...props} edges={[...edges, last]} selectedEdgeId={last.id} />);
      expectFallback('16,385 connections exceed the drawing limit of 16,384');
      expect(layoutGraph).not.toHaveBeenCalled();
      const lastRoute = /^Final route Host Relay\b/;
      const connections =
        /^(?:Connected to Host Relay|Host Hub (?:connected|final route)|Final route Host Relay)\b/;
      expect(table().getAllByRole('button', { name: connections }).length).toBeLessThanOrEqual(200);
      fireEvent.click(table().getByRole('button', { name: lastRoute, pressed: true }));
      expect(props.onSelectEdge).toHaveBeenCalledExactlyOnceWith(last.id);

      fireEvent.click(screen.getByRole('button', { name: 'Previous page' }));
      expect(table().queryByRole('button', { name: lastRoute })).toBeNull();
      expect(
        table().getAllByRole('button', { name: /^Connected to Host Relay\b/ }).length,
      ).toBeLessThanOrEqual(200);
      fireEvent.click(screen.getByRole('button', { name: 'Next page' }));
      expect(table().getByRole('button', { name: lastRoute, pressed: true })).toBeTruthy();
    },
  );
});

describe('GraphCanvas dense bundles', () => {
  // One line stands for all of these. A chooser page holds 50 originals, and a list page 200 connections of a row.
  const parallel = (count: number): CanvasEdge[] =>
    Array.from({ length: count }, (_, index) => ({
      ...route(HUB, RELAY),
      id: `route-${String(index).padStart(5, '0')}`,
    }));
  const bundle = (count: number) => ({
    ...FLOW,
    nodes: [HUB, RELAY],
    edges: parallel(count),
    onSelect: vi.fn(),
    onSelectEdge: vi.fn(),
  });
  const members = (count: number) =>
    within(screen.getByRole('group', { name: `${String(count)} merged connections` }));

  it('mounts one page of a merged line chooser, opened on the page of the selected original', () => {
    const props = { ...bundle(51), selectedEdgeId: 'route-00050' };
    render(<GraphCanvas {...props} />);
    fireEvent.keyDown(graph(), { key: 'c' });
    fireEvent.keyDown(graph(), { key: 'Enter' });

    expect(screen.getByText('Page 2 of 2')).toBeTruthy();
    expect(members(51).getAllByRole('button')).toHaveLength(1);
    expect(document.activeElement).toBe(
      members(51).getByRole('button', { name: /^51\. /, pressed: true }),
    );

    fireEvent.click(screen.getByRole('button', { name: 'Previous page' }));
    expect(screen.getByText('Page 1 of 2')).toBeTruthy();
    const page = members(51).getAllByRole('button');
    expect(page).toHaveLength(50);
    expect(page.at(0)?.textContent).toMatch(/^1\. /);
    fireEvent.click(page.at(1)!);
    expect(props.onSelectEdge).toHaveBeenCalledExactlyOnceWith('route-00001');
    expect(screen.queryByRole('group', { name: '51 merged connections' })).toBeNull();
  });

  it('opens a merged line chooser again on the page of its original, not the page the last chooser was left on', () => {
    render(<GraphCanvas {...bundle(51)} />);
    fireEvent.keyDown(graph(), { key: 'c' });
    fireEvent.keyDown(graph(), { key: 'Enter' });
    fireEvent.click(screen.getByRole('button', { name: 'Next page' }));
    expect(screen.getByText('Page 2 of 2')).toBeTruthy();

    fireEvent.keyDown(members(51).getAllByRole('button').at(0)!, { key: 'Escape' });
    expect(screen.queryByRole('group', { name: '51 merged connections' })).toBeNull();
    fireEvent.keyDown(graph(), { key: 'Enter' });
    expect(screen.getByText('Page 1 of 2')).toBeTruthy();
    expect(members(51).getAllByRole('button')).toHaveLength(50);
    expect(members(51).getAllByRole('button').at(0)?.textContent).toMatch(/^1\. /);
  });

  it('pages the list of a dense bundle below the drawing limit and opens it on the original chosen in the chooser', () => {
    const props = bundle(201);
    const { container } = render(<GraphCanvas {...props} />);
    fireEvent.keyDown(graph(), { key: 'c' });
    fireEvent.keyDown(graph(), { key: 'Enter' });
    for (let page = 1; page < 5; page += 1) {
      fireEvent.click(screen.getByRole('button', { name: 'Next page' }));
    }

    fireEvent.click(members(201).getByRole('button', { name: /^201\. / }));
    expect(props.onSelectEdge).toHaveBeenCalledExactlyOnceWith('route-00200');

    // The host selected nothing and no limit is crossed: the list opens where the keyboard went.
    fireEvent.keyDown(graph(), { key: 'l' });
    expect(screen.getByText('Page 2 of 4')).toBeTruthy();
    expect(container.querySelectorAll('li[data-ov-edge]').length).toBeLessThanOrEqual(200);
    expect(container.querySelector('li[data-ov-edge="route-00200"] button')).not.toBeNull();
    expect(statusText()).not.toEqual(
      expect.arrayContaining([expect.stringContaining(LIMIT_PREFIX)]),
    );
  });

  it('opens the list on the original connection a count of merged lines stands for, not on the page of the selected one', () => {
    const props = { ...bundle(451), selectedEdgeId: 'route-00250' };
    const { container } = render(<GraphCanvas {...props} />);
    fireEvent.click(screen.getByRole('button', { name: '450 connections merged' }));

    expect(screen.getByText('Page 1 of 6')).toBeTruthy();
    expect(container.querySelectorAll('li[data-ov-edge]').length).toBeLessThanOrEqual(200);
    expect(statusText()).not.toEqual(
      expect.arrayContaining([expect.stringContaining(LIMIT_PREFIX)]),
    );
    expect(document.activeElement).toBe(
      container.querySelector('li[data-ov-edge="route-00001"] button'),
    );
    expect(props.onSelectEdge).not.toHaveBeenCalled();
  });
});

describe('GraphCanvas counts of what the drawing left out', () => {
  // The budget draws 250 of 300 isolated cards and leaves out the last 50, which the list reads after the others: on its last page.
  const cards = Array.from({ length: 300 }, (_, index): CanvasNode => ({
    ...endpoint(index),
    form: 'card',
  }));
  const props = (selectedId: string) => ({
    ...FLOW,
    centreId: undefined,
    nodes: cards,
    edges: [],
    selectedId,
    onSelect: vi.fn(),
  });
  const rowOf = (node: CanvasNode) =>
    table().getByRole('rowheader', { name: new RegExp(`^${node.label}`) });
  const over = (selectedId: string) => {
    const left = shapeGraph({ nodes: cards, edges: [], selectedId }).overflow;
    expect(left).toHaveLength(50);
    return cards.find(({ id }) => id === left.at(0))!;
  };

  it('opens the list on the originals the count stands for, not on the page of the selection, and selects nothing', () => {
    const selected = cards.at(10)!;
    const canvas = props(selected.id);
    render(<GraphCanvas {...canvas} />);
    fireEvent.click(screen.getByRole('button', { name: '50 resources over budget' }));

    expect(screen.getByText('Page 6 of 6')).toBeTruthy();
    expect(rowOf(over(selected.id)).contains(document.activeElement)).toBe(true);
    expect(table().queryByRole('button', { name: selected.label })).toBeNull();
    expect(canvas.onSelect).not.toHaveBeenCalled();
  });

  it('opens an ordinary switch to the list on the page of the selection, also after a count asked for another', () => {
    const selected = cards.at(120)!;
    render(<GraphCanvas {...props(selected.id)} />);
    fireEvent.click(screen.getByRole('button', { name: '50 resources over budget' }));
    expect(screen.getByText('Page 6 of 6')).toBeTruthy();

    fireEvent.keyDown(document.activeElement!, { key: 'l' });
    expect(screen.queryByRole('table')).toBeNull();
    fireEvent.keyDown(graph(), { key: 'l' });
    expect(screen.getByText('Page 3 of 6')).toBeTruthy();
    expect(document.activeElement).toBe(
      table().getByRole('button', { name: selected.label, pressed: true }),
    );
  });

  it('opens a list its host asks for on the page of the selection, though a count it answered earlier opened another', () => {
    const selected = cards.at(120)!;
    const canvas = { ...props(selected.id), onViewChange: vi.fn() };
    const { rerender } = render(<GraphCanvas {...canvas} view="graph" />);
    fireEvent.click(screen.getByRole('button', { name: '50 resources over budget' }));
    expect(canvas.onViewChange).toHaveBeenCalledExactlyOnceWith('list');
    rerender(<GraphCanvas {...canvas} view="list" />);
    expect(screen.getByText('Page 6 of 6')).toBeTruthy();

    rerender(<GraphCanvas {...canvas} view="graph" />);
    rerender(<GraphCanvas {...canvas} view="list" />);
    expect(screen.getByText('Page 3 of 6')).toBeTruthy();
  });

  it('keeps the focus on the selection when the list opens on its page and the keyboard was on another', () => {
    const selected = cards.at(120)!;
    render(<GraphCanvas {...props(selected.id)} />);
    fireEvent.keyDown(graph(), { key: 'Home' });
    fireEvent.keyDown(graph(), { key: 'l' });

    expect(screen.getByText('Page 3 of 6')).toBeTruthy();
    expect(document.activeElement).toBe(
      table().getByRole('button', { name: selected.label, pressed: true }),
    );
  });
});

describe('GraphCanvas flow identity', () => {
  it('reselects the original connection with Enter after leaving the merged list', () => {
    const a = { ...route(HUB, RELAY), id: 'a', label: 'routes' };
    const b = { ...a, id: 'b', label: 'relays' };
    const props = {
      ...FLOW,
      nodes: [HUB, RELAY],
      edges: [a, b],
      onSelect: vi.fn(),
      onSelectEdge: vi.fn(),
    };
    const { rerender } = render(<GraphCanvas {...props} />);

    fireEvent.click(screen.getByRole('button', { name: '1 connection merged' }));
    const original = /^Relays Host Relay\b.*one of 2 merged$/;
    fireEvent.click(table().getByRole('button', { name: original }));
    rerender(<GraphCanvas {...props} selectedEdgeId={b.id} />);
    fireEvent.keyDown(table().getByRole('button', { name: original, pressed: true }), { key: 'l' });

    const surface = graph();
    expect(document.activeElement).toBe(surface);
    fireEvent.keyDown(surface, { key: 'Enter' });
    expect(props.onSelectEdge.mock.calls).toEqual([[b.id], [b.id]]);
  });

  it('keeps Enter on the original chosen in the list while the host still holds another original of that line', () => {
    const a = { ...route(HUB, RELAY), id: 'a', label: 'routes' };
    const b = { ...a, id: 'b', label: 'relays' };
    const props = {
      ...FLOW,
      nodes: [HUB, RELAY],
      edges: [a, b],
      selectedEdgeId: a.id,
      onSelect: vi.fn(),
      onSelectEdge: vi.fn(),
    };
    render(<GraphCanvas {...props} />);

    fireEvent.click(screen.getByRole('button', { name: '1 connection merged' }));
    const original = /^Relays Host Relay\b.*one of 2 merged$/;
    fireEvent.click(table().getByRole('button', { name: original }));
    fireEvent.keyDown(table().getByRole('button', { name: original }), { key: 'l' });

    const surface = graph();
    expect(document.activeElement).toBe(surface);
    fireEvent.keyDown(surface, { key: 'Enter' });
    expect(props.onSelectEdge.mock.calls).toEqual([[b.id], [b.id]]);
  });

  it('keeps an opened group open when a new original claims the old summary id', () => {
    const group = { id: 'g', label: 'Relay pool', collapsed: true };
    const members = [
      { ...RELAY, groupId: group.id },
      { ...endpoint(0), groupId: group.id },
    ];
    const nodes = [HUB, ...members];
    const edges = members.map((member) => route(HUB, member));
    const props = { ...FLOW, edges, groups: [group], onSelect: vi.fn() };
    const viewport = { x: 100, y: 50, k: 1 };
    const { rerender } = render(<GraphCanvas {...props} nodes={nodes} viewport={viewport} />);

    expect(screen.getByRole('button', { name: '1 resource collapsed' })).toBeTruthy();
    const summary = within(graph()).getByRole('img', { name: /^Relay pool, 2 members/ });
    expect(summary.dataset.ovForm).toBe('summary');
    const newcomer = { ...RELAY, id: summary.dataset.ovId!, label: 'New relay' };
    fireEvent.keyDown(graph(), { key: 'n' });
    fireEvent.keyDown(graph(), { key: 'Enter' });
    expect(screen.queryByRole('button', { name: '1 resource collapsed' })).toBeNull();

    const updated = [...nodes, newcomer];
    for (const [k, zoom] of [
      [1, 'full'],
      [0.45, 'compact'],
      [0.2, 'overview'],
      [1, 'full'],
    ] as const) {
      rerender(<GraphCanvas {...props} nodes={updated} viewport={{ ...viewport, k }} />);
      expect(screen.queryByRole('button', { name: '1 resource collapsed' })).toBeNull();
      const surface = graph();
      expect(surface.querySelector('[data-ov-camera]')?.getAttribute('data-ov-zoom')).toBe(zoom);
      for (const { id, label } of [...members, newcomer]) {
        const card = within(surface).getByRole('img', {
          name: (name) => name.startsWith(`${label},`),
        });
        expect(card.dataset.ovId).toBe(id);
        expect(card.dataset.ovForm).toBe('card');
        if (zoom === 'overview') {
          expect(card.textContent).toBe('');
        } else {
          expect(within(card).getByText(label)).toBeTruthy();
        }
      }
    }

    expect(props.onSelect).not.toHaveBeenCalled();
  });

  it('exposes ancestor collapse controls from an inner member and its summary', () => {
    const outer = { id: 'region', label: 'Region' };
    const inner = { id: 'pool', label: 'Relay pool', parentId: outer.id };
    const members = [
      { ...RELAY, groupId: inner.id },
      { ...endpoint(0), groupId: inner.id },
    ];
    const props = {
      ...FLOW,
      nodes: [HUB, ...members],
      edges: members.map((member) => route(HUB, member)),
      onSelect: vi.fn(),
      onCollapse: vi.fn(),
    };
    const { rerender } = render(<GraphCanvas {...props} groups={[outer, inner]} />);
    const surface = graph();

    fireEvent.keyDown(surface, { key: 'n' });
    expect(screen.getByRole('button', { name: 'Collapse Region' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Collapse Relay pool' }));
    const closed = { ...inner, collapsed: true };
    rerender(<GraphCanvas {...props} groups={[outer, closed]} />);

    fireEvent.keyDown(surface, { key: 'Home' });
    fireEvent.keyDown(surface, { key: 'n' });
    expect(statusText()).toEqual(
      expect.arrayContaining([expect.stringMatching(/Relay pool.*Press Enter to expand/)]),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Collapse Region' }));
    expect(props.onCollapse).toHaveBeenLastCalledWith(outer.id, true);

    rerender(<GraphCanvas {...props} groups={[{ ...outer, collapsed: true }, closed]} />);
    fireEvent.keyDown(surface, { key: 'Home' });
    fireEvent.keyDown(surface, { key: 'n' });
    fireEvent.click(screen.getByRole('button', { name: 'Expand Region' }));
    expect(props.onCollapse.mock.calls).toEqual([
      [inner.id, true],
      [outer.id, true],
      [outer.id, false],
    ]);
  });
});
