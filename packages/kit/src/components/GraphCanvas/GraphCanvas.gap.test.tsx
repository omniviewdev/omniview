import { fireEvent, render, screen } from '@testing-library/react';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { GraphKey } from './GraphKey';
import type { CanvasEdge, GraphLegend, CanvasNode, GraphTime } from './types';

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
    configurable: true,
    get: () => 800,
  });
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get: () => 500,
  });
  vi.stubGlobal(
    'ResizeObserver',
    class {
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

// What a time in a gap draws: one signal on the canvas (a hatched frame, named in the key), the nodes that stand drawn as last seen with no clock, and a badge only on a node whose state differs from the others.

const nodes: CanvasNode[] = [
  {
    id: 'app',
    kind: 'application',
    label: 'checkout-api',
    step: 0,
    state: 'last-seen',
    stateLabel: 'Last known',
  },
  {
    id: 'cfg',
    kind: 'settings',
    label: 'checkout-api-config',
    step: 1,
    state: 'last-seen',
    stateLabel: 'Last known',
  },
  {
    id: 'gone',
    kind: 'instance',
    label: 'checkout-api-2xk4q',
    step: 1,
    state: 'removed',
    stateLabel: 'Removed',
  },
  {
    id: 'miss',
    kind: 'instance',
    label: 'Instances',
    step: 1,
    state: 'unknown',
    stateLabel: 'Not observed',
  },
];
const edges: CanvasEdge[] = nodes
  .slice(1)
  .map((node) => ({
    id: `e-${node.id}`,
    from: 'app',
    to: node.id,
    label: undefined,
    state: 'last-seen',
  }));

const draw = (time: GraphTime, legend?: GraphLegend) =>
  render(
    <GraphCanvas
      state="ready"
      label="Graph"
      time={time}
      nodes={nodes}
      edges={edges}
      kinds={SAMPLE_KINDS}
      nouns={SAMPLE_NOUNS}
      centreId="app"
      legend={legend}
      onSelect={vi.fn()}
    />,
  );

/** The badge in the upper right of a node (a circle of 7.5 units, its glyph or sign inside), or none. */
const badgeOf = (container: HTMLElement, id: string) =>
  container.querySelector(`svg g[data-ov-id="${id}"] circle[r="7.5"]`);

describe('GraphCanvas in a time inside a gap', () => {
  it('draws no clock on a node last seen, since the frame says it and every node would carry one', () => {
    const { container } = draw('gap');

    expect(badgeOf(container, 'app')).toBeNull();
    expect(badgeOf(container, 'cfg')).toBeNull();
    expect(container.querySelector('svg g[data-ov-id="app"]')?.getAttribute('data-ov-state')).toBe(
      'last-seen',
    );
    expect(container.querySelector('svg g[data-ov-id="app"] circle[fill^="url("]')).not.toBeNull();
  });

  it('keeps the badge of a node whose state differs from the others: removed, and not observed', () => {
    const { container } = draw('gap');

    expect(badgeOf(container, 'gone')).not.toBeNull();
    expect(badgeOf(container, 'miss')).not.toBeNull();
  });

  it('keeps the clock of a node last seen when the rest are seen live, where it is what differs', () => {
    const { container } = draw('live');

    expect(badgeOf(container, 'cfg')).not.toBeNull();
    expect(badgeOf(container, 'cfg')?.parentElement?.querySelector('path')).not.toBeNull();
  });

  it('says its time on the canvas for the frame to draw', () => {
    const { container } = draw('gap');

    expect(
      container.querySelector('[data-ov-part="graph-canvas"]')?.getAttribute('data-ov-time'),
    ).toBe('gap');
  });
});

describe('the key of a canvas', () => {
  const entries: GraphLegend['entries'] = [
    { kind: 'frame', label: 'Time not observed' },
    { kind: 'node', state: 'last-seen', label: 'Last known state' },
    { kind: 'node', state: 'removed', label: 'Removed' },
  ];
  const samples = (container: HTMLElement) =>
    [...container.querySelectorAll('li')].map((row) => row.querySelector('svg'));

  it('draws a frame row as the hatched band, in its own words', () => {
    const { container } = render(<GraphKey title="Key" entries={entries} time="gap" />);

    expect(screen.getByText('Time not observed')).toBeDefined();
    const [frame] = samples(container);
    expect(frame?.querySelector('path[fill-rule="evenodd"]')?.getAttribute('fill')).toMatch(
      /^url\(#.+-frame\)$/u,
    );
    expect(container.querySelector('pattern')).not.toBeNull();
  });

  it('draws a node last seen as the canvas does for its time: no clock in a gap, the clock otherwise', () => {
    const inGap = render(<GraphKey title="Key" entries={entries} time="gap" />);
    const [, last, removed] = samples(inGap.container);
    expect(last?.querySelector('circle[r="7.5"]')).toBeNull();
    expect(removed?.querySelector('circle[r="7.5"]')).not.toBeNull();
    inGap.unmount();

    const live = render(<GraphKey title="Key" entries={entries} />);
    expect(samples(live.container)[1]?.querySelector('circle[r="7.5"]')).not.toBeNull();
  });

  it('is the key the canvas opens, drawn for the canvas’s own time', () => {
    const { container } = draw('gap', { title: 'Key', entries });
    fireEvent.click(screen.getByRole('button', { name: 'Key' }));

    const rows = [...container.querySelectorAll('[role="group"][aria-label="Key"] li')];
    expect(rows).toHaveLength(3);
    expect(rows[1]?.querySelector('circle[r="7.5"]')).toBeNull();
  });
});
