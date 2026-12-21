import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { DetailPageDefinition, DetailSection, DetailSource, DetailView } from '@omniviewdev/runtime/ui/pages/v1';
import { StagedPageContext } from '../shell/tabs/settle';
import { DetailPage } from './DetailPage';

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view, and it has no canvas to measure text on.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 1117 : 0;
} });

// A section is the plugin's data and the plugin's cells, and an Overview is the aggregate of independent reads: one section that cannot be drawn is that section's failure, said in its own card, and the page's header and every
// other section stay (S2 of the review of HM3b). The page is plugin-agnostic, so the tests are too: an invented widget in an invented bay.

const definition: DetailPageDefinition = {
  kind: 'Widget',
  tile: { icon: 'box' },
  identity: { name: 'name' },
  tabs: [{ id: 'overview', label: 'Overview' }],
};

type Bay = { readonly key: string; readonly name: string };
const BAYS: readonly Bay[] = [
  { key: 'b1', name: 'north bay' },
  { key: 'b2', name: 'south bay' },
];

/** What the cell of the Bays table does: it throws while the test says the plugin's code is broken. */
const plugin = { broken: true };

const columns = [
  {
    id: 'name',
    header: 'Name',
    fit: 'flex' as const,
    width: 160,
    text: (row: Bay) => row.name,
    cell: (row: Bay) => {
      if (plugin.broken) {
        throw new Error('SECRET the cell of the plugin');
      }

      return row.name;
    },
  },
];

const bays: DetailSection = { id: 'bays', kind: 'table', title: 'Bays', columns, rows: BAYS, getRowKey: (row: Bay) => row.key };
const details: DetailSection = { id: 'details', kind: 'kv', title: 'Details', rows: [{ label: 'Site', value: 'north' }] };
const recent: DetailSection = { id: 'recent', kind: 'list', title: 'Recent', rows: [{ id: 'moved', title: 'lathe-4 was moved', detail: 'Two days ago', meta: '2' }] };

const viewOf = (sections: readonly DetailSection[]): DetailView => ({
  state: { role: 'running', label: 'Running' },
  tabs: { overview: { kind: 'overview', sections } },
});

const sourceOf = (sections: readonly DetailSection[]): DetailSource => ({ state: { kind: 'ready' }, view: viewOf(sections), refreshing: false, refresh: async () => undefined });

const page = (sections: readonly DetailSection[]) => <DetailPage definition={definition} params={{ name: 'lathe-4' }} source={sourceOf(sections)} />;

const section = (id: string): HTMLElement => {
  const found = document.querySelector<HTMLElement>(`[data-detail-section="${id}"]`);
  if (found === null) {
    throw new Error(`the page draws no section "${id}"`);
  }

  return found;
};

/** What stays when one section cannot be drawn: the header, and each section that was fine, drawn. */
function expectTheRestStays(): void {
  expect(screen.getByRole('heading', { level: 1, name: 'lathe-4' })).toBeInTheDocument();
  expect(within(section('details')).getByText('north')).toBeInTheDocument();
  expect(within(section('recent')).getByRole('list', { name: 'Recent' })).toHaveTextContent('lathe-4 was moved');
}

beforeEach(() => {
  plugin.broken = true;
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

it('mounts the latest overview table only when its page enters the final layout', () => {
  plugin.broken = false;
  const draw = (staged: boolean, rows: readonly Bay[]) => (
    <StagedPageContext value={staged}>{page([{ ...bays, rows }])}</StagedPageContext>
  );
  const view = render(draw(true, BAYS));
  const header = screen.getByRole('heading', { level: 1, name: 'lathe-4' });
  expect(document.querySelector('table')).toBeNull();

  view.rerender(draw(false, BAYS.slice(1)));
  expect(header).toBeInTheDocument();
  expect(within(section('bays')).getByText('south bay')).toBeInTheDocument();
  expect(screen.queryByText('north bay')).toBeNull();
});

describe('the count of a section', () => {
  it('is the kit\'s count box beside the title and not a word of the heading, and a section without one draws none', () => {
    render(page([{ ...details, count: 7 }, recent]));

    expect(section('details').querySelector('[data-ov-part="count-box"]')).toHaveTextContent('7');
    expect(section('details').querySelector('[data-ov-part="meta"]')).toBeNull();
    expect(section('recent').querySelector('[data-ov-part="count-box"]')).toBeNull();
  });
});

describe('the figures of an Overview (pages-summary)', () => {
  const totals: DetailSection = {
    id: 'totals',
    kind: 'stats',
    title: 'Capacity',
    priority: 0,
    columns: 3,
    items: [{ label: 'Bays', value: 12 }, { label: 'In use', value: '75%', tone: 'warning' }, { label: 'Free slots', value: null, note: 'not reported' }],
  };
  const spread: DetailSection = {
    id: 'spread',
    kind: 'bar',
    title: 'Spread',
    placement: 'aside',
    parts: [
      { label: 'north', value: 7, tone: 'blue' },
      { label: 'south', value: 5, tone: 'purple' },
    ],
  };

  it('draws a stats section as the kit\'s stat strip in its card, named by its title, a missing value as the dash and never a zero', () => {
    render(page([details, totals]));

    const strip = within(section('totals')).getByRole('group', { name: 'Capacity' });
    expect(within(section('totals')).getByRole('heading', { level: 2, name: 'Capacity' })).toBeInTheDocument();
    expect(strip).toHaveAttribute('data-ov-columns', '3');
    expect([...strip.querySelectorAll('[data-ov-part="stat"]')].map((stat) => stat.textContent)).toEqual(['Bays12', 'In use75%', 'Free slots—not reported']);
    expect(within(strip).getByRole('img', { name: 'No free slots' })).toBeInTheDocument();
    // First in the main column: its priority is the lowest.
    expect([...document.querySelectorAll('[data-detail-part="overview"] [data-detail-section]')].map((card) => card.getAttribute('data-detail-section'))).toEqual(['totals', 'details']);
  });

  it('draws a bar section as the kit\'s stack bar with its key, in the aside it asks for, named by its title unless it has a label of its own', () => {
    const { rerender } = render(page([details, spread]));

    const card = section('spread');
    expect(card.closest('[data-detail-part="aside"]')).not.toBeNull();
    expect(within(card).getByRole('img', { name: 'Spread: north 7 (58%); south 5 (42%)' })).toBeInTheDocument();
    expect(within(card).getAllByRole('listitem').map((item) => item.textContent)).toEqual(['north7', 'south5']);

    rerender(page([details, { ...spread, label: 'Bays by site', legend: 'column' }]));
    expect(within(section('spread')).getByRole('img', { name: /^Bays by site: / })).toBeInTheDocument();
    expect(within(section('spread')).getByRole('list')).toHaveAttribute('data-ov-layout', 'column');
  });

  it('leaves out a stats section with no values and a bar section with no parts, as it leaves out any section with nothing to say', () => {
    render(page([details, { ...totals, items: [] }, { ...spread, parts: [] }]));

    expect(document.querySelectorAll('[data-detail-section]')).toHaveLength(1);
  });
});

describe('the charts of an Overview (kit wave B)', () => {
  const start = Date.UTC(2026, 11, 14, 0, 0);
  const trend: DetailSection = {
    id: 'trend',
    kind: 'chart',
    title: 'Throughput',
    format: (value) => `${String(value)} MB/s`,
    series: [{ id: 'out', label: 'Out', tone: 'blue', area: true, points: [{ timeMs: start, value: 2 }, { timeMs: start + 3_600_000, value: null }, { timeMs: start + 7_200_000, value: 4 }] }],
  };
  const health: DetailSection = {
    id: 'health',
    kind: 'donut',
    title: 'Health',
    placement: 'aside',
    center: '18/22',
    centerNote: 'healthy',
    parts: [
      { label: 'Healthy', value: 18, tone: 'success' },
      { label: 'Unhealthy', value: 4, tone: 'error' },
    ],
  };

  it('draws a chart section as the kit\'s line chart in its card, named by its title unless it has a label of its own, and keeps a gap', () => {
    const { rerender } = render(page([details, trend]));

    const card = section('trend');
    expect(within(card).getByRole('img', { name: 'Throughput: Out latest 4 MB/s, lowest 2 MB/s, highest 4 MB/s' })).toBeInTheDocument();
    expect(card.querySelector('[data-ov-part="line"]')?.getAttribute('d')?.match(/M/g)).toHaveLength(2);

    rerender(page([details, { ...trend, label: 'Egress, last 2 hours' }]));
    expect(within(section('trend')).getByRole('img', { name: /^Egress, last 2 hours: / })).toBeInTheDocument();
  });

  it('draws a donut section as the kit\'s donut with its key beside it, in the aside it asks for', () => {
    render(page([details, health]));

    const card = section('health');
    expect(card.closest('[data-detail-part="aside"]')).not.toBeNull();
    expect(within(card).getByRole('img', { name: 'Health, 18/22 healthy: Healthy 18 (82%); Unhealthy 4 (18%)' })).toBeInTheDocument();
    expect(within(card).getByRole('list')).toHaveAttribute('data-ov-layout', 'column');
  });

  it('leaves out a chart section with no series and a donut section with no parts', () => {
    render(page([details, { ...trend, series: [] }, { ...health, parts: [] }]));

    expect(document.querySelectorAll('[data-detail-section]')).toHaveLength(1);
  });
});

describe('a section whose cell throws', () => {
  it('says that it failed in its own card, in the page\'s words and none of the plugin\'s, and the header and the other sections stay', () => {
    render(page([details, bays, recent]));

    expectTheRestStays();
    const card = within(section('bays'));
    expect(card.getByRole('heading', { level: 2, name: 'Bays' })).toBeInTheDocument();
    expect(card.getByRole('alert')).toHaveTextContent('Bays failed to display.');
    expect(card.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    // Only that card says it failed: nothing else on the page is an alert, and the plugin's own words stay in the log.
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    expect(document.body.textContent).not.toContain('SECRET');
    expect(console.error).toHaveBeenCalledWith('[placements] section bays failed to render', expect.any(Error), expect.any(String));
  });

  it('is in its column and in its place among the sections, as the one it stands for was', () => {
    render(page([details, { ...bays, priority: 10 }, recent]));

    expect([...document.querySelectorAll('[data-detail-section]')].map((card) => card.getAttribute('data-detail-section'))).toEqual(['bays', 'details', 'recent']);
  });

  it('draws it again on Retry once what threw works, and draws no other section again', () => {
    render(page([details, bays, recent]));
    const kept = section('details');
    expect(screen.getByRole('alert')).toBeInTheDocument();

    plugin.broken = false;
    fireEvent.click(within(section('bays')).getByRole('button', { name: 'Retry' }));

    expect(screen.queryByRole('alert')).toBeNull();
    expect(within(section('bays')).getByRole('region', { name: 'Bays' })).toHaveTextContent('south bay');
    expectTheRestStays();
    expect(section('details')).toBe(kept);
  });

  it('says it again, and offers Retry again, when Retry finds the cell still throwing', () => {
    render(page([details, bays, recent]));

    fireEvent.click(within(section('bays')).getByRole('button', { name: 'Retry' }));

    expect(within(section('bays')).getByRole('alert')).toHaveTextContent('Bays failed to display.');
    expect(within(section('bays')).getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    expectTheRestStays();
  });

  it('tries again by itself when the plugin gives the section anew: a read that works after one that did not needs no press', () => {
    const { rerender } = render(page([details, bays, recent]));
    expect(screen.getByRole('alert')).toBeInTheDocument();

    plugin.broken = false;
    rerender(page([details, { ...bays }, recent]));

    expect(screen.queryByRole('alert')).toBeNull();
    expect(within(section('bays')).getByRole('region', { name: 'Bays' })).toHaveTextContent('north bay');
  });

  it('keeps saying it while the plugin gives the section anew and it still throws, and logs each failure', () => {
    const { rerender } = render(page([details, bays, recent]));

    rerender(page([details, { ...bays }, recent]));

    expect(within(section('bays')).getByRole('alert')).toHaveTextContent('Bays failed to display.');
    expectTheRestStays();
    expect(vi.mocked(console.error).mock.calls.filter(([said]) => said === '[placements] section bays failed to render')).toHaveLength(2);
  });

  it('says it in the aside when the section it stands for was there, and the main column stays', () => {
    render(page([details, { id: 'broken', kind: 'list', title: 'Broken', placement: 'aside', rows: undefined } as unknown as DetailSection, recent]));

    const aside = within(screen.getByRole('group', { name: 'Side sections' }));
    expect(aside.getByRole('alert')).toHaveTextContent('Broken failed to display.');
    expectTheRestStays();
  });
});

describe('a section whose data is not what its kind says', () => {
  const malformed: ReadonlyArray<readonly [string, DetailSection]> = [
    ['a key-value section with no rows', { id: 'broken', kind: 'kv', title: 'Broken', rows: undefined } as unknown as DetailSection],
    ['a table with no rows', { id: 'broken', kind: 'table', title: 'Broken', columns, rows: undefined, getRowKey: (row: Bay) => row.key } as unknown as DetailSection],
    ['a list with no rows', { id: 'broken', kind: 'list', title: 'Broken', rows: undefined } as unknown as DetailSection],
    ['a list whose rows are not a list', { id: 'broken', kind: 'list', title: 'Broken', rows: { length: 1 } } as unknown as DetailSection],
    ['a tags section with no items', { id: 'broken', kind: 'tags', title: 'Broken', items: undefined } as unknown as DetailSection],
    ['a stats section whose values are not a list', { id: 'broken', kind: 'stats', title: 'Broken', items: { length: 1 } } as unknown as DetailSection],
    ['a bar section with no parts', { id: 'broken', kind: 'bar', title: 'Broken', parts: undefined } as unknown as DetailSection],
    ['a chart section whose series are not a list', { id: 'broken', kind: 'chart', title: 'Broken', series: { length: 1 } } as unknown as DetailSection],
    ['a donut section with no parts', { id: 'broken', kind: 'donut', title: 'Broken', parts: undefined } as unknown as DetailSection],
  ];

  it.each(malformed)('says that %s failed in its own card, and the header and the other sections stay', (_name, broken) => {
    render(page([details, broken, recent]));

    expectTheRestStays();
    const card = within(section('broken'));
    expect(card.getByRole('heading', { level: 2, name: 'Broken' })).toBeInTheDocument();
    expect(card.getByRole('alert')).toHaveTextContent('Broken failed to display.');
    expect(card.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    expect(screen.getAllByRole('alert')).toHaveLength(1);
  });

  it('says it failed in words of the page\'s own when its title is not text, and does not draw the title', () => {
    render(page([details, { id: 'broken', kind: 'list', title: { secret: true }, rows: [{ id: 'one', title: 'x' }] } as unknown as DetailSection, recent]));

    expectTheRestStays();
    expect(within(section('broken')).getByRole('alert')).toHaveTextContent('This section failed to display.');
  });

  it('leaves out what is no section at all, as it leaves out a kind it does not know, and draws the others', () => {
    render(page([details, null, undefined, 7, { id: 'map', kind: 'map', title: 'Map' }, recent] as unknown as readonly DetailSection[]));

    expectTheRestStays();
    expect(document.querySelectorAll('[data-detail-section]')).toHaveLength(2);
    expect(screen.queryByRole('alert')).toBeNull();
  });
});
