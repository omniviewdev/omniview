import { renderHook } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { useDrawing, type Drawing } from './drawing';
import type { GraphSize } from './engine';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import type { GraphLayout } from './layout';
import { newPatience } from './patientSetter';
import type { CanvasEdge, CanvasNode, GraphCanvasReady } from './types';

const WIDE: GraphSize = { width: 800, height: 500 };
const TALL: GraphSize = { width: 400, height: 800 };

// Four frames of one card each pack side by side in a wide pane and in a column in a tall one.
const ids = ['a', 'b', 'c', 'd'];
const canvas: GraphCanvasReady = {
  state: 'ready',
  layout: 'flow',
  kinds: SAMPLE_KINDS,
  nouns: SAMPLE_NOUNS,
  nodes: ids.map((id): CanvasNode => ({
    id,
    label: id,
    kind: 'application',
    step: 1,
    state: 'present',
    groupId: `frame-${id}`,
  })),
  edges: [],
  groups: ids.map((id) => ({ id: `frame-${id}`, label: id })),
  onSelect: vi.fn(),
};

const places = (layout: GraphLayout) => layout.nodes.map(({ id, x, y }) => [id, x, y]);

type Shown = { readonly size: GraphSize; readonly laid: Drawing | undefined };

/** What the canvas does: it hands the drawing it showed last back to the next observation. */
function mount(size: GraphSize) {
  const start: Shown = { size, laid: undefined };
  const hook = renderHook(
    (input: Shown) =>
      useDrawing(canvas, input.size, undefined, input.laid, undefined, newPatience()),
    { initialProps: start },
  );
  hook.rerender({ size, laid: hook.result.current.drawing });
  return {
    current: () => hook.result.current,
    resize: (next: GraphSize) => {
      hook.rerender({ size: next, laid: hook.result.current.drawing });
    },
    show: (drawing: Drawing, next: GraphSize) => {
      hook.rerender({ size: next, laid: drawing });
    },
  };
}

describe('Bundled lines in a live flow', () => {
  const ends = ['hub', 'relay'].map((id): CanvasNode => ({
    id,
    label: id,
    kind: 'application',
    step: 1,
    state: 'present',
  }));
  const parallel = (id: string, look: Partial<CanvasEdge> = {}): CanvasEdge => ({
    id,
    from: 'hub',
    to: 'relay',
    role: 'flow',
    state: 'present',
    ...look,
  });
  const shown = (edges: readonly CanvasEdge[]): GraphCanvasReady => ({
    state: 'ready',
    layout: 'flow',
    kinds: SAMPLE_KINDS,
    nouns: SAMPLE_NOUNS,
    nodes: ends,
    edges,
    onSelect: vi.fn(),
  });
  type Seen = { readonly canvas: GraphCanvasReady; readonly laid: Drawing | undefined };

  it.each<[string, Partial<CanvasEdge>]>([
    ['state', { state: 'removed' }],
    ['mark', { mark: 'added' }],
    ['strength', { strength: 'weak' }],
    ['dimming', { dimmed: true }],
  ])(
    'draws a line apart from its bundle when its %s changes, and in it again when it changes back',
    (_look, change) => {
      const start: Seen = { canvas: shown([parallel('a'), parallel('b')]), laid: undefined };
      const hook = renderHook(
        (seen: Seen) =>
          useDrawing(seen.canvas, WIDE, undefined, seen.laid, undefined, newPatience()),
        { initialProps: start },
      );
      const show = (edges: readonly CanvasEdge[]) => {
        hook.rerender({ canvas: shown(edges), laid: hook.result.current.drawing });
      };

      const lines = () =>
        hook.result.current.drawing!.layout.edges.map(
          ({ id, route }) => `${id} x${String(route.path.count ?? 1)}`,
        );

      show([parallel('a'), parallel('b')]);
      expect(lines()).toEqual(['a x2']);
      show([parallel('a'), parallel('b', change)]);
      expect(lines()).toEqual(['a x1', 'b x1']);
      show([parallel('a'), parallel('b')]);
      expect(lines()).toEqual(['a x2']);
    },
  );
});

describe('Re-arrange of a flow', () => {
  it('packs for the pane as it is now, as a new drawing would, and keeps that aspect for the updates after it', () => {
    const fresh = mount(TALL).current().drawing!;
    const pane = mount(WIDE);
    const first = pane.current().drawing!;
    expect(places(first.layout)).not.toEqual(places(fresh.layout));

    // A resize never packs the frames again, so the drawing still holds the wide pane's order.
    pane.resize(TALL);
    expect(places(pane.current().drawing!.layout)).toEqual(places(first.layout));

    const arranged = pane.current().arrange('rearrange')!;
    expect(places(arranged.layout)).toEqual(places(fresh.layout));
    expect(arranged.flow.aspect).toBe(TALL.width / TALL.height);

    pane.show(arranged, TALL);
    expect(places(pane.current().drawing!.layout)).toEqual(places(fresh.layout));
    expect(pane.current().drawing!.flow.aspect).toBe(TALL.width / TALL.height);
  });
});
