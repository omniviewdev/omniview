import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler } from 'react';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import {
  FLOW_KINDS,
  SAMPLE_KINDS,
  SAMPLE_NOUNS,
  basicGraph,
  nodeFormsGraph,
  trustGraph,
} from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import type { CanvasEdge, GraphViewport } from './types';

const LABEL = 'Flow graph';
const WIDTH = 800;
const HEIGHT = 500;
const FLOW = { state: 'ready', label: LABEL, layout: 'flow', nouns: SAMPLE_NOUNS } as const;
const CARD = '[data-ov-form="card"]';

beforeAll(() => {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(WIDTH);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(HEIGHT);
});

afterEach(() => {
  vi.useRealTimers();
});

afterAll(() => {
  vi.restoreAllMocks();
});

// jsdom does not project the positioned cards through the CSS camera.
function poseOf(camera: HTMLElement): GraphViewport {
  const transform = camera.style.transform;
  const matrix = /^matrix\((.+)\)$/.exec(transform)?.[1];
  if (matrix === undefined) {
    throw new Error(`Expected a CSS camera matrix, got "${transform}"`);
  }

  const [k, , , , x, y] = matrix.split(',');
  return { x: Number(x), y: Number(y), k: Number(k) };
}

function boxOf(card: HTMLElement) {
  const { style } = card;
  const left = Number.parseFloat(style.getPropertyValue('--_x'));
  const top = Number.parseFloat(style.getPropertyValue('--_y'));
  const width = Number.parseFloat(style.getPropertyValue('--_width'));
  const height = Number.parseFloat(style.getPropertyValue('--_height'));
  return { left, top, width, height };
}

function centreOf(card: HTMLElement, { x, y, k }: GraphViewport) {
  const { left, top, width, height } = boxOf(card);
  return { clientX: x + (left + width / 2) * k, clientY: y + (top + height / 2) * k };
}

function inView(card: HTMLElement, { x, y, k }: GraphViewport) {
  const { left, top, width, height } = boxOf(card);
  return (
    x + left * k < WIDTH &&
    x + (left + width) * k > 0 &&
    y + top * k < HEIGHT &&
    y + (top + height) * k > 0
  );
}

describe('GraphCanvas flow forms', () => {
  it('pans a visible drawing in one HTML camera without commits, then reculls at the settled view', () => {
    vi.useFakeTimers({
      toFake: ['setTimeout', 'clearTimeout', 'requestAnimationFrame', 'cancelAnimationFrame'],
    });
    // A continuous route several screens wide at full scale, without siblings that fold.
    const nodes = trustGraph().nodes.slice(0, 12);
    const first = nodes.at(0)!;
    const last = nodes.at(-1)!;
    const edges = nodes.slice(1).map((node, index): CanvasEdge => {
      const from = nodes.at(index)!.id;
      return { id: `${from}>${node.id}`, from, to: node.id, role: 'flow', state: 'present' };
    });
    const committed = vi.fn();
    const onSelect = vi.fn();
    const onViewportChange = vi.fn();
    render(
      <Profiler id="flow" onRender={committed}>
        <GraphCanvas
          {...FLOW}
          nodes={nodes}
          edges={edges}
          centreId={first.id}
          kinds={FLOW_KINDS}
          onSelect={onSelect}
          onViewportChange={onViewportChange}
        />
      </Profiler>,
    );
    const graph = screen.getByRole('group', { name: LABEL });
    const camera = graph.querySelector<HTMLDivElement>('[data-ov-camera]')!;
    const card = (id: string) => graph.querySelector<HTMLElement>(`${CARD}[data-ov-id="${id}"]`);
    const path = graph.querySelector(`svg g[data-ov-id="${edges.at(0)!.id}"] path[d]`)!;
    expect(camera).toBeInstanceOf(HTMLDivElement);
    expect(graph.querySelectorAll('[data-ov-camera]')).toHaveLength(1);
    expect(path.closest('[data-ov-camera]')).toBe(camera);
    expect(path.closest('[transform]')).toBeNull();
    expect(card(first.id)?.closest('[data-ov-camera]')).toBe(camera);

    const fitted = poseOf(camera);
    const firstAtFit = centreOf(card(first.id)!, fitted);
    const lastAtFit = centreOf(card(last.id)!, fitted);
    fireEvent.wheel(graph, { ...firstAtFit, deltaY: -1000 });
    act(() => {
      vi.advanceTimersByTime(200);
    });
    expect(camera.dataset.ovZoom).toBe('full');
    expect(card(last.id)).toBeNull();

    const before = poseOf(camera);
    const start = centreOf(card(first.id)!, before);
    const distance = ((lastAtFit.clientX - firstAtFit.clientX) * before.k) / fitted.k;
    expect(distance).toBeGreaterThan(2 * WIDTH);
    const pointer = { pointerId: 1, pointerType: 'mouse', button: 0 };
    const end = { clientX: start.clientX - distance, clientY: start.clientY };
    fireEvent.pointerDown(graph, { ...pointer, ...start });
    committed.mockClear();
    onViewportChange.mockClear();

    let previousX = before.x;
    for (const dx of [80, 240, distance]) {
      fireEvent.pointerMove(graph, {
        ...pointer,
        clientX: start.clientX - dx,
        clientY: start.clientY,
      });
      act(() => {
        vi.advanceTimersToNextFrame();
      });
      const preview = poseOf(camera);
      expect(preview.x).toBeLessThan(previousX);
      if (dx < WIDTH) {
        expect(preview.x).toBeCloseTo(before.x - dx);
      }

      expect(
        Array.from(camera.querySelectorAll<HTMLElement>(CARD)).some((node) =>
          inView(node, preview),
        ),
      ).toBe(true);
      previousX = preview.x;
    }

    expect(committed).not.toHaveBeenCalled();
    expect(onViewportChange).not.toHaveBeenCalled();
    fireEvent.pointerUp(graph, { ...pointer, ...end });

    expect(onSelect).not.toHaveBeenCalled();
    expect(onViewportChange).toHaveBeenCalledExactlyOnceWith({
      x: expect.closeTo(before.x - distance),
      y: expect.closeTo(before.y),
      k: expect.closeTo(before.k),
    });
    expect(graph.querySelector('[data-ov-camera]')).toBe(camera);
    expect(card(first.id)).toBeNull();
    expect(centreOf(card(last.id)!, poseOf(camera)).clientX).toBeCloseTo(start.clientX);
  });

  it('reports an animated Fit only when the camera is at its pose, though the last frame could paint only a preview of it', () => {
    vi.useFakeTimers({
      toFake: ['setTimeout', 'clearTimeout', 'requestAnimationFrame', 'cancelAnimationFrame'],
    });
    const nodes = trustGraph().nodes.slice(0, 12);
    const first = nodes.at(0)!;
    const last = nodes.at(-1)!;
    const edges = nodes.slice(1).map((node, index): CanvasEdge => {
      const from = nodes.at(index)!.id;
      return { id: `${from}>${node.id}`, from, to: node.id, role: 'flow', state: 'present' };
    });
    const cameraNow = () =>
      screen.getByRole('group', { name: LABEL }).querySelector<HTMLElement>('[data-ov-camera]')!;
    const seen: GraphViewport[] = [];
    const onViewportChange = vi.fn(() => {
      seen.push(poseOf(cameraNow()));
    });
    render(
      <GraphCanvas
        {...FLOW}
        nodes={nodes}
        edges={edges}
        centreId={first.id}
        kinds={FLOW_KINDS}
        animate
        onSelect={vi.fn()}
        onViewportChange={onViewportChange}
      />,
    );
    const graph = screen.getByRole('group', { name: LABEL });
    const card = (id: string) => graph.querySelector<HTMLElement>(`${CARD}[data-ov-id="${id}"]`);

    // Zoom in until the far end of the route is more than a screen away and not mounted.
    fireEvent.wheel(graph, { ...centreOf(card(first.id)!, poseOf(cameraNow())), deltaY: -1000 });
    act(() => {
      vi.advanceTimersByTime(200);
    });
    expect(card(last.id)).toBeNull();
    onViewportChange.mockClear();
    seen.length = 0;

    fireEvent.click(screen.getByRole('button', { name: 'Fit' }));
    act(() => {
      vi.advanceTimersByTime(400);
    });
    expect(onViewportChange).toHaveBeenCalledTimes(1);
    const [[reported]] = onViewportChange.mock.calls as unknown as [[GraphViewport]];
    expect(card(last.id)).not.toBeNull();
    expect(seen).toEqual([
      {
        x: expect.closeTo(reported.x, 2),
        y: expect.closeTo(reported.y, 2),
        k: expect.closeTo(reported.k, 5),
      },
    ]);
  });

  it('uses hysteresis to change painted detail without changing card boxes or accessible names', () => {
    const input = basicGraph();
    const centre = input.nodes.at(0)!;
    const fullLabel = 'checkout-api-regional-fleet-trace-z81';
    const nodes = [
      { ...centre, label: fullLabel, stateLabel: 'Connection refused', activity: 'error' as const },
      ...input.nodes.slice(1),
    ];
    const props = {
      ...FLOW,
      nodes,
      edges: input.edges,
      centreId: centre.id,
      kinds: SAMPLE_KINDS,
      onSelect: vi.fn(),
    };
    const pan = { x: 200, y: 180 };
    const { rerender } = render(<GraphCanvas {...props} viewport={{ ...pan, k: 0.7 }} />);
    const graph = screen.getByRole('group', { name: LABEL });
    const camera = graph.querySelector<HTMLElement>('[data-ov-camera]')!;
    const name = /checkout-api-regional-fleet-trace-z81.*Connection refused/i;
    const nameIsTruncated = (text: string) =>
      text.startsWith('checkout') && text.includes('…') && text.endsWith('z81');
    const original = within(graph).getByRole('img', { name });
    const box = boxOf(original);
    const accessibleName = original.getAttribute('aria-label');
    expect(camera.dataset.ovZoom).toBe('full');
    expect(original.getAttribute('data-ov-tip')).toBe(fullLabel);

    for (const [k, zoom] of [
      [0.57, 'full'],
      [0.54, 'compact'],
      [0.62, 'compact'],
      [0.66, 'full'],
      [0.29, 'compact'],
      [0.24, 'overview'],
      [0.32, 'overview'],
      [0.36, 'compact'],
    ] as const) {
      rerender(<GraphCanvas {...props} viewport={{ ...pan, k }} />);
      expect(camera.dataset.ovZoom, String(k)).toBe(zoom);
      const next = within(graph).getByRole('img', { name });
      expect(next.getAttribute('aria-label')).toBe(accessibleName);
      expect(boxOf(next)).toEqual(box);
      expect(within(next).queryByText(nameIsTruncated) !== null).toBe(zoom !== 'overview');
      expect(graph.querySelector('[data-ov-docked]') !== null).toBe(zoom === 'full');
    }
  });

  it.each(['dot', 'pill', 'stack', 'summary'] as const)(
    'draws a reference leaf and its line when its owner becomes a %s',
    (form) => {
      const input = basicGraph();
      const owner = { ...input.nodes.at(0)!, form: 'card' } as const;
      const leaf = input.nodes.at(1)!;
      const link = input.edges.at(0)!;
      const props = {
        ...FLOW,
        edges: [link],
        kinds: SAMPLE_KINDS,
        viewport: { x: 200, y: 180, k: 1 },
        onSelect: vi.fn(),
      };
      const { rerender } = render(<GraphCanvas {...props} nodes={[owner, leaf]} />);
      const graph = screen.getByRole('group', { name: LABEL });
      const docked = () => graph.querySelector(`[data-ov-id="${leaf.id}"][data-ov-docked]`);
      const path = () => graph.querySelector(`svg g[data-ov-id="${link.id}"] path[d]`);
      expect(docked()).not.toBeNull();
      expect(path()).toBeNull();

      rerender(<GraphCanvas {...props} nodes={[{ ...owner, form }, leaf]} />);
      expect(
        graph.querySelector(`[data-ov-id="${owner.id}"][data-ov-form="${form}"]`),
      ).not.toBeNull();
      expect(graph.querySelector(`${CARD}[data-ov-id="${leaf.id}"]`)).not.toBeNull();
      expect(docked()).toBeNull();
      expect(path()).not.toBeNull();
    },
  );

  it('moves a flow port to the new footprint when the caller swaps a card for a dot and back', () => {
    const input = basicGraph();
    const owner = { ...input.nodes.at(0)!, label: 'Hub', form: 'card' } as const;
    const target = input.nodes.at(1)!;
    const link = { ...input.edges.at(0)!, role: 'flow' } as const;
    const props = {
      ...FLOW,
      edges: [link],
      kinds: SAMPLE_KINDS,
      viewport: { x: 200, y: 180, k: 1 },
      onSelect: vi.fn(),
    };
    const cards = [owner, target];
    const { rerender } = render(<GraphCanvas {...props} nodes={cards} />);
    const graph = screen.getByRole('group', { name: LABEL });
    const card = () => graph.querySelector<HTMLElement>(`${CARD}[data-ov-id="${owner.id}"]`);
    const portX = () => {
      const path = graph.querySelector(`svg g[data-ov-id="${link.id}"] path[d]`);
      return Number(/^M([^,]+),/.exec(path?.getAttribute('d') ?? '')?.[1]);
    };

    const before = boxOf(card()!);
    expect(portX()).toBeCloseTo(before.left + before.width);

    rerender(<GraphCanvas {...props} nodes={[{ ...owner, form: 'dot' }, target]} />);
    const dot = graph.querySelector(`svg g[data-ov-id="${owner.id}"][data-ov-form="dot"]`)!;
    const x = Number(/^translate\(([^ ]+)/.exec(dot.getAttribute('transform') ?? '')?.[1]);
    expect(card()).toBeNull();
    // The port clears the dot, but no longer reserves the wider card's footprint.
    expect(portX() - x).toBeGreaterThan(15);
    expect(portX() - x).toBeLessThan(before.width / 2);

    rerender(<GraphCanvas {...props} nodes={cards} />);
    const restored = boxOf(card()!);
    expect(portX()).toBeCloseTo(restored.left + restored.width);
  });

  it('draws every form without duplicate nodes and lists every original node and connection', () => {
    const input = nodeFormsGraph();
    render(
      <GraphCanvas
        {...input}
        {...FLOW}
        kinds={FLOW_KINDS}
        viewport={{ x: 0, y: 0, k: 1 }}
        onSelect={vi.fn()}
        onSelectEdge={vi.fn()}
      />,
    );
    const graph = screen.getByRole('group', { name: LABEL });
    const drawing = Array.from(graph.querySelectorAll('[data-ov-id][data-ov-hue]'));
    expect(new Set(drawing.map((node) => node.getAttribute('data-ov-form')))).toEqual(
      new Set(['card', 'dot', 'pill', 'stack', 'summary']),
    );
    expect(new Set(drawing.map((node) => node.getAttribute('data-ov-id'))).size).toBe(
      drawing.length,
    );

    fireEvent.click(screen.getByRole('button', { name: /^\d+ resources? collapsed$/i }));
    const table = screen.getByRole('table');
    const rows = within(table).getAllByRole('row').slice(1);
    expect(rows.map((row) => row.dataset.ovId).sort()).toEqual(
      input.nodes.map(({ id }) => id).sort(),
    );
    const listed = rows.flatMap((row) =>
      Array.from(
        row.querySelectorAll<HTMLElement>('li[data-ov-edge]'),
        (link) =>
          `${String(link.dataset.ovEdge)} ${String(link.dataset.ovDirection)} ${String(row.dataset.ovId)}`,
      ),
    );
    const expected = input.edges.flatMap(({ id, from, to }) => [
      `${id} out ${from}`,
      `${id} in ${to}`,
    ]);
    expect(listed.sort()).toEqual(expected.sort());
    expect(document.activeElement?.closest('table')).toBe(table);
    fireEvent.keyDown(document.activeElement!, { key: 'l' });
    expect(screen.queryByRole('table')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('group', { name: LABEL }));
  });
});
