// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import type {
  DetailPageDefinition,
  DetailSection,
  DetailSource,
} from '@omniviewdev/runtime/ui/pages/v1';
import { DetailPage } from './DetailPage';

const definition: DetailPageDefinition = {
  kind: 'Widget',
  tile: { icon: 'box' },
  identity: { name: 'name' },
  tabs: [{ id: 'overview', label: 'Overview' }],
};
const chart = (over: Partial<Extract<DetailSection, { kind: 'chart' }>>): DetailSection => ({
  id: 'history',
  kind: 'chart',
  title: 'CPU, last hour',
  series: [],
  ...over,
});
const source = (section: DetailSection): DetailSource => ({
  state: { kind: 'ready' },
  view: {
    state: { role: 'running', label: 'Running' },
    tabs: { overview: { kind: 'overview', sections: [section] } },
  },
  refreshing: false,
  refresh: async () => undefined,
});

const page = (section: DetailSection, gap = true) =>
  render(
    <DetailPage
      definition={definition}
      params={{ name: 'lathe-4' }}
      source={source(section)}
      gap={gap ? () => <p>the way in</p> : undefined}
    />,
  );

const unread = {
  id: 'cpu',
  label: 'CPU',
  tone: 'info' as const,
  points: [{ timeMs: 1_000, value: null }],
};

afterEach(cleanup);

describe('a chart that says it needs a source', () => {
  it('has the host draw in its place while it has no reading, also with no series at all', () => {
    page(chart({ needsSource: 'metrics' }));
    expect(screen.getByText('the way in')).toBeTruthy();
    cleanup();

    page(chart({ needsSource: 'metrics', series: [unread] }));
    expect(screen.getByText('the way in')).toBeTruthy();
    expect(screen.queryByRole('radio', { name: 'Table' })).toBeNull();
  });

  // The way in is loaded after the card is first drawn: it is told what stood there, or it could not keep that height.
  it('tells the way in that the card waited for readings, also once none are on their way', () => {
    const drawn = (section: DetailSection) => (
      <DetailPage
        definition={definition}
        params={{ name: 'lathe-4' }}
        source={source(section)}
        gap={(_section, _drawn, waited) => <p>{waited ? 'waited' : 'never waited'}</p>}
      />
    );
    const shown = render(drawn(chart({ loading: true })));
    shown.rerender(drawn(chart({ needsSource: 'metrics' })));
    expect(screen.getByText('waited')).toBeTruthy();
    cleanup();

    render(drawn(chart({ needsSource: 'metrics' })));
    expect(screen.getByText('never waited')).toBeTruthy();
  });

  it('has the host draw in its place while its readings are on their way, also with no series at all', () => {
    page(chart({ loading: true }));
    expect(screen.getByText('the way in')).toBeTruthy();
  });

  it('is drawn as a chart once it has one, and when it says nothing of a source', () => {
    page(
      chart({
        needsSource: 'metrics',
        series: [{ ...unread, points: [{ timeMs: 1_000, value: 2 }] }],
      }),
    );
    expect(screen.queryByText('the way in')).toBeNull();
    cleanup();

    page(chart({ series: [unread] }));
    expect(screen.queryByText('the way in')).toBeNull();
    expect(screen.getByRole('radio', { name: 'Table' })).toBeTruthy();
  });

  it('is the chart with no data where the window gives no way in', () => {
    page(chart({ needsSource: 'metrics' }), false);
    expect(screen.getByRole('img', { name: /CPU, last hour/ })).toBeTruthy();
  });
});
