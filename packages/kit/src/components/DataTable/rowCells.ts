/** What a mounted row says in one column: the column's name and the words of its cell. */
export type RowCell = { readonly header: string; readonly text: string };

/** A missing value draws the dash and nothing else. */
const MISSING = '\u2014';

/** A row of chips draws the ones that fit and names the rest in its `+N` button; a `+N` that the page itself draws says them in its tip. */
function chipWords(chips: Element): string {
  const shown = Array.from(chips.querySelectorAll(':scope > [data-ov-item]'), (item) => {
    const text = item.textContent.trim();
    return (
      (/^\+\d+$/.test(text)
        ? item.querySelector('[data-ov-tip]')?.getAttribute('data-ov-tip')
        : undefined) ?? text
    );
  });
  const rest = chips.querySelector(':scope > button')?.getAttribute('aria-label');
  return [...shown, ...(rest == null ? [] : [rest.slice(rest.indexOf(': ') + 2)])].join(', ');
}

/** The date an age cell is the age of, from the tip it says it in (`ageTip`). */
function dateOf(cell: Element): string | undefined {
  const tip = cell.querySelector('[data-ov-tip]');
  return tip?.textContent === cell.textContent
    ? /^(.*\d.*) \u00b7 (?:just now|now|in .+|.+ ago)$/.exec(
        tip.getAttribute('data-ov-tip') ?? '',
      )?.[1]
    : undefined;
}

/** The words of an element as a person reads them, a line for each part that is set apart: a button is a command and no value. */
function words(element: Element): string[] {
  if (element.tagName === 'BUTTON') {
    return [];
  }

  // What is drawn as a glyph alone and is still an answer (`MissingValue`: not known, not shared) says so in words, so that a copy never holds an empty value for it.
  const said = element.getAttribute('data-ov-words');
  if (said !== null) {
    return [said];
  }

  // Text of its own makes one run of an element, with the marks inside it.
  if (
    Array.from(element.childNodes).some(
      (node) => node.nodeType === Node.TEXT_NODE && node.textContent?.trim() !== '',
    )
  ) {
    return [element.textContent.trim()];
  }

  return Array.from(element.children).flatMap(words);
}

/**
 * What the row of `trigger` (a `DataTable` row, or anything inside one) says, column by column as it is drawn: what a person reads there, whole where the screen cuts it. A column of the table's own (the selection, the row's menu), a
 * sensitive value, a value there is none of and a cell with no words say nothing; a value that is not known or not shared says that. An age says its date, and a column whose words `textOf` answers says those
 * in place of what its cell draws (a name drawn as a button). Read when it is asked (a menu that opens), never while rows render.
 * @category Tables & lists
 */
export function rowCells(
  trigger: Element,
  textOf?: (column: string) => string | undefined,
): RowCell[] {
  const row = trigger.closest<HTMLTableRowElement>('tr[data-ov-index]');
  const heads = row?.closest('table')?.tHead?.rows[0]?.cells;
  if (row === null || heads === undefined) {
    return [];
  }

  return Array.from(row.cells).flatMap((cell, index) => {
    if (
      cell.hasAttribute('data-ov-kind') ||
      cell.querySelector('[data-ov-part="sensitive-value"]') !== null
    ) {
      return [];
    }

    const chips = cell.querySelector('[data-ov-part="chip-row"]');
    const header = heads[index]?.textContent.trim() ?? '';
    const column = heads[index]?.getAttribute('data-ov-column');
    const own = column == null ? undefined : textOf?.(column);
    const drawn = () =>
      words(cell)
        .filter((word) => word !== '')
        .join('\n');
    const text =
      chips === null
        ? (dateOf(cell) ?? (own === undefined || own === '' ? drawn() : own))
        : chipWords(chips);
    return header === '' || text === '' || text === MISSING ? [] : [{ header, text }];
  });
}
