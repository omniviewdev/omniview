import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import * as layouts from './layout';
import * as routing from './route';
import type { CanvasEdge, CanvasNode, GraphCanvasProps } from './types';

beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(500);
});

afterEach(() => {
  vi.restoreAllMocks();
});

type ReadyCanvas = Extract<GraphCanvasProps, { readonly state: 'ready' }>;
const LABEL = 'Live graph';
const node = (id: string, over: Partial<CanvasNode> = {}): CanvasNode => ({ id, label: id, kind: 'application', step: 1, state: 'present', form: 'card', ...over });
const link = (from: string, to: string): CanvasEdge => ({ id: `${from}>${to}`, from, to, role: 'flow', state: 'present' });
const chain = (...ids: readonly string[]) => ({ nodes: ids.map((id) => node(id)), edges: ids.slice(1).map((id, i) => link(ids.at(i)!, id)) });
const props = (input: Pick<ReadyCanvas, 'nodes' | 'edges'>, over: Partial<ReadyCanvas> = {}): ReadyCanvas => ({
  state: 'ready', label: LABEL, layout: 'flow', kinds: SAMPLE_KINDS, nouns: SAMPLE_NOUNS, onSelect: vi.fn(), ...input, ...over,
});

const canvas = () => screen.getByRole('group', { name: LABEL });
const camera = (root: HTMLElement) => root.querySelector<HTMLElement>('[data-ov-camera]')!;
const pose = (root: HTMLElement) => camera(root).style.transform;
const card = (root: HTMLElement, id: string) => camera(root).querySelector<HTMLElement>(`[data-ov-form][data-ov-id="${id}"]`)!;

// jsdom has no layout. The HTML card exposes the painted box in graph units.
function boxOf(element: HTMLElement) {
  const px = (name: string) => Number.parseFloat(element.style.getPropertyValue(name));
  return { x: px('--_x'), y: px('--_y'), width: px('--_width'), height: px('--_height') };
}

const boxes = (root: HTMLElement) => Object.fromEntries(Array.from(
  camera(root).querySelectorAll<HTMLElement>('[data-ov-form][data-ov-id]'),
  (element) => [element.dataset.ovId!, boxOf(element)] as const,
));
const tidy = () => screen.getByRole('button', { name: 'Tidy' });

function countGeometry() {
  const place = vi.spyOn(layouts, 'layoutGraph');
  const route = vi.spyOn(routing, 'routeFlow');
  return {
    start() {
      expect(place).toHaveBeenCalled();
      expect(route).toHaveBeenCalled();
      place.mockClear();
      route.mockClear();
    },
    expectIdle() {
      expect(place).not.toHaveBeenCalled();
      expect(route).not.toHaveBeenCalled();
    },
  };
}

describe('GraphCanvas: live flow', () => {
  it('keeps the camera, surviving boxes and keyboard focus through a delta, then recovers to the deleted node’s parent', () => {
    const onSelect = vi.fn();
    const onViewportChange = vi.fn();
    const input = props(chain('source', 'review', 'finish'), { centreId: 'source', onSelect, onViewportChange });
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const graph = canvas();
    const fitted = pose(container);
    act(() => {
      graph.focus(); 
    });
    fireEvent.keyDown(graph, { key: 'ArrowRight' });
    fireEvent.keyDown(graph, { key: 'ArrowRight' });
    expect(card(container, 'finish').dataset.ovFocused).toBe('true');
    fireEvent.keyDown(graph, { key: 'ArrowLeft', shiftKey: true });
    fireEvent.keyDown(graph, { key: '+', ctrlKey: true });
    const moved = pose(container);
    expect(moved).not.toBe(fitted);
    onViewportChange.mockClear();
    const before = boxes(container);

    const grown = chain('source', 'review', 'finish', 'archive');
    rerender(<GraphCanvas {...input} {...grown} />);
    const after = boxes(container);
    expect(after.archive).toBeDefined();
    expect(after).toMatchObject(before);
    expect(pose(container)).toBe(moved);
    expect(document.activeElement).toBe(graph);
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(onSelect).toHaveBeenCalledExactlyOnceWith('finish');
    onSelect.mockClear();

    rerender(<GraphCanvas {...input} nodes={grown.nodes.filter(({ id }) => id !== 'finish')} edges={grown.edges.filter(({ from, to }) => from !== 'finish' && to !== 'finish')} />);
    expect(boxes(container)).toEqual({ source: after.source, review: after.review, archive: after.archive });
    expect(pose(container)).toBe(moved);
    expect(onViewportChange).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(graph);
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(onSelect).toHaveBeenCalledExactlyOnceWith('review');
  });

  it('follows a focused member into its folded frame and back to the same original', () => {
    const group = { id: 'batch', label: 'Batch', arrange: 'aligned' } as const;
    const onCollapse = vi.fn();
    const onSelect = vi.fn();
    const input = props({
      nodes: [node('source'), node('review', { groupId: group.id }), node('finish', { groupId: group.id })],
      edges: [link('source', 'review'), link('review', 'finish')],
    }, { centreId: 'source', groups: [group], onCollapse, onSelect });
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const graph = canvas();
    act(() => {
      graph.focus(); 
    });
    fireEvent.keyDown(graph, { key: 'ArrowRight' });
    fireEvent.keyDown(graph, { key: 'ArrowRight' });
    expect(card(container, 'finish').dataset.ovFocused).toBe('true');
    const viewport = pose(container);
    const originOfFrame = () => {
      const frame = camera(container).querySelector('[data-ov-part="group"] rect')!;
      return { x: Number(frame.getAttribute('x')), y: Number(frame.getAttribute('y')) };
    };

    const origin = originOfFrame();
    const before = boxes(container);

    fireEvent.click(screen.getByRole('button', { name: 'Collapse Batch' }));
    expect(onCollapse).toHaveBeenCalledExactlyOnceWith(group.id, true);
    rerender(<GraphCanvas {...input} groups={[{ ...group, collapsed: true }]} />);
    const summary = camera(container).querySelector<HTMLElement>('[data-ov-form="summary"]')!;
    expect(summary.dataset.ovFocused).toBe('true');
    expect(boxes(container)).not.toHaveProperty('finish');
    expect(boxOf(card(container, 'source'))).toEqual(before.source);
    expect(pose(container)).toBe(viewport);

    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(onCollapse).toHaveBeenLastCalledWith(group.id, false);
    expect(onSelect).not.toHaveBeenCalled();
    rerender(<GraphCanvas {...input} />);
    expect(originOfFrame()).toEqual(origin);
    expect(boxes(container)).toEqual(before);
    expect(pose(container)).toBe(viewport);
    expect(document.activeElement).toBe(graph);
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(onSelect).toHaveBeenCalledExactlyOnceWith('finish');
  });

  it('offers Tidy above the score threshold and compacts holes without taking the camera or focus', () => {
    const onSelect = vi.fn();
    const siblings = ['alpha', 'beta', 'gamma'];
    const input = props({
      nodes: ['hub', ...siblings, 'audit-a', 'audit-b', 'audit-c', 'audit-d'].map((id) => node(id)),
      edges: siblings.map((id) => link('hub', id)),
    }, { centreId: 'hub', onSelect });
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const graph = canvas();
    act(() => {
      graph.focus(); 
    });
    fireEvent.keyDown(graph, { key: 'p' });
    expect(card(container, 'gamma').dataset.ovFocused).toBe('true');
    fireEvent.keyDown(graph, { key: 'ArrowLeft', shiftKey: true });
    const panned = pose(container);
    const initial = boxes(container);

    const edges = input.edges.filter(({ to }) => to !== 'beta');
    const reduced = input.nodes.filter(({ id }) => id !== 'beta');
    rerender(<GraphCanvas {...input} nodes={reduced} edges={edges} />);
    expect(tidy().dataset.ovOffered).toBeUndefined(); // 1 hole / 7 drawn
    rerender(<GraphCanvas {...input} nodes={reduced.filter(({ id }) => id !== 'audit-d')} edges={edges} />);
    expect(tidy().dataset.ovOffered).toBe('true'); // 2 holes / 6 drawn
    const withHoles = boxes(container);
    expect(withHoles.alpha).toEqual(initial.alpha);
    expect(withHoles.gamma).toEqual(initial.gamma);
    expect(pose(container)).toBe(panned);

    fireEvent.click(screen.getByRole('button', { name: 'Fit' }));
    const fitted = pose(container);
    expect(fitted).not.toBe(panned);
    expect(boxes(container)).toEqual(withHoles);
    expect(tidy().dataset.ovOffered).toBe('true');

    const beforeGap = boxOf(card(container, 'gamma')).y - boxOf(card(container, 'alpha')).y;
    fireEvent.click(tidy());
    const alpha = boxOf(card(container, 'alpha'));
    const gamma = boxOf(card(container, 'gamma'));
    expect(alpha.x).toBe(gamma.x);
    expect(alpha.x).toBeGreaterThan(boxOf(card(container, 'hub')).x);
    expect(gamma.y - alpha.y).toBeGreaterThan(0);
    expect(gamma.y - alpha.y).toBeLessThan(beforeGap);
    expect(tidy().dataset.ovOffered).toBeUndefined();
    expect(pose(container)).toBe(fitted);
    expect(document.activeElement).toBe(graph);
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(onSelect).toHaveBeenCalledExactlyOnceWith('gamma');
  });

  it('counts a blocked arrival, lists it beside every original, and places it on request', () => {
    // The aligned frames block growth on both sides of the middle frame after its spare slot is used.
    const groups = ['a', 'b', 'c'].map((id) => ({ id, label: `Frame ${id}`, arrange: 'aligned' as const }));
    const input = props({
      nodes: groups.flatMap(({ id }) => [node(`${id}-source`, { groupId: id }), node(`${id}-ready`, { groupId: id })]),
      edges: groups.map(({ id }) => link(`${id}-source`, `${id}-ready`)),
    }, { groups });
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const fitted = pose(container);
    const before = boxes(container);
    const arrivals = ['arrival-a', 'arrival-b'];
    const nodes = [...input.nodes, ...arrivals.map((id) => node(id, { groupId: 'b' }))];
    const edges = [...input.edges, ...arrivals.map((id) => link('b-source', id))];
    rerender(<GraphCanvas {...input} nodes={nodes} edges={edges} />);

    const waitingName = '+1 waiting for b-source. Tidy to make room';
    expect(screen.getByRole('button', { name: waitingName }).textContent).toContain('+1 waiting');
    expect(screen.getAllByRole('status').some((status) => status.textContent?.includes('1 waiting'))).toBe(true);
    expect(boxes(container)).toMatchObject(before);
    expect(boxes(container)).not.toHaveProperty('arrival-b');
    expect(pose(container)).toBe(fitted);

    fireEvent.click(screen.getByRole('radio', { name: 'List' }));
    const rows = [...container.querySelectorAll<HTMLElement>('tbody tr[data-ov-id]')];
    expect(rows.map((row) => row.dataset.ovId!).sort()).toEqual(nodes.map(({ id }) => id).sort());
    const waitingRow = rows.find((row) => row.dataset.ovId === 'arrival-b')!;
    expect(within(waitingRow).getByText('Waiting for space')).toBeDefined();
    fireEvent.click(screen.getByRole('radio', { name: 'Graph' }));
    fireEvent.click(screen.getByRole('button', { name: waitingName }));
    expect(screen.queryByRole('button', { name: /waiting for b-source/ })).toBeNull();
    expect(Object.keys(boxes(container)).sort()).toEqual(nodes.map(({ id }) => id).sort());
    expect(pose(container)).toBe(fitted);
  });

  it('marks a selection outside the first fit instead of moving the camera, and reveals it on request', () => {
    const input = props(chain('source', 'review', 'finish'), { centreId: 'source' });
    const { container, rerender } = render(<GraphCanvas {...input} selectedId="finish" />);
    const fitted = pose(container);
    expect(screen.queryByRole('button', { name: /Show selection:/ })).toBeNull();

    rerender(<GraphCanvas {...input} {...chain('source', 'review', 'finish', 'archive', 'deliver')} selectedId="deliver" />);
    expect(pose(container)).toBe(fitted);
    fireEvent.click(screen.getByRole('button', { name: 'Show selection: deliver' }));
    expect(pose(container)).not.toBe(fitted);
    expect(card(container, 'deliver').dataset.ovSelected).toBe('true');
    expect(screen.queryByRole('button', { name: /Show selection:/ })).toBeNull();
  });

  it('repaints activity, marks, status, selection and dimming without layout or routing', () => {
    const geometry = countGeometry();
    const source = node('source');
    const target = node('target');
    const member = node('member', { groupId: 'closed' });
    const line = link(source.id, target.id);
    const memberLine = link(source.id, member.id);
    const input = props({ nodes: [source, target, member], edges: [line, memberLine] }, {
      centreId: source.id, groups: [{ id: 'closed', label: 'Closed', collapsed: true }], onSelectEdge: vi.fn(),
    });
    const show = (updated: CanvasNode, edge: CanvasEdge, over: Partial<ReadyCanvas> = {}) => (
      <GraphCanvas {...input} {...over} nodes={[source, updated, member]} edges={[edge, memberLine]} />
    );
    const { container, rerender } = render(show(target, line));
    const targetCard = () => card(container, target.id);
    const edgeShape = () => camera(container).querySelector<SVGGElement>(`g[data-ov-id="${line.id}"]`)!;
    const before = boxes(container);
    const fitted = pose(container);
    const path = edgeShape().querySelector('path')!.getAttribute('d');
    geometry.start();

    const working: CanvasNode = { ...target, activity: 'progress' };
    rerender(show(working, line));
    expect(targetCard().dataset.ovActivity).toBe('progress');

    const marked: CanvasNode = { ...working, mark: 'changed' };
    const markedLine: CanvasEdge = { ...line, mark: 'added' };
    rerender(show(marked, markedLine));
    expect(targetCard().dataset.ovMark).toBe('changed');
    expect(edgeShape().dataset.ovMark).toBe('added');

    const recorded: CanvasNode = { ...marked, state: 'last-seen', stateLabel: 'Refresh pending' };
    const recordedLine: CanvasEdge = { ...markedLine, state: 'last-seen' };
    rerender(show(recorded, recordedLine, { status: 'Read finished' }));
    expect(targetCard().getAttribute('aria-label')).toContain('Refresh pending');
    expect(edgeShape().dataset.ovState).toBe('last-seen');
    expect(screen.getByText('Read finished')).toBeDefined();

    rerender(show(recorded, recordedLine, { selectedId: target.id }));
    expect(targetCard().dataset.ovSelected).toBe('true');
    rerender(show(recorded, recordedLine, { selectedEdgeId: line.id }));
    expect(edgeShape().dataset.ovPicked).toBe('true');

    rerender(show({ ...recorded, dimmed: true }, { ...recordedLine, dimmed: true }, { selectedEdgeId: line.id }));
    expect(targetCard().dataset.ovDimmed).toBe('true');
    expect(edgeShape().dataset.ovDimmed).toBe('true');
    expect(edgeShape().querySelector('path')!.getAttribute('d')).toBe(path);
    expect(boxes(container)).toEqual(before);
    expect(pose(container)).toBe(fitted);
    geometry.expectIdle();
  });

  it('shows 50 status changes without moving a box or routing a line', () => {
    const geometry = countGeometry();
    const nodes = Array.from({ length: 50 }, (_, index) => node(`task-${index}`));
    const edges = nodes.flatMap(({ id }, index) => index % 5 === 0 ? [] : [link(nodes.at(index - 1)!.id, id)]);
    const input = props({ nodes, edges });
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const before = boxes(container);
    expect(Object.keys(before)).toHaveLength(50);
    geometry.start();

    rerender(<GraphCanvas {...input} nodes={nodes.map((current): CanvasNode => ({ ...current, activity: 'healthy', stateLabel: 'Verified' }))} />);
    expect(camera(container).querySelectorAll('[data-ov-form="card"][data-ov-activity="healthy"]')).toHaveLength(50);
    expect(boxes(container)).toEqual(before);
    geometry.expectIdle();
  });

  it('waits for controlled direction and layout, and keeps an owned viewport across new drawings', () => {
    const onDirectionChange = vi.fn();
    const onLayoutChange = vi.fn();
    const onViewportChange = vi.fn();
    const input = props(chain('source', 'review', 'finish'), {
      centreId: 'source', fit: 'before', direction: 'right', viewport: { x: 70, y: 80, k: 0.75 }, onDirectionChange, onLayoutChange, onViewportChange,
    });
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const controlled = pose(container);
    expect(controlled).toBe('matrix(0.75, 0, 0, 0.75, 70, 80)');
    const right = boxes(container);
    expect(boxOf(card(container, 'review')).x).toBeGreaterThan(boxOf(card(container, 'source')).x);
    fireEvent.click(screen.getByRole('radio', { name: 'Down' }));
    expect(onDirectionChange).toHaveBeenCalledExactlyOnceWith('down');
    expect(boxes(container)).toEqual(right);

    const down = { ...input, direction: 'down' as const };
    rerender(<GraphCanvas {...down} />);
    const vertical = boxes(container);
    expect(boxOf(card(container, 'review')).y).toBeGreaterThan(boxOf(card(container, 'source')).y);
    expect(pose(container)).toBe(controlled);

    const changed = { ...down, edges: down.edges.slice(1) };
    rerender(<GraphCanvas {...changed} />);
    expect(boxes(container)).toEqual(vertical);
    rerender(<GraphCanvas {...changed} fit="after" />);
    expect(boxOf(card(container, 'review')).y).toBe(boxOf(card(container, 'source')).y);
    expect(pose(container)).toBe(controlled);
    expect(onViewportChange).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Fit' }));
    expect(onViewportChange).toHaveBeenCalledTimes(1);
    expect(pose(container)).toBe(controlled);

    fireEvent.click(screen.getByRole('radio', { name: 'Rings' }));
    expect(onLayoutChange).toHaveBeenCalledExactlyOnceWith('rings');
    expect(canvas().dataset.ovLayout).toBe('flow');
    rerender(<GraphCanvas {...changed} fit="after" layout="rings" />);
    expect(camera(container).querySelector('svg [data-ov-step]')).not.toBeNull();
    expect(pose(container)).toBe(controlled);
  });

  it.each([
    ['direction', { direction: 'down' }],
    ['centre', { centreId: 'review' }],
    ['fit key', { fit: 'after' }],
    ['layout', { layout: 'rings' }],
  ] as const)('fits a new drawing after a change of %s, even after a pan', (_change, options) => {
    const input = props(chain('source', 'review', 'finish'), { centreId: 'source' });
    const { container, rerender } = render(<GraphCanvas {...input} />);
    const fitted = pose(container);
    fireEvent.keyDown(canvas(), { key: 'ArrowLeft', shiftKey: true });
    expect(pose(container)).not.toBe(fitted);
    const panned = pose(container);

    const next = <GraphCanvas {...input} {...options} />;
    rerender(next);
    const fresh = render(next);
    expect(pose(container)).not.toBe(panned);
    expect(pose(container)).toBe(pose(fresh.container));
  });
});
