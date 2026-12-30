import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { HoverCardHost } from '../HoverCard';
import { TooltipHost } from '../TooltipHost';
import { GraphCanvas } from './GraphCanvas';
import * as examples from './GraphCanvas.examples';
import * as layouts from './layout';
import * as routes from './route';
import type { CanvasEdge, CanvasNode, GraphCanvasReady, GraphChip } from './types';

const FLOW = {
  state: 'ready',
  layout: 'flow',
  label: 'Worker topology',
  centreId: 'primary',
  viewport: { x: 200, y: 180, k: 1 },
  kinds: { unit: { label: 'Worker', hue: 'blue', glyph: 'box' } },
  nouns: { node: { noun: 'worker', plural: 'workers' }, edge: { noun: 'link', plural: 'links' } },
} as const satisfies Omit<GraphCanvasReady, 'nodes' | 'edges' | 'onSelect'> & {
  readonly label: string;
};

const node = (id: string, label: string, fields: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  label,
  kind: 'unit',
  step: 1,
  state: 'present',
  ...fields,
});
const primary = node('primary', 'Primary worker');
const receiver = node('receiver', 'Receiving worker');
const pipe: CanvasEdge = {
  id: 'delivery-route',
  from: primary.id,
  to: receiver.id,
  label: 'feeds',
  state: 'present',
  role: 'flow',
};
const chips = [
  {
    id: 'bandwidth',
    text: 'Bandwidth accepted during backfill',
    tip: 'Measured over the last minute',
  },
  { id: 'region', text: 'Regional flags' },
  { id: 'cold', text: 'Cold path', tip: ' Cold path ' },
  { id: 'queue', text: 'Work queued', tip: 'Waiting for approval' },
  { id: 'ownership', text: 'Shared owner' },
] as const satisfies readonly GraphChip[];

const canvas = () => screen.getByRole('group', { name: FLOW.label });
const advance = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

const pointer = { pointerType: 'mouse' };
const hover = (target: Element) => {
  fireEvent.pointerOver(target, pointer);
  advance(500);
};

const leave = (target: Element) => {
  fireEvent.pointerOut(target, { ...pointer, relatedTarget: document.body });
  advance(120);
};

// jsdom needs the browser's popover visibility and keyboard focus behavior.
const popoverMethods = ['showPopover', 'hidePopover'] as const;
const popoverDescriptors = popoverMethods.map((method) =>
  Object.getOwnPropertyDescriptor(HTMLElement.prototype, method),
);
const matches = Element.prototype.matches;

beforeEach(() => {
  vi.useFakeTimers();
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(500);
  vi.spyOn(Element.prototype, 'matches').mockImplementation(function (this: Element, selector) {
    if (selector === ':focus-visible') {
      return this === document.activeElement;
    }

    return selector === ':hover' ? false : matches.call(this, selector);
  });
  Object.defineProperties(HTMLElement.prototype, {
    showPopover: {
      configurable: true,
      value(this: HTMLElement) {
        this.style.display = 'block';
      },
    },
    hidePopover: {
      configurable: true,
      value(this: HTMLElement) {
        this.style.display = '';
      },
    },
  });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  popoverMethods.forEach((method, index) => {
    const descriptor = popoverDescriptors[index];
    if (descriptor === undefined) {
      Reflect.deleteProperty(HTMLElement.prototype, method);
    } else {
      Object.defineProperty(HTMLElement.prototype, method, descriptor);
    }
  });
});

describe('GraphCanvas details', () => {
  it('shows the chips the card has room for and an overflow count while speaking and tipping the full words', () => {
    const props = { ...FLOW, nodes: [{ ...primary, chips }], edges: [], onSelect: vi.fn() };
    const { rerender } = render(
      <>
        <TooltipHost />
        <GraphCanvas {...props} />
      </>,
    );
    const graph = canvas();
    const card = within(graph).getByRole('img', {
      name: /Primary worker.*Bandwidth accepted during backfill \(Measured over the last minute\).*Regional flags.*Cold path.*Work queued \(Waiting for approval\).*Shared owner/u,
    });
    // Two chips of fourteen characters do not share a line of a card: the first is whole, the others are counted (the name, the list and the hover card say them all).
    expect(
      [...card.querySelectorAll('[data-ov-part="chip"]')].map((chip) => chip.textContent),
    ).toEqual(['Bandwidth acc…']);
    expect(card.querySelector('[data-ov-part="chips-more"]')?.textContent).toBe('+4');
    expect(card.getAttribute('aria-label')?.match(/Cold path/gu)).toHaveLength(1);

    fireEvent.keyDown(graph, { key: 'Home' });
    const spoken = screen.getAllByRole('status')[0]?.textContent;
    expect(spoken).toContain('Work queued (Waiting for approval)');
    expect(spoken?.match(/Cold path/gu)).toHaveLength(1);

    hover(within(card).getByText('Bandwidth acc…'));
    expect(screen.getByRole('tooltip').textContent).toBe(
      'Bandwidth accepted during backfill (Measured over the last minute)',
    );

    rerender(<GraphCanvas {...props} view="list" />);
    const table = within(screen.getByRole('table'));
    const full =
      'Bandwidth accepted during backfill (Measured over the last minute) · Regional flags · Cold path · Work queued (Waiting for approval) · Shared owner';
    const original = table.getByRole('button', { name: primary.label, description: full });
    expect(original.closest('th')?.textContent).toContain(full);

    rerender(<GraphCanvas {...props} layout="rings" view="list" />);
    expect(screen.getByRole('table').textContent).not.toContain(
      'Bandwidth accepted during backfill',
    );
  });

  it.each([
    ['trace', 'Trace'],
    ['debug', 'Debug'],
    ['info', 'Info'],
    ['warning', 'Warning'],
    ['error', 'Error'],
    ['fatal', 'Fatal'],
  ] as const)(
    'draws %s findings as a badge of that step of the severity scale, and says them, without changing status',
    (severity, word) => {
      const facts = {
        ...primary,
        status: { role: 'healthy', label: 'Available' } as const,
        findings: { count: 2, severity },
      };
      render(<GraphCanvas {...FLOW} nodes={[facts]} edges={[]} onSelect={vi.fn()} />);
      const card = within(canvas()).getByRole('img', {
        name: (name) =>
          name.includes('Available (Healthy)') &&
          name.includes(`2 findings (highest severity: ${word.toLowerCase()})`),
      });
      const badge = card.querySelector('[data-ov-part="findings"] [data-ov-part="badge"]');
      expect(badge?.getAttribute('data-ov-severity')).toBe(severity);
      expect(badge?.getAttribute('aria-label')).toBe(`${word} findings: 2`);
      expect(badge?.textContent).toBe('2');
      expect(card.getAttribute('data-ov-status')).toBe('healthy');
    },
  );

  it('opens the caller’s preview for an original card and its exact line, by pointer and keyboard', () => {
    const renderNodeHover = vi.fn((id: string) =>
      id === receiver.id
        ? { label: 'Receiving worker details', content: <p>Receiver is accepting work</p> }
        : undefined,
    );
    const renderEdgeHover = vi.fn((id: string) =>
      id === pipe.id
        ? { label: 'Delivery route details', content: <p>Delivery passes work downstream</p> }
        : undefined,
    );
    render(
      <HoverCardHost>
        <GraphCanvas
          {...FLOW}
          nodes={[primary, receiver]}
          edges={[pipe]}
          onSelect={vi.fn()}
          onSelectEdge={vi.fn()}
          renderNodeHover={renderNodeHover}
          renderEdgeHover={renderEdgeHover}
        />
      </HoverCardHost>,
    );
    expect(renderNodeHover).not.toHaveBeenCalled();
    expect(renderEdgeHover).not.toHaveBeenCalled();
    const graph = canvas();
    const card = within(graph).getByRole('img', { name: /^Receiving worker\b/u });
    hover(card);
    const nodePreview = screen.getByRole('dialog', { name: 'Receiving worker details' });
    expect(nodePreview.textContent).toBe('Receiver is accepting work');
    expect(new Set(renderNodeHover.mock.calls.map(([id]) => id))).toEqual(new Set([receiver.id]));
    leave(card);

    const line = graph.querySelector('path[data-ov-graph-edge]')!;
    hover(line);
    const edgePreview = screen.getByRole('dialog', { name: 'Delivery route details' });
    expect(edgePreview.textContent).toBe('Delivery passes work downstream');
    expect(new Set(renderEdgeHover.mock.calls.map(([id]) => id))).toEqual(new Set([pipe.id]));
    leave(line);
    expect(screen.queryByRole('dialog')).toBeNull();
    renderEdgeHover.mockClear();

    act(() => {
      graph.focus();
    });
    fireEvent.keyDown(graph, { key: 'c' });
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Delivery route details' }).textContent).toBe(
      'Delivery passes work downstream',
    );
    expect(new Set(renderEdgeHover.mock.calls.map(([id]) => id))).toEqual(new Set([pipe.id]));
    expect(document.activeElement).toBe(graph);
  });

  it('hovers, previews and picks the nearest of two lines, not the one whose stroke is on top', () => {
    const second: CanvasEdge = {
      ...pipe,
      id: 'return-route',
      from: receiver.id,
      to: primary.id,
      label: 'answers',
    };
    const onSelectEdge = vi.fn();
    const renderEdgeHover = vi.fn((id: string) => ({ label: `Details of ${id}`, content: id }));
    render(
      <HoverCardHost>
        <GraphCanvas
          {...FLOW}
          nodes={[primary, receiver]}
          edges={[pipe, second]}
          onSelect={vi.fn()}
          onSelectEdge={onSelectEdge}
          renderEdgeHover={renderEdgeHover}
        />
      </HoverCardHost>,
    );
    const graph = canvas();
    const strokeOf = (id: string) =>
      [...graph.querySelectorAll('path[data-ov-graph-edge]')].find(
        (path) => path.getAttribute('data-ov-graph-edge') === id,
      )!;
    const [k = NaN, x = NaN, y = NaN] = /matrix\(([^,]+),[^,]+,[^,]+,[^,]+,([^,]+),([^,]+)\)/u
      .exec(graph.querySelector<HTMLElement>('[data-ov-camera]')!.style.transform)!
      .slice(1)
      .map(Number);
    const at = (id: string) => {
      const [fromX = NaN, fromY = NaN, toX = NaN, toY = NaN] = strokeOf(id)
        .getAttribute('d')!
        .match(/-?[\d.]+/gu)!
        .map(Number);
      return {
        clientX: x + ((fromX + toX) / 2) * k,
        clientY: y + ((fromY + toY) / 2) * k,
        pointerId: 1,
        button: 0,
        ...pointer,
      };
    };

    // The pointer stays on the stroke of the first line while it goes to the second.
    const top = strokeOf(pipe.id);
    fireEvent.pointerOver(top, at(pipe.id));
    fireEvent.pointerMove(top, at(pipe.id));
    expect(top.closest('[data-ov-id]')?.getAttribute('data-ov-hovered')).toBe('true');
    fireEvent.pointerMove(top, at(second.id));
    expect(top.closest('[data-ov-id]')?.getAttribute('data-ov-hovered')).toBeNull();
    expect(strokeOf(second.id).closest('[data-ov-id]')?.getAttribute('data-ov-hovered')).toBe(
      'true',
    );
    advance(500);
    expect(screen.getByRole('dialog', { name: 'Details of return-route' })).toBeTruthy();
    expect(renderEdgeHover.mock.calls).toEqual([[second.id]]);
    fireEvent.pointerDown(top, at(second.id));
    fireEvent.pointerUp(top, at(second.id));
    expect(onSelectEdge).toHaveBeenLastCalledWith(second.id);
  });

  it('keeps a docked original’s full details and selection in the single-stop keyboard list', () => {
    const leaf = node('spare', 'Spare worker', {
      chips: [{ id: 'notes', text: '<button>Run</button>', tip: 'Eligibility checked' }],
      findings: { count: 1, severity: 'error' },
    });
    const reference = {
      ...pipe,
      id: 'spare-link',
      to: leaf.id,
      label: 'uses',
      role: 'reference',
    } as const;
    const onSelect = vi.fn();
    const onSelectEdge = vi.fn();
    render(
      <GraphCanvas
        {...FLOW}
        view="list"
        selectedId={primary.id}
        nodes={[primary, leaf]}
        edges={[reference]}
        onSelect={onSelect}
        onSelectEdge={onSelectEdge}
      />,
    );
    const table = within(screen.getByRole('table'));
    const owner = table.getByRole('button', { name: primary.label });
    // The row's one description holds where it is docked, then the facts of the original.
    const original = table.getByRole('button', {
      name: leaf.label,
      description:
        /^Docked to Primary worker\s*<button>Run<\/button> \(Eligibility checked\) · 1 finding \(highest severity: error\)$/u,
    });
    const outbound = table.getByRole('button', { name: 'Uses Worker Spare worker, strong' });
    expect(original.closest('tr')?.textContent).toContain('Docked to Primary worker');
    expect(table.queryByRole('button', { name: 'Run' })).toBeNull();
    expect(table.getAllByRole('button').filter((button) => button.tabIndex === 0)).toEqual([owner]);

    act(() => {
      owner.focus();
    });
    fireEvent.keyDown(owner, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(outbound);
    fireEvent.keyDown(outbound, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(original);
    expect(table.getAllByRole('button').filter((button) => button.tabIndex === 0)).toEqual([
      original,
    ]);
    fireEvent.click(original);
    expect(onSelect).toHaveBeenLastCalledWith(leaf.id);
    fireEvent.click(outbound);
    expect(onSelectEdge).toHaveBeenLastCalledWith(reference.id);
  });

  it('leaves stale, unavailable and duplicate records out of detail in both views', () => {
    const hidden = (text: string) =>
      ({ chips: [{ id: 'private', text }], findings: { count: 8, severity: 'error' } }) as const;
    const older = node('older', 'Last observed worker', {
      state: 'last-seen',
      ...hidden('Stale fact'),
    });
    const missing = node('missing', 'Unshown worker', {
      state: 'unavailable',
      ...hidden('Unavailable fact'),
    });
    const duplicate = node(primary.id, 'Rejected worker', hidden('Duplicate fact'));
    const props = {
      ...FLOW,
      nodes: [primary, duplicate, older, missing],
      edges: [],
      onSelect: vi.fn(),
    };
    const { rerender } = render(<GraphCanvas {...props} />);
    const drawing = within(canvas());
    const privateWords = /Stale fact|Unavailable fact|Duplicate fact|8 findings/u;
    for (const original of [primary, missing, older]) {
      const card = drawing.getByRole('img', { name: (name) => name.startsWith(original.label) });
      expect(card.getAttribute('aria-label')).not.toMatch(privateWords);
      expect(card.querySelector('[data-ov-part="chip"], [data-ov-part="findings"]')).toBeNull();
    }

    expect(drawing.queryByRole('img', { name: /^Rejected worker/u })).toBeNull();

    rerender(<GraphCanvas {...props} view="list" />);
    const table = screen.getByRole('table');
    expect(table.textContent).not.toMatch(privateWords);
    expect(within(table).queryByRole('button', { name: duplicate.label })).toBeNull();
  });

  it('repaints a chip and a count-only update without laying out, routing or moving the picture', () => {
    const layout = vi.spyOn(layouts, 'layoutGraph');
    const route = vi.spyOn(routes, 'routeFlow');
    const before = {
      ...primary,
      chips: [{ id: 'reading', text: 'Bandwidth 30' }],
      findings: { count: 2, severity: 'warning' } as const,
    };
    const props = { ...FLOW, edges: [pipe], onSelect: vi.fn() };
    const { rerender } = render(<GraphCanvas {...props} nodes={[before, receiver]} />);
    const graph = canvas();
    const card = () => within(graph).getByRole('img', { name: /^Primary worker\b/u });
    const line = () => graph.querySelector(`svg g[data-ov-id="${pipe.id}"] > path[d]`);
    const box = card().getAttribute('style');
    const path = line()!.getAttribute('d');
    const camera = graph.querySelector<HTMLElement>('[data-ov-camera]')!;
    const pose = camera.style.transform;
    expect(layout).toHaveBeenCalled();
    expect(route).toHaveBeenCalled();
    layout.mockClear();
    route.mockClear();
    act(() => {
      graph.focus();
    });

    const read = { ...before, chips: [{ id: 'reading', text: 'Bandwidth 50' }] };
    rerender(<GraphCanvas {...props} nodes={[read, receiver]} />);
    advance(500);
    expect(card().querySelector('[data-ov-part="chip"]')?.textContent).toBe('Bandwidth 50');

    rerender(
      <GraphCanvas
        {...props}
        nodes={[{ ...read, findings: { count: 6, severity: 'warning' } }, receiver]}
      />,
    );
    advance(500);
    expect(card().getAttribute('aria-label')).toContain('6 findings (highest severity: warning)');
    expect(card().querySelector('[data-ov-part="findings"]')?.textContent).toBe('6');
    expect(card().getAttribute('style')).toBe(box);
    expect(line()!.getAttribute('d')).toBe(path);
    expect(camera.style.transform).toBe(pose);
    expect(document.activeElement).toBe(graph);
    expect(layout).not.toHaveBeenCalled();
    expect(route).not.toHaveBeenCalled();
  });
});

describe('the card facts example', () => {
  it('shows two of five chips and counts the rest, a badge for every step of the severity scale and a double line, says in its hover card what its inspector says, and moves no card when it reads again', () => {
    // The whole release has to fit at full detail, where cards draw their chips and badges.
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1600);
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(1000);
    render(
      <>
        <TooltipHost />
        <examples.CardFacts />
      </>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Draw the card facts' }));
    const graph = screen.getByRole('group', { name: 'Checkout release with what was read of it' });
    const card = (id: string) =>
      graph.querySelector<HTMLElement>(`[data-ov-id="${id}"][data-ov-form]`)!;
    const checkout = card('checkout');
    expect(
      [...checkout.querySelectorAll('[data-ov-part="chip"]')].map((chip) =>
        chip.getAttribute('data-ov-chip'),
      ),
    ).toEqual(['restarts', 'ready']);
    expect(checkout.querySelector('[data-ov-part="chips-more"]')?.textContent).toBe('+3');
    const steps = [
      ...graph.querySelectorAll('[data-ov-part="findings"] [data-ov-part="badge"]'),
    ].map((badge) => badge.getAttribute('data-ov-severity'));
    expect([...new Set(steps)].sort()).toEqual([
      'debug',
      'error',
      'fatal',
      'info',
      'trace',
      'warning',
    ]);
    expect(
      graph.querySelector('svg g[data-ov-id="same"]')?.getAttribute('data-ov-equivalent'),
    ).toBe('true');

    // One function writes the rows of both: what the card says of the node is what the inspector says of it once it is selected.
    const rowsOf = (element: Element | null) =>
      element?.querySelector('[data-ov-part="key-value"]')?.textContent;
    hover(checkout);
    const said = rowsOf(screen.getByRole('dialog', { name: 'checkout-api details' }));
    expect(said).toContain('3 restarts (Restarted 3 times since the last release)');
    expect(said).toContain('3 open, highest warning');
    leave(checkout);
    fireEvent.click(screen.getByRole('radio', { name: 'List' }));
    fireEvent.click(
      within(screen.getByRole('table')).getByRole('button', { name: 'checkout-api' }),
    );
    expect(rowsOf(screen.getByRole('group', { name: 'Graph inspector' }))).toBe(said);

    fireEvent.click(screen.getByRole('radio', { name: 'Graph' }));
    const placed = card('checkout').getAttribute('style');
    fireEvent.click(screen.getByRole('button', { name: 'Read again' }));
    advance(500);
    expect(card('checkout').querySelector('[data-ov-chip="restarts"]')?.textContent).toBe(
      '4 restarts',
    );
    expect(
      card('checkout')
        .querySelector('[data-ov-part="findings"] [data-ov-part="badge"]')
        ?.getAttribute('data-ov-severity'),
    ).toBe('error');
    expect(card('checkout').getAttribute('style')).toBe(placed);
  });
});
