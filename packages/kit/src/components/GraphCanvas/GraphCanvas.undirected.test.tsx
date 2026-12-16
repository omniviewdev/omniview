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
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 800 });
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: () => 500 });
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
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: false, media: query, addEventListener: () => undefined, removeEventListener: () => undefined }));
});

// A connection whose sense is not known is drawn as a line with no head, and read from either end, never as if it ran one way. One whose sense is known keeps its head, and `directed: true` is what no `directed` says.

const NODES: readonly CanvasNode[] = [
  { id: 'app', kind: 'application', label: 'checkout-api', step: 0, state: 'present' },
  { id: 'rel', kind: 'release', label: '…-7f5b9c6d4', step: 1, state: 'present' },
  { id: 'cfg', kind: 'settings', label: 'checkout-api-config', step: 1, state: 'present' },
];
const EDGES: readonly CanvasEdge[] = [
  { id: 'known', from: 'app', to: 'rel', label: 'owns', state: 'present' },
  { id: 'unknown', from: 'app', to: 'cfg', label: 'uses', state: 'present', directed: false },
];

const headOf = (container: HTMLElement, id: string): Element | null => container.querySelector(`svg g[data-ov-id="${id}"] polygon`);

describe('a connection whose sense is not known', () => {
  it('is drawn with no head, and one whose sense is known keeps it', () => {
    const { container } = render(<GraphCanvas state="ready" label="Graph" nodes={NODES} edges={EDGES} kinds={SAMPLE_KINDS} nouns={SAMPLE_NOUNS} centreId="app" onSelect={vi.fn()} />);

    expect(container.querySelector('svg g[data-ov-id="unknown"] path')).not.toBeNull();
    expect(headOf(container, 'unknown')).toBeNull();
    expect(headOf(container, 'known')).not.toBeNull();
  });

  it('keeps its head when it says it is directed', () => {
    const edges = EDGES.map((edge) => ({ ...edge, directed: true }));
    const { container } = render(<GraphCanvas state="ready" label="Graph" nodes={NODES} edges={edges} kinds={SAMPLE_KINDS} nouns={SAMPLE_NOUNS} centreId="app" onSelect={vi.fn()} />);

    expect(headOf(container, 'unknown')).not.toBeNull();
  });

  it('is read from either end as joined, with its word, and one whose sense is known is read in its sense', () => {
    const model = buildModel(NODES, EDGES, 'app');
    const rows = buildRows(model, layoutGraph(model, 'rings', 1), SAMPLE_KINDS);
    const connections = (id: string) => rows.find((row) => row.node.id === id)?.connections.map((connection) => connection.text);

    expect(connections('app')).toEqual(expect.arrayContaining(['Owns Release …-7f5b9c6d4', 'Connected to Settings checkout-api-config, uses']));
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
    expect(samples[0]?.querySelector('polygon')).not.toBeNull();
    expect(samples[1]?.querySelector('polygon')).toBeNull();
    expect(samples[1]?.querySelector('path')).not.toBeNull();
  });
});
