// What a comparison says in words: how a value is written, the sentence that names a row for a screen reader, the heading's counts, and the plain text a
// copy carries. Pure functions of the data, so that a test pins each. The caller's words (a key, a reason, a note) are never rewritten.
import type {
  DiffCell,
  DiffCounts,
  DiffGroup,
  DiffRow,
  DiffRows,
  DiffUnchanged,
  DiffValue,
} from './types';

export const SIGNS = { added: '+', removed: '\u2212', changed: '\u2260', same: '=' } as const;
export const WORDS = { added: 'Added', removed: 'Removed', changed: 'Changed' } as const;

/** The most characters of one value that are drawn: the rest is counted, so that nothing is cut without saying so. */
export const MAX_TEXT = 600;

/** Names printed in the caption of what did not change, before "and N more". */
const NAMES_SHOWN = 5;

const isList = (value: DiffValue): value is readonly DiffValue[] => Array.isArray(value);

/** Text that would read as another kind of value is written in quotes: a number, `true`, `false`, `null`, and text with a space at either end. */
const AMBIGUOUS = /^(?:true|false|null|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)$/;

function compact(value: DiffValue): string {
  if (typeof value === 'string') {
    return JSON.stringify(value);
  }

  if (value === null || typeof value !== 'object') {
    return String(value);
  }

  if (isList(value)) {
    return `[${value.map(compact).join(', ')}]`;
  }

  return `{${Object.entries(value)
    .map(([key, item]) => `${JSON.stringify(key)}: ${compact(item)}`)
    .join(', ')}}`;
}

/**
 * A value as it is drawn: text as it is (in quotes when it could be mistaken for a number, a boolean or null, so that `"1"` and `1` never look alike), a
 * number or a boolean as it reads, and a list or an object as one line of JSON.
 */
export function textOf(value: DiffValue): string {
  if (typeof value === 'string') {
    return value !== value.trim() || AMBIGUOUS.test(value) ? JSON.stringify(value) : value;
  }

  return compact(value);
}

/** A text cut to `MAX_TEXT` characters, and how many it left out. */
export function clip(text: string): { readonly shown: string; readonly rest: number } {
  return text.length <= MAX_TEXT
    ? { shown: text, rest: 0 }
    : { shown: text.slice(0, MAX_TEXT), rest: text.length - MAX_TEXT };
}

/** One side of a row in words, for a screen reader and for a copy. */
export function cellText(cell: DiffCell): string {
  if (cell.kind === 'unknown') {
    return cell.reason;
  }

  return cell.value === '' ? 'empty' : textOf(cell.value);
}

/** What a sentence ends with already. */
const END = /[.!?\u2026]$/;
const sentence = (text: string | undefined): string => {
  const trimmed = text?.trim() ?? '';
  return trimmed === '' || END.test(trimmed) ? trimmed : `${trimmed}.`;
};

/** The counts of the rows of a block, by status. */
export function countRows(rows: readonly DiffRow[]): DiffCounts {
  const counts = { added: 0, removed: 0, changed: 0 };
  for (const row of rows) {
    counts[row.status] += 1;
  }

  return counts;
}

/** `1 added · 1 removed · 1 changed`, a count of zero left out; `No differences` when there is nothing to count. */
export function countsText(counts: DiffCounts, omitted: number): string {
  const parts = (['added', 'removed', 'changed'] as const).flatMap((status) =>
    counts[status] === 0 ? [] : [`${String(counts[status])} ${status}`],
  );
  return parts.length === 0 && omitted === 0 ? 'No differences' : parts.join(' \u00b7 ');
}

/** `3 unchanged: Status, Address, Image`, with the names it has; `160 unchanged` when it has none; `7 unchanged: A, B, C, D, E and 2 more`. */
export function unchangedText({ count, items }: DiffUnchanged): string {
  if (items === undefined || items.length === 0) {
    return `${String(count)} unchanged`;
  }

  const names = items.slice(0, NAMES_SHOWN).map((item) => item.key);
  const rest = count - names.length;
  return `${String(count)} unchanged: ${names.join(', ')}${rest > 0 ? ` and ${String(rest)} more` : ''}`;
}

/** The counts of a nested value, for the sentence that names its row: `1 changed, 2 added`. */
function nestedSummary(nested: DiffRows): string {
  const counts = countRows(nested.rows);
  const parts = (['changed', 'added', 'removed'] as const).flatMap((status) =>
    counts[status] === 0 ? [] : [`${String(counts[status])} ${status}`],
  );
  if ((nested.omitted ?? 0) > 0) {
    parts.push(`${String(nested.omitted)} more not shown`);
  }

  return parts.join(', ');
}

/** A chip's arrow is "to" when it is spoken. */
const spoken = (text: string) => text.replaceAll('\u2192', 'to');

/**
 * A row as one sentence: `Changed: Restarts, from 1 to 2.` `Added: debug, true.` `Removed: tier, was backend.` `Changed: containers. 1 changed, 2 added.`, and its note after it.
 * The sign is not read; the word is.
 */
export function rowSentence(row: DiffRow): string {
  const head = `${WORDS[row.status]}: ${row.key}`;
  let body: string;
  if (row.nested !== undefined) {
    body = `${head}. ${nestedSummary(row.nested)}.`;
  } else if (row.status === 'added') {
    body = `${head}, ${cellText(row.after)}.`;
  } else if (row.status === 'removed') {
    body = `${head}, was ${cellText(row.before)}.`;
  } else {
    body = `${head}, from ${cellText(row.before)} to ${cellText(row.after)}.`;
  }

  return [body, spoken(sentence(row.note))].filter((part) => part !== '').join(' ');
}

function rowLines(row: DiffRow, indent: string): string[] {
  const head = `${indent}${SIGNS[row.status]} ${WORDS[row.status]}: ${row.key}`;
  const lines: string[] = [];
  if (row.nested !== undefined) {
    lines.push(head);
    for (const child of row.nested.rows) {
      lines.push(...rowLines(child, `${indent}  `));
    }

    if (row.nested.unchanged.count > 0) {
      lines.push(`${indent}  ${unchangedText(row.nested.unchanged)}`);
    }
  } else if (row.status === 'added') {
    lines.push(`${head}: ${cellText(row.after)}`);
  } else if (row.status === 'removed') {
    lines.push(`${head}: ${cellText(row.before)}`);
  } else {
    lines.push(`${head}: ${cellText(row.before)} \u2192 ${cellText(row.after)}`);
  }

  if (row.note !== undefined && row.note.trim() !== '') {
    lines.push(`${indent}  ${row.note.trim()}`);
  }

  return lines;
}

/** The groups as plain text, one line for each row with its sign and its word, nested rows indented: what a copy carries. */
export function groupsText(groups: readonly DiffGroup[]): string {
  return groups
    .flatMap((group) => [
      `${group.title} (${countsText(group.counts ?? countRows(group.rows), group.omitted ?? 0)})`,
      ...group.rows.flatMap((row) => rowLines(row, '')),
      ...(group.unchanged.count > 0 ? [unchangedText(group.unchanged)] : []),
    ])
    .join('\n');
}
