import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ChooserPanel, type ChooserPanelProps } from './index';

// The panel on its own, with the words a caller gives it. What it does with the rows (the order, the switches, what is unavailable, the groups) is `ColumnChooser.test.tsx`'s, which draws it inside the Columns command.

afterEach(cleanup);

const rows = [
  { id: 'alpha', header: 'Alpha' },
  { id: 'beta', header: 'Beta' },
  { id: 'gamma', header: 'Gamma' },
];

function draw(over: Partial<ChooserPanelProps> = {}) {
  const onLayoutChange = vi.fn();
  render(<ChooserPanel label="Arrange" columns={rows} onLayoutChange={onLayoutChange} noun="things" {...over} />);
  return onLayoutChange;
}

describe('the chooser panel', () => {
  it('says nothing under the list and draws no reset when the caller gives neither', () => {
    draw();

    expect(screen.getAllByRole('checkbox').map((box) => box.getAttribute('aria-label') ?? box.closest('label')?.textContent)).toEqual(['Alpha', 'Beta', 'Gamma']);
    expect(screen.queryByRole('button')).toBeNull();
    expect(document.querySelector('p')).toBeNull();
  });

  it('says the hint the caller gives while more than one row can move, and its reset with the reason it is unavailable while there is nothing to reset', () => {
    draw({ hint: 'Drag a thing.', reset: { label: 'Reset things', unchanged: 'Nothing was changed.' } });

    expect(screen.getByText('Drag a thing.').tagName).toBe('P');
    const reset = screen.getByRole('button', { name: 'Reset things' });
    expect(reset.getAttribute('aria-disabled')).toBe('true');
    expect(document.getElementById(reset.getAttribute('aria-describedby') ?? '')?.textContent).toBe('Nothing was changed.');
  });

  it('draws no hint for a list in which one row can move', () => {
    draw({ columns: rows.slice(0, 1), hint: 'Drag a thing.' });

    expect(screen.queryByText('Drag a thing.')).toBeNull();
  });

  it('names its empty states and its search with the noun it was given', async () => {
    const many = Array.from({ length: 13 }, (_, index) => ({ id: `row-${String(index)}`, header: `Row ${String(index)}` }));
    draw({ columns: many });

    await userEvent.type(screen.getByRole('searchbox', { name: 'Search things' }), 'zzz');
    expect(screen.getByText('No matching things.').tagName).toBe('P');
    cleanup();

    draw({ columns: [] });
    expect(screen.getByText('No things.').tagName).toBe('P');
  });

  it('says the whole next layout when a row is hidden, and keeps the widths it was given', async () => {
    const onLayoutChange = draw({ layout: { widths: { alpha: 120 } } });

    await userEvent.click(screen.getByRole('checkbox', { name: 'Beta' }));
    expect(onLayoutChange).toHaveBeenCalledExactlyOnceWith({ order: ['alpha', 'beta', 'gamma'], hidden: ['beta'], widths: { alpha: 120 } });
  });
});
