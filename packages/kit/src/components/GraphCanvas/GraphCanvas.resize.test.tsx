import { act, fireEvent, render } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { FLOW_KINDS, SAMPLE_NOUNS, graphScenarios } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';

// A host's toolbar can wrap as the choice that draws a flow appears, so the box is smaller by the time the observer says so than when the drawing was first fitted.
let height = 500;
const observers = new Set<() => void>();

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 800 });
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: () => height });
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

function resize(next: number): void {
  height = next;
  act(() => {
    for (const notify of observers) {
      notify();
    }
  });
}

function canvas() {
  const { nodes, edges, groups } = graphScenarios.release();
  return <GraphCanvas state="ready" label="Release" nodes={nodes} edges={edges} groups={groups} kinds={FLOW_KINDS} nouns={SAMPLE_NOUNS} layout="flow" onSelect={() => undefined} />;
}

describe('the view of a flow when its box changes size', () => {
  it('fits a view the person has not moved to the new box, and keeps one they moved', () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'requestAnimationFrame', 'cancelAnimationFrame'] });
    const { container } = render(canvas());
    const fitted = poseOf(container);
    expect(fitted).toMatch(/^matrix\(/u);

    resize(250);
    const smaller = poseOf(container);
    expect(smaller).not.toBe(fitted);
    // The drawing fills the new box: at most the scale that fits the old one.
    expect(Number(/matrix\(([^,]+),/u.exec(smaller ?? '')?.[1])).toBeLessThan(Number(/matrix\(([^,]+),/u.exec(fitted ?? '')?.[1]));

    const group = container.querySelector<HTMLElement>('[aria-roledescription="graph"]')!;
    fireEvent.wheel(group, { deltaY: -100, clientX: 300, clientY: 120 });
    act(() => {
      vi.advanceTimersByTime(400);
    });
    const moved = poseOf(container);
    expect(moved).not.toBe(smaller);
    resize(400);
    expect(poseOf(container)).toBe(moved);
  });
});
