import type { Cell } from '@omniviewdev/kit';
import { CELL_LIMITS } from '../../packages/omniviewdev-runtime/src/ui/contract/cell';

// How a detail page treats the LENGTH of what a plugin sends. Real data is longer than any limit (a scheduler's message, an image reference, a list of peers), and a plugin that is refused for it draws a dash for a value that was fine. The page does not refuse
// a length: it cuts the text to the limit of its member and ends it with a mark that says it was cut. The cell contract's limits are unchanged and `admitCell` still refuses a cell that is longer (for a surface that does not clip); this step runs before it,
// on the page's own copy of a cell, by the shape of its kind, and never reads a member that kind does not have. What is still refused is a wrong shape or a kind, and a cell that costs more work than the copy's budget.

/** The mark at the end of a text that was cut. It takes the last place of the limit, so a clipped text is exactly as long as the limit. */
export const CLIP_MARK = '…';

/**
 * A value that is on its way, in a row of the host's own section: the row draws the still bar. A row holds it by itself, which no plugin's data can: one that reads like it is the dash it is.
 */
export const PENDING_CELL: Cell = Object.freeze({ kind: 'none', reason: 'Loading' });

/** The dots of a value that is not shown: as many whatever it is. */
export const HIDDEN_DOTS = '••••••••';

/** A value that is not shown, in a cell of the host's own section: it is drawn as the lists draw one, and reads as its dots wherever else it is read. */
export const HIDDEN_CELL: Cell = Object.freeze({ kind: 'text', text: HIDDEN_DOTS, tip: 'Hidden' });

/**
 * For a column of a host's table whose width is not to follow what its rows say: the words it is sized for, in their place. A table whose columns all have them keeps them where they are while its values arrive and change.
 */
export const COLUMN_ROOM = new WeakMap<WeakKey, string>();

/** The rows of a host's section that stay one line each, so that a value that changes moves nothing: a long text is cut in the middle, its whole in the tip. */
export const ONE_LINE_ROWS = new WeakSet();

/** A set of tags of a host's section that has no tags to draw, by its list: what the card says in their place, in the room of one line of tags. */
export const TAGS_STATE = new WeakMap<WeakKey, Cell>();

/** How many tags the host left out of the tags it gives a section, by that list: the card says it under them, where no tag can be taken for it. */
export const UNSHOWN_TAGS = new WeakMap<WeakKey, number>();

const isHighSurrogate = (unit: number): boolean => unit >= 0xd800 && unit <= 0xdbff;
const isLowSurrogate = (unit: number): boolean => unit >= 0xdc00 && unit <= 0xdfff;

/**
 * A text of at most `limit` units: the text itself when it fits, else its start, the mark, and (when `tail` says so) its last `tail` units, so that what tells siblings apart stays. A pair of units is never cut in two. A tail that does not leave room for a
 * head is cut to what does.
 */
export function clipText(text: string, limit: number, tail = 0): string {
  if (text.length <= limit) {
    return text;
  }

  const kept = Math.max(0, Math.min(tail, limit - 2));
  let headEnd = limit - 1 - kept;
  if (headEnd > 0 && isHighSurrogate(text.charCodeAt(headEnd - 1))) {
    headEnd -= 1;
  }

  let tailStart = text.length - kept;
  if (kept > 0 && isLowSurrogate(text.charCodeAt(tailStart))) {
    tailStart += 1;
  }

  return `${text.slice(0, headEnd)}${CLIP_MARK}${kept === 0 ? '' : text.slice(tailStart)}`;
}

type Members = Readonly<Record<string, unknown>>;

export const isRecord = (value: unknown): value is Members =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

/** The texts of each kind that have a limit, with the limit. Every other member of a kind is a shape, not a length. */
const TEXTS: Readonly<Record<string, ReadonlyArray<readonly [member: string, limit: number]>>> =
  Object.freeze({
    text: [
      ['text', CELL_LIMITS.text],
      ['tip', CELL_LIMITS.tip],
    ],
    ref: [
      ['text', CELL_LIMITS.text],
      ['tip', CELL_LIMITS.tip],
    ],
    status: [
      ['label', CELL_LIMITS.word],
      ['tip', CELL_LIMITS.tip],
    ],
    none: [['reason', CELL_LIMITS.word]],
    ratio: [
      ['label', CELL_LIMITS.word],
      ['text', CELL_LIMITS.word],
    ],
    bool: [
      ['trueLabel', CELL_LIMITS.word],
      ['falseLabel', CELL_LIMITS.word],
    ],
    mark: [['tip', CELL_LIMITS.tip]],
    sparkline: [['label', CELL_LIMITS.word]],
    stackbar: [['label', CELL_LIMITS.word]],
  });

/** The members of an item (a tag, a part of a bar) that are texts, with their limit. */
const ITEM_TEXTS: ReadonlyArray<readonly [member: string, limit: number]> = [
  ['text', CELL_LIMITS.word],
  ['value', CELL_LIMITS.word],
  ['label', CELL_LIMITS.word],
];

/** The members of a record with the texts of `specs` clipped, and an empty one left out (an empty text is no text: the member is not there). The record itself when nothing changed. `kept` is the tail the first member keeps. */
function clipMembers(
  record: Members,
  specs: ReadonlyArray<readonly [member: string, limit: number]>,
  kept = 0,
): Members {
  // What each text member becomes: its clipped text, or nothing when it is empty.
  const edits = new Map<string, string | undefined>();
  for (const [index, [member, limit]] of specs.entries()) {
    const value = record[member];
    if (typeof value !== 'string') {
      continue;
    }

    // A required text that is empty is left for admission to refuse: a text cell with no text is not a text, it is no value.
    const empty = value === '' && !(member === 'text' && index === 0);
    const next = empty ? undefined : clipText(value, limit, index === 0 ? kept : 0);
    if (next !== value) {
      edits.set(member, next);
    }
  }

  if (edits.size === 0) {
    return record;
  }

  return Object.freeze(
    Object.fromEntries(
      Object.entries(record).flatMap(([member, value]) =>
        edits.has(member)
          ? edits.get(member) === undefined
            ? []
            : [[member, edits.get(member)]]
          : [[member, value]],
      ),
    ),
  );
}

/** The tags of a cell: each tag clipped, and more than the limit is the first of them and one more tag that says how many were left out. */
function clipTags(items: readonly unknown[]): readonly unknown[] {
  const clipped = items.map((item) =>
    isRecord(item) ? clipMembers(item, ITEM_TEXTS.slice(0, 2)) : item,
  );
  if (clipped.length <= CELL_LIMITS.tags) {
    return clipped.every((item, index) => item === items[index]) ? items : Object.freeze(clipped);
  }

  const shown = CELL_LIMITS.tags - 1;
  return Object.freeze([
    ...clipped.slice(0, shown),
    Object.freeze({ text: `${String(clipped.length - shown)} more` }),
  ]);
}

/**
 * A cell as the detail page admits it: the page's own copy of what a plugin sent (`snapshot`), with every text that is over the limit of its member clipped to it and ended with `CLIP_MARK`, an empty optional text left out, and more tags than a cell
 * holds cut to the first and a tag that says how many more. `tail` is how many trailing units a `text` cell keeps (a table column's `keepEnd`). The cell is the same object when nothing was over a limit, and what is not a cell, or has a kind that is not
 * the vocabulary's, is as it was, for admission to refuse. The copy is read by shape: only the members a kind has, and only to the depth a cell has.
 */
export function clipCell(cell: unknown, tail: number): unknown {
  if (!isRecord(cell) || typeof cell.kind !== 'string') {
    return cell;
  }

  const { kind } = cell;
  if (kind === 'tags') {
    return Array.isArray(cell.items)
      ? withMember(cell, 'items', clipTags(cell.items as readonly unknown[]))
      : cell;
  }

  if (kind === 'stackbar') {
    const labelled = clipMembers(cell, TEXTS.stackbar ?? []);
    return Array.isArray(labelled.parts)
      ? withMember(labelled, 'parts', clipParts(labelled.parts as readonly unknown[]))
      : labelled;
  }

  const specs = Object.hasOwn(TEXTS, kind) ? TEXTS[kind] : undefined;
  return specs === undefined ? cell : clipMembers(cell, specs, kind === 'text' ? tail : 0);
}

/** The parts of a bar: the label of each clipped. */
function clipParts(parts: readonly unknown[]): readonly unknown[] {
  const clipped = parts.map((part) =>
    isRecord(part) ? clipMembers(part, ITEM_TEXTS.slice(2)) : part,
  );
  return clipped.every((part, index) => part === parts[index]) ? parts : Object.freeze(clipped);
}

/** The record with one member replaced: the record itself when the member is the same. */
function withMember(record: Members, member: string, value: unknown): Members {
  return record[member] === value ? record : Object.freeze({ ...record, [member]: value });
}
