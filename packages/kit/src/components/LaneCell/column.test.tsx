import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { DataTable, type DataTableColumn } from '../DataTable';
import { LaneCell } from './LaneCell';

const spans = Array.from({ length: 500 }, (_, index) => ({
  from: index,
  to: index + 1,
  label: 's',
}));

describe('a lane in a column with a head', () => {
  const lane = (width: number) => {
    const columns: Array<DataTableColumn<string>> = [
      {
        id: 'time',
        header: 'Time',
        fit: 'fixed',
        width,
        head: <span>axis</span>,
        cell: (row) => <LaneCell label={row} domain={[0, 500]} width={100} spans={spans} />,
      },
    ];
    return columns;
  };

  it('is as wide as the column the table draws, whatever number it was given', () => {
    const { container, rerender } = render(
      <DataTable label="T" rows={['a']} getRowKey={(row) => row} columns={lane(320)} />,
    );
    const cell = () => container.querySelector<HTMLElement>('[data-ov-part="lane-cell"]')!;
    expect(cell().style.getPropertyValue('--_width')).toBe('100%');
    expect(cell().querySelector('svg')?.getAttribute('viewBox')).toBe('0 0 300 8');
    rerender(
      <DataTable
        label="T"
        rows={['a']}
        getRowKey={(row) => row}
        columns={lane(320)}
        layout={{ widths: { time: 440 } }}
      />,
    );
    expect(cell().querySelector('svg')?.getAttribute('viewBox')).toBe('0 0 420 8');
  });
});
