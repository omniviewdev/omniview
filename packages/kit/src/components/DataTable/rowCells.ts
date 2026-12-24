/** What a mounted row says in one column: the column's name and the words of its cell. */
export type RowCell = { readonly header: string; readonly text: string };

/** A missing value draws the dash and nothing else. */
const MISSING = '\u2014';

/** A row of chips draws the ones that fit and names the rest in its `+N` button. */
function chipWords(chips: Element): string {
  const shown = Array.from(chips.querySelectorAll(':scope > [data-ov-item]'), (item) => item.textContent.trim());
  const rest = chips.querySelector(':scope > button')?.getAttribute('aria-label');
  return [...shown, ...(rest == null ? [] : [rest.slice(rest.indexOf(': ') + 2)])].join(', ');
}

/**
 * What the row of `trigger` (a `DataTable` row, or anything inside one) says, column by column as it is drawn: what a person reads there, whole where the screen cuts it. A column of the table's own (the selection, the row's menu), a
 * sensitive value, a missing value and a cell with no words say nothing. Read when it is asked (a menu that opens), never while rows render.
 * @category Tables & lists
 */
export function rowCells(trigger: Element): RowCell[] {
  const row = trigger.closest<HTMLTableRowElement>('tr[data-ov-index]');
  const heads = row?.closest('table')?.tHead?.rows[0]?.cells;
  if (row === null || heads === undefined) {
    return [];
  }

  return Array.from(row.cells).flatMap((cell, index) => {
    if (cell.hasAttribute('data-ov-kind') || cell.querySelector('[data-ov-part="sensitive-value"]') !== null) {
      return [];
    }

    const chips = cell.querySelector('[data-ov-part="chip-row"]');
    const header = heads[index]?.textContent.trim() ?? '';
    const text = chips === null ? cell.textContent.trim() : chipWords(chips);
    return header === '' || text === '' || text === MISSING ? [] : [{ header, text }];
  });
}
