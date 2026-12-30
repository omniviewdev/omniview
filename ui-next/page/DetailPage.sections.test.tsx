import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useContext } from 'react';
import { LinkProvider, type Cell, type LinkHandler } from '@omniviewdev/kit';
import type {
  DetailPageDefinition,
  DetailSection,
  DetailSource,
  DetailTableColumn,
  DetailView,
} from '@omniviewdev/runtime/ui/pages/v1';
import { DetailFocus } from '../plugins/host/detail/DetailFocus';
import { createLinkHandler } from '../plugins/host/pages/links';
import type { TabsStore } from '../shell';
import { StagedPageContext } from '../shell/tabs/settle';
import { CoveredChecks } from './coveredChecks';
import { DetailPage } from './DetailPage';
// The chunks a page loads late are loaded with the file, so that their load is not on a test's clock.
import './RowNote';
import { forgetRefusals } from './sectionCells';
import { PENDING_CELL, TAGS_STATE, UNSHOWN_TAGS } from './sectionClip';
import { SECTION_LIMITS } from './sectionLimits';

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view, and it has no canvas to measure text on.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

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

/** What the key of a row of the Bays table does: it throws while the test says the plugin's code is broken (a failure of the section, which is its boundary's). A cell that throws is the cell's. */
const plugin = { broken: true };

const columns: ReadonlyArray<DetailTableColumn<Bay>> = [
  { id: 'name', header: 'Name', cell: (row) => ({ kind: 'text', text: row.name }) },
];

const text = (words: string): Cell => ({ kind: 'text', text: words });

const bayKey = (row: Bay): string => {
  if (plugin.broken) {
    throw new Error('SECRET the key of the plugin');
  }

  return row.key;
};

const bays: DetailSection = {
  id: 'bays',
  kind: 'table',
  title: 'Bays',
  columns,
  rows: BAYS,
  getRowKey: bayKey,
};
const details: DetailSection = {
  id: 'details',
  kind: 'kv',
  title: 'Details',
  rows: [{ label: 'Site', cell: text('north') }],
};
const recent: DetailSection = {
  id: 'recent',
  kind: 'list',
  title: 'Recent',
  rows: [
    { id: 'moved', title: text('lathe-4 was moved'), detail: 'Two days ago', meta: text('2') },
  ],
};

const viewOf = (sections: readonly DetailSection[], layer?: DetailView['layer']): DetailView => ({
  state: { role: 'running', label: 'Running' },
  ...(layer === undefined ? {} : { layer }),
  tabs: { overview: { kind: 'overview', sections } },
});

const sourceOf = (
  sections: readonly DetailSection[],
  layer?: DetailView['layer'],
): DetailSource => ({
  state: { kind: 'ready' },
  view: viewOf(sections, layer),
  refreshing: false,
  refresh: async () => undefined,
});

const page = (sections: readonly DetailSection[], layer?: DetailView['layer']) => (
  <DetailPage
    definition={definition}
    params={{ name: 'lathe-4' }}
    source={sourceOf(sections, layer)}
  />
);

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
  expect(within(section('recent')).getByRole('list', { name: 'Recent' })).toHaveTextContent(
    'lathe-4 was moved',
  );
}

beforeEach(() => {
  forgetRefusals();
  plugin.broken = true;
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

type Refused = { readonly refusal: string; readonly value: unknown };

/** The first value of the runtime's golden corpus of refused cells for each code: what a plugin could send that the host must not draw. */
function refusedCells(): ReadonlyMap<string, unknown> {
  const where = join(
    dirname(fileURLToPath(import.meta.url)),
    '../../packages/omniviewdev-runtime/src/ui/contract/cell-corpus/invalid',
  );
  const first = new Map<string, unknown>();
  for (const file of readdirSync(where)
    .filter((name) => name.endsWith('.json'))
    .sort()) {
    const { refusal, value } = JSON.parse(readFileSync(join(where, file), 'utf8')) as Refused;
    if (!first.has(refusal)) {
      first.set(refusal, value);
    }
  }

  return first;
}

const REFUSED = refusedCells();

describe('the cells of a section', () => {
  it('draws a key-value row, a list row and a table cell through the vocabulary, each as the kit draws that kind', () => {
    plugin.broken = false;
    const ok: DetailSection = {
      id: 'states',
      kind: 'kv',
      title: 'States',
      rows: [
        { label: 'Health', cell: { kind: 'status', label: 'Degraded', role: 'attention' } },
        { label: 'Serial', cell: { kind: 'text', text: 'LX-0042', code: true } },
        { label: 'Quota', cell: { kind: 'quantity', value: 1_572_864, unit: 'bytes' } },
        { label: 'Spare', cell: { kind: 'none' } },
      ],
    };
    render(page([ok, bays, recent]));

    const states = within(section('states'));
    expect(states.getByText('Degraded')).toBeInTheDocument();
    expect(states.getByText('LX-0042')).toBeInTheDocument();
    expect(states.getByText('2 MiB')).toBeInTheDocument();
    expect(states.getByRole('img', { name: 'Not applicable' })).toBeInTheDocument();
    expect(within(section('bays')).getByText('north bay')).toBeInTheDocument();
    expect(within(section('recent')).getByRole('list', { name: 'Recent' })).toHaveTextContent(
      'lathe-4 was moved',
    );
    expect(within(section('recent')).getByText('2')).toBeInTheDocument();
  });

  it("draws the text of a key-value row as the row's own words, which wrap in their column, and not as the cell's one clipped line; its tip and code face stay", () => {
    plugin.broken = false;
    const long = 'RollingUpdate · surge 25% · unavailable 25%';
    const words: DetailSection = {
      id: 'words',
      kind: 'kv',
      title: 'Words',
      rows: [
        { label: 'Strategy', cell: text(long) },
        {
          label: 'Selector',
          cell: { kind: 'text', text: 'app=orders-api', code: true, tip: 'the selector' },
        },
      ],
    };
    render(page([words]));

    const [strategy, selector] = [...section('words').querySelectorAll('[data-ov-part="value"]')];
    expect(strategy?.children).toHaveLength(0);
    expect(strategy).toHaveTextContent(long);
    expect(selector?.querySelector('[data-ov-tip="the selector"]')).toHaveTextContent(
      'app=orders-api',
    );
  });

  it.each([...REFUSED])(
    'draws a value the host refuses (%s) as the dash and logs its code and nothing the plugin sent, and the rest of the section stays',
    (code, value) => {
      plugin.broken = false;
      vi.spyOn(console, 'warn').mockImplementation(() => undefined);
      const bad = {
        kind: 'kv',
        id: 'bad',
        title: 'Bad',
        rows: [
          { label: 'Site', cell: text('north') },
          { label: 'Shaft', cell: value },
        ],
      } as unknown as DetailSection;
      const table = {
        ...bays,
        id: 'table',
        columns: [
          {
            id: 'name',
            header: 'Name',
            cell: (row: Bay) => (row.key === 'b1' ? value : text(row.name)),
          },
        ],
      } as unknown as DetailSection;
      const list = {
        id: 'list',
        kind: 'list',
        title: 'List',
        rows: [
          { id: 'one', title: text('one'), meta: value },
          { id: 'two', title: value },
        ],
      } as unknown as DetailSection;
      render(page([bad, table, list]));

      expect(within(section('bad')).getByText('north')).toBeInTheDocument();
      expect(within(section('bad')).getByRole('img', { name: 'No shaft' })).toBeInTheDocument();
      expect(within(section('table')).getByText('south bay')).toBeInTheDocument();
      expect(within(section('table')).getAllByRole('img', { name: 'No name' })).toHaveLength(1);
      expect(within(section('list')).getAllByRole('img', { name: 'No value' })).toHaveLength(1);
      expect(within(section('list')).getAllByRole('img', { name: 'No title' })).toHaveLength(1);
      expect(screen.queryByRole('alert')).toBeNull();
      const said = vi.mocked(console.warn).mock.calls.map((call) => call.join(' '));
      expect(said.length).toBeGreaterThan(0);
      expect(
        said.every((line) => line.includes(`refused: ${code}`) && !line.includes('SECRET')),
      ).toBe(true);
    },
  );

  it('logs the refusal of a cell once while the plugin keeps giving the same one, and again for another', () => {
    plugin.broken = false;
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const wrong = { kind: 'age' };
    const view = (cell: unknown): DetailSection =>
      ({
        id: 'bad',
        kind: 'kv',
        title: 'Bad',
        rows: [{ label: 'Site', cell }],
      }) as unknown as DetailSection;
    const { rerender } = render(page([view(wrong)]));

    rerender(page([view(wrong)]));
    expect(warn).toHaveBeenCalledTimes(1);

    rerender(page([view({ kind: 'nothing' })]));
    expect(warn).toHaveBeenCalledTimes(2);
  });
});

describe('admission is complete and inert', () => {
  const warned = (): string[] => vi.mocked(console.warn).mock.calls.map((call) => call.join(' '));
  const kv = (id: string, cell: unknown): DetailSection =>
    ({ id, kind: 'kv', title: 'T', rows: [{ label: 'Site', cell }] }) as unknown as DetailSection;

  it('logs the code of a refusal and nothing else: not the id of the section, not what the plugin sent', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    render(page([kv('SECRET-section-id', { kind: 'age', at: 'SECRET-value' })]));

    expect(vi.mocked(console.warn).mock.calls).toEqual([
      ['[detail] a cell of a key-value section was refused: field'],
    ]);
  });

  it('logs once for each kind of section and code, however many cells or sections are refused', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    render(
      page([
        kv('a', { kind: 'age' }),
        kv('b', { kind: 'age' }),
        kv('c', { kind: 'text', text: 1 }),
        kv('d', { kind: 'nothing' }),
        {
          id: 'recent',
          kind: 'list',
          title: 'Recent',
          rows: [{ id: 'x', title: { kind: 'age' } }],
        } as unknown as DetailSection,
      ]),
    );

    expect(warned().sort()).toEqual([
      '[detail] a cell of a key-value section was refused: field',
      '[detail] a cell of a key-value section was refused: kind',
      '[detail] a cell of a list section was refused: field',
    ]);
  });

  it('draws the dash for the label of a pair and leaves out the detail of a row when they are not plain text, and never draws a node it is given', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const node = <b data-testid="node">SECRET node</b>;
    const wrongLabel = {
      id: 'k',
      kind: 'kv',
      title: 'K',
      rows: [{ label: node, cell: text('north') }],
    } as unknown as DetailSection;
    const wrongDetail = {
      id: 'l',
      kind: 'list',
      title: 'L',
      rows: [
        { id: 'one', title: text('one'), detail: node },
        { id: 'two', title: text('two'), detail: 'a plain line' },
      ],
    } as unknown as DetailSection;
    render(page([wrongLabel, wrongDetail]));

    expect(screen.queryByTestId('node')).toBeNull();
    expect(within(section('k')).getByText('north')).toBeInTheDocument();
    expect(within(section('k')).getByText('—')).toBeInTheDocument();
    expect(within(section('l')).getByText('one')).toBeInTheDocument();
    expect(within(section('l')).getByText('two')).toBeInTheDocument();
    expect(section('l')).toHaveTextContent('a plain line');
    expect(warned().sort()).toEqual([
      '[detail] a cell of a key-value section was refused: field',
      '[detail] a cell of a list section was refused: field',
    ]);
  });

  it('draws the cell it admitted, whatever the plugin does to its object afterwards, and reads no getter and no member that is not enumerable', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const given: { kind: string; text: unknown; tip?: string } = { kind: 'text', text: 'north' };
    const reads = vi.fn(() => 'SECRET');
    const getter: Record<string, unknown> = { kind: 'text' };
    Object.defineProperty(getter, 'text', { enumerable: true, get: reads });
    const hidden = { kind: 'text', text: 'quiet' };
    Object.defineProperty(hidden, 'tip', { enumerable: false, value: 'SECRET tip' });
    const rows = [
      { label: 'Site', cell: given },
      { label: 'Shaft', cell: getter },
      { label: 'Quiet', cell: hidden },
    ];
    const make = (): DetailSection =>
      ({ id: 'kv', kind: 'kv', title: 'T', rows }) as unknown as DetailSection;
    const { rerender } = render(page([make()]));

    given.text = <i data-testid="swapped">SECRET</i>;
    rerender(page([make()]));

    expect(within(section('kv')).getByText('north')).toBeInTheDocument();
    expect(screen.queryByTestId('swapped')).toBeNull();
    expect(reads).not.toHaveBeenCalled();
    expect(within(section('kv')).getByRole('img', { name: 'No shaft' })).toBeInTheDocument();
    expect(section('kv').querySelector('[data-ov-tip="SECRET tip"]')).toBeNull();
    expect(within(section('kv')).getByText('quiet')).toBeInTheDocument();
  });

  it('draws no more than the limits allow of a section whatever it is given, and says in a fixed line how many it left out', () => {
    plugin.broken = false;
    const many = (n: number) => Array.from({ length: n }, (_, i) => i);
    const pairs: DetailSection = {
      id: 'pairs',
      kind: 'kv',
      title: 'Pairs',
      rows: many(500).map((i) => ({ label: `k${String(i)}`, cell: text('v') })),
    };
    const items: DetailSection = {
      id: 'items',
      kind: 'list',
      title: 'Items',
      rows: many(1000).map((i) => ({ id: `r${String(i)}`, title: text('t') })),
    };
    const wide: DetailSection = {
      id: 'wide',
      kind: 'table',
      title: 'Wide',
      columns: many(40).map((i) => ({
        id: `c${String(i)}`,
        header: `C${String(i)}`,
        cell: () => text('x'),
      })),
      rows: many(2000),
      getRowKey: (row: number) => String(row),
    };
    render(page([pairs, items, wide]));

    expect(section('pairs').querySelectorAll('[data-ov-part="row"]')).toHaveLength(128);
    expect(section('pairs')).toHaveTextContent('372 more not shown');
    expect(section('items').querySelectorAll('li')).toHaveLength(200);
    expect(section('items')).toHaveTextContent('800 more not shown');
    expect(section('wide').querySelectorAll('[role="columnheader"]').length).toBeLessThanOrEqual(
      24,
    );
    expect(section('wide')).toHaveTextContent(/more not shown/);
  });

  it('draws the first sections of a view and no more than the limit of them', () => {
    plugin.broken = false;
    const sections = Array.from({ length: 100 }, (_, i): DetailSection => ({
      id: `s${String(i)}`,
      kind: 'kv',
      title: `S${String(i)}`,
      rows: [{ label: 'A', cell: text('b') }],
    }));
    render(page(sections));

    expect(document.querySelectorAll('[data-detail-section]')).toHaveLength(64);
    expect(document.querySelector('[data-detail-section="s63"]')).not.toBeNull();
    expect(document.querySelector('[data-detail-section="s64"]')).toBeNull();
  });

  it('shares what a view may draw among its sections: the cells of the first sections are drawn, the rest are left out whole', () => {
    plugin.broken = false;
    const table = (id: string): DetailSection => ({
      id,
      kind: 'table',
      title: id,
      columns: Array.from({ length: 20 }, (_, i) => ({
        id: `c${String(i)}`,
        header: `C${String(i)}`,
        cell: () => text('x'),
      })),
      rows: Array.from({ length: 400 }, (_, i) => i),
      getRowKey: (row: number) => String(row),
    });
    render(page([table('t1'), table('t2'), table('t3')]));

    expect(section('t1')).not.toHaveTextContent(/more not shown/);
    expect(section('t2')).toHaveTextContent('300 more not shown');
    expect(document.querySelector('[data-detail-section="t3"]')).toBeNull();
  });
});

describe('rows whose ids have one long beginning', () => {
  // A history key names the provider, the authority and the type before the object's own name: siblings differ only past 128 units.
  const key =
    '["omniview.address.v1","plant","local:0b9c1f6e-2f4a-4f0e-9a57-5d1d1c0a7b11","plant/lathes",[["bay","the-north-bay-of-hall-two"]],';
  const list = (names: readonly string[], note?: string): DetailSection => ({
    id: 'used',
    kind: 'list',
    title: 'Used by',
    rows: [
      ...(note === undefined ? [] : [{ id: 'incomplete', title: text(note) }]),
      ...names.map((name) => ({ id: `${key}"${name}"]`, title: text(name) })),
    ],
  });
  const titles = () =>
    within(section('used'))
      .getAllByRole('listitem')
      .map((row) => row.textContent);

  it('shows the rows of the newer answer and none of the older', () => {
    const many = [
      'lathe-1',
      'lathe-2',
      'press-1',
      'press-2',
      'press-3',
      'press-4',
      'press-5',
      'saw-1',
    ];
    const few = ['lathe-1', 'saw-1'];
    // A first, partial answer leads with a note that the whole one does not have, so no row keeps its place.
    const { rerender } = render(page([list(many, 'More may use this')]));
    expect(titles()).toEqual(['More may use this', ...many]);

    rerender(page([list(few)]));
    expect(titles()).toEqual(few);

    rerender(page([list(many)]));
    expect(titles()).toEqual(many);
  });
});

describe('a long text', () => {
  const image = `registry.example.io/orders/orders-api@sha256:${'0123456789abcdef'.repeat(4)}`;

  it('is drawn whole in a pair, a list title and a table cell: an image reference of 160 units is not a dash, and its whole is in the tip', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const long = `${image}:${'t'.repeat(160 - image.length - 1)}`;
    expect(long).toHaveLength(160);
    const pair: DetailSection = {
      id: 'pair',
      kind: 'kv',
      title: 'Pair',
      rows: [{ label: 'Image', cell: { kind: 'text', text: long, code: true } }],
    };
    const row: DetailSection = {
      id: 'row',
      kind: 'list',
      title: 'Row',
      rows: [{ id: 'one', title: { kind: 'text', text: long } }],
    };
    const cells: DetailSection = {
      id: 'cells',
      kind: 'table',
      title: 'Cells',
      columns: [
        { id: 'image', header: 'Image', cell: () => ({ kind: 'text', text: long, code: true }) },
      ],
      rows: BAYS,
      getRowKey: (bay: Bay) => bay.key,
    };
    render(page([pair, row, cells]));

    expect(within(section('pair')).getByText(long)).toBeInTheDocument();
    expect(section('row')).toHaveTextContent(long);
    expect(section('cells').querySelector(`[data-ov-tip="${long}"]`)).not.toBeNull();
    expect(screen.queryByRole('img', { name: /No / })).toBeNull();
    expect(console.warn).not.toHaveBeenCalled();
  });

  it('is clipped over 512 units, with the mark in the last place: drawn, never refused, and nothing is logged', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const long = `${'x'.repeat(599)}!`;
    const pair: DetailSection = {
      id: 'pair',
      kind: 'kv',
      title: 'Pair',
      rows: [{ label: 'Message', cell: { kind: 'text', text: long } }],
    };
    const row: DetailSection = {
      id: 'row',
      kind: 'list',
      title: 'Row',
      rows: [{ id: 'one', title: { kind: 'text', text: long }, meta: { kind: 'ref', text: long } }],
    };
    const cells: DetailSection = {
      id: 'cells',
      kind: 'table',
      title: 'Cells',
      columns: [{ id: 'm', header: 'M', cell: () => ({ kind: 'text', text: long }) }],
      rows: BAYS,
      getRowKey: (bay: Bay) => bay.key,
    };
    render(page([pair, row, cells]));

    const clipped = `${'x'.repeat(511)}…`;
    expect(within(section('pair')).getByText(clipped)).toBeInTheDocument();
    expect(section('row')).toHaveTextContent(clipped);
    expect(section('cells').querySelector(`[data-ov-full="${clipped}"]`)).not.toBeNull();
    expect(screen.queryByRole('img', { name: /^No / })).toBeNull();
    expect(console.warn).not.toHaveBeenCalled();
  });

  it('opens the whole words of a list row that has a note, keeps the row one line, and copies them', async () => {
    const writeText = vi.fn(async () => undefined);
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    const note = `${'the valve does not answer. '.repeat(40)}end`;
    const listed: DetailSection = {
      id: 'conditions',
      kind: 'list',
      title: 'Conditions',
      rows: [
        {
          id: 'one',
          lead: { kind: 'status', label: 'Settled', role: 'attention' },
          title: { kind: 'text', text: 'False \u00b7 Stuck' },
          meta: { kind: 'age', at: Date.parse('2026-11-17T02:09:00Z') },
          tip: note,
          note,
        },
      ],
    };
    render(page([listed]));

    const row = within(section('conditions')).getByRole('button', { name: /Settled/ });
    expect(section('conditions').querySelector('[data-ov-part="detail"]')).toBeNull();
    fireEvent.click(row);
    // jsdom's own style sheet hides an element with `popover`, open or not, so the card is found by what it is and not by its role.
    const card = document.querySelector<HTMLElement>('[role="dialog"][aria-label="Settled"]')!;
    // The card is its own chunk: wait for it, however long a busy machine takes to load it.
    await vi.waitFor(() => {
      expect(card.querySelector('[data-ov-selectable]')).toHaveTextContent(note);
    });
    const button = () => card.querySelector<HTMLButtonElement>('button')!;
    expect(button()).toHaveTextContent('Copy');
    fireEvent.click(button());
    await vi.waitFor(() => {
      expect(button()).toHaveTextContent('Copied');
    });
    expect(writeText).toHaveBeenCalledWith(
      `Settled\nFalse \u00b7 Stuck\n2026-11-17T02:09:00.000Z\n${note}`,
    );
  });

  it('draws the short words of a list heading after its count', () => {
    const listed: DetailSection = {
      id: 'conditions',
      kind: 'list',
      title: 'Conditions',
      count: 6,
      meta: '2 not OK',
      rows: [{ id: 'one', title: { kind: 'text', text: 'Ready' } }],
    };
    render(page([listed]));
    expect(section('conditions').querySelector('[data-ov-part="meta"]')).toHaveTextContent(
      '2 not OK',
    );
  });

  it('keeps the status and its word when only its tip is over the limit, and clips the tip', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const conditions: DetailSection = {
      id: 'conditions',
      kind: 'table',
      title: 'Conditions',
      columns: [
        { id: 'type', header: 'Type', cell: () => text('Placed') },
        {
          id: 'status',
          header: 'Status',
          cell: () => ({
            kind: 'status',
            label: 'Unschedulable',
            role: 'error',
            tip: 'm'.repeat(600),
          }),
        },
      ],
      rows: BAYS,
      getRowKey: (bay: Bay) => bay.key,
    };
    render(page([conditions]));

    expect(section('conditions')).toHaveTextContent('Unschedulable');
    expect(
      section('conditions').querySelector('[data-ov-role="error"]')?.getAttribute('data-ov-tip'),
    ).toBe(`${'m'.repeat(511)}…`);
    expect(console.warn).not.toHaveBeenCalled();
  });

  it('clips the label of a pair over 128 units, and the detail of a row over 512', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const pair: DetailSection = {
      id: 'pair',
      kind: 'kv',
      title: 'Pair',
      rows: [{ label: 'l'.repeat(200), cell: text('north') }],
    };
    const row: DetailSection = {
      id: 'row',
      kind: 'list',
      title: 'Row',
      rows: [{ id: 'one', title: text('one'), detail: 'd'.repeat(600) }],
    };
    render(page([pair, row]));

    expect(within(section('pair')).getByText(`${'l'.repeat(127)}…`)).toBeInTheDocument();
    expect(section('row')).toHaveTextContent(`${'d'.repeat(511)}…`);
    expect(console.warn).not.toHaveBeenCalled();
  });

  it('draws the first 63 of 80 tags and says how many it left out as one more tag', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const items = Array.from({ length: 80 }, (_, i) => ({ text: `tag${String(i)}` }));
    render(
      page([
        {
          id: 'pair',
          kind: 'kv',
          title: 'Pair',
          rows: [{ label: 'Labels', cell: { kind: 'tags', items } }],
        },
      ]),
    );

    expect(section('pair')).toHaveTextContent('tag0');
    expect(console.warn).not.toHaveBeenCalled();
    expect(screen.queryByRole('img', { name: 'No labels' })).toBeNull();
  });

  it("clips one cell that two columns share for each column's own keepEnd", () => {
    plugin.broken = false;
    const shared = { kind: 'text', text: `${'p'.repeat(600)}/last-segment` } as const;
    const table: DetailSection = {
      id: 'parts',
      kind: 'table',
      title: 'Parts',
      columns: [
        { id: 'a', header: 'A', keepEnd: () => 5, cell: () => shared },
        { id: 'b', header: 'B', keepEnd: () => 12, cell: () => shared },
      ],
      rows: BAYS.slice(0, 1),
      getRowKey: (bay: Bay) => bay.key,
    };
    render(page([table]));

    const drawn = [...section('parts').querySelectorAll('[data-ov-full]')].map((each) =>
      each.getAttribute('data-ov-full'),
    );
    expect(drawn).toEqual([`${'p'.repeat(506)}…gment`, `${'p'.repeat(499)}…last-segment`]);
  });

  it('keeps the tail of a clipped text in a column that says keepEnd', () => {
    plugin.broken = false;
    const long = `${'p'.repeat(600)}/last-segment`;
    const table: DetailSection = {
      id: 'parts',
      kind: 'table',
      title: 'Parts',
      columns: [
        {
          id: 'path',
          header: 'Path',
          keepEnd: () => 8,
          cell: () => ({ kind: 'text', text: long, code: true }),
        },
      ],
      rows: BAYS,
      getRowKey: (bay: Bay) => bay.key,
    };
    render(page([table]));

    expect(section('parts').querySelector('[data-ov-full]')?.getAttribute('data-ov-full')).toBe(
      `${'p'.repeat(503)}…-segment`,
    );
  });

  it("still refuses a wrong shape, with its code: a number where a text is, a kind that is not the vocabulary's", () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const warned = (): string[] => vi.mocked(console.warn).mock.calls.map((call) => call.join(' '));
    const wrong = (cell: unknown): DetailSection =>
      ({
        id: `s${JSON.stringify(cell).length}`,
        kind: 'kv',
        title: 'T',
        rows: [{ label: 'Site', cell }],
      }) as unknown as DetailSection;
    render(
      page([wrong({ kind: 'text', text: 5 }), wrong({ kind: 'nothing', text: 'x'.repeat(600) })]),
    );

    expect(screen.getAllByRole('img', { name: 'No site' })).toHaveLength(2);
    expect(warned().sort()).toEqual([
      '[detail] a cell of a key-value section was refused: field',
      '[detail] a cell of a key-value section was refused: kind',
    ]);
  });
});

describe('the view of a page is read once, as data', () => {
  it('draws the page without a section whose kind is an accessor that throws, or is inherited, and the page and the other sections stay', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const rows = Array.from({ length: 1000 }, (_, i) => ({
      id: `r${String(i)}`,
      title: text('t'),
    }));
    const throwing = { id: 'a', title: 'A', rows } as unknown as DetailSection;
    Object.defineProperty(throwing, 'kind', {
      enumerable: true,
      get: () => {
        throw new Error('SECRET the kind of the plugin');
      },
    });
    const inherited = Object.create(
      { kind: 'list' },
      {
        id: { value: 'b', enumerable: true },
        title: { value: 'B', enumerable: true },
        rows: { value: rows, enumerable: true },
      },
    ) as DetailSection;
    render(page([details, throwing, inherited, recent]));

    expectTheRestStays();
    expect(document.querySelectorAll('[data-detail-section]')).toHaveLength(2);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(document.body.textContent).not.toContain('SECRET');
  });

  it('draws the page with no sections when the sections of an Overview are a getter that throws, or are not a list', () => {
    plugin.broken = false;
    const content = { kind: 'overview' } as unknown as Extract<
      NonNullable<DetailView['tabs'][string]>,
      { kind: 'overview' }
    >;
    Object.defineProperty(content, 'sections', {
      enumerable: true,
      get: () => {
        throw new Error('SECRET the sections of the plugin');
      },
    });
    const view: DetailView = {
      state: { role: 'running', label: 'Running' },
      tabs: { overview: content },
    };
    const { rerender } = render(
      <DetailPage
        definition={definition}
        params={{ name: 'lathe-4' }}
        source={{
          state: { kind: 'ready' },
          view,
          refreshing: false,
          refresh: async () => undefined,
        }}
      />,
    );

    expect(screen.getByRole('heading', { level: 1, name: 'lathe-4' })).toBeInTheDocument();
    expect(document.querySelectorAll('[data-detail-section]')).toHaveLength(0);

    const notAList = {
      state: { kind: 'ready' },
      view: { ...view, tabs: { overview: { kind: 'overview', sections: { length: 3 } } } },
      refreshing: false,
      refresh: async () => undefined,
    } as unknown as DetailSource;
    rerender(<DetailPage definition={definition} params={{ name: 'lathe-4' }} source={notAList} />);
    expect(screen.getByRole('heading', { level: 1, name: 'lathe-4' })).toBeInTheDocument();
  });
});

describe('what the host spends on what a plugin sends', () => {
  it('does bounded work on a cell whose shared parts repeat: a few members stand for a hundred million copies, and the cell is refused with its code', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const level = (inner: unknown) => Array.from({ length: 30 }, () => inner);
    const deep = {
      kind: 'tags',
      items: level({ text: 'a', more: level({ again: level({ and: level('leaf') }) }) }),
    };
    const reading = vi.spyOn(Object, 'getOwnPropertyDescriptor');
    render(
      page([
        {
          id: 'kv',
          kind: 'kv',
          title: 'T',
          rows: [{ label: 'Site', cell: deep }],
        } as unknown as DetailSection,
      ]),
    );
    const reads = reading.mock.calls.length;
    reading.mockRestore();

    expect(reads).toBeLessThan(20_000);
    expect(within(section('kv')).getByRole('img', { name: 'No site' })).toBeInTheDocument();
    expect(vi.mocked(console.warn).mock.calls).toEqual([
      ['[detail] a cell of a key-value section was refused: cap'],
    ]);
  });

  it('does not read a member it does not use: a getter on a section that throws leaves the page, and a section the limits cut, drawn', () => {
    plugin.broken = false;
    const many = Array.from({ length: 500 }, (_, i) => ({
      label: `k${String(i)}`,
      cell: text('v'),
    }));
    const cut = { id: 'pairs', kind: 'kv', title: 'Pairs', rows: many } as unknown as DetailSection;
    Object.defineProperty(cut, 'unused', {
      enumerable: true,
      get: () => {
        throw new Error('SECRET the getter of the plugin');
      },
    });
    render(page([details, cut, recent]));

    expectTheRestStays();
    expect(section('pairs').querySelectorAll('[data-ov-part="row"]')).toHaveLength(128);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it("fails closed on rows it cannot read: a getter that throws is that section's card, and the page and the other sections stay", () => {
    plugin.broken = false;
    const unreadable = { id: 'broken', kind: 'kv', title: 'Broken' } as unknown as DetailSection;
    Object.defineProperty(unreadable, 'rows', {
      enumerable: true,
      get: () => {
        throw new Error('SECRET the getter of the plugin');
      },
    });
    render(page([details, unreadable, recent]));

    expectTheRestStays();
    expect(within(section('broken')).getByRole('alert')).toHaveTextContent(
      'Broken failed to display.',
    );
    expect(document.body.textContent).not.toContain('SECRET');
  });

  it("draws no more than the limit of rows whose list cannot be sliced as the plugin's own array says", () => {
    plugin.broken = false;
    const rows = Array.from({ length: 500 }, (_, i) => ({
      label: `k${String(i)}`,
      cell: text('v'),
    }));
    Object.defineProperty(rows, 'slice', {
      value: () => {
        throw new Error('SECRET slice');
      },
    });
    render(
      page([
        details,
        { id: 'pairs', kind: 'kv', title: 'Pairs', rows } as unknown as DetailSection,
      ]),
    );

    expect(section('pairs').querySelectorAll('[data-ov-part="row"]')).toHaveLength(128);
    expect(section('pairs')).toHaveTextContent('372 more not shown');
  });

  it('says that a table has more columns than it draws, as it says it of rows', () => {
    plugin.broken = false;
    const wide: DetailSection = {
      id: 'wide',
      kind: 'table',
      title: 'Wide',
      columns: Array.from({ length: 30 }, (_, i) => ({
        id: `c${String(i)}`,
        header: `C${String(i)}`,
        cell: () => text('x'),
      })),
      rows: BAYS,
      getRowKey: (row: Bay) => row.key,
    };
    render(page([wide]));

    expect(section('wide')).toHaveTextContent('6 more columns not shown');
    expect(section('wide')).not.toHaveTextContent('more not shown');
  });

  it('contains a cell that throws to that cell: the dash, the code in the log and nothing else, and the section and the page stay', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const table: DetailSection = {
      id: 'parts',
      kind: 'table',
      title: 'Parts',
      columns: [
        {
          id: 'name',
          header: 'Name',
          cell: (row: Bay) => {
            if (row.key === 'b1') {
              throw new Error('SECRET the cell of the plugin');
            }

            return text(row.name);
          },
        },
      ],
      rows: BAYS,
      getRowKey: (row: Bay) => row.key,
    };
    render(page([details, table, recent]));

    expectTheRestStays();
    expect(within(section('parts')).getByText('south bay')).toBeInTheDocument();
    expect(within(section('parts')).getAllByRole('img', { name: 'No name' })).toHaveLength(1);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(vi.mocked(console.warn).mock.calls).toEqual([
      ['[detail] a cell of a table section was refused: field'],
    ]);
    expect(document.body.textContent).not.toContain('SECRET');
  });

  it('asks a column once for each row, however often the table draws or measures it, and asks keepEnd only for a text cell that was admitted', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const cell = vi.fn((row: string): Cell =>
      row === 'state'
        ? { kind: 'status', label: 'Up', role: 'healthy' }
        : row === 'bad'
          ? ({ kind: 'age' } as unknown as Cell)
          : text(row),
    );
    const keep = vi.fn(() => 4);
    const table: DetailSection = {
      id: 'names',
      kind: 'table',
      title: 'Names',
      columns: [{ id: 'name', header: 'Name', keepEnd: keep, cell }],
      rows: ['alpha', 'state', 'bad'],
      getRowKey: (row: string) => row,
    };
    const { rerender } = render(page([table]));
    rerender(page([table]));

    expect(cell.mock.calls.map(([row]) => row).sort()).toEqual(['alpha', 'bad', 'state']);
    expect(keep.mock.calls).toEqual([['alpha']]);
  });

  it('contains a keepEnd that throws to its cell as well', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const table: DetailSection = {
      id: 'parts',
      kind: 'table',
      title: 'Parts',
      columns: [
        {
          id: 'name',
          header: 'Name',
          keepEnd: (row: Bay) => {
            if (row.key === 'b1') {
              throw new Error('SECRET keep');
            }

            return 4;
          },
          cell: (row: Bay) => text(row.name),
        },
      ],
      rows: BAYS,
      getRowKey: (row: Bay) => row.key,
    };
    render(page([details, table, recent]));

    expectTheRestStays();
    expect(within(section('parts')).getAllByRole('img', { name: 'No name' })).toHaveLength(1);
    expect(screen.queryByRole('alert')).toBeNull();
  });
});

describe('the links of a row', () => {
  const handler: LinkHandler = {
    hrefOf: () => '#',
    onOpen: () => undefined,
    resources: { hrefOf: () => '#', onOpen: () => undefined },
  };
  const linked = (rows: unknown): DetailSection =>
    ({ id: 'rows', kind: 'list', title: 'Rows', rows }) as unknown as DetailSection;
  const withLinks = (sections: readonly DetailSection[]) => (
    <LinkProvider handler={handler}>{page(sections)}</LinkProvider>
  );

  it('is one link for a row that has a destination: the title and the trailing value of it draw no link of their own', () => {
    plugin.broken = false;
    render(
      withLinks([
        linked([
          {
            id: 'one',
            title: { kind: 'ref', text: 'orders-api', to: { page: 'services' } },
            meta: { kind: 'tags', items: [{ text: 'a', to: { page: 'tags' } }] },
            to: { page: 'item', params: { name: 'orders-api' } },
          },
        ]),
      ]),
    );

    const row = section('rows');
    expect(row.querySelectorAll('a')).toHaveLength(1);
    expect(row.querySelector('a a')).toBeNull();
    expect(row).toHaveTextContent('orders-api');
  });

  it('keeps the link of a title in a row that has no destination of its own', () => {
    plugin.broken = false;
    render(
      withLinks([
        linked([
          { id: 'one', title: { kind: 'ref', text: 'orders-api', to: { page: 'services' } } },
        ]),
      ]),
    );

    expect(section('rows').querySelectorAll('a')).toHaveLength(1);
  });

  it('checks the destination of a row as it checks the one of a cell: a refused one leaves a row of text, and the code is logged', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    render(
      withLinks([
        linked([
          { id: 'one', title: text('orders-api'), to: { page: 'p'.repeat(65) } },
          {
            id: 'two',
            title: text('payments'),
            to: {
              resource: {
                plugin: 'orders',
                connection: 'north',
                reference: {
                  address: { provider: 'orders', type: 'services', scope: [], id: 'payments' },
                },
              },
            },
          },
        ]),
      ]),
    );

    expect(section('rows')).toHaveTextContent('orders-api');
    expect(section('rows').querySelectorAll('a')).toHaveLength(1);
    expect(vi.mocked(console.warn).mock.calls).toEqual([
      ['[detail] a cell of a list section was refused: cap'],
    ]);
  });

  it('leads a row with a state: a status cell before the title, and no other kind', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    render(
      withLinks([
        linked([
          {
            id: 'one',
            lead: { kind: 'status', label: 'Error', role: 'error' },
            title: text('orders-api'),
          },
          { id: 'two', lead: { kind: 'text', text: 'SECRET lead' }, title: text('payments') },
        ]),
      ]),
    );

    expect(section('rows').querySelector('[data-ov-role="error"]')).not.toBeNull();
    expect(section('rows')).not.toHaveTextContent('SECRET lead');
    expect(section('rows')).toHaveTextContent('payments');
  });
});

describe('the link of a cell', () => {
  const handler: LinkHandler = {
    hrefOf: () => '#',
    onOpen: () => undefined,
    resources: { hrefOf: () => '#', onOpen: () => undefined },
  };
  const pair = (cell: unknown): DetailSection =>
    ({
      id: 'pair',
      kind: 'kv',
      title: 'Pair',
      rows: [{ label: 'Owner', cell }],
    }) as unknown as DetailSection;
  const withLinks = (sections: readonly DetailSection[]) => (
    <LinkProvider handler={handler}>{page(sections)}</LinkProvider>
  );
  const resource = (id: string) => ({
    resource: {
      plugin: 'orders',
      connection: 'north',
      reference: { address: { provider: 'orders', type: 'services', scope: [], id } },
    },
  });

  it('draws the text of a ref whose target is over the limit, with no link, and logs one line that holds only the code', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    render(withLinks([pair({ kind: 'ref', text: 'orders-api', to: resource('i'.repeat(300)) })]));

    expect(section('pair')).toHaveTextContent('orders-api');
    expect(section('pair').querySelectorAll('a')).toHaveLength(0);
    expect(screen.queryByRole('img', { name: 'No owner' })).toBeNull();
    expect(vi.mocked(console.warn).mock.calls).toEqual([
      ['[detail] the link of a cell of a key-value section was dropped: cap'],
    ]);
  });

  it('keeps the link of a ref whose target is within the limit', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    render(withLinks([pair({ kind: 'ref', text: 'orders-api', to: resource('i'.repeat(256)) })]));

    expect(section('pair')).toHaveTextContent('orders-api');
    expect(section('pair').querySelectorAll('a')).toHaveLength(1);
    expect(console.warn).not.toHaveBeenCalled();
  });

  it('drops the link of a ref whose target is not a destination at all, and keeps its text', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    render(withLinks([pair({ kind: 'ref', text: 'orders-api', to: { page: 5 } })]));

    expect(section('pair')).toHaveTextContent('orders-api');
    expect(section('pair').querySelectorAll('a')).toHaveLength(0);
    expect(vi.mocked(console.warn).mock.calls).toEqual([
      ['[detail] the link of a cell of a key-value section was dropped: field'],
    ]);
  });

  it('drops the link of the one chip whose target is over the limit: its text is drawn, and the other chips keep theirs', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    render(
      withLinks([
        pair({
          kind: 'tags',
          items: [
            { text: 'wide', to: resource('i'.repeat(300)) },
            { text: 'narrow', to: resource('payments') },
            { text: 'plain' },
          ],
        }),
      ]),
    );

    expect(section('pair')).toHaveTextContent('wide');
    expect(section('pair')).toHaveTextContent('narrow');
    expect(section('pair')).toHaveTextContent('plain');
    expect(section('pair').querySelectorAll('a')).toHaveLength(1);
    expect(vi.mocked(console.warn).mock.calls).toEqual([
      ['[detail] the link of a cell of a key-value section was dropped: cap'],
    ]);
  });

  it('still refuses a ref of the wrong shape whole: the dash, and the code', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    render(withLinks([pair({ kind: 'ref', text: 5, to: { page: 'services' } })]));

    expect(within(section('pair')).getByRole('img', { name: 'No owner' })).toBeInTheDocument();
    expect(section('pair').querySelectorAll('a')).toHaveLength(0);
    expect(vi.mocked(console.warn).mock.calls).toEqual([
      ['[detail] a cell of a key-value section was refused: field'],
    ]);
  });

  it('drops the link of a chip whose target inherits its members, and keeps the words and the sibling chips', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    render(
      withLinks([
        pair({
          kind: 'tags',
          items: [
            { text: 'inherited', to: Object.create({ page: 'x' }) },
            { text: 'sound', to: { page: 'services' } },
          ],
        }),
      ]),
    );

    expect(section('pair')).toHaveTextContent('inherited');
    expect(section('pair')).toHaveTextContent('sound');
    expect(section('pair').querySelectorAll('a')).toHaveLength(1);
    expect(screen.queryByRole('img', { name: 'No owner' })).toBeNull();
    expect(vi.mocked(console.warn).mock.calls).toEqual([
      ['[detail] the link of a cell of a key-value section was dropped: field'],
    ]);
  });

  it('drops the link of a ref whose target has an accessor member, and runs no getter', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const getter = vi.fn(() => {
      throw new Error('SECRET params');
    });
    const target = {
      page: 'services',
      get params() {
        return getter();
      },
    };
    render(withLinks([pair({ kind: 'ref', text: 'orders-api', to: target })]));

    expect(getter).not.toHaveBeenCalled();
    expect(section('pair')).toHaveTextContent('orders-api');
    expect(section('pair').querySelectorAll('a')).toHaveLength(0);
    expect(vi.mocked(console.warn).mock.calls).toEqual([
      ['[detail] the link of a cell of a key-value section was dropped: field'],
    ]);
  });

  it('drops the link of a target that holds an accessor deeper in, such as a getter on one parameter list of a resource', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const address = {
      provider: 'orders',
      type: 'services',
      scope: [],
      get id() {
        return 'payments';
      },
    };
    render(
      withLinks([
        pair({
          kind: 'ref',
          text: 'payments',
          to: { resource: { plugin: 'orders', connection: 'north', reference: { address } } },
        }),
      ]),
    );

    expect(section('pair')).toHaveTextContent('payments');
    expect(section('pair').querySelectorAll('a')).toHaveLength(0);
  });

  it('never makes an external link of a page that looks like a URL: the address is a hash of the window, whatever the page says', () => {
    plugin.broken = false;
    const tabs = {} as unknown as TabsStore;
    const real = createLinkHandler({
      tabs,
      platform: 'mac',
      plugin: 'orders',
      connection: undefined,
    });
    render(
      <LinkProvider handler={real}>
        {page([
          pair({
            kind: 'tags',
            items: [
              { text: 'url', to: { page: 'https://example.org/x' } },
              { text: 'script', to: { page: 'javascript:alert(1)' } },
            ],
          }),
        ])}
      </LinkProvider>,
    );

    const anchors = [...section('pair').querySelectorAll('a')];
    expect(anchors.length).toBeGreaterThan(0);
    for (const anchor of anchors) {
      const href = anchor.getAttribute('href') ?? '';
      expect(href.startsWith('#/orders/')).toBe(true);
      expect(href).not.toContain('://');
      expect(href).not.toContain(':alert');
    }
  });

  it('draws the title of a list row whose ref target is over the limit as text', () => {
    plugin.broken = false;
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    render(
      withLinks([
        {
          id: 'rows',
          kind: 'list',
          title: 'Rows',
          rows: [
            {
              id: 'one',
              title: { kind: 'ref', text: 'orders-api', to: resource('i'.repeat(300)) },
            },
          ],
        } as unknown as DetailSection,
      ]),
    );

    expect(section('rows')).toHaveTextContent('orders-api');
    expect(section('rows').querySelectorAll('a')).toHaveLength(0);
  });
});

describe('the columns of a table', () => {
  it('keeps the end of a long text whole where the column says so, and the whole text is in the tip', () => {
    plugin.broken = false;
    const image = 'registry.example.io/orders/orders-api:2.4.1-rc.3';
    const table: DetailSection = {
      id: 'parts',
      kind: 'table',
      title: 'Parts',
      columns: [
        { id: 'name', header: 'Name', cell: (row: Bay) => text(row.name) },
        {
          id: 'image',
          header: 'Image',
          keepEnd: () => 8,
          cell: () => ({ kind: 'text', text: image, code: true }),
        },
      ],
      rows: BAYS,
      getRowKey: (row: Bay) => row.key,
    };
    render(page([table]));

    const halves = section('parts').querySelectorAll('[data-ov-text]');
    expect(section('parts').querySelectorAll('[data-ov-full]')[0]).toHaveAttribute(
      'data-ov-full',
      image,
    );
    expect(halves[1]).toHaveAttribute('data-ov-text', image.slice(-8));
  });
});

describe('the layer of a page when its view is not what its type says', () => {
  it('draws the page and its sections when the layer is a getter that throws: the member is read as data, never run', () => {
    plugin.broken = false;
    const view = viewOf([details, recent]);
    Object.defineProperty(view, 'layer', {
      enumerable: true,
      get: () => {
        throw new Error('SECRET the getter of the plugin');
      },
    });
    render(
      <DetailPage
        definition={definition}
        params={{ name: 'lathe-4' }}
        source={{
          state: { kind: 'ready' },
          view,
          refreshing: false,
          refresh: async () => undefined,
        }}
      />,
    );

    expectTheRestStays();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it("is inside the page's focus tracking: closing a sheet of it whose opener is gone falls back to the selected tab", async () => {
    const markup = (open: boolean, available: boolean) => (
      <DetailFocus id="record" selected="overview">
        <button type="button" id="record-tab-overview">
          Overview
        </button>
        <div id="record-panel">{available && <button type="button">Open shell</button>}</div>
        <div data-detail-layer="">
          {open && (
            <dialog open>
              <button type="button">Cancel</button>
            </dialog>
          )}
        </div>
      </DetailFocus>
    );
    const shown = render(markup(false, true));
    screen.getByText('Open shell').focus();
    shown.rerender(markup(true, true));
    screen.getByText('Cancel').focus();
    shown.rerender(markup(false, false));
    await Promise.resolve();

    expect(screen.getByText('Overview')).toHaveFocus();
  });
});

describe('the layer of a page', () => {
  it('mounts what the plugin gave once, outside the sections, whichever section fails, and draws nothing of its own for a view without one', () => {
    const layer = <aside data-testid="viewer">Viewer</aside>;
    const { rerender } = render(page([details, bays, recent], layer));

    expect(screen.getAllByTestId('viewer')).toHaveLength(1);
    expect(screen.getByTestId('viewer').closest('[data-detail-section]')).toBeNull();
    expect(within(section('bays')).getByRole('alert')).toBeInTheDocument();

    rerender(page([details, recent]));
    expect(screen.queryByTestId('viewer')).toBeNull();
  });

  it('is left out when it cannot be drawn, with the page and its sections staying, and the failure is logged', () => {
    plugin.broken = false;

    const Broken = (): never => {
      throw new Error('SECRET the layer of the plugin');
    };

    render(page([details, recent], <Broken />));

    expectTheRestStays();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(
      vi
        .mocked(console.error)
        .mock.calls.some(([said]) => said === '[placements] detail layer failed to render'),
    ).toBe(true);
  });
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
  it("is the kit's count box beside the title and not a word of the heading, and a section without one draws none", () => {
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
    items: [
      { label: 'Bays', value: 12 },
      { label: 'In use', value: '75%', tone: 'warning' },
      { label: 'Free slots', value: null, note: 'not reported' },
    ],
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

  it("draws a stats section as the kit's stat strip in its card, named by its title, a missing value as the dash and never a zero", () => {
    render(page([details, totals]));

    const strip = within(section('totals')).getByRole('group', { name: 'Capacity' });
    expect(
      within(section('totals')).getByRole('heading', { level: 2, name: 'Capacity' }),
    ).toBeInTheDocument();
    expect(strip).toHaveAttribute('data-ov-columns', '3');
    expect(
      [...strip.querySelectorAll('[data-ov-part="stat"]')].map((stat) => stat.textContent),
    ).toEqual(['Bays12', 'In use75%', 'Free slots—not reported']);
    expect(within(strip).getByRole('img', { name: 'No free slots' })).toBeInTheDocument();
    // First in the main column: its priority is the lowest.
    expect(
      [...document.querySelectorAll('[data-detail-part="overview"] [data-detail-section]')].map(
        (card) => card.getAttribute('data-detail-section'),
      ),
    ).toEqual(['totals', 'details']);
  });

  it("draws a bar section as the kit's stack bar with its key, in the aside it asks for, named by its title unless it has a label of its own", () => {
    const { rerender } = render(page([details, spread]));

    const card = section('spread');
    expect(card.closest('[data-detail-part="aside"]')).not.toBeNull();
    expect(
      within(card).getByRole('img', { name: 'Spread: north 7 (58%); south 5 (42%)' }),
    ).toBeInTheDocument();
    expect(
      within(card)
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual(['north7', 'south5']);

    rerender(page([details, { ...spread, label: 'Bays by site', legend: 'column' }]));
    expect(
      within(section('spread')).getByRole('img', { name: /^Bays by site: / }),
    ).toBeInTheDocument();
    expect(within(section('spread')).getByRole('list')).toHaveAttribute('data-ov-layout', 'column');
  });

  it('leaves out a stats section with no values and a bar section with no parts, as it leaves out any section with nothing to say', () => {
    render(page([details, { ...totals, items: [] }, { ...spread, parts: [] }]));

    expect(document.querySelectorAll('[data-detail-section]')).toHaveLength(1);
  });
});

describe('the charts of an Overview (kit wave B)', () => {
  const start = Date.UTC(2026, 11, 14, 0, 0);
  const trend = {
    id: 'trend',
    kind: 'chart',
    title: 'Throughput',
    format: (value: number) => `${String(value)} MB/s`,
    series: [
      {
        id: 'out',
        label: 'Out',
        tone: 'blue',
        area: true,
        points: [
          { timeMs: start, value: 2 },
          { timeMs: start + 3_600_000, value: null },
          { timeMs: start + 7_200_000, value: 4 },
        ],
      },
    ],
  } satisfies DetailSection;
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

  it("draws a chart section as the kit's line chart in its card, named by its title unless it has a label of its own, and keeps a gap", () => {
    const { rerender } = render(page([details, trend]));

    const card = section('trend');
    expect(
      within(card).getByRole('img', {
        name: 'Throughput: Out latest 4 MB/s, lowest 2 MB/s, highest 4 MB/s',
      }),
    ).toBeInTheDocument();
    expect(
      card.querySelector('[data-ov-part="line"]')?.getAttribute('d')?.match(/M/g),
    ).toHaveLength(2);

    rerender(page([details, { ...trend, label: 'Egress, last 2 hours' }]));
    expect(
      within(section('trend')).getByRole('img', { name: /^Egress, last 2 hours: / }),
    ).toBeInTheDocument();
  });

  it("switches one chart section to its readings as a table, keeps that through a refresh and leaves the plugin's command", () => {
    const onSelect = vi.fn();
    const other = { ...trend, id: 'other', title: 'Errors' } satisfies DetailSection;
    const withAction = {
      ...trend,
      action: { label: 'Open metrics', onSelect },
    } satisfies DetailSection;
    const { rerender } = render(page([details, withAction, other]));

    const card = () => within(section('trend'));
    expect(card().getByRole('radio', { name: 'Chart' })).toBeChecked();
    fireEvent.click(card().getByRole('radio', { name: 'Table' }));
    expect(card().getByRole('columnheader', { name: 'Out' })).toBeInTheDocument();
    expect(card().queryByRole('img', { name: /^Throughput: / })).toBeNull();
    expect(within(section('other')).getByRole('img', { name: /^Errors: / })).toBeInTheDocument();

    // A refresh gives the section anew.
    rerender(
      page([
        details,
        { ...withAction, series: trend.series.map((one) => ({ ...one, points: [...one.points] })) },
        other,
      ]),
    );
    expect(card().getByRole('radio', { name: 'Table' })).toBeChecked();
    // A command may come with the rows of its section: at the lane's own size the heading does not grow under it.
    expect(card().getByRole('button', { name: 'Open metrics' })).toHaveAttribute(
      'data-ov-size',
      'row',
    );
    fireEvent.click(card().getByRole('button', { name: 'Open metrics' }));
    expect(onSelect).toHaveBeenCalledOnce();
  });

  describe('the inspected time of its charts', () => {
    const other = {
      ...trend,
      id: 'other',
      title: 'Errors',
      format: (value: number) => `${String(value)}/s`,
    } satisfies DetailSection;
    const slider = (id: string) => within(section(id)).getByRole('slider');
    const reading = (id: string) => slider(id).getAttribute('aria-valuetext');
    const none = 'No reading selected';

    it('is one for every chart of the Overview, and draws no other section again', () => {
      const cell = vi.fn((row: Bay): Cell => ({ kind: 'text', text: row.name }));
      const table: DetailSection = {
        id: 'bays',
        kind: 'table',
        title: 'Bays',
        columns: [{ id: 'name', header: 'Name', cell }],
        rows: BAYS,
        getRowKey: (row: Bay) => row.key,
      };
      render(page([trend, other, table]));
      expect([reading('trend'), reading('other')]).toEqual([none, none]);
      cell.mockClear();

      fireEvent.keyDown(slider('trend'), { key: 'Home' });
      expect(reading('trend')).toMatch(/ · Out 2 MB\/s$/);
      expect(reading('other')).toMatch(/ · Out 2\/s$/);
      fireEvent.keyDown(slider('other'), { key: 'ArrowRight' });
      expect(reading('trend')).toMatch(/ · Out no data$/);
      expect(cell).not.toHaveBeenCalled();
    });

    it('is not carried to another tab', () => {
      const tabs = [
        { id: 'overview', label: 'Overview' },
        { id: 'usage', label: 'Usage' },
      ];
      const view = {
        ...viewOf([trend]),
        tabs: {
          overview: { kind: 'overview', sections: [trend] },
          usage: { kind: 'overview', sections: [trend] },
        },
      } as const;
      render(
        <DetailPage
          definition={{ ...definition, tabs }}
          params={{ name: 'lathe-4' }}
          source={{ ...sourceOf([trend]), view }}
        />,
      );
      fireEvent.keyDown(slider('trend'), { key: 'Home' });
      fireEvent.click(screen.getByRole('tab', { name: 'Usage' }));
      expect(reading('trend')).toBe(none);
    });

    it('leaves a table sorted as it was through a look at the chart', () => {
      render(page([trend]));
      const show = (view: string) =>
        fireEvent.click(within(section('trend')).getByRole('radio', { name: view }));
      show('Table');
      fireEvent.click(within(section('trend')).getByRole('button', { name: 'Out' }));
      show('Chart');
      show('Table');
      expect(within(section('trend')).getByRole('columnheader', { name: 'Out' })).toHaveAttribute(
        'aria-sort',
        'ascending',
      );
    });

    it('is still there when a table is a chart again, and shows nothing where a chart has no reading at that time', () => {
      const late = {
        ...other,
        series: [{ ...other.series[0], points: [{ timeMs: start + 60_000, value: 1 }] }],
      } satisfies DetailSection;
      render(page([trend, late]));
      fireEvent.keyDown(slider('trend'), { key: 'Home' });
      expect(reading('other')).toBe(none);
      fireEvent.click(within(section('trend')).getByRole('radio', { name: 'Table' }));
      fireEvent.click(within(section('trend')).getByRole('radio', { name: 'Chart' }));
      expect(reading('trend')).toMatch(/ · Out 2 MB\/s$/);
    });
  });

  describe('the events of its charts', () => {
    const release = { id: 'release', label: 'Release 42', startMs: start + 1_800_000 };
    const warning = {
      id: 'warning',
      label: 'Checks failed',
      startMs: start + 3_600_000,
      tone: 'warning',
    } as const;
    const other = { ...trend, id: 'other', title: 'Errors' } satisfies DetailSection;
    const withEvents = (sections: readonly DetailSection[], events: unknown) => {
      const view = {
        ...viewOf(sections),
        tabs: { overview: { kind: 'overview', sections, events } },
      } as unknown as DetailView;
      return (
        <DetailPage
          definition={definition}
          params={{ name: 'lathe-4' }}
          source={{ ...sourceOf(sections), view }}
        />
      );
    };

    const event = (id: string, name: RegExp) => within(section(id)).getByRole('button', { name });
    const lines = (id: string) =>
      section(id).querySelectorAll('[data-ov-part="annotations"] line[data-ov-tone]').length;

    it('draws each on every chart, with its time, and one that is chosen alone on all of them', () => {
      const cell = vi.fn((row: Bay): Cell => ({ kind: 'text', text: row.name }));
      const table: DetailSection = {
        id: 'bays',
        kind: 'table',
        title: 'Bays',
        columns: [{ id: 'name', header: 'Name', cell }],
        rows: BAYS,
        getRowKey: (row: Bay) => row.key,
      };
      const sections = [trend, other, table];
      const { rerender } = render(withEvents(sections, [release, warning]));
      expect([lines('trend'), lines('other')]).toEqual([2, 2]);
      expect(event('trend', /^\d\d:\d\d Release 42$/)).toBeInTheDocument();
      cell.mockClear();

      fireEvent.click(event('trend', /Release 42$/));
      expect([lines('trend'), lines('other')]).toEqual([1, 1]);
      expect(event('other', /Release 42$/)).toHaveAttribute('aria-pressed', 'true');
      expect(cell).not.toHaveBeenCalled();

      // It is gone, and is not chosen when it is there again.
      rerender(withEvents(sections, [warning]));
      expect([lines('trend'), lines('other')]).toEqual([1, 1]);
      rerender(withEvents(sections, [release, warning]));
      expect([lines('trend'), lines('other')]).toEqual([2, 2]);
    });

    it('names them in the table too, and says when some are left out', () => {
      const many = Array.from({ length: 13 }, (_, index) => ({
        ...release,
        id: String(index),
        label: `Release ${String(index)}`,
      }));
      render(withEvents([trend], many));
      expect(section('trend')).toHaveTextContent('Earlier events not shown');
      fireEvent.click(within(section('trend')).getByRole('radio', { name: 'Table' }));
      expect(section('trend')).toHaveTextContent(/\d\d:\d\d Release 12/);
      expect(section('trend')).not.toHaveTextContent('Release 0');
    });

    it.each([[undefined], ['release'], [[null, { ...release, startMs: 'noon' }]]])(
      'draws the charts as they are for %j',
      (events) => {
        render(withEvents([trend], events));
        expect(section('trend').querySelector('[data-ov-part="line"]')).not.toBeNull();
        expect(section('trend').querySelector('[data-ov-part="annotations"]')).toBeNull();
        expect(screen.queryByRole('alert')).toBeNull();
      },
    );
  });

  describe('a buckets section', () => {
    const HOUR = 3_600_000;
    const restarts = {
      id: 'restarts',
      kind: 'buckets',
      title: 'Restarts',
      bucketMs: HOUR,
      series: [
        {
          id: 'oom',
          label: 'Out of memory',
          tone: 'red',
          points: [
            { timeMs: start, value: 2 },
            { timeMs: start + HOUR, value: null },
          ],
        },
        {
          id: 'other',
          label: 'Other',
          tone: 'amber',
          points: [
            { timeMs: start, value: 1 },
            { timeMs: start + HOUR, value: 0 },
          ],
        },
      ],
    } satisfies DetailSection;
    const slider = (id: string) => within(section(id)).getByRole('slider');

    it("draws the kit's bar chart in a card over the whole row, with the switch to its table", () => {
      render(page([details, restarts]));
      const card = section('restarts');
      expect(
        within(card).getByRole('img', {
          name: 'Restarts: Out of memory latest 2, lowest 2, highest 2; Other latest 0, lowest 0, highest 1',
        }),
      ).toBeInTheDocument();
      expect(card.querySelectorAll('[data-ov-part="bar"]')).toHaveLength(2);
      expect(card.querySelectorAll('[data-ov-part="gap"]')).toHaveLength(1);
      fireEvent.click(within(card).getByRole('radio', { name: 'Table' }));
      expect(within(card).getByRole('columnheader', { name: 'Out of memory' })).toBeInTheDocument();
    });

    it('shares the inspected time: the bucket that holds the moment of a line', () => {
      render(page([trend, restarts]));
      fireEvent.keyDown(slider('trend'), { key: 'Home' });
      expect(slider('restarts').getAttribute('aria-valuetext')).toMatch(
        / · Out of memory 2 · Other 1$/,
      );
      fireEvent.keyDown(slider('restarts'), { key: 'ArrowRight' });
      expect(slider('trend').getAttribute('aria-valuetext')).toMatch(/ · Out no data$/);
    });

    it('goes in the aside when it asks for it, and says what the limits left out', () => {
      const part = (id: number) =>
        ({
          id: String(id),
          label: `Part ${String(id)}`,
          tone: 'blue',
          points: [{ timeMs: start, value: 1 }],
        }) as const;
      const many = Array.from({ length: SECTION_LIMITS.series + 2 }, (_, id) => part(id));
      render(
        page([
          details,
          { ...restarts, placement: 'aside', series: many },
          { ...trend, series: many },
          {
            ...trend,
            id: 'long',
            series: [
              {
                ...trend.series[0],
                points: Array.from({ length: SECTION_LIMITS.points + 1 }, (_, i) => ({
                  timeMs: start + i * 60_000,
                  value: 1,
                })),
              },
            ],
          },
        ]),
      );
      const card = section('restarts');
      expect(card.closest('[data-detail-part="aside"]')).not.toBeNull();
      expect(card).toHaveTextContent('Not drawn: it stacks 26 series, and a chart holds 24.');
      expect(card.querySelector('[data-ov-part="bar"]')).toBeNull();
      expect(section('trend')).toHaveTextContent('2 more series not shown');
      expect(section('long')).toHaveTextContent('Earlier readings not shown');
    });
  });

  it("draws a donut section as the kit's donut with its key beside it, in the aside it asks for", () => {
    render(page([details, health]));

    const card = section('health');
    expect(card.closest('[data-detail-part="aside"]')).not.toBeNull();
    expect(
      within(card).getByRole('img', {
        name: 'Health, 18/22 healthy: Healthy 18 (82%); Unhealthy 4 (18%)',
      }),
    ).toBeInTheDocument();
    expect(within(card).getByRole('list')).toHaveAttribute('data-ov-layout', 'column');
  });

  it('leaves out a chart section with no series and a donut section with no parts', () => {
    render(page([details, { ...trend, series: [] }, { ...health, parts: [] }]));

    expect(document.querySelectorAll('[data-detail-section]')).toHaveLength(1);
  });
});

describe('a section whose cell throws', () => {
  it("says that it failed in its own card, in the page's words and none of the plugin's, and the header and the other sections stay", () => {
    render(page([details, bays, recent]));

    expectTheRestStays();
    const card = within(section('bays'));
    expect(card.getByRole('heading', { level: 2, name: 'Bays' })).toBeInTheDocument();
    expect(card.getByRole('alert')).toHaveTextContent('Bays failed to display.');
    expect(card.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    // Only that card says it failed: nothing else on the page is an alert, and the plugin's own words stay in the log.
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    expect(document.body.textContent).not.toContain('SECRET');
    expect(console.error).toHaveBeenCalledWith(
      '[placements] section bays failed to render',
      expect.any(Error),
      expect.any(String),
    );
  });

  it('is in its column and in its place among the sections, as the one it stands for was', () => {
    render(page([details, { ...bays, priority: 10 }, recent]));

    expect(
      [...document.querySelectorAll('[data-detail-section]')].map((card) =>
        card.getAttribute('data-detail-section'),
      ),
    ).toEqual(['bays', 'details', 'recent']);
  });

  it('draws it again on Retry once what threw works, and draws no other section again', () => {
    render(page([details, bays, recent]));
    const kept = section('details');
    expect(screen.getByRole('alert')).toBeInTheDocument();

    plugin.broken = false;
    fireEvent.click(within(section('bays')).getByRole('button', { name: 'Retry' }));

    expect(screen.queryByRole('alert')).toBeNull();
    expect(within(section('bays')).getByRole('region', { name: 'Bays' })).toHaveTextContent(
      'south bay',
    );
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
    expect(within(section('bays')).getByRole('region', { name: 'Bays' })).toHaveTextContent(
      'north bay',
    );
  });

  it('keeps saying it while the plugin gives the section anew and it still throws, and logs each failure', () => {
    const { rerender } = render(page([details, bays, recent]));

    rerender(page([details, { ...bays }, recent]));

    expect(within(section('bays')).getByRole('alert')).toHaveTextContent('Bays failed to display.');
    expectTheRestStays();
    expect(
      vi
        .mocked(console.error)
        .mock.calls.filter(([said]) => said === '[placements] section bays failed to render'),
    ).toHaveLength(2);
  });

  it('says it in the aside when the section it stands for was there, and the main column stays', () => {
    render(
      page([
        details,
        {
          id: 'broken',
          kind: 'list',
          title: 'Broken',
          placement: 'aside',
          rows: undefined,
        } as unknown as DetailSection,
        recent,
      ]),
    );

    const aside = within(screen.getByRole('group', { name: 'Side sections' }));
    expect(aside.getByRole('alert')).toHaveTextContent('Broken failed to display.');
    expectTheRestStays();
  });
});

describe('a section whose data is not what its kind says', () => {
  const malformed: ReadonlyArray<readonly [string, DetailSection]> = [
    [
      'a key-value section with no rows',
      { id: 'broken', kind: 'kv', title: 'Broken', rows: undefined } as unknown as DetailSection,
    ],
    [
      'a table with no rows',
      {
        id: 'broken',
        kind: 'table',
        title: 'Broken',
        columns,
        rows: undefined,
        getRowKey: bayKey,
      } as unknown as DetailSection,
    ],
    [
      'a table with no columns',
      {
        id: 'broken',
        kind: 'table',
        title: 'Broken',
        columns: undefined,
        rows: BAYS,
        getRowKey: bayKey,
      } as unknown as DetailSection,
    ],
    [
      'a list with no rows',
      { id: 'broken', kind: 'list', title: 'Broken', rows: undefined } as unknown as DetailSection,
    ],
    [
      'a list whose rows are not a list',
      {
        id: 'broken',
        kind: 'list',
        title: 'Broken',
        rows: { length: 1 },
      } as unknown as DetailSection,
    ],
    [
      'a tags section with no items',
      { id: 'broken', kind: 'tags', title: 'Broken', items: undefined } as unknown as DetailSection,
    ],
    [
      'a stats section whose values are not a list',
      {
        id: 'broken',
        kind: 'stats',
        title: 'Broken',
        items: { length: 1 },
      } as unknown as DetailSection,
    ],
    [
      'a bar section with no parts',
      { id: 'broken', kind: 'bar', title: 'Broken', parts: undefined } as unknown as DetailSection,
    ],
    [
      'a chart section whose series are not a list',
      {
        id: 'broken',
        kind: 'chart',
        title: 'Broken',
        series: { length: 1 },
      } as unknown as DetailSection,
    ],
    [
      'a buckets section whose series are not a list',
      {
        id: 'broken',
        kind: 'buckets',
        title: 'Broken',
        bucketMs: 60_000,
        series: { length: 1 },
      } as unknown as DetailSection,
    ],
    [
      'a buckets section with no length of a bucket',
      {
        id: 'broken',
        kind: 'buckets',
        title: 'Broken',
        series: [{ id: 'a', label: 'a', tone: 'blue', points: [] }],
      } as unknown as DetailSection,
    ],
    [
      'a donut section with no parts',
      {
        id: 'broken',
        kind: 'donut',
        title: 'Broken',
        parts: undefined,
      } as unknown as DetailSection,
    ],
  ];

  it.each(malformed)(
    'says that %s failed in its own card, and the header and the other sections stay',
    (_name, broken) => {
      render(page([details, broken, recent]));

      expectTheRestStays();
      const card = within(section('broken'));
      expect(card.getByRole('heading', { level: 2, name: 'Broken' })).toBeInTheDocument();
      expect(card.getByRole('alert')).toHaveTextContent('Broken failed to display.');
      expect(card.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
      expect(screen.getAllByRole('alert')).toHaveLength(1);
    },
  );

  it("says it failed in words of the page's own when its title is not text, and does not draw the title", () => {
    render(
      page([
        details,
        {
          id: 'broken',
          kind: 'list',
          title: { secret: true },
          rows: [{ id: 'one', title: text('x') }],
        } as unknown as DetailSection,
        recent,
      ]),
    );

    expectTheRestStays();
    expect(within(section('broken')).getByRole('alert')).toHaveTextContent(
      'This section failed to display.',
    );
  });

  it.each(['main', 'aside'] as const)(
    'draws two sections of one id in the %s column, and takes both away with the data that gave them',
    (placement) => {
      const facts = (id: string, title: string): DetailSection => ({
        id,
        kind: 'kv',
        title,
        placement,
        rows: [{ label: 'Bay', cell: { kind: 'text', text: title } }],
      });
      const twins = [facts('twin', 'First'), facts('twin', 'Second')];
      const drawn = () =>
        [...document.querySelectorAll('[data-detail-section="twin"]')].map(
          (card) => within(card as HTMLElement).getByRole('heading').textContent,
        );
      const { rerender } = render(page([facts('one', 'One'), ...twins]));
      expect(drawn()).toEqual(['First', 'Second']);

      rerender(page([facts('one', 'One'), facts('two', 'Two'), ...twins]));
      expect(drawn()).toEqual(['First', 'Second']);
      rerender(page([facts('one', 'One')]));
      expect(drawn()).toEqual([]);
      expect(console.error).not.toHaveBeenCalled();
    },
  );

  it('leaves out what is no section at all, as it leaves out a kind it does not know, and draws the others', () => {
    render(
      page([
        details,
        null,
        undefined,
        7,
        { id: 'map', kind: 'map', title: 'Map' },
        recent,
      ] as unknown as readonly DetailSection[]),
    );

    expectTheRestStays();
    expect(document.querySelectorAll('[data-detail-section]')).toHaveLength(2);
    expect(screen.queryByRole('alert')).toBeNull();
  });
});

describe('a section of meters', () => {
  it('draws each amount against what bounds it in the kit meter, in the section card, and is left out without an item', () => {
    const load: DetailSection = {
      id: 'load',
      kind: 'meters',
      title: 'Load now',
      items: [
        {
          id: 'mass',
          label: 'Mass',
          value: 250,
          references: [{ role: 'ceiling', name: 'Rating', value: 500 }],
          format: (amount) => `${String(amount)} kg`,
        },
      ],
    };
    render(page([load, { id: 'none', kind: 'meters', title: 'Nothing', items: [] }]));

    expect(within(section('load')).getByRole('group', { name: 'Load now' })).toBeTruthy();
    expect(
      within(section('load')).getByRole('img', { name: /^Mass, 250 kg: 50% of rating \(500 kg\)/ }),
    ).toBeTruthy();
    expect(document.querySelector('[data-detail-section="none"]')).toBeNull();
  });
});

describe('what a page does when a section comes above what is read', () => {
  const made = (id: string): DetailSection => ({
    id,
    kind: 'kv',
    title: id,
    rows: [{ label: 'Site', cell: text('north') }],
  });
  const read = [made('a'), made('b'), made('c')];

  /** Lays the sections out as a browser would: under one another, 100 px each and one named `tall` 300, less what is scrolled. */
  const layOut = () =>
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function box(
      this: Element,
    ) {
      const region = this.closest('[data-ov-part="view-frame-body"]');
      const all = [...document.querySelectorAll('[data-detail-section]')];
      const place = all.indexOf(this);
      const high = (one: Element) =>
        one.getAttribute('data-detail-section') === 'tall' ? 300 : 100;
      const top =
        place < 0 || region === null
          ? 0
          : all.slice(0, place).reduce((sum, one) => sum + high(one), 0) - region.scrollTop;
      const found: DOMRect = {
        top,
        bottom: top + (place < 0 ? 600 : high(this)),
        left: 0,
        right: 0,
        x: 0,
        y: top,
        width: 0,
        height: 0,
        toJSON: () => undefined,
      };
      return found;
    });

  it('keeps what is read where it is once the person scrolled, and leaves a page at its start', () => {
    layOut();
    const view = render(page(read));
    const region = screen.getByRole('region', { name: 'Widget content' });
    const scrollTo = (top: number) => {
      region.scrollTop = top;
      fireEvent.scroll(region);
    };

    scrollTo(150);
    view.rerender(page([made('first'), ...read]));
    expect(region.scrollTop).toBe(250);
    view.rerender(page(read));
    expect(region.scrollTop).toBe(150);
    // The same sections again move nothing, whatever else changed.
    view.rerender(page([...read]));
    expect(region.scrollTop).toBe(150);

    scrollTo(0);
    view.rerender(page([made('first'), ...read]));
    expect(region.scrollTop).toBe(0);
  });

  it('holds what takes most of the view, so that one that comes back above it does not move it', () => {
    layOut();
    const sections = [made('a'), made('b'), made('tall')];
    const view = render(page([made('problem'), ...sections]));
    const region = screen.getByRole('region', { name: 'Widget content' });
    region.scrollTop = 250;
    fireEvent.scroll(region);

    // The problem goes, and a section that stood aside for it comes back above what is read.
    view.rerender(page([made('a'), made('b'), made('usage'), made('tall')]));
    expect(region.scrollTop).toBe(250);
    view.rerender(page([made('a'), made('b'), made('tall')]));
    expect(region.scrollTop).toBe(150);
  });

  it("tells the host's own sections which checks the page has already said", () => {
    const Probe = () => <p>covered: {[...useContext(CoveredChecks)].join(' ')}</p>;
    const said = {
      ...made('problem'),
      covers: ['alpha/one', 'alpha/two', 7],
    } as unknown as DetailSection;
    const view = render(
      <DetailPage
        definition={definition}
        params={{ name: 'lathe-4' }}
        source={sourceOf([said, made('a')])}
        hostSections={<Probe />}
      />,
    );

    expect(screen.getByText(/covered:/).textContent).toBe('covered: alpha/one alpha/two');
    view.rerender(
      <DetailPage
        definition={definition}
        params={{ name: 'lathe-4' }}
        source={sourceOf([made('a')])}
        hostSections={<Probe />}
      />,
    );
    expect(screen.getByText(/covered:/).textContent).toBe('covered: ');
  });
});

describe('a list of tags the host cut', () => {
  it('says under it how many it left out, and no tag says it', () => {
    const items = [{ key: 'tier', value: 'web' }];
    UNSHOWN_TAGS.set(items, 9936);
    render(
      page([
        { id: 'labels', kind: 'tags', title: 'Labels', items },
        { id: 'more', kind: 'tags', title: 'More', items: [{ key: 'tier' }] },
      ]),
    );
    expect(section('labels')).toHaveTextContent('9936 more not shown');
    expect(section('more')).not.toHaveTextContent('not shown');
  });
});

describe('a set of tags of the host with no tags to draw', () => {
  it('says why in their place, under one title, and draws no tag', () => {
    const items = [{ key: 'pending' }];
    TAGS_STATE.set(items, PENDING_CELL);
    render(page([{ id: 'labels', kind: 'tags', title: 'Labels', items }]));
    expect(within(section('labels')).getByRole('img', { name: 'Loading' })).toBeInTheDocument();
    expect(section('labels')).not.toHaveTextContent('pending');
  });
});
