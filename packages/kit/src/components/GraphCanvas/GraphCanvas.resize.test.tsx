import { act, cleanup, fireEvent, render } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { FLOW_KINDS, SAMPLE_NOUNS, graphScenarios } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import type { CanvasNode } from './types';

// A host's toolbar can wrap as the choice that draws a flow appears, so the box is smaller by the time the observer says so than when the drawing was first fitted.
// The viewport is the middle row of the canvas: what its own footer takes (a chip that offers to collapse the frame of the focused node), it loses.
let height = 500;
const FOOTER = 60;
// Whether the footer takes its height as soon as it holds any count, as a browser's does, or only once it offers to collapse a frame.
let anyFooter = false;
const observers = new Set<(entries: never[]) => void>();

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
    configurable: true,
    get: () => 800,
  });
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get(this: HTMLElement) {
      if (this.getAttribute('aria-roledescription') !== 'graph') {
        return height;
      }

      const footer = this.closest('[data-ov-part="graph-canvas"]')?.querySelector(
        '[data-ov-part="reductions"]',
      );
      const takes = anyFooter
        ? footer !== null && footer !== undefined
        : footer?.textContent?.includes('Collapse') === true;
      return height - (takes ? FOOTER : 0);
    },
  });
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(callback: (entries: never[]) => void) {
        observers.add(callback);
      }

      observe() {
        return undefined;
      }

      unobserve() {
        return undefined;
      }

      disconnect() {
        return undefined;
      }
    },
  );
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: false,
    media: query,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
  }));
});

afterEach(() => {
  vi.useRealTimers();
  observers.clear();
  height = 500;
  anyFooter = false;
});

const poseOf = (container: HTMLElement) =>
  container.querySelector<HTMLElement>('[data-ov-camera]')?.style.transform;
const scaleOf = (pose: string | undefined) => Number(/matrix\(([^,]+),/u.exec(pose ?? '')?.[1]);

/** What the browser does after a layout: the observer of each canvas reports the sizes it now has. */
function observe(): void {
  act(() => {
    for (const notify of observers) {
      notify([]);
    }
  });
}

const loose: CanvasNode = {
  id: 'loose',
  kind: 'application',
  label: 'loose',
  step: 1,
  state: 'present',
};

// A fit of this many resources is below full zoom in the box, where a frame's own button is too small to press and the footer offers the command instead.
const release = graphScenarios.cluster250();
const framed = release.nodes.find((node) => node.groupId !== undefined)!.id;

function canvas(selectedId?: string) {
  return (
    <GraphCanvas
      state="ready"
      label="Release"
      nodes={[...release.nodes, loose]}
      edges={release.edges}
      groups={release.groups}
      kinds={FLOW_KINDS}
      nouns={SAMPLE_NOUNS}
      layout="flow"
      selectedId={selectedId}
      onSelect={() => undefined}
      onCollapse={() => undefined}
    />
  );
}

describe('the view of a flow when its box changes size', () => {
  it('keeps fit and list access in a wide panel without duplicating the full zoom controls', () => {
    const props = {
      state: 'ready',
      layout: 'flow',
      label: 'Release',
      nodes: [loose],
      edges: [],
      kinds: FLOW_KINDS,
      nouns: SAMPLE_NOUNS,
      onSelect: vi.fn(),
      onViewChange: vi.fn(),
    } as const;
    const view = render(<GraphCanvas {...props} />);
    expect(view.getByRole('button', { name: 'Zoom in' })).toBeTruthy();
    view.rerender(<GraphCanvas {...props} presentation="panel" />);
    expect(view.queryByRole('button', { name: 'Zoom in' })).toBeNull();
    expect(view.getByRole('button', { name: 'Fit' })).toBeTruthy();
    fireEvent.click(view.getByRole('radio', { name: 'List' }));
    expect(props.onViewChange).toHaveBeenCalledWith('list');
  });

  it('fits a view the person has not moved to the new box, and keeps one they moved', () => {
    vi.useFakeTimers({
      toFake: ['setTimeout', 'clearTimeout', 'requestAnimationFrame', 'cancelAnimationFrame'],
    });
    const { container } = render(canvas());
    const fitted = poseOf(container);
    expect(fitted).toMatch(/^matrix\(/u);

    height = 250;
    observe();
    const smaller = poseOf(container);
    expect(smaller).not.toBe(fitted);
    // The drawing fills the new box: at most the scale that fits the old one.
    expect(scaleOf(smaller)).toBeLessThan(scaleOf(fitted));

    const group = container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
    fireEvent.wheel(group, { deltaY: -100, clientX: 300, clientY: 120 });
    act(() => {
      vi.advanceTimersByTime(400);
    });
    const moved = poseOf(container);
    expect(moved).not.toBe(smaller);
    height = 400;
    observe();
    expect(poseOf(container)).toBe(moved);
  });

  it('keeps the view when only the canvas’s own footer changes, as a chip to collapse a frame comes and goes with the focus', () => {
    const { container, rerender } = render(canvas());
    const fitted = poseOf(container);
    expect(fitted).toMatch(/^matrix\(/u);
    const collapse = () =>
      container.querySelector('[data-ov-part="reductions"]')?.textContent?.includes('Collapse') ===
      true;
    expect(collapse()).toBe(false);

    // A node in a frame: the footer offers to collapse the frame, and the viewport row has that much less.
    rerender(canvas(framed));
    expect(collapse()).toBe(true);
    observe();
    expect(poseOf(container)).toBe(fitted);

    // A node in none: the chip goes, and the row has its height back.
    rerender(canvas('loose'));
    expect(collapse()).toBe(false);
    observe();
    expect(poseOf(container)).toBe(fitted);

    // The box the host gave the canvas is still what a new fit is for.
    height = 300;
    observe();
    expect(poseOf(container)).not.toBe(fitted);
  });
});

describe('the view of a flow the person panned', () => {
  it('keeps a view the person panned when the footer changes later', () => {
    const { container, rerender } = render(canvas());
    const group = container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
    fireEvent.keyDown(group, { key: 'ArrowLeft', shiftKey: true });
    const panned = poseOf(container);
    rerender(canvas(framed));
    observe();
    expect(poseOf(container)).toBe(panned);
  });
});

describe('the fit tool of a flow', () => {
  const chain = graphScenarios.dependencies();
  const offered = (viewport: { x: number; y: number; k: number }) => {
    const view = render(
      <GraphCanvas
        state="ready"
        label="Release"
        nodes={chain.nodes}
        edges={chain.edges}
        groups={chain.groups}
        kinds={FLOW_KINDS}
        nouns={SAMPLE_NOUNS}
        layout="flow"
        viewport={viewport}
        onSelect={() => undefined}
      />,
    );
    const result =
      view.getByRole('button', { name: 'Fit' }).getAttribute('data-ov-offered') === 'true';
    cleanup();
    return result;
  };

  const fitted = () => {
    const view = render(
      <GraphCanvas
        state="ready"
        label="Release"
        nodes={chain.nodes}
        edges={chain.edges}
        groups={chain.groups}
        kinds={FLOW_KINDS}
        nouns={SAMPLE_NOUNS}
        layout="flow"
        onSelect={() => undefined}
      />,
    );
    const [k, , , , x, y] = /matrix\(([^)]+)\)/u
      .exec(poseOf(view.container)!)![1]!
      .split(',')
      .map(Number);
    cleanup();
    return { k: k!, x: x!, y: y! };
  };

  it('is not offered for a fitted drawing, or while some cards are read zoomed in', () => {
    const fit = fitted();
    expect(offered(fit)).toBe(false);
    expect(offered({ k: fit.k * 2, x: fit.x, y: fit.y })).toBe(false);
  });

  it('is offered when no card is in view, or one is out of view at the fit zoom or below', () => {
    const fit = fitted();
    expect(offered({ k: fit.k * 2, x: 100_000, y: 0 })).toBe(true);
    expect(offered({ k: fit.k, x: fit.x + 500, y: fit.y })).toBe(true);
    expect(offered({ k: fit.k / 2, x: fit.x + 600, y: fit.y })).toBe(true);
  });
  it('is offered for an untouched view once Tidy has put cards below the edge', () => {
    const hub = { ...loose, id: 'hub', label: 'hub' };
    const leaves = Array.from({ length: 40 }, (_, i) => ({
      ...loose,
      id: `leaf-${String(i)}`,
      label: `leaf ${String(i)}`,
      step: 2,
      fold: { stackAt: 100 },
    }));
    const tree = (n: number) => (
      <GraphCanvas
        state="ready"
        label="Release"
        nodes={[hub, ...leaves.slice(0, n)]}
        edges={leaves
          .slice(0, n)
          .map((leaf) => ({
            id: leaf.id,
            from: 'hub',
            to: leaf.id,
            role: 'flow' as const,
            state: 'present' as const,
          }))}
        kinds={FLOW_KINDS}
        nouns={SAMPLE_NOUNS}
        layout="flow"
        onSelect={() => undefined}
      />
    );
    const view = render(tree(3));
    view.rerender(tree(40));
    fireEvent.click(view.getByRole('button', { name: 'Tidy' }));
    expect(view.getByRole('button', { name: 'Fit' }).getAttribute('data-ov-offered')).toBe('true');
  });
});

describe('a flow that opens to be read', () => {
  const zone: CanvasNode = { ...loose, id: 'zone', label: 'zone', step: 0 };
  const records = Array.from({ length: 40 }, (_, i): CanvasNode => ({
    ...loose,
    id: `record-${String(i)}`,
    label: `record ${String(i)}`,
    fold: { stackAt: 100 },
  }));
  const draw = (count: number, firstFit?: 'whole' | 'readable') => (
    <GraphCanvas
      state="ready"
      label="Zone"
      nodes={[zone, ...records.slice(0, count)]}
      edges={records
        .slice(0, count)
        .map(({ id }) => ({
          id,
          from: 'zone',
          to: id,
          role: 'hierarchy' as const,
          state: 'present' as const,
        }))}
      kinds={FLOW_KINDS}
      nouns={SAMPLE_NOUNS}
      layout="flow"
      centreId="zone"
      firstFit={firstFit}
      onSelect={() => undefined}
    />
  );

  it('keeps the size of the cards of a drawing that does not fit, with its centre in view, where the default shrinks it', () => {
    const whole = render(draw(40));
    expect(scaleOf(poseOf(whole.container))).toBeLessThan(0.8);
    cleanup();

    const { container } = render(draw(40, 'readable'));
    expect(scaleOf(poseOf(container))).toBe(0.8);
    expect(container.querySelector('[data-ov-id="zone"]')).not.toBeNull();
  });

  it('shows a drawing that fits as the default does', () => {
    const whole = poseOf(render(draw(2)).container);
    cleanup();
    expect(poseOf(render(draw(2, 'readable')).container)).toBe(whole);
  });

  it('shows the whole on Fit, and keeps it when the box changes size', () => {
    const { container, getByRole } = render(draw(40, 'readable'));
    fireEvent.click(getByRole('button', { name: 'Fit' }));
    const fitted = poseOf(container);
    expect(scaleOf(fitted)).toBeLessThan(0.8);
    height = 400;
    observe();
    expect(poseOf(container)).toBe(fitted);
  });
});
