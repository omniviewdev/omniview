import { act, fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { GraphRow } from './describe';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { GraphList } from './GraphList';
import { graphRows } from './rows';
import { NODE_LIMIT } from './shape';
import type { CanvasNode } from './types';

const node = (id: string): CanvasNode => ({ id, label: id, kind: 'host', state: 'present', step: 1 });
const row = (id: string): GraphRow => ({ node: node(id), centre: false, kind: 'Host', state: 'Present', mark: undefined, hidden: 0, slots: [], connections: [] });
const target = { ...row('Target'), node: { ...node('Target'), live: true }, hidden: 3 };
const first = [...Array.from({ length: 49 }, (_, i) => row(`Item ${String(i)}`)), target];
const props = { label: 'Network', kinds: SAMPLE_KINDS, nouns: SAMPLE_NOUNS, pagedReason: 'Too large to draw.' };

function focus(name: string) {
  const button = screen.getByRole('button', { name });
  act(() => {
    button.focus();
  });
  return button;
}

describe('GraphList live pages', () => {
  it.each([
    ['Open Target', 'onActivate'],
    ['3 more connections', 'onExpand'],
  ] as const)('keeps %s on the same original across a page break', (name, action) => {
    const commands = { onSelect: vi.fn(), onActivate: vi.fn(), onExpand: vi.fn() };
    const rows = [...first, row('Last')];
    const { rerender } = render(<GraphList {...props} {...commands} rows={rows} />);
    focus(name);
    rerender(<GraphList {...props} {...commands} rows={[row('New'), ...rows]} />);

    expect(screen.getByText('Page 2 of 2')).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole('button', { name }));
    fireEvent.click(document.activeElement!);
    expect(commands[action]).toHaveBeenCalledExactlyOnceWith('Target');
    expect(commands.onSelect).not.toHaveBeenCalled();
  });

  it.each([
    ['Open Target', 'onActivate'],
    ['3 more connections', 'onExpand'],
  ] as const)('keeps %s on the same original when a list with no limit to explain gains a second page', (name, action) => {
    const { pagedReason: _, ...plain } = props;
    const commands = { onSelect: vi.fn(), onActivate: vi.fn(), onExpand: vi.fn() };
    const { rerender } = render(<GraphList {...plain} {...commands} rows={first} />);
    expect(screen.queryByText(/^Page /)).toBeNull();
    focus(name);
    rerender(<GraphList {...plain} {...commands} rows={[row('New'), ...first]} />);

    expect(screen.getByText('Page 2 of 2')).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole('button', { name }));
    fireEvent.click(document.activeElement!);
    expect(commands[action]).toHaveBeenCalledExactlyOnceWith('Target');
    expect(commands.onSelect).not.toHaveBeenCalled();
  });

  it('does not reclaim focus for a list with no limit to explain after the user leaves the row', () => {
    const { pagedReason: _, ...plain } = props;
    const list = { ...plain, onSelect: vi.fn(), onActivate: vi.fn() };
    const { rerender } = render(<GraphList {...list} rows={first} />);
    const open = focus('Open Target');
    act(() => {
      open.blur();
    });
    rerender(<GraphList {...list} rows={[row('New'), ...first]} />);
    expect(screen.getByText(/^Page \d of 2$/)).toBeTruthy();
    expect(document.activeElement).toBe(document.body);
  });

  it('returns to the original name if Open disappears as the list gains a second page', () => {
    const commands = { onSelect: vi.fn(), onActivate: vi.fn(), onExpand: vi.fn() };
    const { rerender } = render(<GraphList {...props} {...commands} rows={first} />);
    focus('Open Target');
    rerender(<GraphList {...props} {...commands} rows={[row('New'), ...first.slice(0, -1), { ...target, node: node('Target') }]} />);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Target' }));
    fireEvent.click(document.activeElement!);
    expect(commands.onSelect).toHaveBeenCalledExactlyOnceWith('Target');
  });

  it('does not reclaim focus after the user leaves the row', () => {
    const list = { ...props, onSelect: vi.fn(), onActivate: vi.fn() };
    const { rerender } = render(<GraphList {...list} rows={first} />);
    const open = focus('Open Target');
    act(() => {
      open.blur();
    });
    rerender(<GraphList {...list} rows={[row('New'), ...first]} />);
    expect(document.activeElement).toBe(document.body);
  });

  it('tracks the incoming end of a loop onto its continuation page', () => {
    const edges = Array.from({ length: 100 }, (_, i) => ({ id: String(i).padStart(3, '0'), label: `route ${String(i)}`, from: 'Hub', to: 'Hub', state: 'present' as const }));
    const input = { layout: 'flow', kinds: SAMPLE_KINDS, nodes: [node('Hub')], edges } as const;
    const rows = graphRows(input);
    const last = rows.at(0)!.connections.at(-1)!;
    const list = { ...props, onSelect: vi.fn(), onSelectEdge: vi.fn() };
    const { rerender } = render(<GraphList {...list} rows={rows} />);
    focus(last.text);
    // The merged line now counts one more original, so the words of the same end have changed.
    const more = graphRows({ ...input, edges: [...edges, { ...edges.at(0)!, id: '100', label: 'new route' }] });
    rerender(<GraphList {...list} rows={more} />);
    expect(screen.getByText('Page 2 of 2')).toBeTruthy();
    expect(document.activeElement?.closest('li')?.getAttribute('data-ov-direction')).toBe('in');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: more.at(0)!.connections.find((c) => c.edge.id === last.edge.id && c.direction === 'in')!.text }));
    fireEvent.click(document.activeElement!);
    expect(list.onSelectEdge).toHaveBeenCalledExactlyOnceWith(last.edge.id);
  });
});

it('rejects an unsupported layout before falling back to the list', () => {
  const nodes = Array.from({ length: NODE_LIMIT + 1 }, (_, i) => node(String(i)));
  // @ts-expect-error A prebuilt caller can still supply an obsolete layout.
  expect(() => render(<GraphCanvas {...props} state="ready" layout="layers" nodes={nodes} edges={[]} onSelect={vi.fn()} />)).toThrow(TypeError);
});

it('pages a list under the drawing limit by row count, with no limit text', () => {
  const rows = Array.from({ length: 51 }, (_, i) => row(`Item ${String(i)}`));
  const { pagedReason: _, ...plain } = props;
  const { container } = render(<GraphList {...plain} onSelect={vi.fn()} rows={rows} />);
  expect(screen.getByText('Page 1 of 2')).toBeTruthy();
  expect(container.querySelectorAll('tbody tr')).toHaveLength(50);
  expect(container.querySelector('[data-ov-part="graph-limit"]')).toBeNull();
  expect(container.querySelector('[data-ov-paged]')).toBeNull();
});

it('draws a list that fits one page as a plain table', () => {
  const { pagedReason: _, ...plain } = props;
  render(<GraphList {...plain} onSelect={vi.fn()} rows={first} />);
  expect(screen.queryByText(/^Page /)).toBeNull();
  expect(screen.getAllByRole('row')).toHaveLength(51);
});
