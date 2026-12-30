import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { readEnvelope, type Envelope } from '@omniviewdev/runtime/api';
import { typeVisualKey, type VisualReader, type VisualStyle } from '@omniviewdev/runtime/ui/v2';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createGraphDouble } from '../../testing/graphDouble';
import type { ResultGraph } from '../core/resultGraph';
import { targetOf } from '../core/resultSelection';
import type { HistoryPort, Selection } from '../core/types';
import {
  answerRows,
  edge,
  neighbourhood,
  PLUGIN,
  settle,
  wireEdge,
  wireNode,
  WIRE_INSTANT,
} from '../testing';
import { pictureOf, ringNodeAt } from '../testing/camera';
import GraphResult from './ResultGraph';

const hub = wireNode('widgets', 'hub');
const leaf = wireNode('gadgets', 'leaf', '', false);
const more = Array.from({ length: 20 }, (_, index) => wireNode('gadgets', `more-${String(index)}`));
const growthFrom = (root: typeof hub) =>
  neighbourhood(
    [root, ...more].map(({ resource }, index) => ({
      resource,
      unresolved: false,
      state: 'live',
      depth: Number(index !== 0),
    })),
    more.map((_, i) => edge(0, i + 1)),
  );
const growth = growthFrom(hub);
const leafGrowth = growthFrom(leaf);
const answer = (live: boolean) =>
  readEnvelope(
    answerRows([['thing', 'node']], [[{ node: 0 }]], {
      graph: { nodes: [hub, leaf], edges: [wireEdge(0, 1)] },
      meta: { live },
    }).envelope,
  )!;
const name = (kind: string) => kind;

function Drawing({
  envelope,
  read,
  visuals,
}: {
  readonly envelope: Envelope;
  readonly read: HistoryPort['neighbourhood'];
  readonly visuals?: VisualReader;
}) {
  const [expanded, setExpanded] = useState<ResultGraph>();
  const [selection, setSelection] = useState<Selection>();
  return (
    <GraphResult
      envelope={envelope}
      at=""
      read={read}
      kindName={name}
      selection={selection}
      onSelect={(kind, id) => {
        setSelection(id === undefined ? undefined : { kind, id });
      }}
      expanded={expanded}
      onExpand={setExpanded}
      visuals={visuals}
    />
  );
}

/** The expansion of a node by double-click is of Rings, which a person chooses. */
const chooseRings = () => fireEvent.click(screen.getByRole('radio', { name: 'Rings' }));

function activate(canvas: HTMLElement, id = hub.resource.addressKey) {
  const { point } = ringNodeAt(canvas, id);
  const mouse = { ...point, pointerType: 'mouse', pointerId: 1, button: 0 };
  for (let press = 0; press < 2; press += 1) {
    fireEvent.pointerDown(canvas, mouse);
    fireEvent.pointerUp(canvas, mouse);
  }

  fireEvent.doubleClick(canvas, { ...point, detail: 2 });
}

beforeEach(() => {
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(420);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe('the result in the kit canvas', () => {
  it('ranks dependencies down then right without centring the answer, losing keyboard focus or reading neighbours', () => {
    const host = createGraphDouble();
    const sink = wireNode('gadgets', 'sink');
    const envelope = readEnvelope(
      answerRows([], [], {
        graph: { nodes: [hub, sink], edges: [wireEdge(0, 1, { type: 'uses' })] },
      }).envelope,
    )!;
    const onSelect = vi.fn();
    render(
      <GraphResult
        envelope={envelope}
        at=""
        read={host.reads.neighbourhood}
        kindName={name}
        selection={{ kind: 'node', id: hub.resource.addressKey }}
        onSelect={onSelect}
        expanded={undefined}
        onExpand={vi.fn()}
      />,
    );
    const canvas = () => screen.getByRole('group', { name: /^Graph of resources,/ });
    expect(screen.getByRole('radio', { name: 'Structure', checked: true })).toBeInTheDocument();
    expect(canvas().querySelector('[data-ov-centre="true"]')).toBeNull();
    chooseRings();
    expect(canvas().querySelector('[data-ov-centre="true"]')).toHaveAttribute(
      'data-ov-id',
      hub.resource.addressKey,
    );
    fireEvent.click(screen.getByRole('radio', { name: 'Structure' }));
    fireEvent.change(screen.getByRole('combobox', { name: 'Lens' }), {
      target: { value: 'dependencies' },
    });
    expect(canvas().querySelector('[data-ov-centre="true"]')).toBeNull();
    expect(screen.getByRole('radio', { name: 'Down', checked: true })).toBeInTheDocument();

    fireEvent.keyDown(canvas(), { key: 'ArrowDown' });
    fireEvent.click(screen.getByRole('radio', { name: 'Right' }));
    fireEvent.keyDown(canvas(), { key: 'l' });
    expect(document.activeElement?.closest('tr')).toHaveAttribute(
      'data-ov-id',
      sink.resource.addressKey,
    );
    fireEvent.keyDown(screen.getByRole('table'), { key: 'l' });
    expect(canvas()).toHaveFocus();
    fireEvent.keyDown(canvas(), { key: 'ArrowLeft' });
    fireEvent.keyDown(canvas(), { key: 'Enter' });
    expect(onSelect).toHaveBeenCalledWith('node', hub.resource.addressKey);

    fireEvent.change(screen.getByRole('combobox', { name: 'Group by' }), {
      target: { value: 'connection' },
    });
    fireEvent.click(screen.getByRole('radio', { name: 'List' }));
    const list = within(screen.getByRole('table'));
    expect(list.getByRole('columnheader', { name: 'Group' })).toBeInTheDocument();
    expect(list.getAllByRole('cell', { name: hub.resource.route.connection })).toHaveLength(2);
    fireEvent.click(screen.getByRole('radio', { name: 'Graph' }));
    fireEvent.click(screen.getByRole('radio', { name: 'Rings' }));
    expect(canvas().querySelector('[data-ov-centre="true"]')).toHaveAttribute(
      'data-ov-id',
      hub.resource.addressKey,
    );
    expect(host.calls.neighbourhood).toHaveLength(0);
  });

  it('keeps every component in the list and selects the original parallel relationship, not its bundle', () => {
    const host = createGraphDouble();
    const alone = wireNode('widgets', 'isolated');
    const envelope = readEnvelope(
      answerRows([['line', 'any']], [[{ edge: 1 }], [{ edge: 0 }]], {
        graph: {
          nodes: [hub, leaf, alone],
          edges: [wireEdge(0, 1, { type: 'uses' }), wireEdge(0, 1, { type: 'uses' })],
        },
        meta: { partial: true },
      }).envelope,
    )!;
    const onSelect = vi.fn();
    const selection = targetOf(envelope, envelope.rows.at(0)!);
    render(
      <GraphResult
        envelope={envelope}
        at=""
        read={host.reads.neighbourhood}
        kindName={name}
        selection={selection}
        onSelect={onSelect}
        expanded={undefined}
        onExpand={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('radio', { name: 'Structure' }));
    fireEvent.change(screen.getByRole('combobox', { name: 'Lens' }), {
      target: { value: 'dependencies' },
    });
    fireEvent.click(screen.getByRole('radio', { name: 'List' }));
    const table = screen.getByRole('table');
    expect(
      [...table.querySelectorAll('tbody tr')].map((row) => row.getAttribute('data-ov-id')).sort(),
    ).toEqual([hub, leaf, alone].map((node) => node.resource.addressKey).sort());
    expect(table).toHaveTextContent('Only referenced');
    expect(table.querySelector('[data-ov-centre]')).toBeNull();
    expect(screen.getByRole('img', { name: 'Partly observed' })).toBeInTheDocument();
    const picked = within(table).getByRole('button', { name: /^Uses gadgets leaf/, pressed: true });
    expect(picked.closest('li')).toHaveAttribute('data-ov-edge', selection?.id);
    fireEvent.click(
      within(table).getByRole('button', { name: /^Uses gadgets leaf/, pressed: false }),
    );
    expect(onSelect).toHaveBeenCalledWith('edge', targetOf(envelope, envelope.rows.at(1)!)?.id);
    expect(host.calls.neighbourhood).toHaveLength(0);
  });

  it('merges twenty arrivals by the next frame without moving any node or the viewport, and Reset removes exactly those arrivals', async () => {
    vi.useFakeTimers({ toFake: ['requestAnimationFrame', 'cancelAnimationFrame'] });
    const host = createGraphDouble();
    const alone = wireNode('widgets', 'isolated');
    const envelope = readEnvelope(
      answerRows([], [], {
        graph: { nodes: [hub, leaf, alone], edges: [wireEdge(0, 1)] },
        meta: { live: false },
      }).envelope,
    )!;
    const { container } = render(<Drawing envelope={envelope} read={host.reads.neighbourhood} />);
    chooseRings();
    const canvas = container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
    const before = pictureOf(canvas);
    const selected = 'svg g[data-ov-hue][data-ov-selected="true"]';
    expect(before.places.size).toBe(3);
    expect(canvas.querySelector('svg')?.getAttribute('data-ov-time')).toBe('past');
    expect(canvas.querySelector('g[data-ov-dimmed="true"]')?.getAttribute('data-ov-id')).toBe(
      leaf.resource.addressKey,
    );
    activate(canvas, leaf.resource.addressKey);
    activate(canvas, leaf.resource.addressKey);
    expect(host.calls.neighbourhood).toHaveLength(1);
    expect(host.calls.neighbourhood[0]?.request).toMatchObject({
      at: WIRE_INSTANT,
      up: 1,
      down: 1,
      maxNodes: 250,
      target: { reference: leaf.resource.reference },
    });
    expect(canvas.querySelector(selected)).toHaveAttribute('data-ov-id', leaf.resource.addressKey);
    let painted: typeof before | undefined;
    requestAnimationFrame(() => {
      painted = pictureOf(canvas);
    });
    await act(async () => {
      // A new distance of two would move the isolated resource onto a third ring in a whole layout.
      host.calls.neighbourhood[0]?.resolve(leafGrowth);
      await settle();
    });
    vi.advanceTimersToNextFrame();
    expect(painted?.places.size).toBe(23);
    expect(canvas).toHaveTextContent('Ring 2');
    for (const [id, place] of before.places) {
      expect(painted?.places.get(id)).toEqual(place);
    }

    expect(painted?.view).toEqual(before.view);
    expect(canvas.querySelector(selected)).toHaveAttribute('data-ov-id', leaf.resource.addressKey);
    fireEvent.click(screen.getByRole('button', { name: 'Reset' }));
    expect(pictureOf(canvas)).toEqual(before);
    expect(host.calls.neighbourhood).toHaveLength(1);
  });

  it('cancels pending work on another walk, Reset or a new answer and never merges late walks', async () => {
    const host = createGraphDouble();
    const { container, rerender } = render(
      <Drawing envelope={answer(true)} read={host.reads.neighbourhood} />,
    );
    chooseRings();
    const canvas = container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
    expect(canvas.querySelector('svg')?.getAttribute('data-ov-time')).toBe('live');
    const original = pictureOf(canvas);
    activate(canvas, leaf.resource.addressKey);
    activate(canvas);
    const [superseded, pending] = host.calls.neighbourhood;
    expect(superseded?.cancelled()).toBe(true);
    expect(pending?.cancelled()).toBe(false);
    await act(async () => {
      superseded?.resolve(leafGrowth);
      await settle();
    });
    expect(pictureOf(canvas)).toEqual(original);
    fireEvent.click(screen.getByRole('button', { name: 'Reset' }));
    expect(pending?.cancelled()).toBe(true);
    activate(canvas);
    rerender(<Drawing envelope={answer(false)} read={host.reads.neighbourhood} />);
    const replaced = host.calls.neighbourhood[2];
    expect(replaced?.cancelled()).toBe(true);
    await act(async () => {
      pending?.resolve(growth);
      replaced?.resolve(growth);
      await settle();
    });
    expect(pictureOf(canvas).places.size).toBe(2);
    expect(screen.queryByRole('button', { name: 'Reset' })).toBeNull();
  });

  it('rejects a walk from another authority after a reconnect, and retries from the original resource', async () => {
    const host = createGraphDouble();
    const { container } = render(
      <Drawing envelope={answer(true)} read={host.reads.neighbourhood} />,
    );
    chooseRings();
    const canvas = container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
    const original = pictureOf(canvas);
    activate(canvas);
    const moved = {
      ...hub.resource,
      addressKey: 'another-authority',
      reference: { address: { ...hub.resource.reference.address, authority: 'another' } },
    };
    await act(async () => {
      host.calls.neighbourhood[0]?.resolve(growthFrom({ ...hub, resource: moved }));
      await settle();
    });
    expect(pictureOf(canvas)).toEqual(original);
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(host.calls.neighbourhood[1]?.request).toEqual(host.calls.neighbourhood[0]?.request);
    await act(async () => {
      host.calls.neighbourhood[1]?.resolve(growth);
      await settle();
    });
    expect(pictureOf(canvas).places.size).toBe(22);
  });

  it('draws a flow again from the hints of a pack that arrives after the answer or changes, as the explorer does', () => {
    const host = createGraphDouble();
    const styles = new Map<string, VisualStyle>();
    const listeners = new Map<string, () => void>();
    const visuals: VisualReader = {
      get: (key) => styles.get(key),
      subscribe: (key, listener) => {
        listeners.set(key, listener);
        return () => {
          listeners.delete(key);
        };
      },
    };
    const key = typeVisualKey(PLUGIN, 'widgets');
    const pack = (id: number, form: 'card' | 'dot'): VisualStyle => ({
      id,
      graph: { types: [{ target: { provider: PLUGIN, type: 'widgets' }, form }] },
    });
    const said = () => {
      act(() => {
        listeners.get(key)?.();
      });
    };

    const envelope = readEnvelope(
      answerRows([], [], {
        graph: { nodes: [hub, wireNode('widgets', 'spoke')], edges: [wireEdge(0, 1)] },
      }).envelope,
    )!;
    const { container } = render(
      <Drawing envelope={envelope} read={host.reads.neighbourhood} visuals={visuals} />,
    );
    fireEvent.click(screen.getByRole('radio', { name: 'Structure' }));
    const formOf = () =>
      [...container.querySelectorAll('[data-ov-form]')]
        .find((part) => part.getAttribute('data-ov-id') === hub.resource.addressKey)
        ?.getAttribute('data-ov-form');
    expect(formOf()).toBe('card');

    // The pack comes after the answer: the form its type asks for is drawn.
    styles.set(key, pack(1, 'dot'));
    said();
    expect(formOf()).toBe('dot');
    // Another pack for the same type asks for another.
    styles.set(key, pack(2, 'card'));
    said();
    expect(formOf()).toBe('card');
    expect(host.calls.neighbourhood).toHaveLength(0);
  });

  it('reports the resource and edge bounds separately and draws a single group', () => {
    const host = createGraphDouble();
    const nodes = Array.from({ length: 512 }, (_, i) => wireNode('widgets', String(i)));
    const edges = Array.from({ length: 620 }, (_, i) =>
      wireEdge(Math.floor(i / 40), (i % 40) + 20),
    );
    const envelope = readEnvelope(answerRows([], [], { graph: { nodes, edges } }).envelope)!;
    const { container } = render(<Drawing envelope={envelope} read={host.reads.neighbourhood} />);
    chooseRings();
    const status = screen.getByRole('group', { name: 'Graph status' });
    expect(status).toHaveTextContent('300 of 512 resources');
    expect(status).toHaveTextContent('600 of 620 relationships');
    expect(container.querySelectorAll('svg g[data-ov-state="group"]')).toHaveLength(1);
    expect(container.querySelector('svg g[data-ov-state="group"]')).toHaveTextContent('+212');
  });
});
