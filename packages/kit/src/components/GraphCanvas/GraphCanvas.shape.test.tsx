import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import { pathData, pathPoint } from './path';
import type { CanvasEdge, CanvasNode, GraphCanvasReady, GraphView } from './types';

const LABEL = 'Routing graph';
const NODES: readonly CanvasNode[] = [
  { id: 'router', kind: 'application', label: 'Router', state: 'present', step: 0 },
  { id: 'key', kind: 'settings', label: 'Signing key', state: 'present', step: 1 },
  { id: 'east', kind: 'host', label: 'East endpoint', state: 'present', step: 1, groupId: 'pool' },
  { id: 'west', kind: 'host', label: 'West endpoint', state: 'present', step: 1, groupId: 'pool' },
];
const EDGES: readonly CanvasEdge[] = [
  {
    id: 'read-key',
    from: 'router',
    to: 'key',
    role: 'reference',
    label: 'reads',
    strength: 'weak',
    state: 'present',
  },
  { id: 'serve-east', from: 'router', to: 'east', role: 'flow', label: 'serves', state: 'present' },
  { id: 'serve-west', from: 'router', to: 'west', role: 'flow', label: 'serves', state: 'present' },
];

const FLOW = {
  state: 'ready',
  label: LABEL,
  layout: 'flow',
  centreId: 'router',
  kinds: SAMPLE_KINDS,
  nouns: SAMPLE_NOUNS,
} as const;
const ROUTER = NODES.at(0)!;

const lineProps = () => ({
  ...FLOW,
  nodes: [ROUTER, NODES.at(2)!],
  viewport: { x: 0, y: 0, k: 1 },
  selectedId: ROUTER.id,
  onSelect: vi.fn(),
  onSelectEdge: vi.fn(),
});

function endpoints(prefix: string, groupId?: string): CanvasNode[] {
  return Array.from({ length: 4 }, (_, index): CanvasNode => ({
    id: `${prefix}-${index}`,
    label: `${prefix} ${index}`,
    kind: 'host',
    state: 'present',
    step: 1,
    groupId,
  }));
}

function routes(
  nodes: readonly CanvasNode[],
  strength: CanvasEdge['strength'] = 'strong',
): CanvasEdge[] {
  return nodes.map(({ id }) => ({
    id: `serve-${id}`,
    from: ROUTER.id,
    to: id,
    role: 'flow',
    label: 'serves',
    strength,
    state: 'present',
  }));
}

function ReducedCanvas({
  onCollapse,
  onSelect,
}: Partial<Pick<GraphCanvasReady, 'onCollapse' | 'onSelect'>>) {
  const [view, setView] = useState<GraphView>('graph');
  const [closed, setClosed] = useState(true);
  const [selectedId, setSelectedId] = useState<string>();
  const [selectedEdgeId, setSelectedEdgeId] = useState<string>();
  return (
    <GraphCanvas
      state="ready"
      label={LABEL}
      nodes={NODES}
      edges={EDGES}
      groups={[{ id: 'pool', label: 'Regional pool', collapsed: closed }]}
      centreId="router"
      kinds={SAMPLE_KINDS}
      nouns={SAMPLE_NOUNS}
      layout="flow"
      view={view}
      onViewChange={setView}
      selectedId={selectedId}
      onSelect={(id) => {
        setSelectedId(id);
        onSelect?.(id);
      }}
      selectedEdgeId={selectedEdgeId}
      onSelectEdge={setSelectedEdgeId}
      onCollapse={(id, collapsed) => {
        setClosed(collapsed);
        onCollapse?.(id, collapsed);
      }}
    />
  );
}

describe('GraphCanvas flow reductions', () => {
  it('closes a controlled frame even after opening its stack', () => {
    const members = endpoints('Local', 'pool');
    const onCollapse = vi.fn();
    const props = {
      ...FLOW,
      nodes: [ROUTER, ...members],
      edges: routes(members),
      onSelect: vi.fn(),
      onCollapse,
    };
    const group = { id: 'pool', label: 'Regional pool' };
    const { rerender } = render(<GraphCanvas {...props} groups={[group]} />);
    const graph = screen.getByRole('group', { name: LABEL });
    expect(screen.getByRole('button', { name: /3 resources stacked/i })).toBeTruthy();
    act(() => {
      graph.focus();
    });
    fireEvent.keyDown(graph, { key: 'n' });
    expect(graph.querySelector('[data-ov-form="stack"][data-ov-focused="true"]')).not.toBeNull();
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(screen.queryByRole('button', { name: /resources stacked/i })).toBeNull();
    expect(document.activeElement).toBe(graph);
    for (const member of members) {
      expect(
        graph.querySelector(`[data-ov-form="card"][data-ov-id="${member.id}"]`),
      ).not.toBeNull();
    }

    fireEvent.click(screen.getByRole('button', { name: 'Collapse Regional pool' }));
    expect(onCollapse).toHaveBeenCalledExactlyOnceWith('pool', true);
    rerender(<GraphCanvas {...props} groups={[{ ...group, collapsed: true }]} />);

    fireEvent.click(screen.getByRole('button', { name: /3 resources collapsed/i }));
    expect(
      screen.getAllByRole('rowheader', { name: /^Local \d.*collapsed.*Regional pool/i }),
    ).toHaveLength(members.length);
    expect(props.onSelect).not.toHaveBeenCalled();
  });

  it('opens every member of a budget stack, including a second cohort absorbed into the card', () => {
    const strong = endpoints('Primary');
    const weak = endpoints('Secondary');
    // Two stacks plus the router and 248 unrelated nodes exceed the drawing limit by one.
    const others = Array.from({ length: 248 }, (_, index) => ({
      ...ROUTER,
      id: `other-${index}`,
      label: `Other ${index}`,
    }));
    const nodes = [ROUTER, ...strong, ...weak, ...others];
    const edges = [...routes(strong), ...routes(weak, 'weak')];
    const onSelect = vi.fn<GraphCanvasReady['onSelect']>();
    render(
      <GraphCanvas
        {...FLOW}
        nodes={nodes}
        edges={edges}
        selectedId={ROUTER.id}
        onSelect={onSelect}
      />,
    );
    const graph = screen.getByRole('group', { name: LABEL });
    expect(screen.getByRole('button', { name: /7 resources stacked/i })).toBeTruthy();
    fireEvent.keyDown(graph, { key: 'n' });
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(screen.queryByRole('button', { name: /resources? stacked/i })).toBeNull();

    // Keep the router selected and visit each neighbour once.
    edges.forEach(() => {
      fireEvent.keyDown(graph, { key: 'n' });
      fireEvent.keyDown(graph, { key: 'Enter' });
    });

    expect(onSelect.mock.calls.map(([id]) => id).sort()).toEqual(edges.map(({ to }) => to).sort());
  });

  it('links each reduction to its own rows when a closed frame contains another stack', () => {
    const inside = endpoints('Inside', 'pool');
    const outside = endpoints('Outside');
    const nodes = [ROUTER, ...inside, ...outside];
    const groups = [{ id: 'pool', label: 'Regional pool', collapsed: true }];
    render(
      <GraphCanvas
        {...FLOW}
        nodes={nodes}
        edges={routes([...inside, ...outside])}
        groups={groups}
        onSelect={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: /3 resources stacked/i }));
    const stacked = screen.getAllByRole('rowheader', { name: /^Outside \d.*stack/i });
    expect(stacked).toHaveLength(outside.length);
    expect(stacked.some((header) => header.contains(document.activeElement))).toBe(true);

    fireEvent.keyDown(document.activeElement!, { key: 'l' });
    fireEvent.click(screen.getByRole('button', { name: /3 resources collapsed/i }));
    const collapsed = screen.getAllByRole('rowheader', {
      name: /^Inside \d(?=.*stack)(?=.*collapsed.*Regional pool)/i,
    });
    expect(collapsed).toHaveLength(inside.length);
    expect(collapsed.some((header) => header.contains(document.activeElement))).toBe(true);
  });

  it('takes Merged to the retry connection in the worker row instead of the first row', () => {
    const endpoint = { ...ROUTER, id: 'worker', label: 'Worker', step: 1 };
    const edges: CanvasEdge[] = [
      ...routes([endpoint]),
      {
        id: 'retry',
        from: endpoint.id,
        to: endpoint.id,
        role: 'flow',
        label: 'retries',
        state: 'present',
      },
      {
        id: 'resume',
        from: endpoint.id,
        to: endpoint.id,
        role: 'flow',
        label: 'resumes',
        state: 'present',
      },
    ];
    render(
      <GraphCanvas
        {...FLOW}
        nodes={[ROUTER, endpoint]}
        edges={edges}
        onSelect={vi.fn()}
        onSelectEdge={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: /1 connection merged/i }));
    const worker = screen.getByRole('rowheader', { name: /^Worker\b/i });
    expect(screen.getAllByRole('rowheader')[0]).not.toBe(worker);
    const row = within(worker.closest('tr')!);
    expect(document.activeElement).toBe(
      row.getByRole('button', { name: 'Retries Application Worker, strong, one of 2 merged' }),
    );
    for (const label of ['retries', 'resumes']) {
      expect(
        row.getAllByRole('button', { name: new RegExp(`${label}.*one of 2 merged`, 'i') }),
      ).toHaveLength(2);
    }
  });

  it.each([false, true])(
    'revalidates a pressed line when another link takes its place (original survives: %s)',
    (survives) => {
      const original = EDGES.at(1)!;
      const other = { ...original, id: 'alternate', label: 'routes' };
      const props = lineProps();
      const edges = [original];
      const { rerender } = render(<GraphCanvas {...props} edges={edges} />);
      const graph = screen.getByRole('group', { name: LABEL });
      const model = buildModel(props.nodes, edges, props.centreId, false);
      const { path } = layoutGraph(model, props.layout, 2).edges.at(0)!.route;
      expect(graph.querySelector(`g[data-ov-id="${original.id}"] path`)?.getAttribute('d')).toBe(
        pathData(path),
      );
      expect(within(graph).queryByText('serves')).toBeNull();
      const { x, y } = pathPoint(path, 0.5);
      const pointer = { pointerId: 1, pointerType: 'mouse', button: 0, clientX: x, clientY: y };
      fireEvent.pointerDown(graph, pointer);
      rerender(<GraphCanvas {...props} edges={survives ? [other, original] : [other]} />);
      fireEvent.pointerUp(graph, pointer);

      expect(screen.queryByRole('group', { name: /2 merged/ })).toBeNull();
      if (survives) {
        expect(props.onSelectEdge).toHaveBeenCalledExactlyOnceWith(original.id);
        expect(props.onSelect).toHaveBeenCalledExactlyOnceWith(undefined);
      } else {
        expect(props.onSelectEdge).not.toHaveBeenCalled();
        expect(props.onSelect).not.toHaveBeenCalled();
      }
    },
  );

  it('cancels a press when a bundle keeps its representative and count but changes a member', () => {
    const original = EDGES.at(1)!;
    const representative = { ...original, id: 'alternate', label: 'routes' };
    const replacement = { ...original, id: 'forward', label: 'forwards' };
    const props = lineProps();
    const { rerender } = render(<GraphCanvas {...props} edges={[representative, original]} />);
    const graph = screen.getByRole('group', { name: LABEL });
    const count = within(graph).getByText('×2');
    const pointer = {
      pointerId: 1,
      pointerType: 'mouse',
      button: 0,
      clientX: Number(count.getAttribute('x')),
      clientY: Number(count.getAttribute('y')),
    };
    fireEvent.pointerDown(graph, pointer);
    rerender(<GraphCanvas {...props} edges={[representative, replacement]} />);
    fireEvent.pointerUp(graph, pointer);

    expect(screen.queryByRole('group', { name: /2 merged/ })).toBeNull();
    expect(props.onSelectEdge).not.toHaveBeenCalled();
    expect(props.onSelect).not.toHaveBeenCalled();

    fireEvent.pointerDown(graph, pointer);
    fireEvent.pointerUp(graph, pointer);
    const choices = screen.getByRole('group', { name: /2 merged/ });
    expect(within(choices).getByRole('button', { name: /forwards/i })).toBeTruthy();
    expect(within(choices).queryByRole('button', { name: /serves/i })).toBeNull();
  });

  it.each([false, true])(
    'returns focus to the surviving flow parent when a child and its hierarchy parent disappear (folded: %s)',
    (folded) => {
      const parent: CanvasNode = {
        id: 'parent',
        label: 'Parent',
        kind: 'host',
        groupId: 'pool',
        step: 1,
        state: 'present',
      };
      const child = { ...ROUTER, id: 'child', label: 'Child' };
      const former = { ...ROUTER, id: 'former', label: 'Former' };
      const nodes = [ROUTER, parent, { ...parent, id: 'peer', label: 'Peer' }];
      const edges: CanvasEdge[] = [
        { id: 'a', from: former.id, to: child.id, role: 'hierarchy', state: 'present' },
        { id: 'b', from: parent.id, to: child.id, role: 'flow', state: 'present' },
        { id: 'c', from: child.id, to: ROUTER.id, role: 'flow', state: 'present' },
      ];
      const group = { id: 'pool', label: 'Regional pool' };
      const props = { ...FLOW, onSelect: vi.fn(), onCollapse: vi.fn() };
      const { rerender } = render(
        <GraphCanvas {...props} nodes={[...nodes, child, former]} edges={edges} groups={[group]} />,
      );
      const graph = screen.getByRole('group', { name: LABEL });
      act(() => {
        graph.focus();
      });
      fireEvent.keyDown(graph, { key: 'n' });
      fireEvent.keyDown(graph, { key: 'Enter' });
      expect(props.onSelect).toHaveBeenCalledExactlyOnceWith(child.id);
      rerender(
        <GraphCanvas
          {...props}
          nodes={nodes}
          edges={[]}
          groups={[{ ...group, collapsed: folded }]}
        />,
      );
      expect(document.activeElement).toBe(graph);
      fireEvent.keyDown(graph, { key: 'Enter' });
      if (folded) {
        expect(props.onCollapse).toHaveBeenCalledExactlyOnceWith('pool', false);
        expect(props.onSelect).toHaveBeenCalledTimes(1);
      } else {
        expect(props.onSelect).toHaveBeenLastCalledWith(parent.id);
      }
    },
  );

  it.each(['n', 'p'])(
    'restores the focused original after a live frame closes and reopens (travel: %s)',
    (key) => {
      const group = { id: 'pool', label: 'Regional pool' };
      const onCollapse = vi.fn();
      const onSelect = vi.fn<GraphCanvasReady['onSelect']>();
      const props = {
        ...FLOW,
        nodes: NODES,
        edges: EDGES,
        selectedId: ROUTER.id,
        onCollapse,
        onSelect,
      };
      const { rerender } = render(<GraphCanvas {...props} groups={[group]} />);
      const graph = screen.getByRole('group', { name: LABEL });
      act(() => {
        graph.focus();
      });
      fireEvent.keyDown(graph, { key });
      fireEvent.keyDown(graph, { key: 'Enter' });
      const focused = onSelect.mock.lastCall?.[0];
      expect(NODES.filter((node) => node.groupId === group.id).map(({ id }) => id)).toContain(
        focused,
      );
      onSelect.mockClear();

      rerender(<GraphCanvas {...props} groups={[{ ...group, collapsed: true }]} />);
      expect(document.activeElement).toBe(graph);
      expect(
        graph
          .querySelector('[data-ov-form="summary"][data-ov-focused="true"]')
          ?.getAttribute('aria-label'),
      ).toContain(group.label);
      fireEvent.keyDown(graph, { key: 'Enter' });
      expect(onCollapse).toHaveBeenCalledExactlyOnceWith(group.id, false);
      expect(onSelect).not.toHaveBeenCalled();

      rerender(<GraphCanvas {...props} groups={[group]} />);
      expect(document.activeElement).toBe(graph);
      fireEvent.keyDown(graph, { key: 'Enter' });
      expect(onSelect).toHaveBeenCalledExactlyOnceWith(focused);
    },
  );

  it('opens the full list from a reduction and shows the same hidden connection selected at both ends', () => {
    render(<ReducedCanvas />);
    fireEvent.click(screen.getByRole('button', { name: /1 resources? docked/i }));
    const table = within(screen.getByRole('table'));
    expect(table.getAllByRole('rowheader')).toHaveLength(NODES.length);
    for (const { label } of NODES) {
      expect(table.getByRole('rowheader', { name: new RegExp(`^${label}\\b`, 'i') })).toBeTruthy();
    }

    const docked = table.getByRole('rowheader', { name: /^Signing key\b.*docked.*Router/i });
    expect(docked.contains(document.activeElement)).toBe(true);
    expect(
      table.getByRole('rowheader', { name: /^East endpoint\b.*collapsed.*Regional pool/i }),
    ).toBeTruthy();
    const router = table.getByRole('rowheader', { name: /^Router\b/i }).closest('tr')!;
    const key = docked.closest('tr')!;
    fireEvent.click(within(router).getByRole('button', { name: /reads.*Signing key.*weak/i }));
    expect(
      within(key).getByRole('button', { name: /Router.*reads.*weak/i, pressed: true }),
    ).toBeTruthy();

    fireEvent.keyDown(within(key).getByRole('button', { name: /^Signing key\b/i }), { key: 'l' });
    expect(screen.queryByRole('table')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('group', { name: LABEL }));
    expect(screen.queryByRole('button', { name: /resources? docked/i })).toBeNull();
  });

  it('announces a summary during keyboard travel and opens it without selecting a synthetic id', () => {
    const onCollapse = vi.fn();
    const onSelect = vi.fn();
    render(<ReducedCanvas onCollapse={onCollapse} onSelect={onSelect} />);
    const graph = screen.getByRole('group', { name: LABEL });
    expect(screen.getByRole('button', { name: /1 resources? collapsed/i })).toBeTruthy();
    act(() => {
      graph.focus();
    });
    fireEvent.keyDown(graph, { key: 'n' });
    expect(screen.getAllByRole('status').map((status) => status.textContent)).toEqual(
      expect.arrayContaining([expect.stringMatching(/Regional pool/i)]),
    );
    fireEvent.keyDown(graph, { key: 'Enter' });

    expect(onCollapse).toHaveBeenCalledExactlyOnceWith('pool', false);
    expect(onSelect).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(graph);
    expect(screen.queryByRole('button', { name: /resources? collapsed/i })).toBeNull();
    fireEvent.keyDown(graph, { key: 'l' });
    const table = within(screen.getByRole('table'));
    expect(table.getByRole('rowheader', { name: /^East endpoint\b/i }).textContent).not.toMatch(
      /collapsed/i,
    );
  });
});

describe('GraphCanvas flow cycles', () => {
  const hosts = ['a', 'b', 'c'].map((id): CanvasNode => ({
    id,
    kind: 'host',
    label: `Host ${id}`,
    state: 'present',
    step: 1,
  }));
  const call = (id: string, from: string, to: string): CanvasEdge => ({
    id,
    from,
    to,
    role: 'flow',
    label: 'calls',
    state: 'present',
  });
  const chain = [call('ab', 'a', 'b'), call('bc', 'b', 'c')];
  const props = { ...FLOW, centreId: undefined, nodes: hosts, onSelect: vi.fn() };
  // The count is said twice, to the eye in the chip and to a screen reader in the live region, so ask for each by its part.
  const chip = () => document.querySelector<HTMLElement>('[data-ov-part="cycle-count"]');
  const live = () => document.querySelector<HTMLElement>('[role="status"][data-ov-part="status"]');

  it('says how many connections are drawn back to close a cycle, counting each original, and nothing for a graph without one', () => {
    const { rerender } = render(<GraphCanvas {...props} edges={chain} />);
    expect(screen.queryByText(/loops? back/)).toBeNull();

    rerender(<GraphCanvas {...props} edges={[...chain, call('ca', 'c', 'a')]} />);
    expect(chip()?.textContent).toBe('1 connection loops back');
    expect(chip()?.closest('button')).toBeNull();

    // Two connections from c to a share one line. It is turned back once and holds both.
    rerender(
      <GraphCanvas
        {...props}
        edges={[...chain, call('ca', 'c', 'a'), call('ca-again', 'c', 'a')]}
      />,
    );
    expect(chip()?.textContent).toBe('2 connections loop back');
    expect(screen.getByRole('button', { name: /1 connection merged/i })).toBeTruthy();
  });

  it('leaves out a connection with no direction, alone or on the line of one that has a direction', () => {
    const either = { ...call('ca', 'c', 'a'), directed: false };
    const { rerender } = render(<GraphCanvas {...props} edges={[...chain, either]} />);
    expect(chip()).toBeNull();

    rerender(<GraphCanvas {...props} edges={[...chain, either, call('ca-again', 'c', 'a')]} />);
    expect(chip()?.textContent).toBe('1 connection loops back');
  });

  it('counts a connection from a resource to itself', () => {
    render(<GraphCanvas {...props} nodes={hosts.slice(0, 1)} edges={[call('aa', 'a', 'a')]} />);
    expect(chip()?.textContent).toBe('1 connection loops back');
  });

  it('stands beside the group of the reductions, not in it, and leaves no empty group where it is the only note', () => {
    const { rerender } = render(
      <GraphCanvas
        {...props}
        edges={[...chain, call('ca', 'c', 'a'), call('ca-again', 'c', 'a')]}
      />,
    );
    const group = screen.getByRole('group', { name: 'Graph reductions' });
    expect(within(group).getByRole('button', { name: /1 connection merged/i })).toBeTruthy();
    expect(chip()).not.toBeNull();
    expect(group.contains(chip())).toBe(false);
    expect(chip()?.parentElement).toBe(group.parentElement);

    rerender(<GraphCanvas {...props} edges={[...chain, call('ca', 'c', 'a')]} />);
    expect(chip()?.textContent).toBe('1 connection loops back');
    expect(screen.queryByRole('group', { name: 'Graph reductions' })).toBeNull();
  });

  it('says the count in the live region after the caller’s own sentence, and drops it with the cycle', () => {
    const { rerender } = render(<GraphCanvas {...props} status="Read at 12:00" edges={chain} />);
    expect(live()?.textContent).toBe('Read at 12:00');

    rerender(
      <GraphCanvas {...props} status="Read at 12:01" edges={[...chain, call('ca', 'c', 'a')]} />,
    );
    expect(live()?.textContent).toBe('Read at 12:01 · 1 connection loops back');

    rerender(<GraphCanvas {...props} status="Read at 12:02" edges={chain} />);
    expect(live()?.textContent).toBe('Read at 12:02');
  });
});

describe('closing what was opened', () => {
  const members = endpoints('Local');
  const props = { ...FLOW, edges: routes(members), onSelect: vi.fn() };
  const stacked = () => screen.queryByRole('button', { name: /resources? stacked/i });

  it('stacks an opened stack again, leaving out the selected and the failing member, and puts the focus on it', () => {
    const { rerender } = render(<GraphCanvas {...props} nodes={[ROUTER, ...members]} />);
    const graph = screen.getByRole('group', { name: LABEL });
    act(() => {
      graph.focus();
    });
    fireEvent.keyDown(graph, { key: 'n' });
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(stacked()).toBeNull();

    const failing = members.map((member, index) =>
      index === 1 ? { ...member, activity: 'error' as const } : member,
    );
    rerender(<GraphCanvas {...props} nodes={[ROUTER, ...failing]} selectedId="Local-0" />);
    fireEvent.click(screen.getByRole('button', { name: 'Stack 2 again' }));
    expect(screen.getByRole('button', { name: /1 resource stacked/i })).toBeTruthy();
    for (const id of ['Local-0', 'Local-1']) {
      expect(graph.querySelector(`[data-ov-form="card"][data-ov-id="${id}"]`)).not.toBeNull();
    }

    expect(document.activeElement).toBe(graph);
    expect(graph.querySelector('[data-ov-form="stack"][data-ov-focused="true"]')).not.toBeNull();
    expect(screen.queryByRole('button', { name: /again/i })).toBeNull();
  });

  it('closes an opened stack from the keyboard', () => {
    render(<GraphCanvas {...props} nodes={[ROUTER, ...members]} />);
    const graph = screen.getByRole('group', { name: LABEL });
    fireEvent.keyDown(graph, { key: 'n' });
    fireEvent.keyDown(graph, { key: 'Enter' });
    fireEvent.keyDown(graph, { key: '-' });
    expect(screen.getByRole('button', { name: /3 resources stacked/i })).toBeTruthy();
  });

  const open = () => {
    const graph = screen.getByRole('group', { name: LABEL });
    fireEvent.keyDown(graph, { key: 'n' });
    fireEvent.keyDown(graph, { key: 'Enter' });
    return graph;
  };

  const more = [
    ...members,
    { ...members[0]!, id: 'Local-4', label: 'Local 4' },
    { ...members[0]!, id: 'Local-5', label: 'Local 5' },
  ];

  it('offers nothing once too few members are left to stack', () => {
    const { rerender } = render(<GraphCanvas {...props} nodes={[ROUTER, ...members]} />);
    open();
    const fewer = members.slice(0, 3);
    rerender(<GraphCanvas {...props} nodes={[ROUTER, ...fewer]} edges={routes(fewer)} />);
    expect(screen.queryByRole('button', { name: /again/i })).toBeNull();
  });

  it('counts the members that have joined since the stack was opened', () => {
    const { rerender } = render(<GraphCanvas {...props} nodes={[ROUTER, ...members]} />);
    open();
    rerender(<GraphCanvas {...props} nodes={[ROUTER, ...more]} edges={routes(more)} />);
    fireEvent.click(screen.getByRole('button', { name: 'Stack 6 again' }));
    expect(screen.getByRole('button', { name: /5 resources stacked/i })).toBeTruthy();
  });

  it('does not count the docked rows of the members', () => {
    const keys = members.map(
      (member) =>
        ({
          id: `key-${member.id}`,
          label: `Key ${member.id}`,
          kind: 'settings',
          state: 'present',
          step: 2,
        }) as const,
    );
    const reads = members.map(
      (member) =>
        ({
          id: `read-${member.id}`,
          from: member.id,
          to: `key-${member.id}`,
          role: 'reference',
          state: 'present',
        }) as const,
    );
    render(
      <GraphCanvas
        {...props}
        nodes={[ROUTER, ...members, ...keys]}
        edges={[...routes(members), ...reads]}
      />,
    );
    open();
    fireEvent.click(screen.getByRole('button', { name: 'Stack 4 again' }));
    expect(screen.getByRole('button', { name: /3 resources stacked/i })).toBeTruthy();
  });

  it('counts the rows that have been docked since the set was opened', () => {
    const { rerender } = render(
      <GraphCanvas
        {...FLOW}
        nodes={NODES.slice(0, 2)}
        edges={EDGES.slice(0, 1)}
        onSelect={vi.fn()}
      />,
    );
    fireEvent.keyDown(screen.getByRole('group', { name: LABEL }), { key: '+' });
    const second = { ...NODES.at(1)!, id: 'cert', label: 'Certificate' };
    rerender(
      <GraphCanvas
        {...FLOW}
        nodes={[...NODES.slice(0, 2), second]}
        edges={[EDGES.at(0)!, { ...EDGES.at(0)!, id: 'read-cert', to: 'cert' }]}
        onSelect={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Dock 2 again' }));
    expect(screen.getByRole('button', { name: /2 resources docked/i })).toBeTruthy();
  });

  it('docks an opened docked set again', () => {
    render(
      <GraphCanvas
        {...FLOW}
        nodes={NODES.slice(0, 2)}
        edges={EDGES.slice(0, 1)}
        onSelect={vi.fn()}
      />,
    );
    const graph = screen.getByRole('group', { name: LABEL });
    fireEvent.keyDown(graph, { key: '+' });
    expect(screen.queryByRole('button', { name: /resources? docked/i })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Dock 1 again' }));
    expect(screen.getByRole('button', { name: /1 resources? docked/i })).toBeTruthy();
    expect(graph.querySelector('[data-ov-id="router"][data-ov-focused="true"]')).not.toBeNull();
  });
});

describe('reference and placement lines', () => {
  const nodes = [ROUTER, NODES.at(1)!, NODES.at(2)!];
  const edges: readonly CanvasEdge[] = [
    { id: 'serve-east', from: 'router', to: 'east', role: 'flow', state: 'present' },
    { id: 'serve-key', from: 'router', to: 'key', role: 'flow', state: 'present' },
    { id: 'uses', from: 'east', to: 'key', role: 'reference', state: 'present' },
  ];
  const props = { ...FLOW, nodes, edges, onSelect: vi.fn(), onSelectEdge: vi.fn() };
  const line = (container: HTMLElement, id: string) =>
    container.querySelector(`g[data-ov-id="${id}"][data-ov-state]`)!;
  const quiet = (container: HTMLElement, id = 'uses') =>
    line(container, id).getAttribute('data-ov-quiet') === 'true';

  it('are quiet at rest, and the spine is not', () => {
    const { container } = render(<GraphCanvas {...props} />);
    expect(quiet(container)).toBe(true);
    expect(quiet(container, 'serve-east')).toBe(false);
  });

  it('are at full strength while an end is selected, or the line is', () => {
    const { container, rerender } = render(<GraphCanvas {...props} selectedId="key" />);
    expect(quiet(container)).toBe(false);
    rerender(<GraphCanvas {...props} selectedEdgeId="uses" />);
    expect(quiet(container)).toBe(false);
    rerender(<GraphCanvas {...props} />);
    expect(quiet(container)).toBe(true);
  });

  it('are at full strength while the pointer or the keyboard is on an end', () => {
    const { container } = render(<GraphCanvas {...props} />);
    const graph = screen.getByRole('group', { name: LABEL });
    fireEvent.pointerMove(graph.querySelector('[data-ov-form="card"][data-ov-id="key"]')!, {
      pointerType: 'mouse',
    });
    expect(quiet(container)).toBe(false);
    fireEvent.pointerLeave(graph);
    expect(quiet(container)).toBe(true);
    fireEvent.keyDown(graph, { key: 'n' });
    expect(quiet(container)).toBe(false);
  });

  it('keep full strength when weak or failing', () => {
    const { container, rerender } = render(
      <GraphCanvas {...props} edges={[...edges.slice(0, 2), { ...edges[2]!, strength: 'weak' }]} />,
    );
    expect(quiet(container)).toBe(false);
    rerender(
      <GraphCanvas
        {...props}
        edges={[...edges.slice(0, 2), { ...edges[2]!, status: { role: 'error' } }]}
      />,
    );
    expect(quiet(container)).toBe(false);
  });
});
