import { act, render, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { GraphScene, GraphSceneNode } from './engine';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import { buildScene } from './scene';
import type { CanvasNode, GraphChip } from './types';
import { useChipCadence } from './useChipCadence';

const row = (text: string, other = 'stable'): readonly GraphChip[] => [
  { id: 'primary', text },
  { id: 'other', text: other },
];
const node = (id: string, text: string): CanvasNode => ({
  id,
  label: id,
  kind: 'host',
  step: 1,
  form: 'card',
  state: 'present',
  chips: row(text),
});
const first = node('first', 'A');
const second = node('second', 'B');
const edge = { id: 'one', from: first.id, to: second.id, role: 'flow', state: 'present' } as const;

function start(): GraphScene {
  const model = buildModel([first, second], [edge], first.id, false);
  const layout = layoutGraph(model, 'flow', 2, undefined, { direction: 'right', groups: [] });
  return buildScene(model, layout, SAMPLE_KINDS, new Map(), String);
}

function change(scene: GraphScene, id: string, chips: GraphSceneNode['chips']): GraphScene {
  return {
    ...scene,
    nodes: scene.nodes.map((card) => (card.id === id ? { ...card, chips } : card)),
  };
}

function clock() {
  const initial = start();
  const { result, rerender, unmount } = renderHook(
    ({ scene, active }) => useChipCadence(scene, active),
    { initialProps: { scene: initial, active: true } },
  );
  return {
    initial,
    unmount,
    show: (scene: GraphScene, active = true) => {
      rerender({ scene, active });
    },
    picture: () => result.current!,
    card: (id: string) => result.current!.nodes.find((each) => each.id === id)!,
  };
}

const frame = () => {
  act(() => {
    vi.advanceTimersToNextFrame();
  });
};

const advance = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe('flow chip cadence', () => {
  it('coalesces whole rows from independent sources, without delaying other paint or changing geometry', () => {
    const { initial, card, picture, show } = clock();
    const old = card('first');
    const untouched = card('second');
    show(change(initial, 'first', row('C')));
    show(change(initial, 'first', row('D', 'two')));
    expect(picture()).toBe(initial);
    expect(vi.getTimerCount()).toBe(1);
    const latest = change(initial, 'first', row('E', 'three'));
    show({
      ...latest,
      nodes: latest.nodes.map((item) =>
        item.id === 'first' ? { ...item, status: { label: 'Working' } } : item,
      ),
    });
    expect(card('first').status?.label).toBe('Working');
    expect(card('first').chips).toEqual(row('A'));
    frame();
    expect(card('first').chips).toEqual(row('E', 'three'));
    expect(card('first').box).toBe(old.box);
    expect(card('second')).toBe(untouched);
    expect(picture().edges).toBe(initial.edges);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('keeps one clock per card through reordering, without throttling a neighbour or stranding the trailing value', () => {
    const { initial, card, picture, show } = clock();
    const updated = change(initial, 'first', row('1'));
    show(updated);
    frame();
    const next = change(change(updated, 'first', row('2')), 'second', row('different'));
    show({ ...next, nodes: [...next.nodes].reverse() });
    frame();
    expect(card('first').chips).toEqual(row('1'));
    expect(card('second').chips).toEqual(row('different'));
    const latest = change(next, 'first', row('3', 'last'));
    show(latest);
    advance(230);
    expect(card('first').chips).toEqual(row('1'));
    advance(30);
    expect(picture()).toBe(latest);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('admits at most four paints in a second of continuous updates and then stops', () => {
    const { initial, card, show } = clock();
    const paints: number[] = [];
    let latest = card('first').chips;
    for (let i = 1; i <= 62; i += 1) {
      show(change(initial, 'first', row(String(i), String(i * 2))));
      frame();
      const current = card('first').chips;
      if (latest !== current) {
        paints.push(performance.now());
        latest = current;
      }
    }

    expect(paints).toHaveLength(4);
    for (let i = 1; i < paints.length; i += 1) {
      expect(paints.at(i)! - paints.at(i - 1)!).toBeGreaterThanOrEqual(250);
    }

    advance(300);
    expect(card('first').chips).toEqual(row('62', '124'));
    expect(vi.getTimerCount()).toBe(0);
  });

  it('withdraws missing values immediately and cancels obsolete work on removal, disable or unmount', () => {
    const { initial, card, picture, show, unmount } = clock();
    show(change(initial, 'first', row('painted')));
    frame();
    show(change(initial, 'first', [{ id: 'primary', text: 'queued' }]));
    expect(card('first').chips).toEqual([{ id: 'primary', text: 'painted' }]);
    show(change(initial, 'first', undefined));
    expect(card('first').chips).toBeUndefined();
    expect(vi.getTimerCount()).toBe(0);
    show(change(initial, 'first', row('new')));
    frame();
    expect(card('first').chips).toBeUndefined();
    const removed = {
      ...initial,
      nodes: initial.nodes.filter(({ id }) => id !== 'first'),
      edges: [],
    };
    show(removed);
    expect(picture()).toBe(removed);
    expect(vi.getTimerCount()).toBe(0);
    show(initial);
    show(change(initial, 'first', row('hidden')));
    show(initial, false);
    expect(vi.getTimerCount()).toBe(0);
    show(initial);
    expect(card('first').chips).toEqual(row('A'));
    show(change(initial, 'first', row('abandoned')));
    unmount();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('paints tip and icon changes, skips equivalent reads, and drops a retracted update before its frame', () => {
    const { initial, card, show } = clock();
    show(change(initial, 'first', row('A')));
    expect(vi.getTimerCount()).toBe(0);
    const changed = row('A').map((chip) => ({
      ...chip,
      tip: 'Latest reading',
      icon: 'box' as const,
    }));
    show(change(initial, 'first', changed));
    frame();
    expect(card('first').chips).toEqual(changed);
    show(change(initial, 'first', row('obsolete')));
    show(change(initial, 'first', changed));
    expect(vi.getTimerCount()).toBe(0);
    expect(card('first').chips).toEqual(changed);
  });

  it('paints a waiting row even where a coarse clock still reads before its time when the timer fires', () => {
    const { initial, card, show } = clock();
    const exact = performance.now.bind(performance);
    vi.spyOn(performance, 'now').mockImplementation(() => Math.floor(exact() / 100) * 100);
    show(change(initial, 'first', row('1')));
    frame();
    expect(card('first').chips).toEqual(row('1'));
    show(change(initial, 'first', row('2')));
    expect(card('first').chips).toEqual(row('1'));
    advance(300);
    expect(card('first').chips).toEqual(row('2'));
    expect(vi.getTimerCount()).toBe(0);
  });

  it('paints the real card only on a frame, then clears a stale observation without flashing the pending values', () => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(800);
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(500);
    const props = {
      state: 'ready',
      label: 'Graph',
      layout: 'flow',
      centreId: first.id,
      kinds: SAMPLE_KINDS,
      nouns: SAMPLE_NOUNS,
      edges: [],
      onSelect: vi.fn(),
    } as const;
    const { container, rerender } = render(
      <GraphCanvas {...props} nodes={[node('first', 'original')]} />,
    );
    const text = () =>
      container.querySelector('[data-ov-form="card"][data-ov-id="first"]')?.textContent;
    rerender(<GraphCanvas {...props} nodes={[node('first', 'updated')]} />);
    expect(text()).toContain('original');
    frame();
    expect(text()).toContain('updated');
    rerender(<GraphCanvas {...props} nodes={[node('first', 'queued')]} />);
    rerender(
      <GraphCanvas {...props} nodes={[{ ...node('first', 'missing'), state: 'last-seen' }]} />,
    );
    expect(text()).not.toMatch(/updated|queued|missing/);
    advance(500);
    expect(text()).not.toMatch(/updated|queued|missing/);
    expect(vi.getTimerCount()).toBe(0);
  });
});
