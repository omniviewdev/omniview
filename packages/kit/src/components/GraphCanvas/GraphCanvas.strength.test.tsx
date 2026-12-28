import { render } from '@testing-library/react';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { buildRows } from './describe';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import { buildScene } from './scene';
import type { CanvasEdge, CanvasNode } from './types';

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

// A connection that something inferred and nothing declared is `weak`: drawn dashed in the ink of its own role, and said to be weak by the list and by what a screen reader hears. Absent is `strong`, and so is a value the part does not know.

const NODES: readonly CanvasNode[] = [
  { id: 'app', kind: 'application', label: 'checkout-api', step: 0, state: 'present' },
  { id: 'rel', kind: 'release', label: '…-7f5b9c6d4', step: 1, state: 'present' },
  { id: 'cfg', kind: 'settings', label: 'checkout-api-config', step: 1, state: 'present' },
  { id: 'db', kind: 'credential', label: 'checkout-db', step: 1, state: 'present' },
  { id: 'gone', kind: 'instance', label: 'checkout-api-old', step: 1, state: 'removed' },
];
const EDGES: readonly CanvasEdge[] = [
  { id: 'declared', from: 'app', to: 'rel', role: 'hierarchy', label: 'owns', state: 'present' },
  {
    id: 'said-strong',
    from: 'app',
    to: 'cfg',
    role: 'reference',
    label: 'uses',
    state: 'present',
    strength: 'strong',
  },
  {
    id: 'inferred',
    from: 'app',
    to: 'db',
    role: 'flow',
    label: 'uses',
    state: 'present',
    strength: 'weak',
  },
  {
    id: 'inferred-gone',
    from: 'app',
    to: 'gone',
    role: 'reference',
    label: 'owned',
    state: 'removed',
    strength: 'weak',
    directed: false,
  },
  {
    id: 'unknown-value',
    from: 'rel',
    to: 'cfg',
    role: 'reference',
    label: 'reads',
    state: 'present',
    strength: 'maybe' as unknown as CanvasEdge['strength'],
  },
];

const strengthOf = (container: HTMLElement, id: string): string | null | undefined =>
  container
    .querySelector(`svg g[data-ov-id="${id}"] > path[d]`)
    ?.parentElement?.getAttribute('data-ov-strength');

describe('a weak connection', () => {
  it.each(['rings', 'flow'] as const)('marks only weak paths for dashes in %s', (layout) => {
    const { container } = render(
      <GraphCanvas
        state="ready"
        layout={layout}
        label="Graph"
        nodes={NODES}
        edges={EDGES}
        kinds={SAMPLE_KINDS}
        nouns={SAMPLE_NOUNS}
        centreId="app"
        onSelect={vi.fn()}
      />,
    );

    expect(strengthOf(container, 'inferred')).toBe('weak');
    expect(strengthOf(container, 'inferred-gone')).toBe('weak');
    expect([
      strengthOf(container, 'declared'),
      strengthOf(container, 'said-strong'),
      strengthOf(container, 'unknown-value'),
    ]).toEqual([null, null, null]);
  });

  it('keeps the state it was given: a removed weak connection is still removed', () => {
    const { container } = render(
      <GraphCanvas
        state="ready"
        label="Graph"
        nodes={NODES}
        edges={EDGES}
        kinds={SAMPLE_KINDS}
        nouns={SAMPLE_NOUNS}
        centreId="app"
        onSelect={vi.fn()}
      />,
    );

    expect(
      container.querySelector('svg g[data-ov-id="inferred-gone"]')?.getAttribute('data-ov-state'),
    ).toBe('removed');
    expect(
      container.querySelector('svg g[data-ov-id="inferred"]')?.getAttribute('data-ov-state'),
    ).toBe('present');
  });

  it.each(['rings', 'flow'] as const)(
    'gives an engine the dash flag independently of path, arrow and state in %s',
    (layout) => {
      const model = buildModel(NODES, EDGES, 'app');
      const scene = buildScene(
        model,
        layoutGraph(model, layout, 1),
        SAMPLE_KINDS,
        new Map(),
        String,
      );
      const weak = scene.edges.filter((edge) => edge.weak);
      expect(weak.map((edge) => edge.id).sort()).toEqual(['inferred', 'inferred-gone']);

      const present = weak.find((edge) => edge.id === 'inferred')!;
      expect(present.path.kind).toBe(layout === 'rings' ? 'straight' : 'elbow');
      expect(present.arrow?.at(0)).toEqual(present.path.points.at(-1));
      const removed = weak.find((edge) => edge.id === 'inferred-gone')!;
      expect(removed.path.kind).toBe(layout === 'rings' ? 'straight' : 'curve');
      expect(removed.state).toBe('removed');
      expect(removed.arrow).toBeUndefined();
    },
  );

  it('is said to be weak where the connection is read, from either end, and no other is', () => {
    const model = buildModel(NODES, EDGES, 'app');
    const rows = buildRows(model, layoutGraph(model, 'rings', 1), SAMPLE_KINDS);
    const connections = (id: string) =>
      rows.find((row) => row.node.id === id)?.connections.map((connection) => connection.text);

    expect(connections('app')).toEqual(
      expect.arrayContaining([
        'Owns Release …-7f5b9c6d4',
        'Uses Settings checkout-api-config',
        'Uses Credential checkout-db, weak',
        'Connected to Instance checkout-api-old, owned, weak',
      ]),
    );
    expect(connections('db')).toEqual(['Application checkout-api uses, weak']);
    expect(connections('rel')).toEqual(expect.arrayContaining(['Application checkout-api owns']));
  });

  it('is said to be weak in the list, which is the text alternative of the picture', () => {
    const { container } = render(
      <GraphCanvas
        state="ready"
        view="list"
        label="Graph"
        nodes={NODES}
        edges={EDGES}
        kinds={SAMPLE_KINDS}
        nouns={SAMPLE_NOUNS}
        centreId="app"
        onSelect={vi.fn()}
      />,
    );
    const said = (edge: string, direction: 'out' | 'in') =>
      container.querySelector(`li[data-ov-edge="${edge}"][data-ov-direction="${direction}"]`)
        ?.textContent;

    expect(said('inferred', 'out')).toBe('Uses Credential checkout-db, weak');
    expect(said('inferred', 'in')).toBe('Application checkout-api uses, weak');
    expect(said('declared', 'out')).toBe('Owns Release …-7f5b9c6d4');
  });
});
