import { expect, it, vi } from 'vitest';
import { rowOpenItems } from './rowOpen';

const items = (cells: string) => {
  document.body.innerHTML = `<table><tbody><tr data-ov-index="0">${cells}</tr></tbody></table>`;
  return rowOpenItems(document.querySelector('tr')!, false);
};
const CHECK = '<td data-ov-kind="select"><input type="checkbox"></td>';

it('opens the link of the name where the cell is a plain link, as the keys of a press say', () => {
  const [open] = items(
    `${CHECK}<td><a href="#/one">one</a></td><td><a href="#/node">node</a></td>`,
  );
  const pressed = vi.fn((event: Event) => {
    event.preventDefault();
  });
  document.querySelector('a[href="#/one"]')!.addEventListener('click', pressed);
  expect(open).toMatchObject({ kind: 'action', label: 'Open in new tab' });
  if (open.kind === 'action') {
    open.onSelect?.();
  }

  expect(pressed).toHaveBeenCalledOnce();
});

it('offers nothing where the name is no link, whatever another cell leads to', () => {
  expect(items(`${CHECK}<td>one</td><td><a href="#/node">node</a></td>`)).toEqual([]);
});
