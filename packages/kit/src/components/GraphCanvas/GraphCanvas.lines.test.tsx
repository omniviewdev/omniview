import { fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { graphRows } from './rows';
import { SAMPLE_KINDS, SAMPLE_NOUNS } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { shapeGraph } from './shape';
import type { CanvasEdge, CanvasNode } from './types';

// A line can say one more thing of the connection by its ink (`CanvasEdge.tone`), and always says it in words too (`meaning`).

beforeAll(() => {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(900);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(500);
});

afterAll(() => {
  vi.restoreAllMocks();
});

const node = (id: string, step = 1): CanvasNode => ({
  id,
  kind: 'host',
  label: id,
  state: 'present',
  step,
});
const edge = (from: string, to: string, fields: Partial<CanvasEdge> = {}): CanvasEdge => ({
  id: `${from}:${to}`,
  from,
  to,
  label: 'serves',
  role: 'flow',
  state: 'present',
  ...fields,
});
const NODES = [node('app', 0), node('blue'), node('green'), node('red')];
const TONED = [
  edge('app', 'blue', { tone: 'orange', meaning: 'Weighted' }),
  edge('app', 'green', { tone: 'orange', meaning: 'Weighted' }),
  edge('app', 'red'),
];
const props = {
  state: 'ready',
  layout: 'flow',
  label: 'Routes',
  kinds: SAMPLE_KINDS,
  nouns: SAMPLE_NOUNS,
  centreId: 'app',
  nodes: NODES,
  onSelect: () => undefined,
} as const;
const canvas = (edges: readonly CanvasEdge[], more = {}) => (
  <GraphCanvas {...props} edges={edges} {...more} />
);
const lineOf = (id: string) => document.querySelector(`g[data-ov-id="${id}"][data-ov-state]`)!;
const meanings = () =>
  within(screen.getByRole('list', { name: 'Lines' }))
    .getAllByRole('listitem')
    .map((item) => item.textContent);

describe('the tone of a line', () => {
  it('is on the lines that have one, and is listed on the drawing once for each meaning, two of one tone too', () => {
    const { rerender } = render(canvas(TONED));
    expect(lineOf('app:blue').getAttribute('data-ov-tone')).toBe('orange');
    expect(lineOf('app:red').getAttribute('data-ov-tone')).toBeNull();
    expect(meanings()).toEqual(['Weighted']);

    rerender(
      canvas([
        TONED[0]!,
        edge('app', 'green', { tone: 'orange', meaning: 'Canary' }),
        edge('app', 'red', { tone: 'teal', meaning: 'Latency' }),
      ]),
    );
    expect([...meanings()].sort()).toEqual(['Canary', 'Latency', 'Weighted']);
  });

  it('has no list where no line has one, and no ink where nothing says what it means', () => {
    render(canvas([edge('app', 'blue', { tone: 'orange' }), edge('app', 'green')]));
    expect(screen.queryByRole('list', { name: 'Lines' })).toBeNull();
    expect(lineOf('app:blue').getAttribute('data-ov-tone')).toBeNull();
  });

  it('is listed on the drawing while the key of the canvas is closed, and in the key while it is open', () => {
    render(
      canvas(TONED, {
        legend: { title: 'Key', entries: [{ kind: 'node', state: 'present', label: 'Exists' }] },
      }),
    );
    expect(meanings()).toEqual(['Weighted']);
    fireEvent.click(screen.getByRole('button', { name: 'Key' }));
    expect(screen.queryByRole('list', { name: 'Lines' })).toBeNull();
    const key = screen.getByRole('group', { name: 'Key' });
    expect(
      within(key)
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual(['Exists', 'Weighted']);
  });

  it('gives way to the mark of a comparison, and is then not listed', () => {
    render(canvas([edge('app', 'blue', { tone: 'orange', meaning: 'Weighted', mark: 'added' })]));
    expect(lineOf('app:blue').getAttribute('data-ov-mark')).toBe('added');
    expect(screen.queryByRole('list', { name: 'Lines' })).toBeNull();
  });

  it('is not listed where its only line is in the ink of a failure, and is where that status takes no ink', () => {
    const toned = { tone: 'orange', meaning: 'Weighted' } as const;
    const failing = { ...toned, status: { role: 'error' } } as const;
    const { rerender } = render(canvas([edge('app', 'blue', failing)]));
    expect(lineOf('app:blue').getAttribute('data-ov-status')).toBe('error');
    expect(screen.queryByRole('list', { name: 'Lines' })).toBeNull();
    for (const shown of [
      { ...failing, strength: 'weak' },
      { ...failing, dimmed: true },
      { ...toned, status: { role: 'healthy' } },
    ] as const) {
      rerender(canvas([edge('app', 'blue', shown)]));
      expect(meanings()).toEqual(['Weighted']);
    }
  });

  it('stays listed when its line is selected', () => {
    render(
      canvas(TONED.slice(0, 1), { selectedEdgeId: 'app:blue', onSelectEdge: () => undefined }),
    );
    expect(lineOf('app:blue').getAttribute('data-ov-picked')).toBe('true');
    expect(meanings()).toEqual(['Weighted']);
  });

  it('is said in words where the connection is read', () => {
    const rows = graphRows({ ...props, edges: TONED });
    expect(rows[0]?.connections.map(({ text }) => text)).toEqual([
      expect.stringMatching(/Weighted/),
      expect.stringMatching(/Weighted/),
      expect.not.stringMatching(/Weighted/),
    ]);
  });

  it('changes without moving a card', () => {
    const { rerender } = render(canvas(TONED));
    const placed = document
      .querySelector('[data-ov-id="blue"][data-ov-form]')!
      .getAttribute('style');
    rerender(
      canvas([TONED[0]!, TONED[1]!, edge('app', 'red', { tone: 'teal', meaning: 'Latency' })]),
    );
    expect(lineOf('app:red').getAttribute('data-ov-tone')).toBe('teal');
    expect(document.querySelector('[data-ov-id="blue"][data-ov-form]')!.getAttribute('style')).toBe(
      placed,
    );
  });

  it('gives way to the plain ink on the stretch and the head that lines of other tones share, and not once the line is selected', () => {
    const tones = ['orange', 'teal', 'red', 'blue', 'green', 'purple', 'pink'] as const;
    const nodes = [node('app', 0), ...tones.map((tone) => node(tone))];
    const edges = tones.map((tone) => edge(tone, 'app', { tone, meaning: tone }));
    const parts = () =>
      [...lineOf('orange:app').querySelectorAll('[data-ov-part]')].map((part) =>
        part.getAttribute('data-ov-part'),
      );
    const more = { nodes, onSelectEdge: () => undefined };
    const { rerender } = render(canvas(edges, more));
    expect(parts()).toEqual(['line', 'shared-line']);
    rerender(canvas(edges, { ...more, selectedEdgeId: 'orange:app' }));
    expect(parts()).toEqual(['line']);
    rerender(canvas(edges.slice(0, 2), { ...more, nodes: nodes.slice(0, 3) }));
    expect(parts()).toEqual(['line']);
  });

  it.each([
    ['all of one tone and meaning', 'Weighted', 'orange'],
    ['one with another meaning', 'Canary', undefined],
    ['one with none', undefined, undefined],
  ])('is on a merged line only where every line in it has it: %s', (_, meaning, tone) => {
    const members = ['a', 'b', 'c', 'd'];
    const { edges } = shapeGraph({
      nodes: [node('app', 0), ...members.map((id) => node(id))],
      edges: members.map((id, index) =>
        edge('app', id, {
          role: 'hierarchy',
          ...(index < 3
            ? { tone: 'orange', meaning: 'Weighted' }
            : meaning === undefined
              ? {}
              : { tone: 'orange', meaning }),
        }),
      ),
    });
    expect(edges).toHaveLength(1);
    expect(edges[0]?.tone).toBe(tone);
    expect(edges[0]?.meaning).toBe(tone === undefined ? undefined : 'Weighted');
  });

  it('leaves a merged line, and comes back to it, when one of its members changes', () => {
    const members = ['a', 'b', 'c', 'd'];
    const nodes = [node('app', 0), ...members.map((id) => node(id))];
    const lines = (last: string) =>
      members.map((id) =>
        edge('app', id, {
          role: 'hierarchy',
          tone: 'orange',
          meaning: id === 'd' ? last : 'Weighted',
        }),
      );
    const drawn = () =>
      document.querySelector('g[data-ov-tone][data-ov-state][data-ov-id^="app:"]');
    const { rerender } = render(canvas(lines('Weighted'), { nodes }));
    expect(drawn()).not.toBeNull();
    rerender(canvas(lines('Canary'), { nodes }));
    expect(drawn()).toBeNull();
    expect(screen.queryByRole('list', { name: 'Lines' })).toBeNull();
    rerender(canvas(lines('Weighted'), { nodes }));
    expect(drawn()).not.toBeNull();
  });
});
