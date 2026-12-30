import {
  cellTip,
  CellView,
  HiddenValue,
  Link,
  MiddleEllipsis,
  MissingValue,
  PendingValue,
  formatUnit,
  type Cell,
  type CellTag,
  type DataTableAlign,
  type DataTableColumn,
  type KeyValueRow,
  type LinkTarget,
  type ListRow,
  type TextRun,
  KindTile,
  isKindTileTone,
  isIconName,
} from '@omniviewdev/kit';
import { lazy, Suspense, type ReactNode } from 'react';
import {
  admitCell,
  admitLinkTarget,
  CELL_LIMITS,
  type CellRefusal,
} from '../../packages/omniviewdev-runtime/src/ui/contract/cell';
import {
  clipCell,
  clipText,
  COLUMN_ROOM,
  HIDDEN_CELL,
  ONE_LINE_ROWS,
  PENDING_CELL,
} from './sectionClip';
import { isRecord } from '../shell/core/values';
import styles from './sectionCells.module.css';
import { own, SECTION_LIMITS } from './sectionLimits';

/** The card of a row is drawn only when a person opens one. */
const RowNote = lazy(async () => ({ default: (await import('./RowNote')).RowNote }));

// The rows of the sections that hold cells (key-value, list, table), turned into the kit's rows and columns. What a plugin sends is DATA from outside, so the host reads it as data and nothing else: a member is read from the object's own enumerable
// properties (a getter is never run), a cell is copied into an object nobody else holds before it is checked (`admitCell`) and drawn from that copy, so that what is drawn is what was checked, and a text that is not plain and bounded is refused. A refusal is
// the dash and a log line that holds its code, the kind of section and nothing the plugin sent, once for each pair of them. The one thing that is not refused whole is a link: a ref or a chip whose destination the host cannot admit (a part over its limit) is drawn
// as its words with no link, and the line says so with the code.

export type SectionKind = 'key-value' | 'list' | 'table';

/** The words of a section's refusals already told of: one log line for each kind of section and code, however many cells a plugin gives. */
const told = new Set<string>();

/** Forgets what was told of, so that a test starts from nothing. */
export function forgetRefusals(): void {
  told.clear();
}

function refuse(kind: SectionKind, code: CellRefusal): void {
  const key = `${kind}|${code}`;
  if (!told.has(key)) {
    told.add(key);
    console.warn(`[detail] a cell of a ${kind} section was refused: ${code}`);
  }
}

/** What a link the host dropped is told as: one line for each kind of section and code, with no word of what the plugin sent. */
function dropped(kind: SectionKind, code: CellRefusal): void {
  const key = `link|${kind}|${code}`;
  if (!told.has(key)) {
    told.add(key);
    console.warn(`[detail] the link of a cell of a ${kind} section was dropped: ${code}`);
  }
}

/** A ref or a tag with no link when its `to` is not a destination the host admits (a part over its limit, or no destination at all); the same object when it has none or it is sound. */
function withoutBadLink(holder: unknown, kind: SectionKind): unknown {
  if (!isRecord(holder) || holder.to === undefined) {
    return holder;
  }

  const refusal = admitLinkTarget(holder.to);
  if (typeof refusal !== 'string') {
    return holder;
  }

  dropped(kind, refusal);
  return Object.freeze(
    Object.fromEntries(Object.entries(holder).filter(([member]) => member !== 'to')),
  );
}

/**
 * The cell with the link of its ref, or of each of its chips, left out when the destination cannot be admitted: the words of the cell are the plugin's and are drawn, and a link to nowhere the host can name is not. Only the destination is judged here; the
 * shape of the cell is `admitCell`'s, and a cell of a wrong shape is refused whole.
 */
function withoutBadLinks(cell: unknown, kind: SectionKind): unknown {
  if (!isRecord(cell)) {
    return cell;
  }

  if (cell.kind === 'ref') {
    return withoutBadLink(cell, kind);
  }

  if (cell.kind === 'tags' && Array.isArray(cell.items)) {
    const items = (cell.items as readonly unknown[]).map((item) => withoutBadLink(item, kind));
    return items.every((item, index) => item === (cell.items as readonly unknown[])[index])
      ? cell
      : Object.freeze({ ...cell, items: Object.freeze(items) });
  }

  return cell;
}

/** The dash, as the label of a pair that has none the host can draw. */
const DASH = '—';

/**
 * What a value measures at the most when it is copied: the depth of a cell (a resource destination in a tag is eight deep), the members of a list and of an object, and the values visited in all. The last is what bounds the work: an object
 * that holds one part many times over is a few members and a hundred million visits, and the copy stops at `nodes` whatever shape it has. The largest cell the vocabulary admits (64 tags, each with a resource destination of eight scope
 * entries) is about 3,000 values.
 */
const COPY = Object.freeze({ depth: 10, list: 1024, members: 256, nodes: 8192 });

/** A value that cannot be copied as data, and why. */
class Fault extends Error {
  constructor(readonly code: CellRefusal) {
    super(code);
  }
}

/**
 * A copy of a value, read as data: an object of the language's own (`Object.prototype` or none) or a list, its own enumerable data members, numbers, texts, booleans, `null` and `undefined`; a getter is a member left out, a function, a symbol or an
 * object of any other class is no data. The copy is frozen. A value over `COPY` is refused whole.
 */
function snapshot(value: unknown, visits: Visits, depth = 0, role: Role = undefined): unknown {
  visits.left -= 1;
  if (visits.left < 0) {
    throw new Fault('cap');
  }

  if (
    value === null ||
    value === undefined ||
    typeof value === 'string' ||
    typeof value === 'number' ||
    typeof value === 'boolean'
  ) {
    return value;
  }

  if (typeof value !== 'object' || depth > COPY.depth) {
    throw new Fault('field');
  }

  if (Array.isArray(value)) {
    if (value.length > COPY.list) {
      throw new Fault('cap');
    }

    const items: unknown[] = [];
    for (let index = 0; index < value.length; index += 1) {
      items.push(
        snapshot(
          member(value, String(index), role),
          visits,
          depth + 1,
          role === 'chips' ? 'chip' : role === 'target' ? 'target' : undefined,
        ),
      );
    }

    return Object.freeze(items);
  }

  const prototype: unknown = Object.getPrototypeOf(value);
  if (prototype !== Object.prototype && prototype !== null) {
    throw new Fault('field');
  }

  const names = Object.keys(value);
  if (names.length > COPY.members) {
    throw new Fault('cap');
  }

  const kind = role === 'cell' ? own(value, 'kind') : undefined;
  const entries: Array<readonly [string, unknown]> = [];
  for (const name of names) {
    const inner = roleOfMember(role, kind, name);
    if (inner !== 'target' || role === 'target') {
      entries.push([
        name,
        snapshot(
          member(value as Readonly<Record<string, unknown>>, name, role),
          visits,
          depth + 1,
          inner,
        ),
      ]);
      continue;
    }

    // The root of a link target: a fault in copying it (an inherited or accessor member, a cost over the copy's limits) drops this link and nothing else of the cell. The budget it spent stays spent.
    try {
      entries.push([name, snapshot(own(value, name), visits, depth + 1, 'target')]);
    } catch (fault) {
      if (!(fault instanceof Fault)) {
        throw fault;
      }

      visits.dropped.push(fault.code);
    }
  }

  return Object.freeze(Object.fromEntries(entries));
}

/** What a copy has left to spend, and the codes of the links it left out. */
type Visits = { left: number; readonly dropped: CellRefusal[] };

/**
 * Where a value sits in a cell, for the one place a fault is not the cell's: the cell itself, the list of a `tags` cell's chips, one chip, and a link target (the `to` of a ref or a chip, and all it holds). A target is read as strictly as the host can say: an
 * accessor member of it is a fault, and no getter is run.
 */
type Role = 'cell' | 'chips' | 'chip' | 'target' | undefined;

/** The role of a member of an object: the chips of a `tags` cell, the `to` of a ref or of a chip, and everything inside a target. `kind` is the cell's, read only for the cell itself. */
function roleOfMember(role: Role, kind: unknown, name: string): Role {
  if (role === 'target') {
    return 'target';
  }

  if (role === 'cell') {
    return kind === 'tags' && name === 'items'
      ? 'chips'
      : kind === 'ref' && name === 'to'
        ? 'target'
        : undefined;
  }

  return role === 'chip' && name === 'to' ? 'target' : undefined;
}

/** A member of a value as data, or, inside a link target, a fault when it is an accessor (a getter is not run and its value is not guessed at). */
function member(
  object: Readonly<Record<string, unknown>> | readonly unknown[],
  name: string,
  role: Role,
): unknown {
  if (role === 'target') {
    const found = Object.getOwnPropertyDescriptor(object, name);
    if (found !== undefined && !('value' in found)) {
      throw new Fault('field');
    }
  }

  return own(object, name);
}

/** A copy of a cell with the whole of `COPY.nodes` to spend on it, and the codes of the links it left out. */
const copyOf = (
  value: unknown,
  role: Role = undefined,
): { readonly copy: unknown; readonly dropped: readonly CellRefusal[] } => {
  const visits: Visits = { left: COPY.nodes, dropped: [] };
  return { copy: snapshot(value, visits, 0, role), dropped: visits.dropped };
};

/** The cells the host admitted, by the object the plugin gave and the tail its text keeps (a clip depends on it, and two columns may share a cell): a cell is read once for each, when the host first meets the object, and drawn from the copy it checked. */
const admittedCells = new WeakMap<WeakKey, Map<number, Cell | undefined>>();

function readCell(value: unknown, kind: SectionKind, tail: number): Cell | undefined {
  try {
    // A length is clipped, never refused (`sectionClip`); what is refused is the shape, a kind, and a cell that costs more than the copy's budget.
    const { copy, dropped: lost } = copyOf(value, 'cell');
    for (const code of lost) {
      dropped(kind, code);
    }

    const result = admitCell(withoutBadLinks(clipCell(copy, tail), kind));
    if (typeof result === 'string') {
      refuse(kind, result);
      return undefined;
    }

    return result;
  } catch (fault) {
    if (fault instanceof Fault) {
      refuse(kind, fault.code);
      return undefined;
    }

    throw fault;
  }
}

/** The cell a plugin sent, or nothing when the host refuses it. `tail` is how many trailing units a text cell keeps when it is clipped (a column's `keepEnd`). */
function admitted(value: unknown, kind: SectionKind, tail = 0): Cell | undefined {
  if (typeof value !== 'object' || value === null) {
    return readCell(value, kind, tail);
  }

  const known = admittedCells.get(value);
  if (known?.has(tail) === true) {
    return known.get(tail);
  }

  const cell = readCell(value, kind, tail);
  if (known === undefined) {
    admittedCells.set(value, new Map([[tail, cell]]));
  } else {
    known.set(tail, cell);
  }

  return cell;
}

/** A cell the row may leave out: absent is none, and anything else is checked. */
const optionalCell = (value: unknown, kind: SectionKind): Cell | undefined =>
  value === undefined ? undefined : admitted(value, kind);

/** The destination a plugin resolved, checked as a cell's `to` is. */
function destination(value: unknown, kind: SectionKind): LinkTarget | undefined {
  if (value === undefined) {
    return undefined;
  }

  try {
    const target = admitLinkTarget(copyOf(value).copy);
    if (typeof target === 'string') {
      refuse(kind, target);
      return undefined;
    }

    return target;
  } catch (fault) {
    if (fault instanceof Fault) {
      refuse(kind, fault.code);
      return undefined;
    }

    throw fault;
  }
}

/** A text that may be left out: plain text, clipped to `limit` units with the mark when it is longer. An empty one is left out; a node or a number is refused. */
function optionalText(value: unknown, limit: number, kind: SectionKind): string | undefined {
  if (value === undefined || value === '') {
    return undefined;
  }

  if (typeof value !== 'string') {
    refuse(kind, 'field');
    return undefined;
  }

  return clipText(value, limit);
}

/** The limit of the id of a row or a column: none. A limit bounds what is drawn, and an id is compared: two ids cut to one are one key, and the rows of an older answer then stay on the page. */
const WHOLE_ID = Number.POSITIVE_INFINITY;

/** A text the row needs: the text, or the fallback when there is none the host can draw. */
function requiredText(value: unknown, limit: number, kind: SectionKind, fallback: string): string {
  const text = optionalText(value, limit, kind);
  if (text !== undefined) {
    return text;
  }

  if (value === undefined || value === '') {
    refuse(kind, 'field');
  }

  return fallback;
}

const drawn = (cell: Cell | undefined, missing: string): ReactNode =>
  cell === undefined ? <MissingValue name={missing} /> : <CellView cell={cell} />;

/** The pairs of a key-value section. A refused value is a pair with no value, which the kit's list draws as the dash named for its label. A `text` cell is the row's own text, not `CellView`'s one clipped line: a value of this list (a selector, a command, an address) is read whole and wraps in its column. */
/** What draws one of the host's own two values, told by what it is: nothing for any other, such as a plugin's cell that reads like one. */
export function ofTheHost(cell: unknown): ReactNode {
  if (cell === PENDING_CELL) {
    return <PendingValue />;
  }

  return cell === HIDDEN_CELL ? <HiddenValue label="Hidden" /> : undefined;
}

export function keyValueRows(rows: readonly unknown[]): readonly KeyValueRow[] {
  return rows.map((row) => {
    const label = requiredText(own(row, 'label'), CELL_LIMITS.word, 'key-value', DASH);
    const id = optionalText(own(row, 'id'), WHOLE_ID, 'key-value');
    const wide = own(row, 'wide') === true ? true : undefined;
    const given = own(row, 'cell');
    const host = ofTheHost(given);
    if (host !== undefined) {
      return { id, label, value: host, wide };
    }

    const shown = admitted(given, 'key-value');
    if (shown === undefined) {
      return { id, label, value: undefined, wide };
    }

    if (typeof row === 'object' && row !== null && ONE_LINE_ROWS.has(row)) {
      // One line whatever the value is: a text is cut in the middle, and any other cell at its end.
      const value =
        shown.kind === 'text' ? (
          <div className={shown.mono === true ? styles.code : styles.tail}>
            <MiddleEllipsis data-ov-tip={shown.tip ?? shown.text}>{shown.text}</MiddleEllipsis>
          </div>
        ) : (
          <div
            className={styles.line}
            data-ov-tip={
              shown.kind === 'status' && shown.tip === undefined ? shown.label : undefined
            }
          >
            <CellView cell={shown} />
          </div>
        );
      return { id, label, value, wide };
    }

    if (shown.kind === 'text') {
      return {
        id,
        label,
        value:
          shown.tip === undefined ? shown.text : <span data-ov-tip={shown.tip}>{shown.text}</span>,
        mono: shown.mono,
        wide,
      };
    }

    // A reference is a name: its text is the list's to cut, in the middle.
    if (shown.kind === 'ref' && shown.tip === undefined) {
      return {
        id,
        label,
        value:
          shown.to === undefined ? (
            shown.text
          ) : (
            <Link to={shown.to}>
              <MiddleEllipsis>{shown.text}</MiddleEllipsis>
            </Link>
          ),
        wide,
      };
    }

    return { id, label, value: <CellView cell={shown} />, wide };
  });
}

const bareTag = ({ text, value, tone, icon }: CellTag): CellTag => ({
  text,
  ...(value === undefined ? {} : { value }),
  ...(tone === undefined ? {} : { tone }),
  ...(icon === undefined ? {} : { icon }),
});

/** The cells already drawn without a link, by the cell they are made from. */
const bareCells = new WeakMap<Cell, Cell>();

/** A cell with no link of its own: a row that is one link holds none, and an anchor in an anchor is not HTML. */
function unlinked(cell: Cell | undefined): Cell | undefined {
  if (cell === undefined || (cell.kind !== 'ref' && cell.kind !== 'tags')) {
    return cell;
  }

  let bare = bareCells.get(cell);
  if (bare === undefined) {
    bare =
      cell.kind === 'ref'
        ? { kind: 'ref', text: cell.text, ...(cell.tip === undefined ? {} : { tip: cell.tip }) }
        : { kind: 'tags', items: cell.items.map(bareTag) };
    bareCells.set(cell, bare);
  }

  return bare;
}

/** The tile of what a list row is, before its title: nothing where the plugin gives none or no glyph in it. */
function tileOf(row: unknown): ReactNode {
  // The tile is an ornament: one that throws as it is read costs its row nothing else.
  try {
    return tileRead(own(row, 'tile'));
  } catch {
    return undefined;
  }
}

function tileRead(tile: unknown): ReactNode {
  const icon =
    typeof tile === 'object' && tile !== null
      ? optionalText(own(tile, 'icon'), CELL_LIMITS.word, 'list')
      : undefined;
  // A glyph that this host's kit does not have draws no tile: the row is said without it.
  if (icon === undefined || !isIconName(icon)) {
    return undefined;
  }

  const tone = own(tile, 'tone');
  return (
    <KindTile
      icon={icon}
      tone={typeof tone === 'string' && isKindTileTone(tone) ? tone : undefined}
      size={20}
    />
  );
}

/** The rows of a list section: a state before the title, the title and the trailing value as cells, and a row with a destination is one link. */
export function listRows(rows: readonly unknown[]): readonly ListRow[] {
  return rows.map((row, index) => {
    const to = destination(own(row, 'to'), 'list');
    const hold = (cell: Cell | undefined): Cell | undefined =>
      to === undefined ? cell : unlinked(cell);
    const lead = optionalCell(own(row, 'lead'), 'list');
    const state = lead?.kind === 'status' || lead?.kind === 'finding' ? lead : undefined;
    if (lead !== undefined && state === undefined) {
      refuse('list', 'field');
    }

    const heading = hold(admitted(own(row, 'title'), 'list'));
    const cells = {
      id: requiredText(own(row, 'id'), WHOLE_ID, 'list', `row-${String(index)}`),
      icon: state === undefined ? tileOf(row) : <CellView cell={state} />,
      // A title that is only words is given as words: the row's title line clips them and says them in a tip where they are cut. A cell of its own says them in a tip wherever the pointer rests, over the row below.
      title:
        ofTheHost(own(row, 'title')) ??
        (heading?.kind === 'text' && heading.mono !== true && heading.tip === undefined
          ? heading.text
          : drawn(heading, 'No title')),
      detail: optionalText(own(row, 'detail'), CELL_LIMITS.tip, 'list'),
      meta:
        own(row, 'meta') === undefined
          ? undefined
          : drawn(hold(admitted(own(row, 'meta'), 'list')), 'No value'),
      tip: optionalText(own(row, 'tip'), CELL_LIMITS.tip, 'list'),
      removed: own(row, 'removed') === true ? true : undefined,
    };
    const meta = own(row, 'meta') === undefined ? undefined : admitted(own(row, 'meta'), 'list');
    if (to !== undefined) {
      // The link lies over what stands before and after the words, and the pointer never reaches their own tips: the row's tip says all of them.
      const said = [cells.tip, state && cellTip(state), meta && cellTip(meta)]
        .filter(Boolean)
        .join('\n');
      return { ...cells, tip: said === '' ? undefined : said, to };
    }

    const note = optionalText(own(row, 'note'), SECTION_LIMITS.note, 'list');
    // A state that has a time and nothing else to say has a card too: its exact time is read there, from the keyboard as well.
    if (note === undefined && (state === undefined || meta?.kind !== 'age')) {
      return cells;
    }

    const title = admitted(own(row, 'title'), 'list');
    const label = state?.kind === 'status' ? state.label : clipText(cells.id, CELL_LIMITS.word);
    return {
      ...cells,
      panel: {
        label,
        content: (
          <Suspense>
            <RowNote state={state} title={title} meta={meta} note={note ?? ''} />
          </Suspense>
        ),
      },
    };
  });
}

/** What the sampled measure of a column reads of a cell: its words in the face the cell draws them in, and room for the glyph a state draws. A kind that is not words measures none. */
function runsOf(cell: Cell | undefined): string | readonly TextRun[] {
  if (cell === undefined) {
    return '';
  }

  if (cell.kind === 'text') {
    return [{ text: cell.text, ...(cell.mono === true ? { font: 'mono' as const } : {}) }];
  }

  if (cell.kind === 'ref') {
    return cell.text;
  }

  if (cell.kind === 'status') {
    return [{ text: cell.label, extra: 22 }];
  }

  if (cell.kind === 'bool') {
    return [
      { text: cell.value ? (cell.trueLabel ?? 'Yes') : (cell.falseLabel ?? 'No'), extra: 22 },
    ];
  }

  if (cell.kind === 'finding') {
    return [{ text: String(cell.count), extra: 22 }];
  }

  if (cell.kind === 'number') {
    return [
      {
        text: formatUnit(
          cell.value,
          cell.unit ?? 'none',
          cell.precision === undefined ? undefined : { precision: cell.precision },
        ),
        font: 'mono',
      },
    ];
  }

  if (cell.kind === 'quantity') {
    return formatUnit(cell.value, cell.unit);
  }

  // The first chip whole, with its edge, its glyph and the room of the `+N` that stands for the others.
  if (cell.kind === 'tags') {
    return cell.items
      .slice(0, 1)
      .map((tag) => ({
        text: tag.value === undefined ? tag.text : `${tag.text}: ${tag.value}`,
        extra: 14 + (tag.icon === undefined ? 0 : 16) + (cell.items.length > 1 ? 28 : 0),
      }));
  }

  return cell.kind === 'age' ? '99d' : '';
}

/** What a column says for a row: the cell the host admitted, and how many trailing characters of its text stay whole (none for a cell that is not text, and for a column that says nothing). */
type Read = { readonly cell: Cell | undefined; readonly keep: number };

const NOTHING_READ: Read = { cell: undefined, keep: 0 };

/**
 * What a column's functions say for a row, asked once for each row that is kept: the table asks for it to draw the cell, to measure the column and to cut its text, and the plugin's functions are called, and a refusal logged, once. A row that is an
 * object is kept by the object; a row that is not (a table of strings) by its value, in a table that holds at most a section's rows. A function that throws is that cell's dash and its code in the log: it never takes the section with it. The
 * host cannot interrupt a function that is slow, so `cell` and `keepEnd` have to be cheap and pure (the contract says so). `keepEnd` is asked only for a text cell that was admitted.
 */
function reader(
  cellOf: ((row: unknown) => unknown) | undefined,
  tailOf: ((row: unknown) => unknown) | undefined,
): (row: unknown) => Read {
  const byObject = new WeakMap<WeakKey, Read>();
  const byValue = new Map<unknown, Read>();
  const ask = (row: unknown): Read => {
    try {
      const raw = cellOf === undefined ? undefined : cellOf(row);
      // The host's own two are told by what they are, before the copy that admitting makes.
      if (raw === HIDDEN_CELL || raw === PENDING_CELL) {
        return { cell: raw as Cell, keep: 0 };
      }

      // The tail a text keeps is asked of a cell that says it is text, before the cell is clipped, for the clip keeps it.
      const asked = tailOf !== undefined && own(raw, 'kind') === 'text' ? tailOf(row) : 0;
      const kept = typeof asked === 'number' && Number.isInteger(asked) && asked > 0 ? asked : 0;
      const cell = admitted(raw, 'table', kept);
      return { cell, keep: cell?.kind === 'text' ? kept : 0 };
    } catch {
      refuse('table', 'field');
      return NOTHING_READ;
    }
  };

  return (row) => {
    if (typeof row === 'object' && row !== null) {
      let found = byObject.get(row);
      if (found === undefined) {
        found = ask(row);
        byObject.set(row, found);
      }

      return found;
    }

    let found = byValue.get(row);
    if (found === undefined) {
      if (byValue.size >= SECTION_LIMITS.tableRows) {
        byValue.clear();
      }

      found = ask(row);
      byValue.set(row, found);
    }

    return found;
  };
}

/** A column's function of a row, when the plugin gave one. */
function functionOf(member: unknown): ((row: unknown) => unknown) | undefined {
  return typeof member === 'function'
    ? (row) => Reflect.apply(member, undefined, [row])
    : undefined;
}

/**
 * The kit's columns of a table section: the first names the row and keeps its words whole, a column with a width is fixed at it, the others share what is left, and every column has its alignment. A table keeps the identity of its columns across
 * renders, so the caller builds them once for the columns the plugin gave.
 */
export function tableColumns(columns: readonly unknown[]): ReadonlyArray<DataTableColumn<unknown>> {
  return columns.map((column, index): DataTableColumn<unknown> => {
    const id = requiredText(own(column, 'id'), WHOLE_ID, 'table', `column-${String(index)}`);
    const header = requiredText(own(column, 'header'), CELL_LIMITS.word, 'table', DASH);
    const width = own(column, 'width');
    const given = own(column, 'align');
    const align: DataTableAlign | undefined =
      given === 'start' || given === 'end' ? given : undefined;
    const tail = functionOf(own(column, 'keepEnd'));
    const read = reader(functionOf(own(column, 'cell')), tail);
    const missing = `No ${header.toLowerCase()}`;

    const draw = (row: unknown): ReactNode => {
      const { cell, keep } = read(row);
      if (cell === undefined) {
        return <MissingValue name={missing} />;
      }

      const host = ofTheHost(cell);
      if (host !== undefined) {
        return host;
      }

      if (cell.kind !== 'text' || keep === 0) {
        return <CellView cell={cell} />;
      }

      return (
        <div className={cell.mono === true ? styles.code : styles.tail}>
          <MiddleEllipsis tail={keep} data-ov-tip={cell.tip ?? cell.text}>
            {cell.text}
          </MiddleEllipsis>
        </div>
      );
    };

    const room =
      typeof column === 'object' && column !== null ? COLUMN_ROOM.get(column) : undefined;
    const shared = {
      id,
      header,
      text: room === undefined ? (row: unknown) => runsOf(read(row).cell) : () => room,
      cell: draw,
      ...(align === undefined ? {} : { align }),
      ...(tail === undefined ? {} : { keepEnd: (row: unknown) => read(row).keep }),
    };
    // The first column names the row and keeps its words whole; a column with a width has it; the rest share what is left. A column that says its room is sized like the rest, the first too.
    if (index === 0 && room === undefined) {
      return { ...shared, fit: 'id' };
    }

    return typeof width === 'number' && Number.isFinite(width) && width > 0
      ? { ...shared, fit: 'fixed', width }
      : { ...shared, fit: 'flex' };
  });
}
