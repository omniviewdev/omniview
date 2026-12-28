import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler } from 'react';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import * as outlines from './boundaryRuns';
import * as layouts from './layout';
import * as routing from './route';
import * as shapes from './shape';
import type { CanvasEdge, CanvasNode } from './types';

const LABEL = 'Service graph';
const FLOW = {
  state: 'ready',
  layout: 'flow',
  label: LABEL,
  kinds: SAMPLE_KINDS,
  nouns: SAMPLE_NOUNS,
  viewport: { x: 200, y: 180, k: 1 },
} as const;
const FORMS = ['card', 'dot', 'pill', 'stack', 'summary'] as const;
const ROLES = [
  ['healthy', 'Healthy', 'status-success'],
  ['running', 'Running', 'play'],
  ['progress', 'In progress', 'loader-circle'],
  ['attention', 'Needs attention', 'status-warning'],
  ['error', 'Error', 'status-error'],
  ['stopped', 'Stopped', 'circle-minus'],
  ['info', 'Information', 'status-info'],
] as const;

beforeAll(() => {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(500);
});

afterAll(() => {
  vi.restoreAllMocks();
});

function node(id: string, fields: Partial<CanvasNode> = {}): CanvasNode {
  return { id, kind: 'host', label: id, state: 'present', step: 1, ...fields };
}

function edge(from: string, to: string, fields: Partial<CanvasEdge> = {}): CanvasEdge {
  return {
    id: `${from}:${to}`,
    from,
    to,
    label: 'connects to',
    role: 'flow',
    state: 'present',
    ...fields,
  };
}

const drawing = () => screen.getByRole('group', { name: LABEL });
const announcement = () => screen.getAllByRole('status')[0]?.textContent;
const rowOf = (label: string) =>
  within(screen.getByRole('table')).getByRole('button', { name: label }).closest('tr')!;

function itemOf(graph: HTMLElement, id: string): Element {
  return graph.querySelector(`[data-ov-id="${id}"][data-ov-form]`)!;
}

describe('GraphCanvas live status', () => {
  it.each(ROLES)(
    'gives %s a glyph and words on every flow form and reads it on the connection',
    (role, spoken, glyph) => {
      const nodes = [
        ...FORMS.map((form) => node(form, { form, status: { role, label: `Observed ${form}` } })),
        node('dock', { status: { role, label: 'Observed dock' } }),
      ];
      const edges = [
        edge('card', 'dot', { status: { role } }),
        edge('card', 'dock', { role: 'reference' }),
      ];
      const props = {
        ...FLOW,
        centreId: 'card',
        nodes,
        edges,
        onSelect: vi.fn(),
        onSelectEdge: vi.fn(),
      };
      const { rerender } = render(<GraphCanvas {...props} />);
      const graph = drawing();

      for (const id of [...FORMS, 'dock']) {
        const item = itemOf(graph, id);
        expect(item.getAttribute('data-ov-form')).toBe(id === 'dock' ? 'pill' : id);
        expect(item.querySelector(`[data-ov-glyph="${glyph}"] path[d]`)).not.toBeNull();
        if (id !== 'dot') {
          expect(
            within(graph).getByRole('img', {
              name: (name) => name.includes(`Observed ${id} (${spoken})`),
            }),
          ).toBe(item);
          if (id === 'pill' || id === 'dock') {
            // A pill has no room for a word beside its name: its glyph stands for the role, and the word is in its name and tip.
            expect(item.querySelector('[data-ov-part="status-word"]')).toBeNull();
            expect(item.querySelector('[data-ov-part="status"]')?.getAttribute('data-ov-tip')).toBe(
              `Observed ${id}`,
            );
          }
        } else {
          // A glyph in the scene is paths: a nested icon takes the size of the page, not of the dot.
          expect(item.querySelector('[data-ov-part="status"] path[d]')).not.toBeNull();
          expect(item.querySelector('[data-ov-part="status"] svg')).toBeNull();
        }
      }

      expect(itemOf(graph, 'dock').getAttribute('data-ov-docked')).toBe('card');
      expect(within(graph).getByText('Observed card')).toBeTruthy();
      const badge = graph.querySelector('g[data-ov-id="card:dot"] > [data-ov-part="edge-status"]');
      if (role === 'error' || role === 'attention') {
        expect(badge?.getAttribute('data-ov-glyph')).toBe(glyph);
        expect(badge?.querySelector('path[d]')).not.toBeNull();
      } else {
        expect(badge).toBeNull();
      }

      // The SVG is decorative; one keyboard focus reads the dot and then its edge.
      fireEvent.keyDown(graph, { key: 'n' });
      expect(announcement()).toContain(`Observed dot (${spoken})`);
      fireEvent.keyDown(graph, { key: 'c' });
      expect(announcement()).toBe(`Host card connects to, ${spoken.toLowerCase()}.`);

      rerender(<GraphCanvas {...props} view="list" />);
      for (const { id } of nodes) {
        expect(
          within(rowOf(id)).getByRole('cell', { name: `Observed ${id} (${spoken})` }),
        ).toBeTruthy();
      }

      expect(
        within(rowOf('card')).getByRole('button', {
          name: `Connects to Host dot, strong, ${spoken.toLowerCase()}`,
        }),
      ).toBeTruthy();
      expect(
        within(rowOf('dot')).getByRole('button', {
          name: `Host card connects to, strong, ${spoken.toLowerCase()}`,
        }),
      ).toBeTruthy();
    },
  );

  it.each([
    ['error', 'status-error'],
    ['attention', 'status-warning'],
  ] as const)(
    'draws the %s failures below a dot as a glyph and a count, not as a colour alone',
    (role, glyph) => {
      const nodes = [
        node('root'),
        node('mid', { form: 'dot' }),
        node('leaf', { status: { role, label: 'Observed leaf' } }),
      ];
      const edges = [
        edge('root', 'mid', { role: 'hierarchy' }),
        edge('mid', 'leaf', { role: 'hierarchy' }),
      ];
      render(
        <GraphCanvas
          {...FLOW}
          nodes={nodes}
          edges={edges}
          centreId="root"
          onSelect={vi.fn()}
          onSelectEdge={vi.fn()}
        />,
      );
      const dot = itemOf(drawing(), 'mid');
      expect(dot.getAttribute('data-ov-form')).toBe('dot');
      const pip = dot.querySelector('[data-ov-part="status-failures"]');
      expect(pip?.textContent).toBe('1');
      expect(pip?.getAttribute('data-ov-glyph')).toBe(glyph);
      expect(pip?.querySelector('path[d]')).not.toBeNull();
    },
  );

  it('reads severity, original member counts, failures below and distinct statuses within a merged line', () => {
    const root = node('root');
    const nodes = [
      root,
      node('pool-0', { status: { role: 'healthy', label: 'Ready' } }),
      node('pool-1', { status: { role: 'running', label: 'Active' } }),
      node('pool-2', { status: { role: 'error', label: 'Cannot start' } }),
      node('pool-3'),
      node('check-0', { groupId: 'checks', status: { role: 'healthy', label: 'Ready' } }),
      node('check-1', { groupId: 'checks', status: { role: 'attention', label: 'Degraded' } }),
      node('check-2', { groupId: 'checks', status: { role: 'progress', label: 'Starting' } }),
    ];
    const edges = [
      edge(root.id, 'pool-0', { role: 'hierarchy', status: { role: 'info' } }),
      edge(root.id, 'pool-1', { role: 'hierarchy', status: { role: 'error' } }),
      ...nodes.slice(3).map(({ id }) => edge(root.id, id, { role: 'hierarchy' })),
    ];
    const groups = [{ id: 'checks', label: 'Checks', collapsed: true }];
    const props = {
      ...FLOW,
      nodes,
      edges,
      groups,
      centreId: root.id,
      selectedId: root.id,
      onSelect: vi.fn(),
      onSelectEdge: vi.fn(),
    };
    const { rerender } = render(<GraphCanvas {...props} />);
    const canvas = drawing();
    const graph = within(canvas);
    const stack = graph.getByRole('img', { name: /Error.*1 of 4 not healthy/i });
    const summary = graph.getByRole('img', {
      name: /Checks.*Needs attention.*1 of 3 not healthy/i,
    });
    expect(stack.getAttribute('data-ov-form')).toBe('stack');
    expect(stack.querySelector('[data-ov-glyph="status-error"] path[d]')).not.toBeNull();
    expect(summary.getAttribute('data-ov-form')).toBe('summary');
    expect(summary.querySelector('[data-ov-glyph="status-warning"] path[d]')).not.toBeNull();
    expect(
      graph
        .getByRole('img', { name: /^root\b.*2 failures below \(Error\)/i })
        .querySelector('[data-ov-part="status-failures"]')?.textContent,
    ).toBe('2');

    fireEvent.keyDown(canvas, { key: 'n' });
    const first = announcement();
    fireEvent.keyDown(canvas, { key: 'n' });
    expect([first, announcement()]).toEqual(
      expect.arrayContaining([
        expect.stringContaining('1 of 4 not healthy'),
        expect.stringContaining('1 of 3 not healthy'),
      ]),
    );

    rerender(<GraphCanvas {...props} view="list" />);
    expect(
      within(rowOf('pool-2')).getByText(/Stack of 4.*Error, 1 of 4 not healthy/i),
    ).toBeTruthy();
    expect(
      within(rowOf('pool-2')).getByRole('cell', { name: 'Cannot start (Error)' }),
    ).toBeTruthy();
    expect(
      within(rowOf('check-0')).getByText(
        /Collapsed group: Checks.*Needs attention, 1 of 3 not healthy/i,
      ),
    ).toBeTruthy();
    const rootRow = within(rowOf(root.label));
    expect(rootRow.getByText(/2 failures below \(Error\)/i)).toBeTruthy();
    expect(
      rootRow.getByRole('button', {
        name: 'Connects to Host pool-0, strong, one of 4 merged, information',
      }),
    ).toBeTruthy();
    expect(
      rootRow.getByRole('button', {
        name: 'Connects to Host pool-1, strong, one of 4 merged, error',
      }),
    ).toBeTruthy();
    expect(
      rootRow.getByRole('button', { name: 'Connects to Host pool-3, strong, one of 4 merged' }),
    ).toBeTruthy();
  });

  it('counts the members of a stack that are in progress again when one more starts', () => {
    const nodes = (starting: number) => [
      node('root'),
      ...Array.from({ length: 5 }, (_, index) =>
        node(`pool-${String(index)}`, {
          status:
            index < starting
              ? { role: 'progress', label: 'Starting' }
              : { role: 'healthy', label: 'Ready' },
        }),
      ),
    ];
    const edges = nodes(0)
      .slice(1)
      .map(({ id }) => edge('root', id, { role: 'hierarchy' }));
    const props = { ...FLOW, edges, centreId: 'root', onSelect: vi.fn(), onSelectEdge: vi.fn() };
    const { rerender } = render(<GraphCanvas {...props} nodes={nodes(1)} />);
    expect(within(drawing()).getByRole('img', { name: /1 of 5 in progress/ })).toBeTruthy();

    rerender(<GraphCanvas {...props} nodes={nodes(2)} />);
    expect(within(drawing()).getByRole('img', { name: /2 of 5 in progress/ })).toBeTruthy();
  });

  it('shows word-only facts as text and does not give absent, stale or unreached facts a status mark', () => {
    const nodes = [
      node('missing'),
      node('word', { status: { label: 'Held by policy' } }),
      node('held', { form: 'pill', status: { label: 'Held as a pill' } }),
      node('stale', {
        state: 'last-seen',
        stateLabel: 'Last seen at noon',
        status: { role: 'error', label: 'Old verdict' },
      }),
      node('stub', { state: 'unknown', status: { role: 'healthy', label: 'Not a verdict' } }),
      node('unreached', { state: 'unavailable', status: { role: 'error', label: 'Not reached' } }),
    ];
    const edges = [
      edge('missing', 'stale', { status: { role: 'error' } }),
      edge('missing', 'word', { state: 'last-seen', status: { role: 'error' } }),
    ];
    const props = {
      ...FLOW,
      nodes,
      edges,
      centreId: 'missing',
      onSelect: vi.fn(),
      onSelectEdge: vi.fn(),
    };
    const { rerender } = render(<GraphCanvas {...props} />);
    const graph = drawing();
    expect(within(graph).getByRole('img', { name: /word.*Held by policy/ })).toBe(
      itemOf(graph, 'word'),
    );
    expect(within(graph).getByText('Held by policy')).toBeTruthy();
    const pilled = itemOf(graph, 'held');
    expect(pilled.getAttribute('data-ov-form')).toBe('pill');
    expect(within(graph).getByRole('img', { name: /held.*Held as a pill/ })).toBe(pilled);
    expect(
      within(pilled as HTMLElement).queryByText('Held as a pill'),
      'a word with no role is text, and a pill has no room for text beside its name',
    ).toBeNull();
    for (const { id } of nodes) {
      const item = itemOf(graph, id);
      expect(item.querySelector('[data-ov-status-glyph]')).toBeNull();
      expect(item.getAttribute('aria-label')).not.toMatch(
        /old verdict|not a verdict|not reached|healthy|error/i,
      );
    }

    rerender(<GraphCanvas {...props} view="list" />);
    expect(within(rowOf('word')).getByRole('cell', { name: 'Held by policy' })).toBeTruthy();
    expect(within(rowOf('stale')).getByRole('cell', { name: 'Last seen at noon' })).toBeTruthy();
    expect(within(rowOf('stub')).getByRole('cell', { name: 'Not observed' })).toBeTruthy();
    expect(within(rowOf('unreached')).getByRole('cell', { name: 'Not shown yet' })).toBeTruthy();
    const rootRow = within(rowOf('missing'));
    expect(rootRow.getByRole('button', { name: 'Connects to Host stale, strong' })).toBeTruthy();
    expect(
      rootRow.getByRole('button', { name: 'Connects to Host word, strong, last seen' }),
    ).toBeTruthy();
  });

  it('leaves ring speech and list rows unchanged even if flow status facts are supplied', () => {
    const nodes = [
      node('source', { activity: 'progress', status: { role: 'error', label: 'Flow-only fact' } }),
      node('target'),
    ];
    const edges = [edge('source', 'target', { status: { role: 'attention' } })];
    const props = {
      ...FLOW,
      layout: 'rings',
      nodes,
      edges,
      centreId: 'source',
      onSelect: vi.fn(),
      onSelectEdge: vi.fn(),
    } as const;
    const { rerender } = render(<GraphCanvas {...props} />);
    const graph = drawing();
    fireEvent.keyDown(graph, { key: 'Home' });
    expect(announcement()).toContain('in progress');
    expect(announcement()).not.toMatch(/Flow-only fact|error|needs attention/i);
    fireEvent.keyDown(graph, { key: 'c' });
    expect(announcement()).toBe('Connects to Host target.');

    rerender(<GraphCanvas {...props} view="list" />);
    expect(within(rowOf('source')).getByRole('cell', { name: 'In progress' })).toBeTruthy();
    expect(
      within(rowOf('source')).getByRole('button', { name: 'Connects to Host target' }),
    ).toBeTruthy();
  });

  it('updates a status word and edge role without reshaping, laying out or moving focus, camera or route', () => {
    const layout = vi.spyOn(layouts, 'layoutGraph');
    const shape = vi.spyOn(shapes, 'shapeOpened');
    try {
      const centre = node('source', { status: { label: 'Loading data', role: 'progress' } });
      const other = node('target');
      const line = edge(centre.id, other.id, { status: { role: 'info' } });
      const props = { ...FLOW, centreId: centre.id, onSelect: vi.fn(), onSelectEdge: vi.fn() };
      const edges = [line];
      const { rerender } = render(<GraphCanvas {...props} nodes={[centre, other]} edges={edges} />);
      const graph = drawing();
      act(() => {
        graph.focus();
      });
      fireEvent.keyDown(graph, { key: 'c' });
      expect(announcement()).toContain('information');
      const camera = graph.querySelector<HTMLElement>('[data-ov-camera]')!;
      const transform = camera.style.transform;
      const path = `svg g[data-ov-id="${line.id}"] path[d]`;
      const route = graph.querySelector(path)!.getAttribute('d');
      expect(layout).toHaveBeenCalled();
      expect(shape).toHaveBeenCalled();
      layout.mockClear();
      shape.mockClear();

      const nodes = [
        { ...centre, status: { label: 'Indexing data', role: 'progress' } } as const,
        other,
      ];
      rerender(<GraphCanvas {...props} nodes={nodes} edges={edges} />);
      expect(
        within(graph).getByRole('img', { name: /source.*Indexing data \(In progress\)/ }),
      ).toBe(itemOf(graph, centre.id));
      expect(layout).not.toHaveBeenCalled();

      rerender(
        <GraphCanvas
          {...props}
          nodes={nodes}
          edges={[{ ...line, status: { role: 'attention' } }]}
        />,
      );
      expect(graph.querySelector('[data-ov-camera]')).toBe(camera);
      expect(camera.style.transform).toBe(transform);
      expect(graph.querySelector(path)?.getAttribute('d')).toBe(route);
      expect(document.activeElement).toBe(graph);
      fireEvent.keyDown(graph, { key: 'c' });
      expect(announcement()).toContain('needs attention');
      expect(layout).not.toHaveBeenCalled();
      expect(shape).not.toHaveBeenCalled();
    } finally {
      shape.mockRestore();
      layout.mockRestore();
    }
  });

  it('shows 50 status changes on cards and lines with no layout, no route and no reshape, and no box moves', () => {
    const layout = vi.spyOn(layouts, 'layoutGraph');
    const route = vi.spyOn(routing, 'routeFlow');
    const shape = vi.spyOn(shapes, 'shapeOpened');
    try {
      const nodes = Array.from({ length: 50 }, (_, index) =>
        node(`task-${String(index)}`, { form: 'card' }),
      );
      const edges = nodes.flatMap(({ id }, index) =>
        index % 5 === 0 ? [] : [edge(nodes.at(index - 1)!.id, id)],
      );
      // Fitted, so that all fifty cards are near the viewport; past the first slice they mount after later frames.
      const props = {
        state: 'ready',
        layout: 'flow',
        label: LABEL,
        kinds: SAMPLE_KINDS,
        nouns: SAMPLE_NOUNS,
        centreId: 'task-0',
        onSelect: vi.fn(),
        onSelectEdge: vi.fn(),
      } as const;
      vi.useFakeTimers({
        toFake: ['setTimeout', 'clearTimeout', 'requestAnimationFrame', 'cancelAnimationFrame'],
      });
      const { rerender } = render(<GraphCanvas {...props} nodes={nodes} edges={edges} />);
      act(() => {
        vi.runAllTimers();
      });
      vi.useRealTimers();
      const graph = drawing();
      const boxes = () =>
        Object.fromEntries(
          [...graph.querySelectorAll<HTMLElement>('[data-ov-form="card"][data-ov-id]')].map(
            (card) => [card.dataset.ovId!, card.style.cssText] as const,
          ),
        );
      const before = boxes();
      expect(Object.keys(before)).toHaveLength(50);
      expect(graph.querySelector('[data-ov-status]')).toBeNull();
      expect(layout).toHaveBeenCalled();
      expect(route).toHaveBeenCalled();
      layout.mockClear();
      route.mockClear();
      shape.mockClear();

      const observed = nodes.map((current, index): CanvasNode => ({
        ...current,
        status: { role: ROLES.at(index % ROLES.length)![0], label: `Observed ${String(index)}` },
      }));
      rerender(
        <GraphCanvas
          {...props}
          nodes={observed}
          edges={edges.map((line): CanvasEdge => ({ ...line, status: { role: 'error' } }))}
        />,
      );
      expect(graph.querySelectorAll('[data-ov-form="card"][data-ov-status]')).toHaveLength(50);
      expect(graph.querySelectorAll('svg g[data-ov-status="error"]').length).toBeGreaterThan(0);
      expect(boxes()).toEqual(before);
      expect(layout).not.toHaveBeenCalled();
      expect(route).not.toHaveBeenCalled();
      expect(shape).not.toHaveBeenCalled();
    } finally {
      shape.mockRestore();
      route.mockRestore();
      layout.mockRestore();
    }
  });

  it('pans a drawing that carries status without a React commit, a layout or a route', () => {
    vi.useFakeTimers({
      toFake: ['setTimeout', 'clearTimeout', 'requestAnimationFrame', 'cancelAnimationFrame'],
    });
    const layout = vi.spyOn(layouts, 'layoutGraph');
    const route = vi.spyOn(routing, 'routeFlow');
    try {
      const nodes = ['a', 'b', 'c', 'd'].map((id, index) =>
        node(id, { form: 'card', status: { role: ROLES.at(index)![0], label: `Observed ${id}` } }),
      );
      const edges = [edge('a', 'b', { status: { role: 'error' } }), edge('b', 'c'), edge('c', 'd')];
      const committed = vi.fn();
      render(
        <Profiler id="status" onRender={committed}>
          <GraphCanvas
            state="ready"
            layout="flow"
            label={LABEL}
            kinds={SAMPLE_KINDS}
            nouns={SAMPLE_NOUNS}
            nodes={nodes}
            edges={edges}
            centreId="a"
            onSelect={vi.fn()}
            onViewportChange={vi.fn()}
          />
        </Profiler>,
      );
      const graph = drawing();
      expect(
        graph.querySelectorAll('[data-ov-part="status"][data-ov-role]').length,
      ).toBeGreaterThan(0);
      layout.mockClear();
      route.mockClear();
      committed.mockClear();
      const pointer = { pointerId: 1, pointerType: 'mouse', button: 0 };
      fireEvent.pointerDown(graph, { ...pointer, clientX: 400, clientY: 250 });
      for (const dx of [20, 60, 120]) {
        fireEvent.pointerMove(graph, { ...pointer, clientX: 400 - dx, clientY: 250 });
        act(() => {
          vi.advanceTimersToNextFrame();
        });
      }

      expect(committed).not.toHaveBeenCalled();
      expect(layout).not.toHaveBeenCalled();
      expect(route).not.toHaveBeenCalled();
      fireEvent.pointerUp(graph, { ...pointer, clientX: 280, clientY: 250 });
    } finally {
      vi.useRealTimers();
      route.mockRestore();
      layout.mockRestore();
    }
  });
});

describe('the frame on a card’s second line', () => {
  it('is left to the header of the drawn frame, a deeper frame included', () => {
    const groups = [
      { id: 'outer', label: 'Outer' },
      { id: 'middle', label: 'Middle', parentId: 'outer' },
      { id: 'deep', label: 'Deep', parentId: 'middle' },
    ];
    const nodes: CanvasNode[] = [
      ['near', 'middle'],
      ['far', 'deep'],
    ].map(([id, groupId]) => ({
      id: id!,
      groupId,
      kind: 'application',
      label: id!,
      step: 1,
      state: 'present',
    }));
    const { container } = render(
      <GraphCanvas {...FLOW} nodes={nodes} edges={[]} groups={groups} onSelect={vi.fn()} />,
    );
    expect(container.textContent).toContain('Middle / Deep');
    for (const name of [/near/, /far/]) {
      expect(screen.getByRole('img', { name }).textContent).not.toMatch(/Middle|Deep/);
      expect(screen.getByRole('img', { name }).getAttribute('aria-label')).toContain('Middle');
    }
  });
});

describe('the reason of a resource on the canvas', () => {
  const node: CanvasNode = {
    id: 'store',
    kind: 'application',
    label: 'store',
    step: 1,
    state: 'present',
    activity: 'error',
    sublabel: 'shop',
    reason: 'Cannot reach replica',
  };

  it('stands in the State cell of the list, and the sublabel not in the Kind cell', () => {
    render(
      <GraphCanvas
        {...FLOW}
        view="list"
        onViewChange={vi.fn()}
        nodes={[node]}
        edges={[]}
        onSelect={vi.fn()}
      />,
    );
    expect(screen.getByRole('cell', { name: 'Error · Cannot reach replica' })).toBeTruthy();
    expect(screen.getByRole('cell', { name: 'Application' })).toBeTruthy();
  });

  it('is repainted when only it changes', () => {
    const { rerender } = render(
      <GraphCanvas {...FLOW} nodes={[node]} edges={[]} onSelect={vi.fn()} />,
    );
    rerender(
      <GraphCanvas
        {...FLOW}
        nodes={[{ ...node, reason: 'Disk full' }]}
        edges={[]}
        onSelect={vi.fn()}
      />,
    );
    expect(screen.getByRole('img', { name: /store/ }).textContent).toContain('Disk full');
  });
});

describe('the marks of the overview while the picture zooms', () => {
  const camera = () => document.querySelector('[data-ov-camera]')!;
  const props = {
    ...FLOW,
    nodes: [{ id: 'one', kind: 'application', label: 'one', step: 1, state: 'present' } as const],
    edges: [],
    onSelect: vi.fn(),
  };

  it('follows a controlled camera only when the scale moved by a set ratio', () => {
    const at = (k: number) => <GraphCanvas {...props} viewport={{ x: 100, y: 100, k }} />;
    const { rerender } = render(at(0.1));
    const first = camera().getAttribute('data-ov-scale');
    expect(first).not.toBeNull();
    rerender(at(0.105));
    expect(camera().getAttribute('data-ov-scale')).toBe(first);
    rerender(at(0.2));
    expect(camera().getAttribute('data-ov-scale')).not.toBe(first);
  });

  it('follows a wheel before the gesture settles', () => {
    vi.useFakeTimers({
      toFake: ['setTimeout', 'clearTimeout', 'requestAnimationFrame', 'cancelAnimationFrame'],
    });
    try {
      const { viewport: _controlled, ...uncontrolled } = props;
      render(<GraphCanvas {...uncontrolled} />);
      const graph = screen.getByRole('group', { name: LABEL });
      const wheel = (deltaY: number, ms: number) => {
        fireEvent.wheel(graph, { deltaY, clientX: 100, clientY: 100 });
        act(() => {
          vi.advanceTimersByTime(ms);
        });
      };

      wheel(2000, 1000);
      expect(camera().getAttribute('data-ov-zoom')).toBe('overview');
      const out = Number(camera().getAttribute('data-ov-scale'));
      wheel(-600, 20);
      // Not settled yet: React has not drawn the new level.
      expect(camera().getAttribute('data-ov-zoom')).toBe('overview');
      expect(Number(camera().getAttribute('data-ov-scale'))).toBeGreaterThan(out);
    } finally {
      vi.useRealTimers();
    }
  });

  const POOL = Array.from({ length: 14 }, (_, index) => `unit-${String(index).padStart(2, '0')}`);
  const pool = (failing: Partial<CanvasNode>) => [
    node('root'),
    ...POOL.map((id, index) =>
      node(id, index === 13 ? failing : { status: { role: 'healthy', label: 'Ready' } }),
    ),
  ];
  const POOL_EDGES = POOL.map((id) => edge('root', id, { role: 'hierarchy' }));
  const FAILED = { status: { role: 'error', label: 'Cannot start' } } as const;

  it('colours a member square of a stack by the member status, as it does by its activity', () => {
    const nodes = pool(FAILED).map((each) =>
      each.id === 'unit-00'
        ? { ...each, status: { role: 'attention', label: 'Degraded' } as const }
        : each,
    );
    render(
      <GraphCanvas {...FLOW} nodes={nodes} edges={POOL_EDGES} centreId="root" onSelect={vi.fn()} />,
    );
    const square = (id: string) =>
      drawing().querySelector(`[data-ov-member="${id}"]`)!.getAttribute('data-ov-activity');
    expect([square('unit-00'), square('unit-01'), square('unit-13')]).toEqual([
      'attention',
      'healthy',
      'error',
    ]);
  });

  it('brings a member that is failing by status into view when its stack is opened', async () => {
    const { viewport: _, ...uncontrolled } = FLOW;
    render(
      <GraphCanvas
        {...uncontrolled}
        nodes={pool(FAILED)}
        edges={POOL_EDGES}
        centreId="root"
        onSelect={vi.fn()}
      />,
    );
    const graph = drawing();
    fireEvent.click(graph, { detail: 0 });
    fireEvent.keyDown(graph, { key: 'n' });
    await act(async () => {
      fireEvent.keyDown(graph, { key: 'Enter' });
      await Promise.resolve();
    });

    await vi.waitFor(() => {
      const card = graph.querySelector<HTMLElement>('[data-ov-form="card"][data-ov-id="unit-13"]')!;
      const [k = NaN, x = NaN, y = NaN] = /matrix\(([^,]+),[^,]+,[^,]+,[^,]+,([^,]+),([^)]+)\)/u
        .exec(graph.querySelector<HTMLElement>('[data-ov-camera]')!.style.transform)!
        .slice(1)
        .map(Number);
      const of = (name: string) => parseFloat(card.style.getPropertyValue(name));
      expect(x + k * of('--_x')).toBeGreaterThanOrEqual(0);
      expect(x + k * (of('--_x') + of('--_width'))).toBeLessThanOrEqual(800);
      expect(y + k * of('--_y')).toBeGreaterThanOrEqual(0);
      expect(y + k * (of('--_y') + of('--_height'))).toBeLessThanOrEqual(500);
    });
  });

  it('places no boundary tag again for a change of status alone', () => {
    const boundaries = [
      {
        id: 'team',
        label: 'Team',
        kind: 'ownership',
        hue: 'purple',
        memberIds: ['unit-00', 'unit-01'],
      },
    ] as const;
    const props = { ...FLOW, edges: POOL_EDGES, centreId: 'root', boundaries, onSelect: vi.fn() };
    const { rerender } = render(<GraphCanvas {...props} nodes={pool(FAILED)} />);
    const placed = vi.spyOn(outlines, 'placeBoundaries');
    rerender(
      <GraphCanvas {...props} nodes={pool({ status: { role: 'attention', label: 'Degraded' } })} />,
    );
    expect(placed).not.toHaveBeenCalled();
    placed.mockRestore();
  });
});
