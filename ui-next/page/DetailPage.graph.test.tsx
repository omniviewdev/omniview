import type { DetailTabContent, DetailView } from '@omniviewdev/runtime/ui/pages/v1';
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DetailPage, type DetailPageProps } from './DetailPage';
import type { GraphAsk } from './detailView';

// A tab of kind `graph`, over an invented widget page: what the page asks its host to draw, where the plugin's own content stands, and what the page says where its host draws none. The drawing itself is `plugins/host/relationships/ObjectGraph`.

type Graph = Extract<DetailTabContent, { readonly kind: 'graph' }>;

const page = (content: Graph, graph?: DetailPageProps['graph'], view: Partial<DetailView> = {}) => (
  <DetailPage
    definition={{
      kind: 'Widget',
      tile: { icon: 'box' },
      identity: { name: 'name' },
      tabs: [{ id: 'topology', label: 'Topology' }],
    }}
    params={{ name: 'w-1' }}
    source={{
      state: { kind: 'ready' },
      view: { ...view, tabs: { topology: content } },
      refreshing: false,
      refresh: async () => undefined,
    }}
    graph={graph}
  />
);

/** What the page asks for a tab that says `content`. */
const askOf = (content: Graph, view?: Partial<DetailView>): GraphAsk | undefined => {
  const draw = vi.fn((_: GraphAsk) => null);
  render(page(content, draw, view));
  cleanup();
  return draw.mock.lastCall?.[0];
};

afterEach(() => {
  cleanup();
});

describe('a tab of kind graph', () => {
  it('asks for one step each way where the page says none, and for the steps it says, held to 0 to 5', () => {
    expect(askOf({ kind: 'graph' })?.walk).toEqual({ up: 1, down: 1 });
    expect(askOf({ kind: 'graph', up: 0, down: 4 })?.walk).toEqual({ up: 0, down: 4 });
    expect(askOf({ kind: 'graph', up: -2, down: 9 })?.walk).toEqual({ up: 0, down: 5 });
    expect(askOf({ kind: 'graph', up: Number.NaN, down: 2.9 })?.walk).toEqual({ up: 1, down: 2 });
  });

  it('gives the relationships, the words and the name of the object as the page says them, and leaves out what is none', () => {
    expect(
      askOf(
        { kind: 'graph', relationships: ['owns'], empty: { title: 'No records' } },
        { name: 'example.test' },
      ),
    ).toEqual({
      walk: { up: 1, down: 1, relationships: ['owns'] },
      empty: { title: 'No records', hint: undefined },
      name: 'example.test',
    });
    const broken = { kind: 'graph', relationships: [], empty: { title: 7 } } as unknown as Graph;
    expect(askOf(broken)).toEqual({ walk: { up: 1, down: 1 }, empty: undefined, name: 'w-1' });
  });

  it('says that it cannot be drawn where the host draws none, with what the plugin puts beside it', () => {
    render(page({ kind: 'graph', beside: <p>the legend</p> }));
    expect(screen.getByText('The graph can’t be drawn here')).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'Beside the graph' })).toHaveTextContent(
      'the legend',
    );
  });

  it('keeps the graph when what stands beside it cannot be drawn', () => {
    const reported = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const Broken = (): never => {
      throw new Error('no legend');
    };

    render(page({ kind: 'graph', beside: <Broken /> }, () => <p>the graph</p>));
    expect(screen.getByText('the graph')).toBeInTheDocument();
    expect(screen.getByText('This part failed to display.')).toBeInTheDocument();
    expect(reported).toHaveBeenCalledWith(
      '[placements] beside the graph failed to render',
      expect.objectContaining({ message: 'no legend' }),
      expect.any(String),
    );
    reported.mockRestore();
  });

  it('has no place beside the graph where the plugin puts nothing there', () => {
    render(page({ kind: 'graph' }, () => <p>the graph</p>));
    expect(screen.queryByRole('region', { name: 'Beside the graph' })).toBeNull();
  });
});
