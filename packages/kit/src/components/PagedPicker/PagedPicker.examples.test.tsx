// The examples of the paged picker as the parts page meets them: each is a component with no props that a person opens and uses, with a catalog of its own that answers like a provider's would. What is asserted is that
// each shows the state it is named for once it is opened, with no catalog and no clock but the ones the example makes.
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import type { ReactElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import * as examples from './PagedPicker.examples';

beforeEach(() => {
  // A list of 340 rows is windowed by the height the list has: jsdom has none, so it is 240 px.
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute('role') === 'listbox' ? 240 : 0;
    },
  });
});

afterEach(() => {
  Reflect.deleteProperty(HTMLElement.prototype, 'clientHeight');
  vi.restoreAllMocks();
});

/** The example is drawn, its picker is opened, and the catalog's answers are heard. */
async function open(Example: () => ReactElement) {
  render(<Example />);
  fireEvent.click(screen.getByRole('button', { expanded: false, name: /of \d+ items$/ }));
  await act(async () => {
    await Promise.resolve();
  });
  return screen.getByRole('dialog');
}

const rowsOf = (dialog: HTMLElement) => within(within(dialog).getByRole('listbox', { name: 'Items' })).queryAllByRole('option');

/** The row at a place, which the test says is there. */
const rowAt = (dialog: HTMLElement, index: number): HTMLElement => {
  const found = rowsOf(dialog).at(index);
  if (found === undefined) {
    throw new Error(`No row at ${String(index)}`);
  }

  return found;
};

describe('the examples of the paged picker', () => {
  it('has one for each state worth seeing: facets, loading, the cap, a failure, no match, the limit field and the states', () => {
    expect(Object.keys(examples).sort()).toEqual(['Capped', 'Empty', 'Facets', 'Failed', 'LimitField', 'Loading', 'States']);
  });

  it('Facets: a catalog of 340 rows that pages, with a button for each dimension that lists its values with counts, and offers more of a dimension that has more than twenty', async () => {
    const dialog = await open(examples.Facets);
    expect(rowsOf(dialog).length).toBeGreaterThan(5);
    expect(within(dialog).getByRole('button', { name: 'Group' })).toBeTruthy();
    fireEvent.click(within(dialog).getByRole('button', { name: 'Zone' }));
    const values = within(screen.getByRole('listbox', { name: 'Zone' })).getAllByRole('option');
    expect(values).toHaveLength(20);
    expect(within(screen.getByRole('dialog', { name: 'Zone' })).getByRole('button', { name: 'More values' })).toBeTruthy();
    expect(within(dialog).getByRole('button', { name: /^Select all \d+ matching$/ })).toBeTruthy();
  });

  it('Facets: Apply tells the example what was chosen, and the example says it', async () => {
    const dialog = await open(examples.Facets);
    fireEvent.click(rowAt(dialog, 1));
    fireEvent.click(within(dialog).getByRole('button', { name: 'Apply' }));
    expect(screen.getByRole('status').textContent).toMatch(/^Applied: /);
    expect(screen.getByRole('status').textContent).not.toMatch(/nothing/i);
  });

  it('Loading: a catalog that has not answered: the list says it is loading and has no row', async () => {
    const dialog = await open(examples.Loading);
    expect(within(dialog).getByText('Loading…')).toBeTruthy();
    expect(rowsOf(dialog)).toHaveLength(0);
  });

  it('Capped: 5,000 rows, of which it holds 2,000: the row after them says so', async () => {
    const dialog = await open(examples.Capped);
    const list = within(dialog).getByRole('listbox', { name: 'Items' });
    // The example has dimensions to say under each label: its rows are 40 px high.
    Object.defineProperty(list, 'scrollTop', { configurable: true, writable: true, value: 40 * 2000 });
    fireEvent.scroll(list);
    expect(within(list).getByText('Showing 2,000 of 5,000, refine the search')).toBeTruthy();
  });

  it('Failed: says why the catalog did not answer, and offers to ask again', async () => {
    const dialog = await open(examples.Failed);
    expect(within(dialog).getByText('Could not load the list: The catalog did not answer.')).toBeTruthy();
    expect(within(dialog).getByRole('button', { name: 'Try again' })).toBeTruthy();
  });

  it('Empty: a catalog with no row says so', async () => {
    const dialog = await open(examples.Empty);
    expect(within(dialog).getByText('No matches')).toBeTruthy();
  });

  it('LimitField: a number field with its bounds, and an action that raises it', async () => {
    const dialog = await open(examples.LimitField);
    const field = within(dialog).getByRole<HTMLInputElement>('spinbutton', { name: 'Active at once' });
    expect(field.value).toBe('20');
    expect(field.getAttribute('aria-valuemin')).toBe('1');
    expect(field.getAttribute('aria-valuemax')).toBe('100');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Raise limit to 100' }));
    expect(field.value).toBe('100');
  });

  it('States: rows in every state, each with its glyph and its word, and a state filter', async () => {
    const dialog = await open(examples.States);
    expect(within(dialog).getByRole('combobox', { name: 'State' })).toBeTruthy();
    const text = rowsOf(dialog)
      .map((row) => row.textContent)
      .join(' ');
    for (const word of ['Active', 'Waiting', 'Failed', 'Ended']) {
      expect(text).toContain(word);
    }
  });
});
