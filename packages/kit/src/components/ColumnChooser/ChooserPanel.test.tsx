import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { DataTableLayout } from '../DataTable';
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
  render(
    <ChooserPanel
      label="Arrange"
      columns={rows}
      onLayoutChange={onLayoutChange}
      noun="things"
      {...over}
    />,
  );
  return onLayoutChange;
}

describe('the chooser panel', () => {
  it('says nothing under the list and draws no reset when the caller gives neither', () => {
    draw();

    expect(
      screen
        .getAllByRole('checkbox')
        .map((box) => box.getAttribute('aria-label') ?? box.closest('label')?.textContent),
    ).toEqual(['Alpha', 'Beta', 'Gamma']);
    expect(screen.queryByRole('button')).toBeNull();
    expect(document.querySelector('p')).toBeNull();
  });

  it('says the hint the caller gives while more than one row can move, and its reset with the reason it is unavailable while there is nothing to reset', () => {
    draw({
      hint: 'Drag a thing.',
      reset: { label: 'Reset things', unchanged: 'Nothing was changed.' },
    });

    // What a drag does is told at the grip and to who reads the list, not written on the page.
    expect(screen.queryByText('Drag a thing.')).toBeNull();
    expect([
      screen.getAllByRole('img', { name: 'Drag handle' })[0]!.getAttribute('data-ov-tip'),
      screen.getAllByRole('list')[0]!.getAttribute('aria-description'),
    ]).toEqual(['Drag a thing.', 'Drag a thing.']);
    const reset = screen.getByRole('button', { name: 'Reset things' });
    expect(reset.getAttribute('aria-disabled')).toBe('true');
    expect(document.getElementById(reset.getAttribute('aria-describedby') ?? '')?.textContent).toBe(
      'Nothing was changed.',
    );
  });

  it('draws no hint for a list in which one row can move', () => {
    draw({ columns: rows.slice(0, 1), hint: 'Drag a thing.' });

    expect(screen.queryByText('Drag a thing.')).toBeNull();
  });

  it('names its empty states and its search with the noun it was given', async () => {
    const many = Array.from({ length: 13 }, (_, index) => ({
      id: `row-${String(index)}`,
      header: `Row ${String(index)}`,
    }));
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
    expect(onLayoutChange).toHaveBeenCalledExactlyOnceWith({
      order: ['alpha', 'beta', 'gamma'],
      hidden: ['beta'],
      widths: { alpha: 120 },
    });
  });
});

// A list of what a person added (`chosen`): the added rows first, in their order whatever their group, with a limit.
describe('the chooser panel, of added things', () => {
  const things = [
    { id: 'logs', header: 'Logs', group: 'Own', defaultHidden: true as const },
    { id: 'shell', header: 'Shell', group: 'Own', defaultHidden: true as const },
    { id: 'page', header: 'Page', group: 'Other', defaultHidden: true as const },
  ];
  const chosen = { heading: 'Added', limit: 2, full: '2 at most' };
  const boxes = () =>
    screen.getAllByRole('checkbox').map((box) => box.closest('li')?.getAttribute('data-ov-column'));

  it('lists the added ones first, in the order the person has them across groups, and the rest under their groups', () => {
    draw({
      columns: things,
      chosen,
      layout: { order: ['page', 'logs', 'shell'], hidden: ['shell'] },
    });

    expect(boxes()).toEqual(['page', 'logs', 'shell']);
    expect(screen.getByRole('group', { name: 'Added, 2 of 2' }).textContent).toContain('Page');
  });

  it('adds at the end of the added ones', async () => {
    const onLayoutChange = draw({
      columns: things,
      chosen,
      layout: { order: ['logs', 'shell', 'page'], hidden: ['logs', 'shell'] },
    });

    await userEvent.click(screen.getByRole('checkbox', { name: 'Logs' }));

    expect(onLayoutChange).toHaveBeenCalledExactlyOnceWith({
      order: ['shell', 'page', 'logs'],
      hidden: ['shell'],
    });
  });

  it('lets no more be added at the limit, and says the limit', async () => {
    const onLayoutChange = draw({
      columns: things,
      chosen,
      layout: { order: ['page', 'logs', 'shell'], hidden: ['shell'] },
    });
    const box = screen.getByRole('checkbox', { name: 'Shell' });

    await userEvent.click(box);

    expect(document.getElementById(box.getAttribute('aria-describedby') ?? '')?.textContent).toBe(
      '2 at most',
    );
    expect(onLayoutChange).not.toHaveBeenCalled();
  });

  it('does not count against the limit what is not there to be drawn, and lets it be taken off', async () => {
    const onLayoutChange = draw({
      columns: things,
      chosen: { ...chosen, missing: () => 'Not available' },
      layout: { order: ['gone', 'logs'] },
    });

    await userEvent.click(screen.getByRole('checkbox', { name: 'Shell' }));
    expect(screen.getByRole('group', { name: 'Added, 1 of 2' })).toBeTruthy();
    expect(onLayoutChange).toHaveBeenCalledOnce();
    await userEvent.click(screen.getByRole('checkbox', { name: 'Not available' }));
    expect(onLayoutChange).toHaveBeenCalledTimes(2);
  });

  it('keeps the focus on a row that moves to the added ones, and back, so that Escape is still heard', async () => {
    function Kept() {
      const [layout, setLayout] = useState<DataTableLayout>({ order: ['page'] });
      return (
        <ChooserPanel
          label="Things"
          noun="things"
          columns={things}
          chosen={chosen}
          layout={layout}
          onLayoutChange={setLayout}
        />
      );
    }

    render(<Kept />);

    await userEvent.click(screen.getByRole('checkbox', { name: 'Logs' }));
    const added = document.activeElement;
    await userEvent.click(screen.getByRole('checkbox', { name: 'Logs' }));

    expect([
      added?.closest('[data-ov-column]')?.getAttribute('data-ov-column'),
      added?.isConnected,
      document.activeElement,
    ]).toEqual(['logs', false, screen.getByRole('checkbox', { name: 'Logs' })]);
  });
});
