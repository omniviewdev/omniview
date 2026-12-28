import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { Treemap } from './Treemap';

const logs = { id: 'a', label: 'Logs', area: 0.001, value: '1 MB', share: '<1%' };
const rest = {
  id: 'b',
  label: 'Other',
  area: 0.999,
  value: '999 MB',
  share: '>99%',
  members: ['Cache', 'Index'],
};
const group = { label: 'Data', area: 1, tiles: [logs, rest] };

it('shares one keyboard target between a tile and its exact list entry across group moves', () => {
  const select = vi.fn();
  const view = render(<Treemap label="Disk" groups={[group]} onSelect={select} />);
  const row = screen.getByRole('button', { name: /Data.*Logs.*1 MB.*<1%/u });
  expect(screen.getAllByRole('button')).toHaveLength(2);
  expect(screen.getByRole('button', { name: /Other.*Cache, Index/u })).toBeTruthy();
  row.focus();
  view.rerender(
    <Treemap
      label="Disk"
      groups={[
        { label: 'Data', area: 0.999, tiles: [{ ...rest, area: 1 }] },
        { label: 'Archive', area: 0.001, tiles: [{ ...logs, area: 1 }] },
      ]}
      onSelect={select}
      selectedId="a"
    />,
  );
  expect(screen.getByRole('button', { name: /Archive.*Logs/u })).toBe(row);
  expect(document.activeElement).toBe(row);
  expect(row.getAttribute('aria-current')).toBe('true');
  fireEvent.click(screen.getByText('Logs', { selector: '[aria-hidden="true"] *' }));
  expect(select).toHaveBeenCalledWith('a');
  view.rerender(
    <Treemap
      label="Disk"
      groups={[{ ...group, tiles: [rest, { ...logs, disabled: true, state: 'Access denied' }] }]}
      onSelect={select}
      selectedId="a"
    />,
  );
  row.blur();
  row.focus();
  expect(document.activeElement).toBe(row);
  expect(row.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(screen.getByText('Access denied'));
  fireEvent.click(row);
  expect(select).toHaveBeenCalledOnce();
  expect(screen.queryByRole('button', { current: true })).toBeNull();
});

it('preserves prepared text instead of calculating a share from the drawing', () => {
  render(<Treemap label="Usage" groups={[{ ...group, tiles: [{ ...logs, area: 1 }] }]} />);
  expect(screen.getByRole('list').textContent).toContain('<1%');
  expect(screen.queryByRole('button')).toBeNull();
});

it.each([NaN, Infinity, -1, 0.99, 1.01])(
  'rejects a malformed partition (%s) without drawing a prefix',
  (area) => {
    const view = render(<Treemap label="Disk" groups={[{ ...group, area }]} />);
    expect(screen.queryByRole('list')).toBeNull();
    view.rerender(<Treemap label="Disk" groups={[{ ...group, tiles: [{ ...logs, area }] }]} />);
    expect(screen.queryByRole('list')).toBeNull();
  },
);

it('rejects duplicate keys across groups and counts members at the 128-entry boundary', () => {
  const half = { ...group, area: 0.5 };
  const view = render(<Treemap label="Disk" groups={[half, { ...half, label: 'Mirror' }]} />);
  expect(screen.queryByRole('list')).toBeNull();
  const data = (count: number) => [
    { ...group, tiles: [{ ...rest, area: 1, members: Array<string>(count).fill('Item') }] },
  ];
  view.rerender(<Treemap label="Disk" groups={data(126)} />);
  expect(screen.getByRole('list')).toBeTruthy();
  view.rerender(<Treemap label="Disk" groups={data(127)} overflow="Request a smaller set" />);
  expect(screen.queryByRole('list')).toBeNull();
  expect(screen.getByText('Request a smaller set')).toBeTruthy();
});
