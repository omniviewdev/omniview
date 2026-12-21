import { act, fireEvent, render } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { FLOW_KINDS, SAMPLE_NOUNS, graphScenarios } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import type { CanvasNode } from './types';

// A host's toolbar can wrap as the choice that draws a flow appears, so the box is smaller by the time the observer says so than when the drawing was first fitted.
// The viewport is the middle row of the canvas: what its own footer takes (a chip that offers to collapse the frame of the focused node), it loses.
let height = 500;
const FOOTER = 60;
const observers = new Set<() => void>();

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 800 });
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get(this: HTMLElement) {
      if (this.getAttribute('aria-roledescription') !== 'graph') {
        return height;
      }

      const footer = this.closest('[data-ov-part="graph-canvas"]')?.querySelector('[data-ov-part="reductions"]');
      return height - (footer?.textContent?.includes('Collapse') === true ? FOOTER : 0);
    },
  });
  vi.stubGlobal('ResizeObserver', class {
    constructor(callback: () => void) {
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
  });
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: false, media: query, addEventListener: () => undefined, removeEventListener: () => undefined }));
});

afterEach(() => {
  vi.useRealTimers();
  observers.clear();
  height = 500;
});

const poseOf = (container: HTMLElement) => container.querySelector<HTMLElement>('[data-ov-camera]')?.style.transform;
const scaleOf = (pose: string | undefined) => Number(/matrix\(([^,]+),/u.exec(pose ?? '')?.[1]);

/** What the browser does after a layout: the observer of each canvas reports the sizes it now has. */
function observe(): void {
  act(() => {
    for (const notify of observers) {
      notify();
    }
  });
}

const loose: CanvasNode = { id: 'loose', kind: 'application', label: 'loose', step: 1, state: 'present' };

// A fit of this many resources is below full zoom in the box, where a frame's own button is too small to press and the footer offers the command instead.
const release = graphScenarios.cluster250();
const framed = release.nodes.find((node) => node.groupId !== undefined)!.id;

function canvas(selectedId?: string) {
  return <GraphCanvas state="ready" label="Release" nodes={[...release.nodes, loose]} edges={release.edges} groups={release.groups} kinds={FLOW_KINDS} nouns={SAMPLE_NOUNS} layout="flow" selectedId={selectedId} onSelect={() => undefined} onCollapse={() => undefined} />;
}

describe('the view of a flow when its box changes size', () => {
  it('keeps fit and list access in a wide panel without duplicating the full zoom controls', () => {
    const props = { state: 'ready', layout: 'flow', label: 'Release', nodes: [loose], edges: [], kinds: FLOW_KINDS, nouns: SAMPLE_NOUNS, onSelect: vi.fn(), onViewChange: vi.fn() } as const;
    const view = render(<GraphCanvas {...props} />);
    expect(view.getByRole('button', { name: 'Zoom in' })).toBeTruthy();
    view.rerender(<GraphCanvas {...props} presentation="panel" />);
    expect(view.queryByRole('button', { name: 'Zoom in' })).toBeNull();
    expect(view.getByRole('button', { name: 'Fit' })).toBeTruthy();
    fireEvent.click(view.getByRole('radio', { name: 'List' }));
    expect(props.onViewChange).toHaveBeenCalledWith('list');
  });

  it('fits a view the person has not moved to the new box, and keeps one they moved', () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'requestAnimationFrame', 'cancelAnimationFrame'] });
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
    const collapse = () => container.querySelector('[data-ov-part="reductions"]')?.textContent?.includes('Collapse') === true;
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
