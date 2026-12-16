import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { readEnvelope, type Envelope } from '@omniviewdev/runtime/api';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createGraphDouble } from '../../testing/graphDouble';
import type { ResultGraph } from '../core/resultGraph';
import type { HistoryPort } from '../core/types';
import { answerRows, edge, neighbourhood, settle, wireEdge, wireNode, WIRE_INSTANT } from '../testing';
import GraphResult from './ResultGraph';

const hub = wireNode('widgets', 'hub');
const leaf = wireNode('gadgets', 'leaf', '', false);
const more = Array.from({ length: 20 }, (_, index) => wireNode('gadgets', `more-${String(index)}`));
const growth = neighbourhood([hub, ...more].map(({ resource }, index) => ({ resource, unresolved: false, state: 'live', depth: Number(index !== 0) })), more.map((_, i) => edge(0, i + 1)));
const answer = (live: boolean) => readEnvelope(answerRows([['thing', 'node']], [[{ node: 0 }]], { graph: { nodes: [hub, leaf], edges: [wireEdge(0, 1)] }, meta: { live } }).envelope)!;
const name = (kind: string) => kind;

function Drawing({ envelope, read }: { readonly envelope: Envelope; readonly read: HistoryPort['neighbourhood'] }) {
  const [expanded, setExpanded] = useState<ResultGraph>();
  return <GraphResult envelope={envelope} at="" read={read} kindName={name} selection={undefined} onSelect={vi.fn()} expanded={expanded} onExpand={setExpanded} />;
}

/** Inspect the SVG kit drawing, including the pan and zoom above all the individual node positions. */
function picture(canvas: HTMLElement) {
  const nodes = canvas.querySelectorAll('svg g[data-ov-hue]');
  const places = new Map([...nodes].map((node) => [node.getAttribute('data-ov-id'), node.getAttribute('transform')]));
  const view = nodes[0].parentElement?.parentElement?.getAttribute('transform') ?? '';
  return { places, view };
}

function activate(canvas: HTMLElement, id = hub.resource.addressKey) {
  const { view, places } = picture(canvas);
  const translate = /translate\(([^ ]+) ([^)]+)\)/;
  const offset = translate.exec(view)!;
  const place = translate.exec(places.get(id)!)!;
  const scale = Number(/scale\(([^)]+)\)/.exec(view)?.[1]);
  fireEvent.doubleClick(canvas, { clientX: Number(offset[1]) + Number(place[1]) * scale, clientY: Number(offset[2]) + Number(place[2]) * scale });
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
  it('merges twenty arrivals by the next frame without moving any node or the viewport, and Reset removes exactly those arrivals', async () => {
    vi.useFakeTimers({ toFake: ['requestAnimationFrame', 'cancelAnimationFrame'] });
    const host = createGraphDouble();
    const alone = wireNode('widgets', 'isolated');
    const envelope = readEnvelope(answerRows([], [], { graph: { nodes: [hub, leaf, alone], edges: [wireEdge(0, 1)] }, meta: { live: false } }).envelope)!;
    const { container } = render(<Drawing envelope={envelope} read={host.reads.neighbourhood} />);
    const canvas = container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
    const before = picture(canvas);
    expect(before.places.size).toBe(3);
    expect(canvas.querySelector('svg')?.getAttribute('data-ov-time')).toBe('past');
    expect(canvas.querySelector('g[data-ov-dimmed="true"]')?.getAttribute('data-ov-id')).toBe(leaf.resource.addressKey);
    activate(canvas, leaf.resource.addressKey);
    activate(canvas, leaf.resource.addressKey);
    expect(host.calls.neighbourhood).toHaveLength(1);
    expect(host.calls.neighbourhood[0].request).toMatchObject({ at: WIRE_INSTANT, up: 1, down: 1, maxNodes: 250, target: { reference: leaf.resource.reference } });
    let painted: typeof before | undefined;
    requestAnimationFrame(() => {
      painted = picture(canvas);
    });
    await act(async () => {
      // A new distance of two would move the isolated resource onto a third ring in a whole layout.
      host.calls.neighbourhood[0].resolve({ ...growth, nodes: [{ ...growth.nodes[0], resource: leaf.resource }, ...growth.nodes.slice(1)] });
      await settle();
    });
    vi.advanceTimersToNextFrame();
    expect(painted?.places.size).toBe(23);
    expect(canvas).toHaveTextContent('Ring 2');
    for (const [id, place] of before.places) {
      expect(painted?.places.get(id)).toBe(place);
    }

    expect(painted?.view).toBe(before.view);
    fireEvent.click(screen.getByRole('button', { name: 'Reset' }));
    expect(picture(canvas)).toEqual(before);
    expect(host.calls.neighbourhood).toHaveLength(1);
  });

  it('cancels pending work on Reset or a new answer and never merges either late walk', async () => {
    const host = createGraphDouble();
    const { container, rerender } = render(<Drawing envelope={answer(true)} read={host.reads.neighbourhood} />);
    const canvas = container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
    expect(canvas.querySelector('svg')?.getAttribute('data-ov-time')).toBe('live');
    activate(canvas);
    fireEvent.click(screen.getByRole('button', { name: 'Reset' }));
    expect(host.calls.neighbourhood[0].cancelled()).toBe(true);
    activate(canvas);
    rerender(<Drawing envelope={answer(false)} read={host.reads.neighbourhood} />);
    expect(host.calls.neighbourhood[1].cancelled()).toBe(true);
    await act(async () => {
      for (const call of host.calls.neighbourhood) {
        call.resolve(growth);
      }

      await settle();
    });
    expect(picture(canvas).places.size).toBe(2);
    expect(screen.queryByRole('button', { name: 'Reset' })).toBeNull();
  });

  it('rejects a walk from another authority after a reconnect, and retries from the original resource', async () => {
    const host = createGraphDouble();
    const { container } = render(<Drawing envelope={answer(true)} read={host.reads.neighbourhood} />);
    const canvas = container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
    const original = picture(canvas);
    activate(canvas);
    const moved = { ...hub.resource, addressKey: 'another-authority', reference: { address: { ...hub.resource.reference.address, authority: 'another' } } };
    await act(async () => {
      host.calls.neighbourhood[0].resolve({ ...growth, nodes: [{ ...growth.nodes[0], resource: moved }, ...growth.nodes.slice(1)] });
      await settle();
    });
    expect(picture(canvas)).toEqual(original);
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(host.calls.neighbourhood[1].request).toEqual(host.calls.neighbourhood[0].request);
    await act(async () => {
      host.calls.neighbourhood[1].resolve(growth);
      await settle();
    });
    expect(picture(canvas).places.size).toBe(22);
  });

  it('reports the resource and edge bounds separately and draws a single group', () => {
    const host = createGraphDouble();
    const nodes = Array.from({ length: 512 }, (_, i) => wireNode('widgets', String(i)));
    const edges = Array.from({ length: 620 }, (_, i) => wireEdge(Math.floor(i / 40), i % 40 + 20));
    const envelope = readEnvelope(answerRows([], [], { graph: { nodes, edges } }).envelope)!;
    const { container } = render(<Drawing envelope={envelope} read={host.reads.neighbourhood} />);
    const status = screen.getByRole('group', { name: 'Graph status' });
    expect(status).toHaveTextContent('300 of 512 resources');
    expect(status).toHaveTextContent('600 of 620 relationships');
    expect(container.querySelectorAll('svg g[data-ov-state="group"]')).toHaveLength(1);
    expect(container.querySelector('svg g[data-ov-state="group"]')).toHaveTextContent('+212');
  });
});
