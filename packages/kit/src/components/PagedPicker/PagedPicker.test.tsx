// The paged picker as a person and a catalog meet it. jsdom has no layout, so the geometry the list reads (its height, the height of a row) is stubbed on the elements that report it, and time is the test's:
// the catalog is a function that holds every request until the test answers it, so what is asserted is which answer the picker listens to, what it draws from it, what it reports and when. The rules the
// picker rests on (the reader, the selection value) have tests of their own, with no React in them.
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import type { IconName } from '../Icon';
import { MenuHost, type MenuItem } from '../Menu';
import { PagedPicker } from './PagedPicker';
import { NO_SELECTION } from './selection';
import type {
  PagedPickerDimension,
  PagedPickerFacetPage,
  PagedPickerFacetRequest,
  PagedPickerPage,
  PagedPickerProps,
  PagedPickerRequest,
  PagedPickerRow,
  PagedPickerSelection,
  PagedPickerState,
} from './types';

const DIMENSIONS: readonly PagedPickerDimension[] = [
  { key: 'group', label: 'Group' },
  { key: 'zone', label: 'Zone' },
];

const STATES: readonly PagedPickerState[] = [
  { id: 'active', label: 'Active', role: 'running' },
  { id: 'waiting', label: 'Waiting', role: 'progress', queued: true },
  { id: 'failed', label: 'Failed', role: 'error' },
];

const GROUPS = ['alpha', 'beta', 'gamma'] as const;
const pad = (n: number) => String(n).padStart(3, '0');

/** `count` rows from number `from`: the group and the state go round three, the zone two, every fourth is in the default set. */
function rows(from: number, count: number): PagedPickerRow[] {
  return Array.from({ length: count }, (_, index) => {
    const n = from + index;
    return {
      id: `item-${pad(n)}`,
      label: `Item ${pad(n)}`,
      values: { group: GROUPS[n % 3] ?? 'alpha', zone: n % 2 === 0 ? 'north' : 'south' },
      default: n % 4 === 0,
      state: STATES[n % 3]?.id,
      figure: `${n * 10} lines`,
    };
  });
}

type Pending<Request, Page> = {
  readonly request: Request;
  readonly signal: AbortSignal;
  readonly resolve: (page: Page) => void;
  readonly reject: (error: unknown) => void;
};

/** A catalog that holds every request until the test answers it. */
function holding() {
  const pending: Array<Pending<PagedPickerRequest, PagedPickerPage>> = [];
  const facets: Array<Pending<PagedPickerFacetRequest, PagedPickerFacetPage>> = [];
  return {
    pending,
    facets,
    loadPage: async (request: PagedPickerRequest, signal: AbortSignal) =>
      new Promise<PagedPickerPage>((resolve, reject) => {
        pending.push({ request, signal, resolve, reject });
      }),
    loadFacetValues: async (request: PagedPickerFacetRequest, signal: AbortSignal) =>
      new Promise<PagedPickerFacetPage>((resolve, reject) => {
        facets.push({ request, signal, resolve, reject });
      }),
  };
}

type HarnessProps = Partial<Omit<PagedPickerProps, 'loadPage'>> &
  Pick<PagedPickerProps, 'loadPage'>;

/** A picker written the way a consumer writes it: the caller holds the selection, and what Apply reports becomes it. */
function Harness({ selection: first = NO_SELECTION, onApply, ...rest }: HarnessProps) {
  const [selection, setSelection] = useState(first);
  return (
    <>
      <PagedPicker
        label="Items"
        trigger="3 of 40 items"
        selection={selection}
        onApply={(result) => {
          onApply?.(result);
          setSelection(result.selection);
        }}
        {...rest}
      />
      <button type="button">elsewhere</button>
    </>
  );
}

const trigger = () => screen.getByRole('button', { name: /of 40 items$/ });
const popup = () => screen.getByRole('dialog', { name: 'Items' });
const search = () => screen.getByRole('searchbox', { name: 'Search Items' });
const list = () => screen.getByRole('listbox', { name: 'Items' });
const options = () => within(list()).queryAllByRole('option');
/** The label of a row: the first line of it, without its values, its state or its figure. */
const labelOf = (row: Element) => row.querySelector('[class*="label"]')?.textContent ?? '';
const ids = () => options().map(labelOf);
const option = (label: string) => options().find((candidate) => labelOf(candidate) === label);
/** The row with this label, which the test says is there. */
const row = (label: string): HTMLElement => {
  const found = option(label);
  if (found === undefined) {
    throw new Error(`No row says "${label}"`);
  }

  return found;
};

/** What the lane of the search field says: what a screen reader is told when a query settles. */
const announced = () => popup().querySelector('[data-ov-lane]')?.textContent ?? '';
const button = (name: string | RegExp) => screen.getByRole('button', { name });
/** What a control that is unavailable says of why: its description. */
const reasonOf = (element: HTMLElement) =>
  (element.getAttribute('aria-describedby') ?? '')
    .split(' ')
    .map((id) => document.getElementById(id)?.textContent ?? '')
    .join(' ')
    .trim();

/** The geometry jsdom does not have: a listbox `height` px high, and rows `row` px high. */
function stubGeometry(height: number, row: number): () => void {
  const rect = Element.prototype.getBoundingClientRect;
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute('role') === 'listbox' ? height : 0;
    },
  });
  Element.prototype.getBoundingClientRect = function getBoundingClientRect(this: Element) {
    const tall = this.getAttribute('data-ov-part') === 'probe' ? row : 0;
    return {
      x: 0,
      y: 0,
      top: 0,
      left: 0,
      right: 0,
      bottom: tall,
      width: 0,
      height: tall,
      toJSON: () => ({}),
    };
  };

  return () => {
    Element.prototype.getBoundingClientRect = rect;
    Reflect.deleteProperty(HTMLElement.prototype, 'clientHeight');
  };
}

/** The reader scrolls the list to `top` px. */
function scrollTo(element: HTMLElement, top: number): void {
  Object.defineProperty(element, 'scrollTop', { configurable: true, writable: true, value: top });
  fireEvent.scroll(element);
}

/** The catalog answers a request, and the promise callbacks it starts run. */
async function answer<Page>(
  request: { readonly resolve: (page: Page) => void } | undefined,
  page: Page,
): Promise<void> {
  await act(async () => {
    request?.resolve(page);
  });
}

const advance = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

const type = (value: string) => {
  fireEvent.change(search(), { target: { value } });
};

let undo: () => void;

beforeEach(() => {
  vi.useFakeTimers({
    toFake: [
      'setTimeout',
      'clearTimeout',
      'setInterval',
      'clearInterval',
      'requestAnimationFrame',
      'cancelAnimationFrame',
      'performance',
      'Date',
    ],
  });
  undo = stubGeometry(240, 24);
});

afterEach(() => {
  undo();
  vi.useRealTimers();
});

/** The picker, open, with its first page answered. */
async function opened(page: PagedPickerPage, props: Partial<Omit<HarnessProps, 'loadPage'>> = {}) {
  const catalog = holding();
  const view = render(
    <Harness loadPage={catalog.loadPage} loadFacetValues={catalog.loadFacetValues} {...props} />,
  );
  fireEvent.click(trigger());
  await answer(catalog.pending[0], page);
  return { ...catalog, ...view };
}

describe('PagedPicker: opening', () => {
  it('opens a dialog named by its label with the focus in its search field, asks for the first page with an abort signal, and draws what comes', async () => {
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} dimensions={DIMENSIONS} states={STATES} />);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(trigger().getAttribute('aria-haspopup')).toBe('dialog');
    expect(trigger().getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(trigger());
    expect(trigger().getAttribute('aria-expanded')).toBe('true');
    expect(popup()).toBeTruthy();
    expect(document.activeElement).toBe(search());
    expect(catalog.pending).toHaveLength(1);
    expect(catalog.pending[0]?.request).toEqual({
      text: '',
      where: [],
      states: [],
      cursor: undefined,
    });
    expect(catalog.pending[0]?.signal.aborted).toBe(false);

    await answer(catalog.pending[0], { rows: rows(0, 3), matching: 3 });
    const [first] = options();
    // The row says its label, the values of the dimensions in the order of the dimensions, its state in words and its figure.
    expect(first?.textContent).toContain('Item 000');
    expect(first?.textContent).toContain('alpha · north');
    expect(within(row('Item 000')).getByText('Active')).toBeTruthy();
    expect(first?.textContent).toContain('0 lines');
    expect(options()).toHaveLength(3);
  });

  it('asks nothing while it is closed, and says a loading line (no option, and outside the list) until the first page comes', async () => {
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} />);
    expect(catalog.pending).toHaveLength(0);
    fireEvent.click(trigger());
    expect(options()).toHaveLength(0);
    expect(within(popup()).getByText('Loading…')).toBeTruthy();
    expect(within(list()).queryByText('Loading…')).toBeNull();
    await answer(catalog.pending[0], { rows: rows(0, 2) });
    expect(within(popup()).queryByText('Loading…')).toBeNull();
    expect(options()).toHaveLength(2);
  });

  it('says a catalog with no row matching in words, and says "No match" to a screen reader', async () => {
    await opened({ rows: [], matching: 0 });
    expect(within(popup()).getByText('No matches')).toBeTruthy();
    expect(announced()).toBe('No match');
  });

  it('says why the first page did not come, and asks again for the same query when the reader says Try again', async () => {
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} />);
    fireEvent.click(trigger());
    await act(async () => {
      catalog.pending[0]?.reject(new Error('Forbidden'));
    });
    expect(within(popup()).getByText('Could not load the list: Forbidden')).toBeTruthy();
    fireEvent.click(button('Try again'));
    expect(catalog.pending).toHaveLength(2);
    expect(catalog.pending[1]?.request).toEqual({
      text: '',
      where: [],
      states: [],
      cursor: undefined,
    });
    await answer(catalog.pending[1], { rows: rows(0, 2) });
    expect(options()).toHaveLength(2);
    expect(within(popup()).queryByText(/Could not load/)).toBeNull();
  });

  it('has no axe violation open, with rows, the filters and the footer', async () => {
    await opened(
      {
        rows: rows(0, 6),
        matching: 6,
        facets: [{ key: 'group', values: [{ value: 'alpha', count: 2 }], more: false }],
      },
      {
        dimensions: DIMENSIONS,
        states: STATES,
        footer: '2 selected',
        limit: { label: 'Streams at once', value: 20, min: 1, max: 100 },
      },
    );
    // axe schedules its own work with timers: the clock is the real one for it.
    vi.useRealTimers();
    const result = await axe.run(document.body, {
      rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
    });
    expect(
      result.violations.map(
        (violation) =>
          `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
      ),
    ).toEqual([]);
  });
});

/** What axe finds wrong in the page, as "rule: where". */
async function violations(): Promise<string[]> {
  // axe schedules its own work with timers: the clock is the real one for it.
  vi.useRealTimers();
  const result = await axe.run(document.body, {
    rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
  });
  return result.violations.map(
    (violation) =>
      `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
  );
}

describe('PagedPicker: what axe finds in the states of the list', () => {
  it('finds nothing while the first page is loading, and the list says it is busy', async () => {
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} />);
    fireEvent.click(trigger());
    expect(list().getAttribute('aria-busy')).toBe('true');
    expect(await violations()).toEqual([]);
  });

  it('finds nothing when no row matches, and the list is not busy', async () => {
    await opened({ rows: [], matching: 0 });
    expect(list().getAttribute('aria-busy')).toBeNull();
    expect(await violations()).toEqual([]);
  });

  it('finds nothing when the first page did not come, with its Try again', async () => {
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} />);
    fireEvent.click(trigger());
    await act(async () => {
      catalog.pending[0]?.reject(new Error('Forbidden'));
    });
    expect(list().getAttribute('aria-busy')).toBeNull();
    expect(await violations()).toEqual([]);
  });

  it('finds nothing while a later page is loading, and the list says it is busy, and none when it did not come, with its Try again', async () => {
    const { pending } = await opened({ rows: rows(0, 50), next: 'p2' });
    scrollTo(list(), 24 * 40);
    expect(list().getAttribute('aria-busy')).toBe('true');
    expect(await violations()).toEqual([]);
    await act(async () => {
      pending[1]?.reject(new Error('Timed out'));
    });
    expect(list().getAttribute('aria-busy')).toBeNull();
    expect(within(popup()).getByText('Could not load more: Timed out')).toBeTruthy();
    expect(await violations()).toEqual([]);
  });

  it('finds nothing when the list holds as many rows as it will and says there are more', async () => {
    await opened({ rows: rows(0, 2000), next: 'p2', matching: 5000 });
    scrollTo(list(), 24 * 2000);
    expect(within(popup()).getByText('Showing 2,000 of 5,000, refine the search')).toBeTruthy();
    expect(await violations()).toEqual([]);
  });
});

describe('PagedPicker: placement', () => {
  /** A window `height` px high, and a button of the part at `top` (28 px high), whose dialog would be 800 px high. jsdom has no layout: the window and the button move by what the test says. */
  function stubWindow(height: number, top: number) {
    let anchorTop = top;
    const size = (value: number) => {
      Object.defineProperty(document.documentElement, 'clientHeight', {
        configurable: true,
        value,
      });
    };

    size(height);
    Object.defineProperty(document.documentElement, 'clientWidth', {
      configurable: true,
      value: 800,
    });
    const geometry = Element.prototype.getBoundingClientRect;
    const spy = vi
      .spyOn(Element.prototype, 'getBoundingClientRect')
      .mockImplementation(function getBoundingClientRect(this: Element) {
        if (this.getAttribute('aria-haspopup') === 'dialog') {
          return {
            x: 100,
            y: anchorTop,
            top: anchorTop,
            left: 100,
            right: 220,
            bottom: anchorTop + 28,
            width: 120,
            height: 28,
            toJSON: () => ({}),
          };
        }

        if (this.getAttribute('data-ov-part') === 'popup') {
          return {
            x: 0,
            y: 0,
            top: 0,
            left: 0,
            right: 400,
            bottom: 800,
            width: 400,
            height: 800,
            toJSON: () => ({}),
          };
        }

        return geometry.call(this);
      });
    return {
      /** The button is `value` px from the top of the window now. */
      moveTo: (value: number) => {
        anchorTop = value;
      },
      /** The window is `value` px high now. */
      resizeTo: size,
      restore: () => {
        spy.mockRestore();
        Reflect.deleteProperty(document.documentElement, 'clientHeight');
        Reflect.deleteProperty(document.documentElement, 'clientWidth');
      },
    };
  }

  it('holds the dialog to the room its button leaves on the side with more room, so it never covers the button', async () => {
    const { restore } = stubWindow(1000, 600);
    try {
      await opened({ rows: rows(0, 3), matching: 3 });
      // Above the button there are 592 px (its top, less the 4 px gap and the 4 px margin) and below it 364; the dialog is 800 px high.
      expect(popup().getAttribute('data-ov-side')).toBe('top');
      expect(popup().style.getPropertyValue('--_max')).toBe('592px');
    } finally {
      restore();
    }
  });

  it('puts no limit on the height of a dialog that fits the room', async () => {
    const { restore } = stubWindow(1000, 100);
    try {
      await opened({ rows: rows(0, 3), matching: 3 });
      expect(popup().getAttribute('data-ov-side')).toBe('bottom');
      expect(popup().style.getPropertyValue('--_max')).toBe('');
    } finally {
      restore();
    }
  });

  it('places the dialog again when the window changes size, and keeps it open with its draft: it neither closes nor applies', async () => {
    const onApply = vi.fn();
    const { restore, resizeTo } = stubWindow(1000, 600);
    try {
      await opened({ rows: rows(0, 3), matching: 3 }, { onApply });
      fireEvent.click(row('Item 001'));
      expect(popup().getAttribute('data-ov-side')).toBe('top');
      // At 1,500 px high, the dialog (800 px) fits below the button (600 + 28 + 4 gap + 800 + 4 margin).
      resizeTo(1500);
      fireEvent(window, new Event('resize'));
      expect(onApply).not.toHaveBeenCalled();
      expect(popup().getAttribute('data-ov-side')).toBe('bottom');
      expect(popup().style.getPropertyValue('--_max')).toBe('');
      expect(row('Item 001').getAttribute('aria-selected')).toBe('true');
    } finally {
      restore();
    }
  });

  it('places the dialog again when the page or what holds the button scrolls, and not when its own list scrolls', async () => {
    const onApply = vi.fn();
    const { restore, moveTo } = stubWindow(1000, 100);
    try {
      await opened({ rows: rows(0, 3), matching: 3 }, { onApply });
      fireEvent.click(row('Item 001'));
      expect(popup().getAttribute('data-ov-side')).toBe('bottom');
      moveTo(600);
      scrollTo(list(), 0);
      expect(popup().getAttribute('data-ov-side')).toBe('bottom');
      fireEvent.scroll(document);
      expect(onApply).not.toHaveBeenCalled();
      expect(popup().getAttribute('data-ov-side')).toBe('top');
      expect(popup().style.getPropertyValue('--_max')).toBe('592px');
      expect(row('Item 001').getAttribute('aria-selected')).toBe('true');
    } finally {
      restore();
    }
  });

  // The first real run of LOGS-MS (evidence 10-c-picker-limit-40-draft): the footer says what the choice is, and before it that the changes in the dialog are not applied, and a footer that wraps makes the dialog taller. A dialog
  // that was placed for the height it had must be placed again for the height it has now, or it stands where it no longer fits (over its button, or out of the window).
  it('places the dialog again when the words of its footer change, since a footer that wraps makes the dialog taller', async () => {
    // A window 1,000 px high and a button 600 px from its top: a dialog 300 px high fits below it (364 px of room), one 400 px high does not and goes above it.
    Object.defineProperty(document.documentElement, 'clientHeight', {
      configurable: true,
      value: 1000,
    });
    Object.defineProperty(document.documentElement, 'clientWidth', {
      configurable: true,
      value: 800,
    });
    const geometry = Element.prototype.getBoundingClientRect;
    const box = (top: number, height: number) => ({
      x: 100,
      y: top,
      top,
      left: 100,
      right: 520,
      bottom: top + height,
      width: 420,
      height,
      toJSON: () => ({}),
    });
    const spy = vi
      .spyOn(Element.prototype, 'getBoundingClientRect')
      .mockImplementation(function getBoundingClientRect(this: Element) {
        if (this.getAttribute('aria-haspopup') === 'dialog') {
          return box(600, 28);
        }

        if (this.getAttribute('data-ov-part') === 'popup') {
          return box(0, (this.textContent ?? '').includes('Changes not applied') ? 400 : 300);
        }

        return geometry.call(this);
      });
    try {
      const catalog = await opened(
        { rows: rows(0, 3), matching: 3 },
        { footer: '20 of 340 selected, 20 stream (limit 20)' },
      );
      expect(popup().getAttribute('data-ov-side')).toBe('bottom');
      catalog.rerender(
        <Harness
          loadPage={catalog.loadPage}
          loadFacetValues={catalog.loadFacetValues}
          footer="Changes not applied. 20 of 340 selected, 20 stream (limit 20)"
        />,
      );
      expect(popup().getAttribute('data-ov-side')).toBe('top');
      catalog.rerender(
        <Harness
          loadPage={catalog.loadPage}
          loadFacetValues={catalog.loadFacetValues}
          footer="20 of 340 selected, 20 stream (limit 20)"
        />,
      );
      expect(popup().getAttribute('data-ov-side')).toBe('bottom');
    } finally {
      spy.mockRestore();
      Reflect.deleteProperty(document.documentElement, 'clientHeight');
      Reflect.deleteProperty(document.documentElement, 'clientWidth');
    }
  });
});

describe('PagedPicker: the list', () => {
  it('is a multiselectable listbox whose rows say their place in the set, the size of the set when the catalog knows it, and which row is active', async () => {
    await opened({ rows: rows(0, 5), matching: 340 });
    expect(list().getAttribute('aria-multiselectable')).toBe('true');
    options().forEach((row, index) => {
      expect(row.getAttribute('aria-posinset')).toBe(String(index + 1));
      expect(row.getAttribute('aria-setsize')).toBe('340');
    });
    // The first row is the active one until the reader moves.
    expect(list().getAttribute('aria-activedescendant')).toBe(options()[0]?.id);
    expect(options()[0]?.id).not.toBe('');
  });

  it('says the size of the set is not known (-1) when the catalog does not say how many match', async () => {
    await opened({ rows: rows(0, 3), next: 'p2' });
    expect(options().map((row) => row.getAttribute('aria-setsize'))).toEqual(['-1', '-1', '-1']);
  });

  it("draws the glyph of a row's visual between its mark and its label, and none for a row that has none; a glyph the registry lacks is the generic one and never throws", async () => {
    const visuals: ReadonlyArray<PagedPickerRow['visual']> = [
      { visual: 'res:a', fallback: 'server' },
      undefined,
      { visual: 'res:b', fallback: 'not-a-glyph' as IconName },
    ];
    await opened({
      rows: rows(0, 3).map((entry, index) => ({ ...entry, visual: visuals[index] })),
      matching: 3,
    });
    expect(
      options().map(
        (entry) =>
          entry.querySelector('[data-ov-tone] [data-ov-glyph]')?.getAttribute('data-ov-glyph') ??
          null,
      ),
    ).toEqual(['server', null, 'box']);
  });

  it('mounts a window of the rows and not all of them, the rows in view and a few round them, and the window moves with the scroll with every row keeping its place', async () => {
    await opened({ rows: rows(0, 500), matching: 500 });
    // 240 px of 24 px rows is ten rows in view; the overscan and the step add to it, and nothing more.
    expect(options().length).toBeGreaterThanOrEqual(10);
    expect(options().length).toBeLessThan(40);
    expect(ids()[0]).toBe('Item 000');
    scrollTo(list(), 24 * 300);
    expect(options().length).toBeLessThan(40);
    expect(ids()).toContain('Item 300');
    expect(ids()).not.toContain('Item 000');
    const row = option('Item 300');
    expect(row?.getAttribute('aria-posinset')).toBe('301');
    // The active row was left behind with the first row: no row is named that is not mounted.
    expect(list().getAttribute('aria-activedescendant')).toBeNull();
  });

  it('draws each row from its place in the catalog, in two lines when the picker has dimensions to say, and keeps the row height it reads from the stylesheet', async () => {
    undo();
    undo = stubGeometry(240, 40);
    await opened({ rows: rows(0, 500), matching: 500 }, { dimensions: DIMENSIONS });
    // Six rows in view of 40 px.
    expect(options().length).toBeLessThan(40);
    scrollTo(list(), 40 * 200);
    expect(ids()).toContain('Item 200');
    expect(ids()).not.toContain('Item 100');
  });

  it('tells a screen reader how many rows match once the query has settled, one announcement for each query', async () => {
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} />);
    fireEvent.click(trigger());
    expect(announced()).toBe('');
    await answer(catalog.pending[0], { rows: rows(0, 3), matching: 312 });
    expect(announced()).toBe('312 match');

    const said: string[] = [];
    const lane = popup().querySelector('[data-ov-lane]');
    const watcher = new MutationObserver(() => {
      said.push(lane?.textContent ?? '');
    });
    watcher.observe(lane as Node, { childList: true, characterData: true, subtree: true });
    type('w');
    advance(50);
    type('we');
    advance(50);
    type('web');
    advance(150);
    // A new query is on its way: nothing is claimed of it until it has settled.
    expect(announced()).toBe('');
    await answer(catalog.pending[1], { rows: rows(0, 7), matching: 7 });
    watcher.disconnect();
    expect(announced()).toBe('7 match');
    expect(said.filter((text) => text !== '')).toEqual(['7 match']);
  });

  it('counts the rows it has when the catalog does not say, and says there may be more', async () => {
    await opened({ rows: rows(0, 3), next: 'p2' });
    expect(announced()).toBe('3+ match');
  });
});

describe('PagedPicker: the search', () => {
  it('asks once, 150 ms after the last key, with the text as it stands trimmed, and at once on Enter', async () => {
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} />);
    fireEvent.click(trigger());
    await answer(catalog.pending[0], { rows: rows(0, 3) });

    type('w');
    advance(100);
    type('we');
    advance(100);
    type(' web ');
    expect(catalog.pending).toHaveLength(1);
    advance(149);
    expect(catalog.pending).toHaveLength(1);
    advance(1);
    expect(catalog.pending).toHaveLength(2);
    expect(catalog.pending[1]?.request).toEqual({
      text: 'web',
      where: [],
      states: [],
      cursor: undefined,
    });

    type('db');
    expect(catalog.pending).toHaveLength(2);
    fireEvent.keyDown(search(), { key: 'Enter' });
    expect(catalog.pending).toHaveLength(3);
    expect(catalog.pending[2]?.request.text).toBe('db');
    // The timer that was waiting asks nothing more.
    advance(300);
    expect(catalog.pending).toHaveLength(3);
  });

  it('listens to the newest query only: the answer of the one it typed over is dropped whenever it comes, and its request is aborted', async () => {
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} />);
    fireEvent.click(trigger());
    await answer(catalog.pending[0], { rows: rows(0, 3), matching: 3 });

    type('a');
    advance(150);
    type('ab');
    advance(150);
    expect(catalog.pending.map((call) => call.request.text)).toEqual(['', 'a', 'ab']);
    expect(catalog.pending[1]?.signal.aborted).toBe(true);
    expect(catalog.pending[2]?.signal.aborted).toBe(false);
    await answer(catalog.pending[2], { rows: rows(100, 2), matching: 2 });
    await answer(catalog.pending[1], { rows: rows(0, 5), matching: 5 });
    expect(ids()).toEqual(['Item 100', 'Item 101']);
    expect(announced()).toBe('2 match');
  });

  it('forgets the rows of the old query at once: the list says it is loading, and shows none of them', async () => {
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} />);
    fireEvent.click(trigger());
    await answer(catalog.pending[0], { rows: rows(0, 3), matching: 3 });
    type('x');
    advance(150);
    expect(options()).toHaveLength(0);
    expect(within(popup()).getByText('Loading…')).toBeTruthy();
  });
});

describe('PagedPicker: more pages', () => {
  it('asks for the next page when the list scrolls to its end, with the cursor the page gave, says it is loading while it waits, and appends the page', async () => {
    const { pending } = await opened({ rows: rows(0, 50), next: 'p2', matching: 120 });
    expect(pending).toHaveLength(1);
    scrollTo(list(), 24 * 5);
    expect(pending).toHaveLength(1);
    scrollTo(list(), 24 * 40);
    expect(pending).toHaveLength(2);
    expect(pending[1]?.request).toEqual({ text: '', where: [], states: [], cursor: 'p2' });
    expect(within(popup()).getByText('Loading…')).toBeTruthy();
    await answer(pending[1], { rows: rows(50, 50), next: 'p3', matching: 120 });
    expect(within(popup()).queryByText('Loading…')).toBeNull();
    expect(ids()).toContain('Item 050');
    // The window is where it was: it does not ask again until the reader is at the end of what there is.
    expect(pending).toHaveLength(2);
    scrollTo(list(), 24 * 90);
    expect(pending).toHaveLength(3);
    expect(pending[2]?.request.cursor).toBe('p3');
  });

  it('asks for a page at once when the rows it has do not fill the list', async () => {
    const { pending } = await opened({ rows: rows(0, 4), next: 'p2' });
    expect(pending).toHaveLength(2);
    expect(pending[1]?.request.cursor).toBe('p2');
  });

  it('holds 2,000 rows at most, says "Showing 2,000 of 5,000, refine the search" in the line after the list, and asks for no page after that', async () => {
    const { pending } = await opened({ rows: rows(0, 2000), next: 'p2', matching: 5000 });
    scrollTo(list(), 24 * 2000);
    expect(within(popup()).getByText('Showing 2,000 of 5,000, refine the search')).toBeTruthy();
    expect(pending).toHaveLength(1);
    expect(ids().at(-1)).toBe('Item 1999');
    // The rows say they are among 5,000.
    expect(options().at(-1)?.getAttribute('aria-setsize')).toBe('5000');
  });

  it('cuts a page that goes over 2,000 rows, and says the same', async () => {
    const { pending } = await opened({ rows: rows(0, 1500), next: 'p2', matching: 3000 });
    scrollTo(list(), 24 * 1500);
    expect(pending).toHaveLength(2);
    await answer(pending[1], { rows: rows(1500, 1500), next: 'p3', matching: 3000 });
    scrollTo(list(), 24 * 2000);
    expect(ids().at(-1)).toBe('Item 1999');
    expect(within(popup()).getByText('Showing 2,000 of 3,000, refine the search')).toBeTruthy();
    expect(pending).toHaveLength(2);
  });

  it('says a later page did not come, keeps the rows it has, and asks for the same page when the reader says Try again', async () => {
    const { pending } = await opened({ rows: rows(0, 50), next: 'p2' });
    scrollTo(list(), 24 * 40);
    await act(async () => {
      pending[1]?.reject(new Error('Timed out'));
    });
    expect(within(popup()).getByText('Could not load more: Timed out')).toBeTruthy();
    expect(options().length).toBeGreaterThan(10);
    fireEvent.click(button('Try again'));
    expect(pending).toHaveLength(3);
    expect(pending[2]?.request.cursor).toBe('p2');
  });
});

describe('PagedPicker: a catalog that changes under the list (its revision)', () => {
  /** Two pages are loaded and the reader has scrolled to row 50, which is in the second. */
  async function scrolled(props: Partial<Omit<HarnessProps, 'loadPage'>> = {}) {
    const catalog = holding();
    const view = render(<Harness loadPage={catalog.loadPage} revision={1} {...props} />);
    fireEvent.click(trigger());
    await answer(catalog.pending[0], { rows: rows(0, 40), next: 'p2', matching: 80 });
    scrollTo(list(), 24 * 30);
    await answer(catalog.pending[1], { rows: rows(40, 40), next: 'p3', matching: 80 });
    scrollTo(list(), 24 * 50);
    const again = (revision: number) => {
      view.rerender(<Harness loadPage={catalog.loadPage} revision={revision} {...props} />);
    };

    return { ...catalog, again };
  }

  it('reads again from the page that holds the first row in view, and not from the start, when its revision changes', async () => {
    const { pending, again } = await scrolled();
    expect(pending).toHaveLength(2);
    again(1);
    expect(pending).toHaveLength(2);
    again(2);
    expect(pending).toHaveLength(3);
    expect(pending[2]?.request).toEqual({ text: '', where: [], states: [], cursor: 'p2' });
  });

  it('keeps the rows it has while the answer is on its way, keeps the row that is in the place it was as the same element, and keeps the first row in view where it is when rows come in above it', async () => {
    const { pending, again } = await scrolled();
    const before = option('Item 052');
    again(2);
    expect(option('Item 052')).toBe(before);
    const inserted: PagedPickerRow = {
      id: 'item-045x',
      label: 'Item 045x',
      values: { group: 'alpha', zone: 'north' },
    };
    await answer(pending[2], {
      rows: [...rows(40, 5), inserted, ...rows(45, 35)],
      next: 'p3',
      matching: 81,
    });
    // The element of the row is the one it was, whatever its place now: it is keyed by what it is.
    expect(option('Item 052')).toBe(before);
    expect(option('Item 045x')).toBeTruthy();
    // Item 050 was the first row in view, at index 50: it is at 51 now, and the list is scrolled so that it is where it was.
    expect(list().scrollTop).toBe(24 * 51);
  });

  it('does not read again while the pointer is over the list, and does when it leaves', async () => {
    const { pending, again } = await scrolled();
    fireEvent.pointerEnter(list());
    again(2);
    again(3);
    expect(pending).toHaveLength(2);
    fireEvent.pointerLeave(list());
    expect(pending).toHaveLength(3);
    expect(pending[2]?.request.cursor).toBe('p2');
    // One read for the changes that came: the pointer leaving again asks nothing more.
    fireEvent.pointerEnter(list());
    fireEvent.pointerLeave(list());
    expect(pending).toHaveLength(3);
  });

  it('drops the pages after the one it read again, and asks for them when the reader scrolls on', async () => {
    const { pending, again } = await scrolled();
    again(2);
    await answer(pending[2], { rows: rows(40, 40), next: 'p3b', matching: 80 });
    scrollTo(list(), 24 * 78);
    expect(pending.at(-1)?.request.cursor).toBe('p3b');
  });

  it('loses no row when the catalog changes while the next page is on its way: it asks for no page beside the re-read, and goes on from the cursor the re-read gave', async () => {
    const catalog = holding();
    const { pending } = catalog;
    const view = render(<Harness loadPage={catalog.loadPage} revision={1} />);
    fireEvent.click(trigger());
    await answer(pending[0], { rows: rows(0, 40), next: 'p2', matching: 80 });
    // The list is scrolled to its end: the second page is on its way.
    scrollTo(list(), 24 * 30);
    expect(pending).toHaveLength(2);
    expect(pending[1]?.request.cursor).toBe('p2');
    view.rerender(<Harness loadPage={catalog.loadPage} revision={2} />);
    // The re-read took its place, and the list does not ask for the page again beside it.
    expect(pending[1]?.signal.aborted).toBe(true);
    expect(pending).toHaveLength(3);
    expect(pending[2]?.request.cursor).toBeUndefined();
    // A row came in above the end of the first page: item 039 is pushed off it, and the cursor after the page moved.
    const inserted: PagedPickerRow = { id: 'item-010x', label: 'Item 010x' };
    await answer(pending[2], {
      rows: [...rows(0, 10), inserted, ...rows(10, 29)],
      next: 'p2b',
      matching: 81,
    });
    expect(pending).toHaveLength(4);
    expect(pending[3]?.request.cursor).toBe('p2b');
    await answer(pending[3], { rows: rows(39, 41), matching: 81 });
    scrollTo(list(), 24 * 35);
    expect(ids().filter((label) => label === 'Item 039')).toHaveLength(1);
  });

  it('reads again every page the rows in view are in, so that the rows in view that are in the second page stay while the answer is on its way', async () => {
    const { pending, again } = await scrolled();
    // Rows 35 to 44 are in view: the first five are in the first page and the last five in the second.
    scrollTo(list(), 24 * 35);
    again(2);
    expect(pending).toHaveLength(3);
    expect(pending[2]?.request.cursor).toBeUndefined();
    await answer(pending[2], { rows: rows(0, 40), next: 'p2', matching: 80 });
    expect(pending).toHaveLength(4);
    expect(pending[3]?.request.cursor).toBe('p2');
    expect(ids()).toContain('Item 042');
    await answer(pending[3], { rows: rows(40, 40), next: 'p3', matching: 80 });
    expect(ids()).toContain('Item 042');
    expect(pending).toHaveLength(4);
  });

  it('reads the first page again when the catalog changed while it was on its way: its answer may not have seen the change, and the revision is not forgotten', async () => {
    const catalog = holding();
    const { pending } = catalog;
    const view = render(<Harness loadPage={catalog.loadPage} revision={1} />);
    fireEvent.click(trigger());
    view.rerender(<Harness loadPage={catalog.loadPage} revision={2} />);
    expect(pending).toHaveLength(1);
    await answer(pending[0], { rows: rows(0, 3), matching: 3 });
    expect(pending).toHaveLength(2);
    expect(pending[1]?.request.cursor).toBeUndefined();
    await answer(pending[1], { rows: rows(0, 4), matching: 4 });
    expect(options()).toHaveLength(4);
    expect(pending).toHaveLength(2);
  });
});

describe('PagedPicker: what it reports', () => {
  /** Item 000 and item 004 are in the default set, and so are the rows that say so: the selection's one rule covers them. */
  const DEFAULTS: PagedPickerSelection = {
    rules: [{ defaultsOnly: true }],
    include: ['item-001'],
    exclude: ['item-004'],
  };

  it('ticks the rows the selection covers and names, and not the rows it leaves out', async () => {
    await opened({ rows: rows(0, 8), matching: 8 }, { selection: DEFAULTS });
    const ticked = options().map((row) => row.getAttribute('aria-selected'));
    // 000 by the rule, 001 by name, 004 left out though the rule covers it.
    expect(ticked).toEqual(['true', 'true', 'false', 'false', 'false', 'false', 'false', 'false']);
  });

  it('reports nothing until Apply: a tick edits a draft, naming a row no rule covers and leaving out a row a rule covers', async () => {
    const onApply = vi.fn();
    await opened({ rows: rows(0, 8), matching: 8 }, { selection: DEFAULTS, onApply });
    fireEvent.click(row('Item 000'));
    fireEvent.click(row('Item 002'));
    expect(option('Item 000')?.getAttribute('aria-selected')).toBe('false');
    expect(option('Item 002')?.getAttribute('aria-selected')).toBe('true');
    expect(onApply).not.toHaveBeenCalled();
    fireEvent.click(button('Apply'));
    expect(onApply).toHaveBeenCalledTimes(1);
    expect(onApply).toHaveBeenCalledWith({
      selection: {
        rules: [{ defaultsOnly: true }],
        include: ['item-001', 'item-002'],
        exclude: ['item-004', 'item-000'],
      },
      limit: undefined,
    });
  });

  it('takes the exclusion back when a row a rule covers is ticked again, and the name back when a named row is left', async () => {
    const onApply = vi.fn();
    await opened({ rows: rows(0, 8), matching: 8 }, { selection: DEFAULTS, onApply });
    fireEvent.click(row('Item 004'));
    fireEvent.click(row('Item 001'));
    fireEvent.click(button('Apply'));
    expect(onApply).toHaveBeenCalledWith({
      selection: { rules: [{ defaultsOnly: true }], include: [], exclude: [] },
      limit: undefined,
    });
  });

  it('keeps the pin of a row a rule also covers when it is left and ticked again: the draft is as it was, and nothing is reported', async () => {
    const onApply = vi.fn();
    const pinned: PagedPickerSelection = {
      rules: [{ text: 'Item' }],
      include: ['item-001'],
      exclude: [],
    };
    await opened({ rows: rows(0, 4), matching: 4 }, { selection: pinned, onApply });
    fireEvent.click(row('Item 001'));
    expect(option('Item 001')?.getAttribute('aria-selected')).toBe('false');
    fireEvent.click(row('Item 001'));
    expect(option('Item 001')?.getAttribute('aria-selected')).toBe('true');
    fireEvent.click(button('Apply'));
    expect(onApply).not.toHaveBeenCalled();
  });

  it('adds the rule of the search once when the reader says Select all matching, says how many match, and ticks what the rule covers', async () => {
    const onApply = vi.fn();
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} onApply={onApply} />);
    fireEvent.click(trigger());
    await answer(catalog.pending[0], { rows: rows(0, 8), matching: 8 });
    expect(button('Select all 8 matching')).toBeTruthy();
    type('Item 00');
    advance(150);
    await answer(catalog.pending[1], { rows: rows(0, 8), matching: 8 });
    fireEvent.click(button('Select all 8 matching'));
    expect(options().every((row) => row.getAttribute('aria-selected') === 'true')).toBe(true);
    fireEvent.click(button('Select all 8 matching'));
    fireEvent.click(button('Apply'));
    expect(onApply).toHaveBeenCalledTimes(1);
    expect(onApply).toHaveBeenCalledWith({
      selection: { rules: [{ text: 'Item 00' }], include: [], exclude: [] },
      limit: undefined,
    });
  });

  it('keeps Select all matching from adding the rule of the text before the one that is typed: it is unavailable while the field says what the search has not caught up with, and says why', async () => {
    const onApply = vi.fn();
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} onApply={onApply} />);
    fireEvent.click(trigger());
    await answer(catalog.pending[0], { rows: rows(0, 8), matching: 8 });
    type('Item 00');
    // The query that the list shows is the one before: its rule would be "everything", with the sources that come later.
    const all = button('Select all 8 matching');
    expect(all.getAttribute('aria-disabled')).toBe('true');
    expect(reasonOf(all)).toMatch(/search/i);
    fireEvent.click(all);
    fireEvent.click(button('Apply'));
    expect(onApply).not.toHaveBeenCalled();
  });

  it('has Select all matching again when the search has settled, by a pause or by Enter, and a space at the end of the text is no change of it', async () => {
    const onApply = vi.fn();
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} onApply={onApply} />);
    fireEvent.click(trigger());
    await answer(catalog.pending[0], { rows: rows(0, 8), matching: 8 });
    type('Item 00');
    advance(150);
    await answer(catalog.pending[1], { rows: rows(0, 8), matching: 8 });
    expect(button('Select all 8 matching').getAttribute('aria-disabled')).toBeNull();
    type('Item 00 ');
    expect(button('Select all 8 matching').getAttribute('aria-disabled')).toBeNull();
    type('Item 001');
    expect(button('Select all 8 matching').getAttribute('aria-disabled')).toBe('true');
    fireEvent.keyDown(search(), { key: 'Enter' });
    await answer(catalog.pending[2], { rows: rows(1, 1), matching: 1 });
    fireEvent.click(button('Select all 1 matching'));
    fireEvent.click(button('Apply'));
    expect(onApply).toHaveBeenCalledWith({
      selection: { rules: [{ text: 'Item 001' }], include: [], exclude: [] },
      limit: undefined,
    });
  });

  it('says "Select all matching" when the catalog does not say how many match', async () => {
    await opened({ rows: rows(0, 3) });
    expect(button('Select all matching')).toBeTruthy();
  });

  it('empties the draft on Clear', async () => {
    const onApply = vi.fn();
    await opened({ rows: rows(0, 8), matching: 8 }, { selection: DEFAULTS, onApply });
    fireEvent.click(button('Clear'));
    expect(options().some((row) => row.getAttribute('aria-selected') === 'true')).toBe(false);
    fireEvent.click(button('Apply'));
    expect(onApply).toHaveBeenCalledWith({
      selection: { rules: [], include: [], exclude: [] },
      limit: undefined,
    });
  });

  it('keeps Select all matching from a rule while a state filter is set: it says why, and Select the N shown names the rows instead', async () => {
    const onApply = vi.fn();
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} states={STATES} onApply={onApply} />);
    fireEvent.click(trigger());
    await answer(catalog.pending[0], { rows: rows(0, 6), matching: 6 });
    expect(screen.queryByRole('button', { name: /Select the \d+ shown/ })).toBeNull();
    expect(button('Select all 6 matching').getAttribute('aria-disabled')).toBeNull();

    fireEvent.click(screen.getByRole('combobox', { name: 'State' }));
    fireEvent.click(
      within(screen.getByRole('listbox', { name: 'State' })).getByRole('option', {
        name: 'Failed',
      }),
    );
    expect(catalog.pending[1]?.request.states).toEqual(['failed']);
    await answer(catalog.pending[1], {
      rows: [rows(2, 1)[0], rows(5, 1)[0]].filter(
        (row): row is PagedPickerRow => row !== undefined,
      ),
      matching: 2,
    });
    // The state list is a popup of its own; it closes first.
    fireEvent.keyDown(screen.getByRole('listbox', { name: 'State' }), { key: 'Escape' });
    const all = button('Select all 2 matching');
    expect(all.getAttribute('aria-disabled')).toBe('true');
    expect(reasonOf(all)).toMatch(/state/i);
    fireEvent.click(all);
    expect(options().some((row) => row.getAttribute('aria-selected') === 'true')).toBe(false);

    fireEvent.click(button('Select the 2 shown'));
    expect(options().every((row) => row.getAttribute('aria-selected') === 'true')).toBe(true);
    fireEvent.click(button('Apply'));
    expect(onApply).toHaveBeenCalledWith({
      selection: { rules: [], include: ['item-002', 'item-005'], exclude: [] },
      limit: undefined,
    });
  });

  it('does not name more than 1,000 rows at once: Select the N shown is unavailable above that, and says why', async () => {
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} states={STATES} />);
    fireEvent.click(trigger());
    await answer(catalog.pending[0], { rows: rows(0, 3), matching: 3 });
    fireEvent.click(screen.getByRole('combobox', { name: 'State' }));
    fireEvent.click(
      within(screen.getByRole('listbox', { name: 'State' })).getByRole('option', {
        name: 'Failed',
      }),
    );
    await answer(catalog.pending[1], { rows: rows(0, 1001), matching: 1001 });
    const shown = button('Select the 1,001 shown');
    expect(shown.getAttribute('aria-disabled')).toBe('true');
    expect(reasonOf(shown)).toMatch(/1,000/);
    // 1,000 is the bound itself. The list of states stays open while a state is chosen.
    fireEvent.click(
      within(screen.getByRole('listbox', { name: 'State' })).getByRole('option', {
        name: 'Waiting',
      }),
    );
    await answer(catalog.pending[2], { rows: rows(0, 1000), matching: 1000 });
    expect(button('Select the 1,000 shown').getAttribute('aria-disabled')).toBeNull();
  });

  it('says the footer it is given', async () => {
    await opened(
      { rows: rows(0, 2), matching: 2 },
      { footer: '312 selected, 20 stream (limit 20)' },
    );
    expect(within(popup()).getByText('312 selected, 20 stream (limit 20)')).toBeTruthy();
  });

  it('tells the draft to the caller as it changes, so that the footer can say what Apply would do', async () => {
    const onDraftChange = vi.fn();
    await opened({ rows: rows(0, 4), matching: 4 }, { onDraftChange });
    expect(onDraftChange).not.toHaveBeenCalled();
    fireEvent.click(row('Item 001'));
    expect(onDraftChange).toHaveBeenLastCalledWith({
      selection: { rules: [], include: ['item-001'], exclude: [] },
      limit: undefined,
    });
  });
});

describe('PagedPicker: the bound on the rows a selection names', () => {
  /** `count` ids that name no row of the catalog. */
  const named = (count: number) => Array.from({ length: count }, (_, index) => `gone-${index}`);
  const notice = () => within(popup()).queryByRole('status');
  const REASON = /at most 5,000 rows/;

  it('refuses to name a row beyond 5,000 names (included and left out together), says why where it can be read, tells the caller nothing and keeps the draft', async () => {
    const onApply = vi.fn();
    const onDraftChange = vi.fn();
    await opened(
      { rows: rows(0, 4), matching: 4 },
      { selection: { rules: [], include: named(4999), exclude: [] }, onApply, onDraftChange },
    );
    expect(notice()).toBeNull();
    fireEvent.click(row('Item 000'));
    expect(row('Item 000').getAttribute('aria-selected')).toBe('true');
    expect(onDraftChange).toHaveBeenCalledTimes(1);
    expect(notice()).toBeNull();

    fireEvent.click(row('Item 001'));
    expect(row('Item 001').getAttribute('aria-selected')).toBe('false');
    expect(onDraftChange).toHaveBeenCalledTimes(1);
    expect(notice()?.textContent).toMatch(REASON);

    fireEvent.click(button('Apply'));
    expect(onApply).toHaveBeenCalledWith({
      selection: { rules: [], include: [...named(4999), 'item-000'], exclude: [] },
      limit: undefined,
    });
  });

  it('counts the rows a selection leaves out: a row a rule covers is not left out beyond 5,000 names either', async () => {
    const onDraftChange = vi.fn();
    await opened(
      { rows: rows(0, 4), matching: 4 },
      { selection: { rules: [{}], include: [], exclude: named(5000) }, onDraftChange },
    );
    expect(row('Item 000').getAttribute('aria-selected')).toBe('true');
    fireEvent.click(row('Item 000'));
    expect(row('Item 000').getAttribute('aria-selected')).toBe('true');
    expect(onDraftChange).not.toHaveBeenCalled();
    expect(notice()?.textContent).toMatch(REASON);
  });

  it('refuses Select the N shown when it would name more than the bound, and takes nothing of it', async () => {
    const catalog = holding();
    const onDraftChange = vi.fn();
    render(
      <Harness
        loadPage={catalog.loadPage}
        states={STATES}
        selection={{ rules: [], include: named(4999), exclude: [] }}
        onDraftChange={onDraftChange}
      />,
    );
    fireEvent.click(trigger());
    await answer(catalog.pending[0], { rows: rows(0, 3), matching: 3 });
    fireEvent.click(screen.getByRole('combobox', { name: 'State' }));
    fireEvent.click(
      within(screen.getByRole('listbox', { name: 'State' })).getByRole('option', {
        name: 'Active',
      }),
    );
    await answer(catalog.pending[1], { rows: rows(0, 3), matching: 3 });
    fireEvent.keyDown(screen.getByRole('listbox', { name: 'State' }), { key: 'Escape' });
    fireEvent.click(button('Select the 3 shown'));
    expect(options().some((candidate) => candidate.getAttribute('aria-selected') === 'true')).toBe(
      false,
    );
    expect(onDraftChange).not.toHaveBeenCalled();
    expect(notice()?.textContent).toMatch(REASON);
  });

  it('allows what takes a name away, at the bound, and takes the notice away with the next change', async () => {
    const onDraftChange = vi.fn();
    await opened(
      { rows: rows(0, 4), matching: 4 },
      {
        selection: { rules: [], include: ['item-000', ...named(4999)], exclude: [] },
        onDraftChange,
      },
    );
    fireEvent.click(row('Item 001'));
    expect(notice()?.textContent).toMatch(REASON);
    fireEvent.click(row('Item 000'));
    expect(row('Item 000').getAttribute('aria-selected')).toBe('false');
    expect(notice()).toBeNull();
    fireEvent.click(row('Item 001'));
    expect(row('Item 001').getAttribute('aria-selected')).toBe('true');
    expect(onDraftChange).toHaveBeenCalledTimes(2);
  });

  it('does not count a rule, and a rule is no bound: Select all matching works at the bound', async () => {
    await opened(
      { rows: rows(0, 4), matching: 4 },
      { selection: { rules: [], include: named(5000), exclude: [] } },
    );
    fireEvent.click(button('Select all 4 matching'));
    expect(row('Item 000').getAttribute('aria-selected')).toBe('true');
    expect(notice()).toBeNull();
  });

  it('has no axe violation with the notice shown', async () => {
    await opened(
      { rows: rows(0, 4), matching: 4 },
      { selection: { rules: [], include: named(5000), exclude: [] } },
    );
    fireEvent.click(row('Item 000'));
    expect(notice()).toBeTruthy();
    expect(await violations()).toEqual([]);
  });
});

describe('PagedPicker: the limit', () => {
  const LIMIT = { label: 'Streams at once', value: 20, min: 1, max: 100 };
  const field = () => screen.getByRole<HTMLInputElement>('spinbutton', { name: 'Streams at once' });

  it('says the limit, and what is typed in the field is not in the draft until Enter or blur: typing tells the caller nothing', async () => {
    const onDraftChange = vi.fn();
    await opened({ rows: rows(0, 2), matching: 2 }, { limit: LIMIT, onDraftChange });
    expect(field().value).toBe('20');
    fireEvent.change(field(), { target: { value: '35' } });
    expect(onDraftChange).not.toHaveBeenCalled();
    fireEvent.keyDown(field(), { key: 'Enter' });
    expect(onDraftChange).toHaveBeenLastCalledWith({ selection: NO_SELECTION, limit: 35 });
  });

  it('commits what was typed on Enter', async () => {
    const onApply = vi.fn();
    await opened({ rows: rows(0, 2), matching: 2 }, { limit: LIMIT, onApply });
    fireEvent.change(field(), { target: { value: '35' } });
    fireEvent.keyDown(field(), { key: 'Enter' });
    expect(onApply).not.toHaveBeenCalled();
    fireEvent.click(button('Apply'));
    expect(onApply).toHaveBeenCalledWith({ selection: NO_SELECTION, limit: 35 });
  });

  it('commits what was typed on blur', async () => {
    const onApply = vi.fn();
    await opened({ rows: rows(0, 2), matching: 2 }, { limit: LIMIT, onApply });
    fireEvent.change(field(), { target: { value: '40' } });
    fireEvent.blur(field());
    fireEvent.click(button('Apply'));
    expect(onApply).toHaveBeenCalledWith({ selection: NO_SELECTION, limit: 40 });
  });

  it('puts the number back when what was typed is not a whole number from the minimum to the maximum', async () => {
    const onApply = vi.fn();
    await opened({ rows: rows(0, 2), matching: 2 }, { limit: LIMIT, onApply });
    for (const text of ['500', '0', '2.5', 'many', '']) {
      fireEvent.change(field(), { target: { value: text } });
      fireEvent.keyDown(field(), { key: 'Enter' });
      expect(field().value).toBe('20');
    }

    fireEvent.click(button('Apply'));
    expect(onApply).not.toHaveBeenCalled();
  });

  /** The ways the dialog applies its draft: the button, a press outside, the focus leaving, and a press on the trigger. */
  const closers: ReadonlyArray<readonly [string, () => void]> = [
    [
      'Apply',
      () => {
        fireEvent.click(button('Apply'));
      },
    ],
    [
      'a press outside it',
      () => {
        fireEvent.pointerDown(screen.getByRole('button', { name: 'elsewhere' }));
      },
    ],
    [
      'the focus leaving it',
      () => {
        act(() => {
          screen.getByRole('button', { name: 'elsewhere' }).focus();
        });
      },
    ],
    [
      'a press on the trigger',
      () => {
        fireEvent.click(trigger());
      },
    ],
  ];

  it.each(closers)(
    'applies a number that was typed and not committed when it is closed by %s: the press comes before the field is left',
    async (_way, close) => {
      const onApply = vi.fn();
      await opened({ rows: rows(0, 2), matching: 2 }, { limit: LIMIT, onApply });
      fireEvent.change(field(), { target: { value: '50' } });
      close();
      expect(onApply).toHaveBeenCalledTimes(1);
      expect(onApply).toHaveBeenCalledWith({ selection: NO_SELECTION, limit: 50 });
    },
  );

  it('reports the typed number with the rows that were ticked', async () => {
    const onApply = vi.fn();
    await opened({ rows: rows(0, 2), matching: 2 }, { limit: LIMIT, onApply });
    fireEvent.click(row('Item 000'));
    fireEvent.change(field(), { target: { value: '50' } });
    fireEvent.pointerDown(screen.getByRole('button', { name: 'elsewhere' }));
    expect(onApply).toHaveBeenCalledWith({
      selection: { rules: [], include: ['item-000'], exclude: [] },
      limit: 50,
    });
  });

  it.each(['500', '0', '2.5', 'many', ''])(
    'takes a typed %j that is not a whole number from the minimum to the maximum for the limit it was',
    async (text) => {
      const onApply = vi.fn();
      await opened({ rows: rows(0, 2), matching: 2 }, { limit: LIMIT, onApply });
      fireEvent.click(row('Item 000'));
      fireEvent.change(field(), { target: { value: text } });
      fireEvent.pointerDown(screen.getByRole('button', { name: 'elsewhere' }));
      expect(onApply).toHaveBeenCalledWith({
        selection: { rules: [], include: ['item-000'], exclude: [] },
        limit: 20,
      });
    },
  );

  it('reports nothing for a typed number that is the limit it was, and a typed number is discarded with the rest of the draft by Cancel and by Escape', async () => {
    const onApply = vi.fn();
    await opened({ rows: rows(0, 2), matching: 2 }, { limit: LIMIT, onApply });
    fireEvent.change(field(), { target: { value: '20' } });
    fireEvent.click(button('Apply'));
    expect(onApply).not.toHaveBeenCalled();

    fireEvent.click(trigger());
    fireEvent.change(field(), { target: { value: '50' } });
    fireEvent.click(button('Cancel'));
    fireEvent.click(trigger());
    fireEvent.change(field(), { target: { value: '60' } });
    fireEvent.keyDown(list(), { key: 'Escape' });
    expect(onApply).not.toHaveBeenCalled();
  });

  it('fills the field and the draft with the number the raise action says', async () => {
    const onApply = vi.fn();
    await opened(
      { rows: rows(0, 2), matching: 2 },
      { limit: LIMIT, raiseLimit: { label: 'Raise limit to 100', value: 100 }, onApply },
    );
    fireEvent.click(button('Raise limit to 100'));
    expect(field().value).toBe('100');
    fireEvent.click(button('Apply'));
    expect(onApply).toHaveBeenCalledWith({ selection: NO_SELECTION, limit: 100 });
  });

  it('draws no field and reports no limit without one', async () => {
    const onApply = vi.fn();
    await opened({ rows: rows(0, 2), matching: 2 }, { onApply });
    expect(screen.queryByRole('spinbutton')).toBeNull();
    fireEvent.click(row('Item 000'));
    fireEvent.click(button('Apply'));
    expect(onApply).toHaveBeenCalledWith({
      selection: { rules: [], include: ['item-000'], exclude: [] },
      limit: undefined,
    });
  });
});

describe('PagedPicker: Apply and Cancel', () => {
  const changed = async (onApply: Mock, onOpenChange?: Mock) => {
    const view = await opened(
      { rows: rows(0, 4), matching: 4 },
      { onApply, ...(onOpenChange === undefined ? {} : { onOpenChange }) },
    );
    fireEvent.click(row('Item 001'));
    return view;
  };

  it('applies on Apply, closes, and gives the focus back to the trigger', async () => {
    const onApply = vi.fn();
    const onOpenChange = vi.fn();
    await changed(onApply, onOpenChange);
    expect(onOpenChange).toHaveBeenLastCalledWith(true);
    fireEvent.click(button('Apply'));
    expect(onApply).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(trigger());
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
  });

  it('reports nothing on Cancel, closes and gives the focus back, and the next opening starts from the selection the caller has', async () => {
    const onApply = vi.fn();
    await changed(onApply);
    fireEvent.click(button('Cancel'));
    expect(onApply).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(trigger());
    fireEvent.click(trigger());
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  it('reports nothing on Escape from the list, the search field or the footer, closes and gives the focus back', async () => {
    const onApply = vi.fn();
    await changed(onApply);
    fireEvent.keyDown(list(), { key: 'Escape' });
    expect(onApply).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(trigger());
  });

  it('clears the text of the search field on Escape first, and cancels on the Escape after it', async () => {
    const onApply = vi.fn();
    await changed(onApply);
    type('abc');
    fireEvent.keyDown(search(), { key: 'Escape' });
    expect((search() as HTMLInputElement).value).toBe('');
    expect(screen.getByRole('dialog')).toBeTruthy();
    fireEvent.keyDown(search(), { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(onApply).not.toHaveBeenCalled();
  });

  it('applies when it is closed by a press outside it, and leaves the focus where the reader put it', async () => {
    const onApply = vi.fn();
    await changed(onApply);
    fireEvent.pointerDown(screen.getByRole('button', { name: 'elsewhere' }));
    expect(onApply).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('applies when the focus leaves it, and when the trigger is pressed again', async () => {
    const onApply = vi.fn();
    await changed(onApply);
    act(() => {
      screen.getByRole('button', { name: 'elsewhere' }).focus();
    });
    expect(onApply).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'elsewhere' }));
  });

  it('applies when the trigger is pressed while it is open', async () => {
    const onApply = vi.fn();
    await changed(onApply);
    fireEvent.click(trigger());
    expect(onApply).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('tells its caller that it closed when it goes while it is open, and says nothing when it goes closed', async () => {
    const onOpenChange = vi.fn();
    const view = await opened({ rows: rows(0, 2), matching: 2 }, { onOpenChange });
    expect(onOpenChange.mock.calls).toEqual([[true]]);
    view.unmount();
    expect(onOpenChange.mock.calls).toEqual([[true], [false]]);

    const catalog = holding();
    const closed = render(<Harness loadPage={catalog.loadPage} onOpenChange={onOpenChange} />);
    onOpenChange.mockClear();
    closed.unmount();
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  describe.each([
    ['Apply', () => fireEvent.click(button('Apply'))],
    ['Cancel', () => fireEvent.click(button('Cancel'))],
    ['Escape', () => fireEvent.keyDown(list(), { key: 'Escape' })],
    [
      'a press outside it',
      () => fireEvent.pointerDown(screen.getByRole('button', { name: 'elsewhere' })),
    ],
    ['the trigger', () => fireEvent.click(trigger())],
  ])('when it is closed by %s', (_name, close) => {
    it('aborts the request for the next page that is on its way', async () => {
      const { pending } = await opened({ rows: rows(0, 50), next: 'p2' });
      scrollTo(list(), 24 * 40);
      expect(pending).toHaveLength(2);
      expect(pending[1]?.signal.aborted).toBe(false);
      close();
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(pending[1]?.signal.aborted).toBe(true);
    });

    it('aborts the request for the first page when it has not come', async () => {
      const catalog = holding();
      render(<Harness loadPage={catalog.loadPage} />);
      fireEvent.click(trigger());
      expect(catalog.pending[0]?.signal.aborted).toBe(false);
      close();
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(catalog.pending[0]?.signal.aborted).toBe(true);
    });
  });

  it('reports nothing when nothing changed, however it is closed', async () => {
    const onApply = vi.fn();
    await opened({ rows: rows(0, 4), matching: 4 }, { onApply });
    fireEvent.click(button('Apply'));
    fireEvent.click(trigger());
    fireEvent.pointerDown(screen.getByRole('button', { name: 'elsewhere' }));
    expect(onApply).not.toHaveBeenCalled();
  });

  it('reports nothing when the draft was put back as it was', async () => {
    const onApply = vi.fn();
    await opened({ rows: rows(0, 4), matching: 4 }, { onApply });
    fireEvent.click(row('Item 001'));
    fireEvent.click(row('Item 001'));
    fireEvent.click(button('Apply'));
    expect(onApply).not.toHaveBeenCalled();
  });
});

describe('PagedPicker: where the focus stays', () => {
  it('does not let a press on the dialog take the focus out of it: the padding, the footer and its buttons are not focus targets, and the search field, the limit field and the list are', async () => {
    const limit = { label: 'Streams at once', value: 20, min: 1, max: 100 };
    await opened({ rows: rows(0, 4), matching: 4 }, { footer: '2 selected', limit });
    // A press whose default is prevented takes no focus: `fireEvent` says whether the event was left alone.
    for (const target of [
      popup(),
      button('Clear'),
      button('Apply'),
      within(popup()).getByText('2 selected'),
    ]) {
      expect(fireEvent.mouseDown(target)).toBe(false);
    }

    for (const target of [
      search(),
      screen.getByRole('spinbutton', { name: 'Streams at once' }),
      list(),
      row('Item 000'),
    ]) {
      expect(fireEvent.mouseDown(target)).toBe(true);
    }
  });

  it('puts the focus on the list when Try again is pressed, since the button goes with the failure: Escape still closes the dialog', async () => {
    const catalog = holding();
    render(<Harness loadPage={catalog.loadPage} />);
    fireEvent.click(trigger());
    await act(async () => {
      catalog.pending[0]?.reject(new Error('Forbidden'));
    });
    act(() => {
      button('Try again').focus();
    });
    fireEvent.click(button('Try again'));
    expect(document.activeElement).toBe(list());
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('puts the focus on the list when Try again is pressed for a page after the first', async () => {
    const { pending } = await opened({ rows: rows(0, 50), next: 'p2' });
    scrollTo(list(), 24 * 40);
    await act(async () => {
      pending[1]?.reject(new Error('Timed out'));
    });
    act(() => {
      button('Try again').focus();
    });
    fireEvent.click(button('Try again'));
    expect(document.activeElement).toBe(list());
  });
});

describe('PagedPicker: the keyboard', () => {
  /** What Tab visits in the dialog, in the order of the document: the controls that are in the tab order. */
  const stops = () =>
    [...popup().querySelectorAll<HTMLElement>('button, input, select, textarea, [tabindex]')]
      .filter(
        (element) =>
          element.tabIndex >= 0 &&
          !element.hidden &&
          element.getAttribute('aria-hidden') !== 'true',
      )
      .map(
        (element) => element.getAttribute('aria-label') ?? element.textContent ?? element.tagName,
      );

  it('has every control in the tab order, in the order of the page: the search, the filters, the list, the selection, the limit, Cancel and Apply', async () => {
    await opened(
      { rows: rows(0, 4), matching: 4 },
      {
        dimensions: DIMENSIONS,
        states: STATES,
        limit: { label: 'Streams at once', value: 20, min: 1, max: 100 },
        raiseLimit: { label: 'Raise limit to 100', value: 100 },
      },
    );
    expect(stops()).toEqual([
      'Search Items',
      'Group',
      'Zone',
      'State',
      'Items',
      'Select all 4 matching',
      'Clear',
      'Streams at once',
      'Raise limit to 100',
      'Cancel',
      'Apply',
    ]);
  });

  it('moves the active row with the arrows without going round, to the first and last loaded row with Home and End, and by a screenful with Page Up and Page Down', async () => {
    await opened({ rows: rows(0, 50), next: 'p2', matching: 90 });
    const active = () =>
      document.getElementById(list().getAttribute('aria-activedescendant') ?? '')?.textContent ??
      '';
    act(() => {
      list().focus();
    });
    expect(active()).toContain('Item 000');
    fireEvent.keyDown(list(), { key: 'ArrowDown' });
    fireEvent.keyDown(list(), { key: 'ArrowDown' });
    expect(active()).toContain('Item 002');
    fireEvent.keyDown(list(), { key: 'ArrowUp' });
    expect(active()).toContain('Item 001');
    fireEvent.keyDown(list(), { key: 'ArrowUp' });
    fireEvent.keyDown(list(), { key: 'ArrowUp' });
    expect(active()).toContain('Item 000');
    fireEvent.keyDown(list(), { key: 'End' });
    // The last row that is loaded, not the last row there is.
    expect(active()).toContain('Item 049');
    fireEvent.keyDown(list(), { key: 'ArrowDown' });
    expect(active()).toContain('Item 049');
    fireEvent.keyDown(list(), { key: 'Home' });
    expect(active()).toContain('Item 000');
    fireEvent.keyDown(list(), { key: 'PageDown' });
    expect(active()).toContain('Item 009');
    fireEvent.keyDown(list(), { key: 'PageUp' });
    expect(active()).toContain('Item 000');
  });

  it('keeps the active row in view as it moves, and asks for the next page when it reaches the end of what is loaded', async () => {
    const { pending } = await opened({ rows: rows(0, 30), next: 'p2', matching: 60 });
    act(() => {
      list().focus();
    });
    fireEvent.keyDown(list(), { key: 'End' });
    expect(list().scrollTop).toBeGreaterThan(0);
    expect(ids()).toContain('Item 029');
    expect(list().getAttribute('aria-activedescendant')).toBe(option('Item 029')?.id);
    expect(pending).toHaveLength(2);
  });

  it('ticks the active row with Space and with Enter, and does not take the keys of the search field', async () => {
    const onApply = vi.fn();
    await opened({ rows: rows(0, 6), matching: 6 }, { onApply });
    act(() => {
      list().focus();
    });
    fireEvent.keyDown(list(), { key: 'ArrowDown' });
    fireEvent.keyDown(list(), { key: ' ' });
    expect(option('Item 001')?.getAttribute('aria-selected')).toBe('true');
    fireEvent.keyDown(list(), { key: 'ArrowDown' });
    fireEvent.keyDown(list(), { key: 'Enter' });
    expect(option('Item 002')?.getAttribute('aria-selected')).toBe('true');
    expect(onApply).not.toHaveBeenCalled();
    // Home in the search field moves its caret: the list does not hear it.
    fireEvent.keyDown(search(), { key: 'End' });
    expect(list().getAttribute('aria-activedescendant')).toBe(option('Item 002')?.id);
  });

  it('moves the focus from the search field to the list with the Down arrow', async () => {
    await opened({ rows: rows(0, 6), matching: 6 });
    fireEvent.keyDown(search(), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(list());
  });

  it('keeps the active row when the rows come again from the catalog: it is named by the row and not by its place', async () => {
    const { pending, again } = await (async () => {
      const catalog = holding();
      const view = render(<Harness loadPage={catalog.loadPage} revision={1} />);
      fireEvent.click(trigger());
      await answer(catalog.pending[0], { rows: rows(0, 12), matching: 12 });
      return {
        ...catalog,
        again: (revision: number) => {
          view.rerender(<Harness loadPage={catalog.loadPage} revision={revision} />);
        },
      };
    })();
    act(() => {
      list().focus();
    });
    fireEvent.keyDown(list(), { key: 'ArrowDown' });
    fireEvent.keyDown(list(), { key: 'ArrowDown' });
    const named = () =>
      document.getElementById(list().getAttribute('aria-activedescendant') ?? '')?.textContent ??
      '';
    expect(named()).toContain('Item 002');
    again(2);
    await answer(pending[1], {
      rows: [{ id: 'item-new', label: 'Item new' }, ...rows(0, 12)],
      matching: 13,
    });
    expect(named()).toContain('Item 002');
  });

  /** A picker with `count` rows in one page, its list focused, that reads again when the revision changes. */
  async function readable(count: number) {
    const catalog = holding();
    const view = render(<Harness loadPage={catalog.loadPage} revision={1} />);
    fireEvent.click(trigger());
    await answer(catalog.pending[0], { rows: rows(0, count), matching: count });
    act(() => {
      list().focus();
    });
    return {
      ...catalog,
      again: (revision: number) => {
        view.rerender(<Harness loadPage={catalog.loadPage} revision={revision} />);
      },
    };
  }

  const named = () =>
    document.getElementById(list().getAttribute('aria-activedescendant') ?? '')?.textContent ?? '';

  it('goes on from the place of the active row when a re-read drops it: the row that is last now is the active one, and the next arrow key does not go back to the top of the list', async () => {
    const { pending, again } = await readable(200);
    fireEvent.keyDown(list(), { key: 'End' });
    expect(named()).toContain('Item 199');
    again(2);
    await answer(pending[1], { rows: rows(0, 199), matching: 199 });
    expect(named()).toContain('Item 198');
    fireEvent.keyDown(list(), { key: 'ArrowUp' });
    expect(named()).toContain('Item 197');
    expect(list().scrollTop).toBeGreaterThan(24 * 150);
  });

  it('makes the row that took the place of the active row the active one when a re-read drops it from the middle of the list', async () => {
    const { pending, again } = await readable(100);
    for (let step = 0; step < 50; step += 1) {
      fireEvent.keyDown(list(), { key: 'ArrowDown' });
    }

    expect(named()).toContain('Item 050');
    again(2);
    await answer(pending[1], {
      rows: rows(0, 100).filter((entry) => entry.id !== 'item-050'),
      matching: 99,
    });
    expect(named()).toContain('Item 051');
    fireEvent.keyDown(list(), { key: 'ArrowDown' });
    expect(named()).toContain('Item 052');
  });

  it('follows the active row when rows come in above it, so that the place it goes on from is the place it had last', async () => {
    const { pending, again } = await readable(100);
    for (let step = 0; step < 50; step += 1) {
      fireEvent.keyDown(list(), { key: 'ArrowDown' });
    }

    const added = ['a', 'b', 'c'].map((name): PagedPickerRow => ({
      id: `new-${name}`,
      label: `New ${name}`,
    }));
    again(2);
    await answer(pending[1], { rows: [...added, ...rows(0, 100)], matching: 103 });
    expect(named()).toContain('Item 050');
    again(3);
    await answer(pending[2], {
      rows: [...added, ...rows(0, 100).filter((entry) => entry.id !== 'item-050')],
      matching: 102,
    });
    expect(named()).toContain('Item 051');
  });
});

describe('PagedPicker: the facets', () => {
  const FACETS = [
    {
      key: 'group',
      values: [
        { value: 'alpha', count: 12 },
        { value: 'beta', count: 8 },
        { value: 'gamma', count: 5 },
      ],
      more: true,
    },
    {
      key: 'zone',
      values: [
        { value: 'north', count: 15 },
        { value: 'south', count: 10 },
      ],
      more: false,
    },
  ];
  const facetList = (name: string) => screen.getByRole('listbox', { name });
  const facetOptions = (name: string) => within(facetList(name)).queryAllByRole('option');
  const facetOption = (name: string, index: number): HTMLElement => {
    const found = facetOptions(name).at(index);
    if (found === undefined) {
      throw new Error(`No value at ${String(index)} in ${name}`);
    }

    return found;
  };

  async function withFacets(props: Partial<Omit<HarnessProps, 'loadPage'>> = {}) {
    return opened(
      { rows: rows(0, 6), matching: 25, facets: FACETS },
      { dimensions: DIMENSIONS, ...props },
    );
  }

  it('has a button for each dimension, which lists the values of the dimension with their counts and opens a list of its own', async () => {
    await withFacets();
    expect(button('Group').getAttribute('aria-haspopup')).toBe('dialog');
    expect(button('Group').getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(button('Group'));
    expect(button('Group').getAttribute('aria-expanded')).toBe('true');
    expect(facetList('Group').getAttribute('aria-multiselectable')).toBe('true');
    expect(facetOptions('Group').map((value) => value.textContent)).toEqual([
      'alpha12',
      'beta8',
      'gamma5',
    ]);
    expect(facetOptions('Group').map((value) => value.getAttribute('aria-selected'))).toEqual([
      'false',
      'false',
      'false',
    ]);
  });

  it('draws the count of a value in the count box of the kit, at the end of its row, and no box for a value with no count', async () => {
    const { facets } = await withFacets({ dimensions: DIMENSIONS });
    fireEvent.click(button('Group'));
    expect(
      facetOptions('Group').map(
        (value) => value.querySelector('[data-ov-part="count-box"]')?.textContent,
      ),
    ).toEqual(['12', '8', '5']);
    for (const value of facetOptions('Group')) {
      expect(
        value.lastElementChild?.contains(value.querySelector('[data-ov-part="count-box"]')),
      ).toBe(true);
    }

    fireEvent.click(button('More values'));
    await answer(facets[0], {
      values: [{ value: 'alpha', count: 12 }, { value: 'delta' }],
      next: undefined,
    });
    expect(
      facetOptions('Group').map(
        (value) => value.querySelector('[data-ov-part="count-box"]')?.textContent,
      ),
    ).toEqual(['12', undefined]);
  });

  it('narrows the search by the values it is given, at once, and says what is chosen on its button', async () => {
    const { pending } = await withFacets();
    fireEvent.click(button('Group'));
    fireEvent.click(facetOption('Group', 0));
    expect(pending).toHaveLength(2);
    expect(pending[1]?.request).toEqual({
      text: '',
      where: [{ key: 'group', values: ['alpha'] }],
      states: [],
      cursor: undefined,
    });
    expect(button('Group: alpha')).toBeTruthy();
    expect(facetOptions('Group')[0]?.getAttribute('aria-selected')).toBe('true');
    fireEvent.click(facetOption('Group', 1));
    expect(pending[2]?.request.where).toEqual([{ key: 'group', values: ['alpha', 'beta'] }]);
    expect(button('Group: 2')).toBeTruthy();
    fireEvent.click(facetOption('Group', 0));
    fireEvent.click(facetOption('Group', 1));
    expect(pending.at(-1)?.request.where).toEqual([]);
    expect(button('Group')).toBeTruthy();
  });

  it('shows the counts of the last answer while the next one is on its way, and the new ones when it has come', async () => {
    const { pending } = await withFacets();
    fireEvent.click(button('Zone'));
    fireEvent.click(facetOption('Zone', 0));
    expect(facetOptions('Zone').map((value) => value.textContent)).toEqual(['north15', 'south10']);
    await answer(pending[1], {
      rows: rows(0, 3),
      matching: 12,
      facets: [
        {
          key: 'zone',
          values: [
            { value: 'north', count: 12 },
            { value: 'south', count: 0 },
          ],
          more: false,
        },
      ],
    });
    expect(facetOptions('Zone').map((value) => value.textContent)).toEqual(['north12', 'south0']);
  });

  it('asks the catalog for the values of the dimension, from the start, when the reader asks for more, and lists them as they come', async () => {
    const { facets } = await withFacets({ dimensions: DIMENSIONS });
    fireEvent.click(button('Group'));
    expect(facets).toHaveLength(0);
    fireEvent.click(button('More values'));
    expect(facets).toHaveLength(1);
    expect(facets[0]?.request).toEqual({ key: 'group', text: '', cursor: undefined });
    expect(
      within(screen.getByRole('dialog', { name: 'Group' })).getByText('Loading…'),
    ).toBeTruthy();
    await answer(facets[0], {
      values: [{ value: 'alpha', count: 12 }, { value: 'delta' }, { value: 'epsilon', count: 1 }],
      next: 'f2',
    });
    expect(facetOptions('Group').map((value) => value.textContent)).toEqual([
      'alpha12',
      'delta',
      'epsilon1',
    ]);
    // The list has what it asked for: the button that asked is gone.
    expect(screen.queryByRole('button', { name: 'More values' })).toBeNull();
  });

  it('pages through the values when the list scrolls to its end, and narrows them by the text in its own search field, 150 ms after the last key', async () => {
    const { facets } = await withFacets();
    fireEvent.click(button('Group'));
    fireEvent.click(button('More values'));
    await answer(facets[0], {
      values: Array.from({ length: 40 }, (_, index) => ({ value: `v${pad(index)}` })),
      next: 'f2',
    });
    scrollTo(facetList('Group'), 24 * 35);
    expect(facets).toHaveLength(2);
    expect(facets[1]?.request.cursor).toBe('f2');
    await answer(facets[1], { values: [{ value: 'v040' }] });

    const field = screen.getByRole('searchbox', { name: 'Search Group' });
    fireEvent.change(field, { target: { value: 'v0' } });
    advance(149);
    expect(facets).toHaveLength(2);
    advance(1);
    expect(facets).toHaveLength(3);
    expect(facets[2]?.request).toEqual({ key: 'group', text: 'v0', cursor: undefined });
    await answer(facets[2], { values: [{ value: 'v000' }] });
    expect(facetOptions('Group').map((value) => value.textContent)).toEqual(['v000']);
  });

  it('aborts the request for the values when the list of a dimension closes, and when the picker that holds it does', async () => {
    const { facets } = await withFacets();
    fireEvent.click(button('Group'));
    fireEvent.click(button('More values'));
    expect(facets[0]?.signal.aborted).toBe(false);
    fireEvent.keyDown(facetList('Group'), { key: 'Escape' });
    expect(screen.queryByRole('listbox', { name: 'Group' })).toBeNull();
    expect(facets[0]?.signal.aborted).toBe(true);

    fireEvent.click(button('Group'));
    fireEvent.click(button('More values'));
    expect(facets[1]?.signal.aborted).toBe(false);
    fireEvent.click(button('Cancel'));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(facets[1]?.signal.aborted).toBe(true);
  });

  it('holds 1,000 values at most, says "Showing 1,000, refine the search" in the line after the list, says the set is larger (-1), and asks for no page after that', async () => {
    const { facets } = await withFacets();
    fireEvent.click(button('Group'));
    fireEvent.click(button('More values'));
    await answer(facets[0], {
      values: Array.from({ length: 1000 }, (_, index) => ({ value: `v${pad(index)}` })),
      next: 'f2',
    });
    scrollTo(facetList('Group'), 24 * 1000);
    expect(
      within(screen.getByRole('dialog', { name: 'Group' })).getByText(
        'Showing 1,000, refine the search',
      ),
    ).toBeTruthy();
    expect(facets).toHaveLength(1);
    expect(facetOptions('Group').at(-1)?.textContent).toBe('v999');
    expect(facetOptions('Group').at(-1)?.getAttribute('aria-setsize')).toBe('-1');
  });

  it('has a search field in a facet that has more values, and none in one that has no more', async () => {
    await withFacets();
    fireEvent.click(button('Zone'));
    expect(screen.queryByRole('searchbox', { name: 'Search Zone' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'More values' })).toBeNull();
    fireEvent.keyDown(facetList('Zone'), { key: 'Escape' });
    fireEvent.click(button('Group'));
    expect(screen.getByRole('searchbox', { name: 'Search Group' })).toBeTruthy();
  });

  it('takes the filters into the rule that Select all matching adds', async () => {
    const onApply = vi.fn();
    const { pending } = await withFacets({ onApply });
    fireEvent.click(button('Group'));
    fireEvent.click(facetOption('Group', 0));
    fireEvent.keyDown(facetList('Group'), { key: 'Escape' });
    await answer(pending[1], { rows: rows(0, 3), matching: 9, facets: FACETS });
    fireEvent.click(button('Select all 9 matching'));
    fireEvent.click(button('Apply'));
    expect(onApply).toHaveBeenCalledWith({
      selection: {
        rules: [{ where: [{ key: 'group', values: ['alpha'] }] }],
        include: [],
        exclude: [],
      },
      limit: undefined,
    });
  });

  it('closes its list on Escape and gives the focus back to its button, and the picker stays; the next Escape cancels the picker', async () => {
    const onApply = vi.fn();
    await withFacets({ onApply });
    fireEvent.click(button('Group'));
    fireEvent.keyDown(facetList('Group'), { key: 'Escape' });
    expect(screen.queryByRole('listbox', { name: 'Group' })).toBeNull();
    expect(document.activeElement).toBe(button('Group'));
    expect(screen.getByRole('dialog', { name: 'Items' })).toBeTruthy();
    fireEvent.keyDown(button('Group'), { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(onApply).not.toHaveBeenCalled();
  });

  it('does not close the picker when a value is chosen, and moves through the values with the arrows and chooses with Space', async () => {
    const { pending } = await withFacets();
    fireEvent.click(button('Group'));
    expect(screen.getByRole('dialog', { name: 'Items' })).toBeTruthy();
    const box = facetList('Group');
    fireEvent.keyDown(box, { key: 'ArrowDown' });
    fireEvent.keyDown(box, { key: ' ' });
    expect(pending.at(-1)?.request.where).toEqual([{ key: 'group', values: ['beta'] }]);
  });

  it('has no facet button without dimensions', async () => {
    await opened({ rows: rows(0, 3), matching: 3, facets: FACETS });
    expect(screen.queryByRole('button', { name: 'Group' })).toBeNull();
  });

  it('lists nothing for a dimension the catalog said nothing of', async () => {
    await opened({ rows: rows(0, 3), matching: 3 }, { dimensions: DIMENSIONS });
    fireEvent.click(button('Group'));
    expect(facetOptions('Group')).toHaveLength(0);
  });

  it('does not let a press on the dialog of a dimension take the focus out of it, and leaves the search field and the values alone', async () => {
    await withFacets();
    fireEvent.click(button('Group'));
    for (const target of [screen.getByRole('dialog', { name: 'Group' }), button('More values')]) {
      expect(fireEvent.mouseDown(target)).toBe(false);
    }

    for (const target of [
      screen.getByRole('searchbox', { name: 'Search Group' }),
      facetList('Group'),
      facetOption('Group', 0),
    ]) {
      expect(fireEvent.mouseDown(target)).toBe(true);
    }
  });

  it('puts the focus on the list of values when More values is pressed, since the button goes with the press: Escape closes the list and gives the focus back to its button', async () => {
    await withFacets();
    fireEvent.click(button('Group'));
    act(() => {
      button('More values').focus();
    });
    fireEvent.click(button('More values'));
    expect(document.activeElement).toBe(facetList('Group'));
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    expect(screen.queryByRole('listbox', { name: 'Group' })).toBeNull();
    expect(document.activeElement).toBe(button('Group'));
  });

  it('puts the focus on the list of values when Clear is pressed, since the button goes with the choice', async () => {
    await withFacets();
    fireEvent.click(button('Group'));
    fireEvent.click(facetOption('Group', 0));
    act(() => {
      button('Clear Group').focus();
    });
    fireEvent.click(button('Clear Group'));
    expect(document.activeElement).toBe(facetList('Group'));
  });

  it('puts the focus on the list of values when Try again is pressed for the values that did not come', async () => {
    const { facets } = await withFacets();
    fireEvent.click(button('Group'));
    fireEvent.click(button('More values'));
    await act(async () => {
      facets[0]?.reject(new Error('Timed out'));
    });
    act(() => {
      button('Try again').focus();
    });
    fireEvent.click(button('Try again'));
    expect(document.activeElement).toBe(facetList('Group'));
  });
});

describe('PagedPicker: what axe finds in the states of the list of a dimension', () => {
  const FACETS = [
    {
      key: 'group',
      values: [
        { value: 'alpha', count: 12 },
        { value: 'beta', count: 8 },
      ],
      more: true,
    },
  ];
  const open = async () => {
    const view = await opened(
      { rows: rows(0, 6), matching: 25, facets: FACETS },
      { dimensions: DIMENSIONS },
    );
    fireEvent.click(button('Group'));
    fireEvent.click(button('More values'));
    return view;
  };

  const facetList = () => screen.getByRole('listbox', { name: 'Group' });

  it('finds nothing while the values are loading, and the list says it is busy', async () => {
    await open();
    expect(facetList().getAttribute('aria-busy')).toBe('true');
    expect(await violations()).toEqual([]);
  });

  it('finds nothing when the dimension has no value, and the list is not busy', async () => {
    const { facets } = await open();
    await answer(facets[0], { values: [] });
    expect(facetList().getAttribute('aria-busy')).toBeNull();
    expect(await violations()).toEqual([]);
  });

  it('finds nothing when the values did not come, with their Try again', async () => {
    const { facets } = await open();
    await act(async () => {
      facets[0]?.reject(new Error('Timed out'));
    });
    expect(facetList().getAttribute('aria-busy')).toBeNull();
    expect(await violations()).toEqual([]);
  });

  it('finds nothing when a later page of values did not come, with its Try again', async () => {
    const { facets } = await open();
    await answer(facets[0], {
      values: Array.from({ length: 40 }, (_, index) => ({ value: `v${pad(index)}` })),
      next: 'f2',
    });
    scrollTo(facetList(), 24 * 35);
    await act(async () => {
      facets[1]?.reject(new Error('Timed out'));
    });
    expect(
      within(screen.getByRole('dialog', { name: 'Group' })).getByText(
        'Could not load more: Timed out',
      ),
    ).toBeTruthy();
    expect(facetList().getAttribute('aria-busy')).toBeNull();
    expect(await violations()).toEqual([]);
  });

  it('finds nothing when the list holds as many values as it will and says so', async () => {
    const { facets } = await open();
    await answer(facets[0], {
      values: Array.from({ length: 1000 }, (_, index) => ({ value: `v${pad(index)}` })),
      next: 'f2',
    });
    scrollTo(facetList(), 24 * 1000);
    expect(
      within(screen.getByRole('dialog', { name: 'Group' })).getByText(
        'Showing 1,000, refine the search',
      ),
    ).toBeTruthy();
    expect(await violations()).toEqual([]);
  });
});

describe('PagedPicker: the menu of a row', () => {
  const retry = vi.fn();
  /** The caller's entries: a row that failed has Retry, and no other row has an entry. */
  const failedOnly = (candidate: PagedPickerRow): readonly MenuItem[] =>
    candidate.state === 'failed'
      ? [{ kind: 'action', id: 'retry', label: 'Retry', onSelect: retry }]
      : [];

  // jsdom has no Popover API, and its own rules hide a popover that has not been shown. With a stand-in the dialog is a popover that shows, as it is in an engine, and the menu that a row opens is mounted inside it (the menu
  // host mounts a menu in the popover that holds its trigger): a menu outside the dialog would be "something else was used" to the dialog, which applies its draft and closes.
  beforeEach(() => {
    retry.mockClear();
    HTMLElement.prototype.showPopover = function showPopover(this: HTMLElement) {
      this.style.display = 'block';
    };

    HTMLElement.prototype.hidePopover = function hidePopover(this: HTMLElement) {
      this.style.display = '';
    };
  });

  afterEach(() => {
    Reflect.deleteProperty(HTMLElement.prototype, 'showPopover');
    Reflect.deleteProperty(HTMLElement.prototype, 'hidePopover');
  });

  /** The picker, open, with its first page answered (item 002 is the one that failed), under the host of menus a caller that gives row entries mounts. */
  async function withMenus(
    rowActions: PagedPickerProps['rowActions'] = failedOnly,
    props: Partial<Omit<HarnessProps, 'loadPage'>> = {},
  ) {
    const catalog = holding();
    render(
      <MenuHost>
        <Harness loadPage={catalog.loadPage} states={STATES} rowActions={rowActions} {...props} />
      </MenuHost>,
    );
    fireEvent.click(trigger());
    await answer(catalog.pending[0], { rows: rows(0, 3), matching: 3 });
    return catalog;
  }

  const press = (label: string) => {
    fireEvent.contextMenu(row(label), { button: 2, clientX: 10, clientY: 10 });
  };

  it('opens the entries the caller gives for a row with a right press on it, and runs the one that is chosen', async () => {
    await withMenus();
    press('Item 002');
    fireEvent.click(screen.getByRole('menuitem', { name: 'Retry' }));
    expect(retry).toHaveBeenCalledTimes(1);
  });

  it('asks the caller for the row that was pressed, and opens nothing for a row it gives no entry for', async () => {
    const rowActions = vi.fn(failedOnly);
    await withMenus(rowActions);
    press('Item 000');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(rowActions).toHaveBeenLastCalledWith(
      expect.objectContaining({ id: 'item-000', state: 'active' }),
    );
    press('Item 002');
    expect(screen.getByRole('menu')).toBeTruthy();
    expect(rowActions).toHaveBeenLastCalledWith(
      expect.objectContaining({ id: 'item-002', state: 'failed' }),
    );
  });

  it('opens the menu of the active row from the keyboard, with Shift+F10 on the list, and from the menu key', async () => {
    await withMenus();
    act(() => {
      list().focus();
    });
    fireEvent.keyDown(list(), { key: 'ArrowDown' });
    fireEvent.keyDown(list(), { key: 'ArrowDown' });
    fireEvent.keyDown(list(), { key: 'F10', shiftKey: true });
    fireEvent.click(screen.getByRole('menuitem', { name: 'Retry' }));
    expect(retry).toHaveBeenCalledTimes(1);
    act(() => {
      list().focus();
    });
    fireEvent.keyDown(list(), { key: 'ContextMenu' });
    expect(screen.getByRole('menuitem', { name: 'Retry' })).toBeTruthy();
  });

  it('changes no choice by being opened or used, and leaves the dialog open: a right press does not tick the row, and Escape closes only the menu', async () => {
    const onApply = vi.fn();
    await withMenus(failedOnly, { onApply });
    const ticks = () => options().map((candidate) => candidate.getAttribute('aria-selected'));
    expect(ticks()).toEqual(['false', 'false', 'false']);
    press('Item 002');
    expect(ticks()).toEqual(['false', 'false', 'false']);
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    expect(screen.queryByRole('menu')).toBeNull();
    expect(popup()).toBeTruthy();
    press('Item 002');
    fireEvent.click(screen.getByRole('menuitem', { name: 'Retry' }));
    expect(popup()).toBeTruthy();
    expect(ticks()).toEqual(['false', 'false', 'false']);
    fireEvent.click(button('Apply'));
    expect(onApply).not.toHaveBeenCalled();
  });

  it('draws no menu trigger on a row, and the list has none, when the caller gives no entries', async () => {
    const catalog = holding();
    render(
      <MenuHost>
        <Harness loadPage={catalog.loadPage} states={STATES} />
      </MenuHost>,
    );
    fireEvent.click(trigger());
    await answer(catalog.pending[0], { rows: rows(0, 3), matching: 3 });
    expect(popup().querySelector('[data-ov-menu]')).toBeNull();
  });

  it('has no axe violation with the triggers of a row menu', async () => {
    await withMenus();
    expect(await violations()).toEqual([]);
  });
});
