import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import type {
  DetailPageDefinition,
  DetailSource,
  DetailView,
} from '@omniviewdev/runtime/ui/pages/v1';
import { DetailPage } from './DetailPage';
import type { PageMemory } from './memory';

// The page is plugin-agnostic, so the tests are too: an invented widget with a tab that exists only for some widgets.

const definition: DetailPageDefinition = {
  kind: 'Widget',
  tile: { icon: 'box' },
  identity: { name: 'name' },
  tabs: [{ id: 'overview', label: 'Overview' }],
};

const params = { name: 'lathe-4' };

const view = (over: Partial<DetailView> = {}): DetailView => ({
  state: { role: 'running', label: 'Running' },
  extraTabs: [{ id: 'log', label: 'Log' }],
  tabs: {
    overview: {
      kind: 'overview',
      sections: [
        {
          id: 'details',
          kind: 'kv',
          title: 'Details',
          rows: [{ label: 'Bay', cell: { kind: 'text', text: 'north' } }],
        },
      ],
    },
    log: { kind: 'custom', content: <p>the log of lathe-4</p> },
  },
  ...over,
});

const source = (state: DetailSource['state'], shown: DetailView | undefined): DetailSource => ({
  state,
  view: shown,
  refreshing: false,
  refresh: async () => undefined,
});

/** What the host keeps for the tab: a record the page reads once and writes when the person chooses. */
const memory = (held: unknown = null): PageMemory & { readonly written: unknown[] } => {
  const written: unknown[] = [];
  return {
    written,
    read: () => held,
    write: (value) => {
      written.push(value);
    },
  };
};

afterEach(cleanup);

describe("the tabs an object offers besides the definition's", () => {
  it('draws them in the strip once the object is shown, and shows their content when one is chosen and nothing of it before', () => {
    const kept = memory();
    const { rerender } = render(
      <DetailPage
        definition={definition}
        params={params}
        source={source({ kind: 'loading' }, undefined)}
        memory={kept}
      />,
    );

    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual(['Overview']);

    rerender(
      <DetailPage
        definition={definition}
        params={params}
        source={source({ kind: 'ready' }, view())}
        memory={kept}
      />,
    );
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual(['Overview', 'Log']);
    expect(screen.queryByText('the log of lathe-4')).toBeNull();

    fireEvent.click(screen.getByRole('tab', { name: 'Log' }));
    expect(screen.getByRole('tab', { name: 'Log' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByText('the log of lathe-4')).toBeInTheDocument();
    expect(kept.written).toEqual([{ detailTab: 'log' }]);
  });

  it('gives back the extra tab that was left selected once the object offers it, and the first tab until then', () => {
    const left = memory({ detailTab: 'log' });
    const { rerender } = render(
      <DetailPage
        definition={definition}
        params={params}
        source={source({ kind: 'loading' }, undefined)}
        memory={left}
      />,
    );
    expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true');

    rerender(
      <DetailPage
        definition={definition}
        params={params}
        source={source({ kind: 'ready' }, view())}
        memory={left}
      />,
    );
    expect(screen.getByRole('tab', { name: 'Log' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByText('the log of lathe-4')).toBeInTheDocument();

    // The object stops offering it (the window stopped keeping what it shows): the page is on the first tab, and what was kept is not written over.
    rerender(
      <DetailPage
        definition={definition}
        params={params}
        source={source({ kind: 'ready' }, view({ extraTabs: undefined }))}
        memory={left}
      />,
    );
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual(['Overview']);
    expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true');
    expect(left.written).toEqual([]);
  });

  it('draws nothing for an extra tab that has no content, and no tab with nothing behind it', () => {
    render(
      <DetailPage
        definition={definition}
        params={params}
        source={source(
          { kind: 'ready' },
          view({
            tabs: { overview: view().tabs.overview as NonNullable<DetailView['tabs']['overview']> },
          }),
        )}
        memory={memory()}
      />,
    );

    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual(['Overview']);
  });
});
