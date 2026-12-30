import { render } from '@testing-library/react';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { buildRows } from './describe';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { GraphKey } from './GraphKey';
import { layoutGraph } from './layout';
import { buildModel } from './model';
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

// Unknown sense suppresses the arrow and changes how the list reads the connection.
// A hierarchy also has no arrow in a flow, but still has a direction in the list.

const NODES: readonly CanvasNode[] = [
  { id: 'app', kind: 'application', label: 'checkout-api', step: 0, state: 'present' },
  { id: 'rel', kind: 'release', label: '…-7f5b9c6d4', step: 1, state: 'present' },
  {
    id: 'cfg',
    kind: 'settings',
    form: 'card',
    label: 'checkout-api-config',
    step: 1,
    state: 'present',
  },
];
const EDGES: readonly CanvasEdge[] = [
  { id: 'known', from: 'app', to: 'rel', role: 'flow', label: 'owns', state: 'present' },
  {
    id: 'unknown',
    from: 'app',
    to: 'cfg',
    role: 'reference',
    label: 'uses',
    state: 'present',
    directed: false,
  },
];

const headOf = (container: HTMLElement, id: string): Element | null =>
  container.querySelector(`svg g[data-ov-id="${id}"] polygon`);

describe('a connection whose sense is not known', () => {
  it.each(['rings', 'flow'] as const)(
    'draws a path without a head, but keeps the known direction in %s',
    (layout) => {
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

      expect(container.querySelectorAll('svg g[data-ov-id="unknown"] path[d]')).toHaveLength(1);
      expect(container.querySelectorAll('svg g[data-ov-id="known"] path[d]')).toHaveLength(1);
      expect(headOf(container, 'unknown')).toBeNull();
      expect(headOf(container, 'known')).not.toBeNull();
    },
  );

  it.each(['rings', 'flow'] as const)(
    'keeps the heads on directed flow and reference paths in %s',
    (layout) => {
      const edges = EDGES.map((edge) => ({ ...edge, directed: true }));
      const { container } = render(
        <GraphCanvas
          state="ready"
          layout={layout}
          label="Graph"
          nodes={NODES}
          edges={edges}
          kinds={SAMPLE_KINDS}
          nouns={SAMPLE_NOUNS}
          centreId="app"
          onSelect={vi.fn()}
        />,
      );

      expect(headOf(container, 'unknown')).not.toBeNull();
      expect(headOf(container, 'known')).not.toBeNull();
    },
  );

  it('draws a hierarchy without heads even though the list reads parent to child', () => {
    const edges = EDGES.map((edge): CanvasEdge => ({ ...edge, role: 'hierarchy', directed: true }));
    const props = {
      nodes: NODES,
      edges,
      kinds: SAMPLE_KINDS,
      nouns: SAMPLE_NOUNS,
      centreId: 'app',
      onSelect: vi.fn(),
    };
    const { container, rerender } = render(
      <GraphCanvas {...props} state="ready" layout="flow" label="Graph" />,
    );
    for (const edge of edges) {
      expect(container.querySelector(`svg g[data-ov-id="${edge.id}"] path[d]`)).not.toBeNull();
      expect(headOf(container, edge.id)).toBeNull();
    }

    rerender(<GraphCanvas {...props} state="ready" layout="flow" label="Graph" view="list" />);
    expect(
      container.querySelector('li[data-ov-edge="known"][data-ov-direction="out"]')?.textContent,
    ).toBe('Owns Release …-7f5b9c6d4, strong');
    expect(
      container.querySelector('li[data-ov-edge="known"][data-ov-direction="in"]')?.textContent,
    ).toBe('Application checkout-api owns, strong');
  });

  it('is read from either end as joined, with its word, and one whose sense is known is read in its sense', () => {
    const model = buildModel(NODES, EDGES, 'app');
    const rows = buildRows(model, layoutGraph(model, 'rings', 1), SAMPLE_KINDS);
    const connections = (id: string) =>
      rows.find((row) => row.node.id === id)?.connections.map((connection) => connection.text);

    expect(connections('app')).toEqual(
      expect.arrayContaining([
        'Owns Release …-7f5b9c6d4',
        'Connected to Settings checkout-api-config, uses',
      ]),
    );
    expect(connections('cfg')).toEqual(['Connected to Application checkout-api, uses']);
    expect(connections('rel')).toEqual(['Application checkout-api owns']);
  });

  it('is drawn in the key with no head, as a sample of the line', () => {
    const { container } = render(
      <GraphKey
        title="Key"
        entries={[
          { kind: 'edge', state: 'present', label: 'Relationship' },
          { kind: 'edge', state: 'present', directed: false, label: 'Sense not known' },
        ]}
      />,
    );
    const samples = [...container.querySelectorAll('li')];

    expect(samples).toHaveLength(2);
    expect(samples.at(0)!.querySelector('polygon')).not.toBeNull();
    expect(samples.at(1)!.querySelector('polygon')).toBeNull();
    expect(samples.at(1)!.querySelector('path[d]')).not.toBeNull();
  });
});
