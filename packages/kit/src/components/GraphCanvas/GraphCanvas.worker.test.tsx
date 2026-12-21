import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import type { LayoutAnswer } from './layoutClient';
import { runJob, type LayoutJob } from './layoutJob';
import type { CanvasEdge, CanvasNode, GraphCanvasProps } from './types';

// A layout engine that answers when the test says, in any order, including an answer that arrives after its request was cancelled.
const requests = vi.hoisted(() => [] as Array<{ readonly job: LayoutJob; readonly answer: LayoutAnswer; cancelled: boolean }>);
vi.mock('./layoutClient', () => ({
  layoutEngine: () => ({
    open: () => ({
      request(job: LayoutJob, answer: LayoutAnswer) {
        const entry = { job, answer, cancelled: false };
        requests.push(entry);
        return () => {
          entry.cancelled = true;
        };
      },
    }),
  }),
}));

beforeEach(() => {
  requests.length = 0;
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(500);
});

afterEach(() => {
  vi.restoreAllMocks();
});

type ReadyCanvas = Extract<GraphCanvasProps, { readonly state: 'ready' }>;
const LABEL = 'Worker graph';
const node = (id: string, over: Partial<CanvasNode> = {}): CanvasNode => ({ id, label: id, kind: 'application', step: 1, state: 'present', form: 'card', ...over });
const link = (from: string, to: string): CanvasEdge => ({ id: `${from}>${to}`, from, to, role: 'flow', state: 'present' });
const props = (ids: readonly string[], over: Partial<ReadyCanvas> = {}): ReadyCanvas => ({
  state: 'ready', label: LABEL, layout: 'flow', kinds: SAMPLE_KINDS, nouns: SAMPLE_NOUNS, onSelect: vi.fn(),
  nodes: ids.map((id) => node(id)), edges: ids.slice(1).map((id) => link(ids[0]!, id)), centreId: ids[0], ...over,
});

const camera = (root: HTMLElement) => root.querySelector<HTMLElement>('[data-ov-camera]');
const drawn = (root: HTMLElement) => Array.from(camera(root)?.querySelectorAll<HTMLElement>('[data-ov-form][data-ov-id]') ?? [], (element) => element.dataset.ovId).sort();
const boxOf = (root: HTMLElement, id: string) => camera(root)!.querySelector<HTMLElement>(`[data-ov-form][data-ov-id="${id}"]`)!.style.cssText;

/** Answers a request as the worker would: with the same pure function. */
function answer(index: number) {
  const entry = requests.at(index)!;
  act(() => {
    entry.answer.done(runJob(entry.job));
  });
}

const latest = () => requests.length - 1;

describe('GraphCanvas: a flow laid out in a worker', () => {
  it('draws nothing until the first answer, then keeps the drawing on screen until the next one arrives', () => {
    const input = props(['hub', 'a', 'b']);
    const { container, rerender } = render(<GraphCanvas {...input} />);
    expect(drawn(container)).toEqual([]);
    expect(requests.every(({ job }) => job.op === 'layout' && job.seed === undefined)).toBe(true);
    answer(latest());
    expect(drawn(container)).toEqual(['a', 'b', 'hub']);
    const a = boxOf(container, 'a');

    const grown = props(['hub', 'a', 'b', 'c']);
    rerender(<GraphCanvas {...grown} />);
    expect(drawn(container)).toEqual(['a', 'b', 'hub']);
    const update = requests.at(latest())!.job;
    expect(update.op === 'layout' && update.seed).toBeTruthy();
    answer(latest());
    expect(drawn(container)).toEqual(['a', 'b', 'c', 'hub']);
    expect(boxOf(container, 'a')).toBe(a);
  });

  it('never draws an answer for inputs it no longer has, even one that arrives late', () => {
    const { container, rerender } = render(<GraphCanvas {...props(['hub', 'a'])} />);
    answer(latest());
    rerender(<GraphCanvas {...props(['hub', 'a', 'b'])} />);
    const stale = latest();
    rerender(<GraphCanvas {...props(['hub', 'a', 'c'])} />);
    expect(requests.at(stale)!.cancelled).toBe(true);
    answer(stale);
    expect(drawn(container)).toEqual(['a', 'hub']);
    answer(latest());
    expect(drawn(container)).toEqual(['a', 'c', 'hub']);
  });

  it('repaints a status without a request', () => {
    const input = props(['hub', 'a']);
    const { container, rerender } = render(<GraphCanvas {...input} />);
    answer(latest());
    const asked = requests.length;
    rerender(<GraphCanvas {...input} nodes={input.nodes.map((item) => item.id === 'a' ? { ...item, status: { role: 'error', label: 'Failing' } } : item)} />);
    expect(requests).toHaveLength(asked);
    expect(drawn(container)).toEqual(['a', 'hub']);
  });

  it('keeps keyboard focus on a card while the next drawing is on its way', () => {
    const { container, rerender } = render(<GraphCanvas {...props(['hub', 'a', 'b'])} />);
    answer(latest());
    const graph = screen.getByRole('group', { name: LABEL });
    act(() => {
      graph.focus();
    });
    fireEvent.keyDown(graph, { key: 'ArrowRight' });
    const focused = () => camera(container)!.querySelector<HTMLElement>('[data-ov-focused="true"]')?.dataset.ovId;
    const before = focused();
    expect(before).toBeDefined();
    rerender(<GraphCanvas {...props(['hub', 'a', 'b', 'c'])} />);
    expect(focused()).toBe(before);
    answer(latest());
    expect(focused()).toBe(before);
  });

  it('keeps a Tidy pressed while a layout is on its way, and tidies the drawing that arrives', () => {
    const input = props(['hub', 'a', 'b', 'c', 'd', 'e']);
    const without = (gone: readonly string[]) => ({ nodes: input.nodes.filter(({ id }) => !gone.includes(id)), edges: input.edges.filter(({ to }) => !gone.includes(to)) });
    const { container, rerender } = render(<GraphCanvas {...input} />);
    answer(latest());
    rerender(<GraphCanvas {...input} {...without(['b'])} />);
    answer(latest());
    rerender(<GraphCanvas {...input} {...without(['b', 'd'])} />);
    const update = latest();
    fireEvent.click(screen.getByRole('button', { name: 'Tidy' }));
    expect(requests.filter(({ job }) => job.op === 'tidy')).toHaveLength(0);
    answer(update);
    const holed = boxOf(container, 'e');
    const tidy = requests.at(latest())!;
    expect(tidy.job.op).toBe('tidy');
    expect(tidy.job.model.byId.has('d')).toBe(false);
    answer(latest());
    expect(boxOf(container, 'e')).not.toBe(holed);
  });

  it('tidies through a request and draws its answer', () => {
    const input = props(['hub', 'a', 'b', 'c', 'd']);
    const { container, rerender } = render(<GraphCanvas {...input} />);
    answer(latest());
    rerender(<GraphCanvas {...input} nodes={input.nodes.filter(({ id }) => id !== 'b')} edges={input.edges.filter(({ to }) => to !== 'b')} />);
    answer(latest());
    const holed = boxOf(container, 'c');
    fireEvent.click(screen.getByRole('button', { name: 'Tidy' }));
    expect(requests.at(latest())!.job.op).toBe('tidy');
    expect(boxOf(container, 'c')).toBe(holed);
    answer(latest());
    expect(boxOf(container, 'c')).not.toBe(holed);
    const settled = requests.length;
    rerender(<GraphCanvas {...input} nodes={input.nodes.filter(({ id }) => id !== 'b')} edges={input.edges.filter(({ to }) => to !== 'b')} />);
    expect(requests).toHaveLength(settled);
  });
});
