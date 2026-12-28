import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DataView } from '../DataView';
import { SearchField } from '../SearchField';
import { ListFilterBar, type ListFilterBarField } from './ListFilterBar';
import * as examples from './ListFilterBar.examples';

// The lane of the bar ends with what its view puts there (the Columns chooser): drawn beside Filter, the pinned fields and Clear, whatever state the collection is in.

const FIELDS: readonly ListFilterBarField[] = [
  { id: 'state', label: 'State' },
  { id: 'node', label: 'Node' },
];

const bar = (end?: ReactNode, applied = false) => (
  <ListFilterBar
    label="Search and filter items"
    search={<SearchField label="Search items" value="" onValueChange={() => undefined} />}
    fields={
      applied
        ? FIELDS.map((field) =>
            field.id === 'state'
              ? {
                  ...field,
                  readSelection: () => ({
                    rules: [{ op: 'anyOf' as const, values: [{ label: 'Running' }] }],
                  }),
                }
              : field,
          )
        : FIELDS
    }
    pinned={['state', 'node']}
    onPinnedChange={() => undefined}
    renderEditor={() => <div>editor</div>}
    onRemoveField={() => undefined}
    onClear={() => undefined}
    end={end}
  />
);

const lane = () => screen.getByRole('group', { name: 'Search and filter items' });

// The lane has 208 px for the pinned fields, 104 px each: both fit. A lane is told by the Filter command before it.
function mockFacetLane(width: number) {
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function box(
    this: HTMLElement,
  ) {
    const isProbe = this.tagName === 'SPAN';
    const element = isProbe ? this.parentElement : this;
    if (element?.previousElementSibling?.getAttribute('data-ov-part') !== 'add-filter') {
      return new DOMRect();
    }

    return isProbe ? new DOMRect(0, 0, 104, 0) : new DOMRect(0, 0, width, 28);
  });
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('ListFilterBar end', () => {
  it("draws what it is given at the end of the lane, inside the bar's group, after Filter, the pinned fields and Clear", () => {
    mockFacetLane(208);
    render(bar(<button type="button">Columns</button>, true));
    const columns = within(lane()).getByRole('button', { name: 'Columns' });
    const before = [
      within(lane()).getByRole('searchbox', { name: 'Search items' }),
      within(lane()).getByRole('button', { name: 'Add filter' }),
      ...Array.from(lane().querySelectorAll('button[data-ov-filter-field]')),
      within(lane()).getByRole('button', { name: 'Clear search and filters' }),
    ];
    expect(before).toHaveLength(5);
    for (const control of before) {
      expect(
        control.compareDocumentPosition(columns) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
    }

    const end = columns.closest('[data-ov-end]');
    expect(end?.parentElement).toBe(lane());
    expect(
      end?.previousElementSibling?.contains(
        within(lane()).getByRole('button', { name: 'Clear search and filters' }),
      ),
    ).toBe(true);
  });

  it('draws no end group when it is given nothing', () => {
    mockFacetLane(208);
    render(bar());
    expect(lane().querySelector('[data-ov-end]')).toBeNull();
  });

  it('draws the controls it is given while the collection loads, as they are: Filter is unavailable and they are not', () => {
    mockFacetLane(208);
    const columns = vi.fn();
    const view = (state: 'loading' | 'ready') => (
      <DataView
        label="Items"
        toolbarLayout="compact"
        toolbar={bar(
          <button type="button" onClick={columns}>
            Columns
          </button>,
        )}
        table={{ rows: [], getRowKey: () => '', columns: [] }}
        footer={{ shown: 0, total: { kind: 'exact', value: 0 }, noun: 'item', plural: 'items' }}
        state={{ kind: state }}
      />
    );
    const { rerender } = render(view('loading'));
    const button = screen.getByRole('button', { name: 'Columns' });
    expect(screen.getByRole('button', { name: 'Add filter' }).getAttribute('aria-disabled')).toBe(
      'true',
    );
    expect(button.hasAttribute('aria-disabled')).toBe(false);
    fireEvent.click(button);
    expect(columns).toHaveBeenCalledTimes(1);
    rerender(view('ready'));
    expect(screen.getByRole('button', { name: 'Columns' })).toBe(button);
  });

  it('keeps the pinned fields it can show where they are, and opens its panel, with something at the end of the lane', () => {
    mockFacetLane(208);
    render(bar(<button type="button">Columns</button>));
    expect(
      Array.from(lane().querySelectorAll<HTMLElement>('button[data-ov-filter-field]')).map(
        (field) => field.dataset.ovFilterField,
      ),
    ).toEqual(['state', 'node']);
    fireEvent.click(screen.getByRole('button', { name: 'Add filter' }));
    expect(screen.getByRole('dialog', { name: 'Filter fields' })).toBeTruthy();
    expect(within(lane()).getByRole('button', { name: 'Columns' })).toBeTruthy();
  });

  it('draws the WithEnd example with a Columns command at the end of its lane', () => {
    mockFacetLane(208);
    const { WithEnd } = examples;
    render(<WithEnd />);
    const columns = screen.getByRole('button', { name: 'Columns' });
    expect(columns.closest('[data-ov-end]')?.parentElement).toBe(lane());
  });
});
