import { fireEvent, render, screen, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import type { CanvasEdge, CanvasNode, GraphBoundary, GraphGroup } from './types';

const LABEL = 'Regional routes';
const FLOW = {
  state: 'ready',
  label: LABEL,
  layout: 'flow',
  kinds: SAMPLE_KINDS,
  nouns: SAMPLE_NOUNS,
  onSelect: () => undefined,
} as const;
const POOL: GraphGroup = { id: 'pool', label: 'Relay pool', kind: 'scope' };
const SVG_TEXT = { selector: 'text, tspan' };

const node = (id: string, label: string, options: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  label,
  kind: 'host',
  state: 'present',
  step: 1,
  ...options,
});
const dot = (id: string, label: string, tier?: number): CanvasNode =>
  node(id, label, { form: 'dot', tier });
const line = (from: string, to: string, label: string): CanvasEdge => ({
  id: `${from}:${to}`,
  from,
  to,
  label,
  role: 'flow',
  state: 'present',
});
const boundary = (id: string, label: string, memberIds: readonly string[]): GraphBoundary => ({
  id,
  label,
  memberIds,
  kind: 'custom',
});

const graph = () => screen.getByRole('group', { name: LABEL });
const drawing = () => within(graph());
const painted = (label: string) => drawing().getByText(label, SVG_TEXT);

// jsdom does not lay out SVG. Read the geometry the browser paints, starting from visible labels.
function point(element: Element) {
  const x = element.getAttribute('x');
  const y = element.getAttribute('y');
  if (x === null || y === null) {
    throw new Error(`No painted position for ${element.tagName}`);
  }

  return { x: Number(x), y: Number(y) };
}

function outline(label: Element) {
  const rectangle = label.closest('g')?.querySelector('rect');
  if (rectangle === undefined || rectangle === null) {
    throw new Error(`No painted outline for ${label.textContent ?? ''}`);
  }

  return point(rectangle);
}

function dotPosition(label: string) {
  const transform = painted(label).closest('[transform]')?.getAttribute('transform') ?? '';
  const translation = /translate\(([^ ,]+)[ ,]+([^)]+)\)/.exec(transform);
  if (translation === null) {
    throw new Error(`No painted position for ${label}`);
  }

  return { x: Number(translation[1]), y: Number(translation[2]) };
}

function cameraPose(label: string) {
  for (let parent = painted(label).parentElement; parent !== null; parent = parent.parentElement) {
    if (parent instanceof HTMLElement && parent.style.transform !== '') {
      return parent.style.transform;
    }
  }

  throw new Error(`No camera transform for ${label}`);
}

function listRow(label: string) {
  return within(within(screen.getByRole('table')).getByText(label).closest('tr')!);
}

function expectPrivateLabelsHidden() {
  expect(screen.queryAllByText(/vault/i)).toHaveLength(0);
  for (const role of ['button', 'checkbox', 'img'] as const) {
    expect(screen.queryAllByRole(role, { name: /vault/i })).toHaveLength(0);
  }
}

describe('GraphCanvas regions', () => {
  beforeEach(() => {
    const width = vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(1440);
    const height = vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(900);
    return () => {
      width.mockRestore();
      height.mockRestore();
    };
  });

  it('closes and opens a controlled frame without moving its corner, unrelated nodes or the camera', () => {
    const nodes = [
      dot('sender', 'Sender'),
      node('relay', 'Relay', { groupId: POOL.id }),
      node('filter', 'Filter', { groupId: POOL.id }),
      node('watch', 'Watch', { groupId: POOL.id, activity: 'attention' }),
      dot('archive', 'Archive'),
    ];
    const edges = [
      line('sender', 'relay', 'sends'),
      line('relay', 'filter', 'passes'),
      line('filter', 'watch', 'checks'),
      line('watch', 'archive', 'stores'),
    ];
    const onCollapse = vi.fn();
    const props = { ...FLOW, nodes, edges, onCollapse };
    const { rerender } = render(<GraphCanvas {...props} groups={[POOL]} />);
    const fitted = cameraPose('Sender');
    fireEvent.keyDown(graph(), { key: 'ArrowRight', shiftKey: true });
    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    const picture = () => ({
      corner: outline(painted(POOL.label)),
      outside: [dotPosition('Sender'), dotPosition('Archive')],
      camera: cameraPose('Sender'),
    });
    const before = picture();
    expect(before.camera).not.toBe(fitted);

    // Watch needs attention and stays drawn. The frame counts all three; its summary counts the two it replaces.
    fireEvent.click(
      drawing().getByRole('button', {
        name: 'Collapse Relay pool',
        expanded: true,
        description: /(?=.*3 members)(?=.*needs attention)/i,
      }),
    );
    expect(onCollapse).toHaveBeenCalledExactlyOnceWith(POOL.id, true);
    expect(drawing().queryByRole('img', { name: /^Relay,/ })).not.toBeNull();
    expect(picture()).toEqual(before);

    rerender(<GraphCanvas {...props} groups={[{ ...POOL, collapsed: true }]} />);
    expect(drawing().queryAllByRole('img', { name: /^(Relay|Filter),/ })).toHaveLength(0);
    expect(drawing().queryByRole('img', { name: /^Watch,/ })).not.toBeNull();
    expect(drawing().queryByRole('img', { name: /^Relay pool, 2 members\b/ })).not.toBeNull();
    expect(picture()).toEqual(before);

    fireEvent.click(drawing().getByRole('button', { name: 'Expand Relay pool', expanded: false }));
    expect(onCollapse.mock.calls).toEqual([
      [POOL.id, true],
      [POOL.id, false],
    ]);
    expect(drawing().queryByRole('img', { name: /^Relay pool, 2 members\b/ })).not.toBeNull();
    expect(drawing().queryByRole('img', { name: /^Filter,/ })).toBeNull();
    expect(picture()).toEqual(before);

    rerender(<GraphCanvas {...props} groups={[POOL]} />);
    expect(drawing().getAllByRole('img', { name: /^(Relay|Filter),/ })).toHaveLength(2);
    expect(drawing().queryByRole('img', { name: /^Relay pool, 2 members\b/ })).toBeNull();
    expect(picture()).toEqual(before);
  });

  it('lists every original node and both ends of merged links with frame, lane and boundary membership', () => {
    const nodes = [
      dot('sender', 'Sender', 0),
      node('relay', 'Relay', { groupId: POOL.id, tier: 1 }),
      node('filter', 'Filter', { groupId: POOL.id, tier: 1 }),
    ];
    const edges = [line('sender', 'relay', 'sends'), line('sender', 'filter', 'checks')];
    const onViewChange = vi.fn();
    const onSelectEdge = vi.fn();
    const props = {
      ...FLOW,
      nodes,
      edges,
      groups: [{ ...POOL, collapsed: true }],
      lanes: [{ tier: 1, label: 'Forwarding' }],
      boundaries: [
        boundary('available', 'Remote', ['sender', 'relay']),
        boundary('folded', 'Review', ['relay']),
      ],
      onViewChange,
      onSelectEdge,
    };
    const { rerender } = render(<GraphCanvas {...props} />);
    expect(drawing().queryByRole('img', { name: /^Relay pool, 2 members\b/ })).not.toBeNull();
    expect(drawing().queryByText('Review', SVG_TEXT)).toBeNull();
    fireEvent.click(screen.getByRole('radio', { name: 'List' }));
    expect(onViewChange).toHaveBeenCalledExactlyOnceWith('list');
    rerender(<GraphCanvas {...props} view="list" />);

    const headers = within(screen.getByRole('table')).getAllByRole('rowheader');
    expect(headers.map((header) => within(header).getByRole('button').textContent).sort()).toEqual(
      nodes.map(({ label }) => label).sort(),
    );
    const relay = listRow('Relay');
    expect(relay.queryByRole('cell', { name: 'Relay pool' })).not.toBeNull();
    expect(relay.getByRole('rowheader').textContent).toMatch(/Forwarding/);
    expect(relay.getByRole('rowheader').textContent).toMatch(/Remote/);
    expect(relay.getByRole('rowheader').textContent).toMatch(/Review/);
    expect(listRow('Filter').getByRole('rowheader').textContent).not.toMatch(/Remote|Review/);

    const sender = listRow('Sender');
    expect(sender.getAllByRole('listitem')).toHaveLength(2);
    expect(relay.getAllByRole('listitem')).toHaveLength(1);
    expect(listRow('Filter').getAllByRole('listitem')).toHaveLength(1);
    fireEvent.click(sender.getByRole('button', { name: /^Sends Host Relay\b/ }));
    fireEvent.click(sender.getByRole('button', { name: /^Checks Host Filter\b/ }));
    fireEvent.click(relay.getByRole('button', { name: /^Host Sender sends\b/ }));
    fireEvent.click(listRow('Filter').getByRole('button', { name: /^Host Sender checks\b/ }));
    expect(onSelectEdge.mock.calls).toEqual([
      ['sender:relay'],
      ['sender:filter'],
      ['sender:relay'],
      ['sender:filter'],
    ]);
  });

  it('shows at most three boundaries and swaps outlines through the menu without moving nodes', async () => {
    const nodes = [dot('a', 'Sender'), dot('b', 'Relay'), dot('c', 'Filter'), dot('d', 'Archive')];
    const choices = [
      boundary('a', 'North', ['a']),
      boundary('b', 'South', ['b']),
      boundary('c', 'East', ['c']),
      boundary('d', 'West', ['d']),
    ];
    const props = { ...FLOW, nodes, edges: [] };
    const { rerender } = render(<GraphCanvas {...props} />);
    const places = () => nodes.map(({ label }) => dotPosition(label));
    const before = places();
    rerender(<GraphCanvas {...props} boundaries={choices} />);

    const shown = () =>
      choices.flatMap(({ label }) => {
        const tag = drawing().queryByText(label, SVG_TEXT);
        return tag === null ? [] : [{ label, corner: outline(tag) }];
      });
    const initial = shown();
    expect(initial.map(({ label }) => label)).toEqual(['North', 'South', 'East']);
    expect(places()).toEqual(before);

    fireEvent.click(screen.getByRole('button', { name: 'Boundaries' }));
    const menu = within(await screen.findByRole('dialog', { name: 'Boundaries' }));
    expect(menu.getAllByRole('checkbox')).toHaveLength(4);
    fireEvent.click(menu.getByRole('checkbox', { name: 'West', checked: false }));
    expect(shown()).toEqual(initial);
    fireEvent.click(menu.getByRole('checkbox', { name: 'North', checked: true }));
    expect(shown().map(({ label }) => label)).toEqual(['South', 'East']);
    fireEvent.click(menu.getByRole('checkbox', { name: 'West', checked: false }));
    const swapped = shown();
    expect(swapped.map(({ label }) => label)).toEqual(['South', 'East', 'West']);
    expect(places()).toEqual(before);

    fireEvent.click(screen.getByRole('button', { name: 'Boundaries', expanded: true }));
    const pose = cameraPose('Sender');
    fireEvent.keyDown(graph(), { key: 'ArrowRight', shiftKey: true });
    expect(cameraPose('West')).toBe(cameraPose('Sender'));
    expect(cameraPose('West')).not.toBe(pose);
    expect(shown()).toEqual(swapped);
  });

  it.each(['unknown', 'unavailable'] as const)(
    'redacts frame and boundary labels for a %s end without losing safe counts',
    async (state) => {
      const group: GraphGroup = { ...POOL, label: 'Vault', sublabel: 'Vault key' };
      const nodes = [
        node('public', 'Public relay'),
        node('local', 'Local relay', { groupId: POOL.id, activity: 'healthy' }),
        node('stub', 'Linked end', { groupId: POOL.id, state, activity: 'progress' }),
      ];
      const edges = [
        line('public', 'local', 'sends'),
        { ...line('public', 'stub', 'checks'), state: 'unavailable' } as const,
      ];
      const props = {
        ...FLOW,
        nodes,
        edges,
        onCollapse: vi.fn(),
        boundaries: [
          boundary('mixed', 'Vault=East', ['public', 'stub']),
          boundary('only', 'Vault only', ['stub']),
        ],
      };
      const { rerender } = render(<GraphCanvas {...props} groups={[group]} />);
      expect(
        drawing().queryByRole('button', {
          name: 'Collapse Frame',
          description: /(?=.*2 members)(?=.*healthy)/i,
        }),
      ).not.toBeNull();
      expect(drawing().queryByText('Frame', SVG_TEXT)).not.toBeNull();
      expect(drawing().queryByText('Boundary', SVG_TEXT)).not.toBeNull();
      expectPrivateLabelsHidden();

      fireEvent.click(screen.getByRole('button', { name: 'Boundaries' }));
      const menu = within(await screen.findByRole('dialog', { name: 'Boundaries' }));
      expect(menu.getAllByRole('checkbox')).toEqual([
        menu.getByRole('checkbox', { name: 'Boundary', checked: true }),
      ]);
      expectPrivateLabelsHidden();

      const groups = [{ ...group, collapsed: true }];
      rerender(<GraphCanvas {...props} groups={groups} />);
      expect(
        drawing().queryByRole('img', { name: /^Frame, 2 members\b.*healthy/i }),
      ).not.toBeNull();
      expect(drawing().queryByText('Boundary', SVG_TEXT)).not.toBeNull();
      expectPrivateLabelsHidden();

      rerender(<GraphCanvas {...props} groups={groups} view="list" />);
      expect(listRow('Local relay').queryByRole('cell', { name: 'Frame' })).not.toBeNull();
      expect(
        listRow('Linked end').queryByRole('rowheader', { name: /^Linked end\b/ }),
      ).not.toBeNull();
      expect(listRow('Public relay').getByRole('rowheader').textContent).toMatch(/Boundary/);
      expectPrivateLabelsHidden();
    },
  );

  it('turns lane headers with the flow and reflects renamed lanes, frames and split boundaries', () => {
    const nodes = [
      dot('source', 'Source', 0),
      node('relay', 'Relay', { groupId: 'room', tier: 1 }),
      dot('sink', 'Sink', 2),
    ];
    const edges = [line('source', 'relay', 'sends'), line('relay', 'sink', 'stores')];
    const groups: readonly GraphGroup[] = [
      { id: 'campus', label: 'Campus' },
      { id: 'wing', label: 'Wing', parentId: 'campus' },
      { id: 'room', label: 'Room', parentId: 'wing' },
    ];
    const lanes = [
      { tier: 0, label: 'Entry' },
      { tier: 1, label: 'Transit' },
      { tier: 2, label: 'Exit' },
    ];
    const boundaries = [boundary('shared', 'Shared', ['source', 'sink'])];
    const onDirectionChange = vi.fn();
    const props = {
      ...FLOW,
      nodes,
      edges,
      groups,
      lanes,
      boundaries,
      onDirectionChange,
      onCollapse: vi.fn(),
      viewport: { x: 100, y: 110, k: 1 },
    };
    const { rerender } = render(<GraphCanvas {...props} direction="right" />);
    const expectParts = (name: string) => {
      const corners = drawing().getAllByText(`${name} · 2 parts`, SVG_TEXT).map(outline);
      expect(corners).toHaveLength(2);
      expect(corners[0]).not.toEqual(corners[1]);
    };

    expect(dotPosition('Source').x).toBeLessThan(dotPosition('Sink').x);
    expect(point(painted('Entry')).x).toBeLessThan(point(painted('Exit')).x);
    expect(drawing().getAllByRole('button', { name: /^Collapse / })).toHaveLength(2);
    expect(drawing().queryByText('Wing / Room', SVG_TEXT)).not.toBeNull();
    expectParts('Shared');

    fireEvent.click(screen.getByRole('radio', { name: 'Down' }));
    expect(onDirectionChange).toHaveBeenCalledExactlyOnceWith('down');
    rerender(<GraphCanvas {...props} direction="down" />);
    expect(dotPosition('Source').y).toBeLessThan(dotPosition('Sink').y);
    expect(point(painted('Entry')).y).toBeLessThan(point(painted('Exit')).y);
    expectParts('Shared');

    rerender(
      <GraphCanvas
        {...props}
        direction="down"
        groups={groups.map((group) => (group.id === 'room' ? { ...group, label: 'Hall' } : group))}
        lanes={lanes.map((lane) => (lane.tier === 2 ? { ...lane, label: 'Output' } : lane))}
        boundaries={[boundary('shared', 'Review', ['source', 'sink'])]}
      />,
    );
    expect(point(painted('Entry')).y).toBeLessThan(point(painted('Output')).y);
    expect(drawing().queryByText('Wing / Hall', SVG_TEXT)).not.toBeNull();
    expectParts('Review');
    for (const oldName of ['Exit', 'Wing / Room', 'Shared · 2 parts']) {
      expect(drawing().queryAllByText(oldName, SVG_TEXT)).toHaveLength(0);
    }
  });
});

describe('GraphCanvas regions: reach and paint', () => {
  beforeEach(() => {
    const width = vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(1440);
    const height = vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(900);
    return () => {
      width.mockRestore();
      height.mockRestore();
    };
  });

  const rectangle = (element: Element | null | undefined) => {
    const read = (name: string) => Number(element?.getAttribute(name));
    return {
      x0: read('x'),
      y0: read('y'),
      x1: read('x') + read('width'),
      y1: read('y') + read('height'),
    };
  };

  const apart = (a: ReturnType<typeof rectangle>, b: ReturnType<typeof rectangle>) =>
    a.x1 <= b.x0 || b.x1 <= a.x0 || a.y1 <= b.y0 || b.y1 <= a.y0;
  const follows = (first: Element | null, second: Element | null) =>
    first !== null &&
    second !== null &&
    (first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;

  it('keeps the frame of the focused card among the commands under the drawing while its own button is too small to press', () => {
    const nodes = [
      dot('sender', 'Sender'),
      node('relay', 'Relay', { groupId: POOL.id }),
      node('filter', 'Filter', { groupId: POOL.id }),
    ];
    const edges = [line('sender', 'relay', 'sends'), line('relay', 'filter', 'passes')];
    const onCollapse = vi.fn();
    const props = { ...FLOW, nodes, edges, groups: [POOL], onCollapse, selectedId: 'relay' };
    const commands = () => document.querySelector<HTMLElement>('[data-ov-part="reductions"]');
    const { rerender } = render(<GraphCanvas {...props} viewport={{ x: 0, y: 0, k: 1 }} />);
    expect(drawing().queryByRole('button', { name: 'Collapse Relay pool' })).not.toBeNull();
    expect(commands()).toBeNull();

    // At 0.4 the button is 10 pixels wide and at 0.2 it is 5: the command under the drawing is the one a pointer can press.
    for (const k of [0.4, 0.2]) {
      rerender(<GraphCanvas {...props} viewport={{ x: 0, y: 0, k }} />);
      fireEvent.click(within(commands()!).getByRole('button', { name: 'Collapse Relay pool' }));
    }

    expect(onCollapse.mock.calls).toEqual([
      [POOL.id, true],
      [POOL.id, true],
    ]);
    rerender(<GraphCanvas {...props} viewport={{ x: 0, y: 0, k: 1 }} />);
    expect(commands()).toBeNull();
  });

  it('stretches no name, tag or lane header to a measured length', () => {
    const nodes = [
      dot('source', 'Source', 0),
      node('relay', 'Relay', { groupId: POOL.id, tier: 1 }),
    ];
    render(
      <GraphCanvas
        {...FLOW}
        nodes={nodes}
        edges={[line('source', 'relay', 'sends')]}
        groups={[{ ...POOL, sublabel: 'Region' }]}
        lanes={[
          { tier: 0, label: 'Entry' },
          { tier: 1, label: 'Work' },
        ]}
        boundaries={[boundary('shared', 'Shared', ['source', 'relay'])]}
        onCollapse={vi.fn()}
      />,
    );
    const texts = [
      ...graph().querySelectorAll(
        '[data-ov-part="group"] text, [data-ov-part="boundary"] text, [data-ov-part="lane"] text',
      ),
    ].map((text) => text.textContent);
    expect(texts).toEqual(
      expect.arrayContaining(['Relay pool', 'Region', 'Shared · 2 parts', 'Entry', 'Work']),
    );
    expect(graph().querySelectorAll('text[textLength], text[lengthAdjust]')).toHaveLength(0);
  });

  it('paints the tint of a frame or a boundary under the lines, and its outline, name and tag over them', () => {
    const nodes = [
      dot('sender', 'Sender'),
      node('relay', 'Relay', { groupId: POOL.id }),
      node('filter', 'Filter', { groupId: POOL.id }),
    ];
    const edges = [line('sender', 'relay', 'sends'), line('relay', 'filter', 'passes')];
    const props = {
      ...FLOW,
      nodes,
      edges,
      groups: [POOL],
      boundaries: [boundary('pair', 'Pair', ['relay', 'filter'])],
    };
    // The overview tints the frame as well, and is where a tint hid a line most.
    const { rerender } = render(<GraphCanvas {...props} viewport={{ x: 0, y: 0, k: 0.2 }} />);
    const scene = () => graph().querySelector('svg')!;
    const route = () => scene().querySelector('g[data-ov-id="sender:relay"]');
    expect(scene().querySelector('[data-ov-part="frame-fill"]')).not.toBeNull();
    for (const [tint, ink] of [
      ['frame-fill', 'group'],
      ['boundary-fill', 'boundary'],
    ] as const) {
      expect(
        follows(scene().querySelector(`[data-ov-part="${tint}"]`), route()),
        `${tint} under the line`,
      ).toBe(true);
      expect(
        follows(route(), scene().querySelector(`[data-ov-part="${ink}"]`)),
        `${ink} over the line`,
      ).toBe(true);
    }

    // Below the overview only the boundary is tinted.
    rerender(<GraphCanvas {...props} viewport={{ x: 0, y: 0, k: 1 }} />);
    expect(scene().querySelector('[data-ov-part="frame-fill"]')).toBeNull();
    expect(follows(scene().querySelector('[data-ov-part="boundary-fill"]'), route())).toBe(true);
  });

  it('keeps the tag of a boundary on the top row clear of the lane headers', () => {
    const nodes = [dot('top', 'Top', 0), dot('next', 'Next', 1)];
    render(
      <GraphCanvas
        {...FLOW}
        nodes={nodes}
        edges={[line('top', 'next', 'feeds')]}
        lanes={[
          { tier: 0, label: 'Entry' },
          { tier: 1, label: 'Work' },
        ]}
        boundaries={[boundary('pair', 'Pair', ['top', 'next'])]}
      />,
    );
    const tags = [...graph().querySelectorAll('[data-ov-part="boundary"] rect:nth-of-type(2)')].map(
      rectangle,
    );
    const headings = [...graph().querySelectorAll('[data-ov-part="lane"] rect:nth-of-type(2)')].map(
      rectangle,
    );
    expect(tags).toHaveLength(2);
    expect(headings).toHaveLength(2);
    for (const tag of tags) {
      for (const heading of headings) {
        expect(apart(tag, heading)).toBe(true);
      }
    }
  });
});
