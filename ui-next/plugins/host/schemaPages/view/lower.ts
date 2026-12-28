import {
  formatUnit,
  isStatusRole,
  type Cell,
  type CellTag,
  type MeterStripItem,
  type StatusRole,
  type TagItem,
  type UnitId,
} from '@omniviewdev/kit';
import type {
  DetailKvRow,
  DetailSection,
  DetailTableColumn,
} from '@omniviewdev/runtime/ui/pages/v1';
import type { ResourceAddress, TypePresentation, Value } from '@omniviewdev/runtime/ui/v2';
import { CELL_LIMITS } from '../../../../../packages/omniviewdev-runtime/src/ui/contract/cell';
import {
  clipText,
  COLUMN_ROOM,
  HIDDEN_CELL,
  HIDDEN_DOTS,
  ONE_LINE_ROWS,
  PENDING_CELL,
  TAGS_STATE,
  UNSHOWN_TAGS,
} from '../../../../page/sectionClip';
import { SECTION_LIMITS } from '../../../../page/sectionLimits';
import { own } from '../cells';
import { COVERED } from '../conceal';
import { conditions, identity } from '../overview';
import { HIDDEN } from '../withheld';
import { parseAmount, parseDuration, parseTime } from './amounts';
import type { Column, Meter, Section, ValueSpec, View } from './view';

// A view and one object made into the sections of the detail page. The body is the covered one: nothing of a covered or write-only value is read, so none can reach a label, a tip, a name or a copy. It is plugin data: it is walked over own data
// members alone, and a value of another form than a view asks for is said to be not known, never drawn as none.

export type ViewObject = {
  readonly address: ResourceAddress;
  readonly displayName: string | undefined;
  /** The body as it may be drawn: `undefined` where none is, for the reason `missing` gives. */
  readonly body: Value | undefined;
  /** With no body: it is on its way (still bars), or it cannot be drawn (not known). */
  readonly missing: 'pending' | 'unknown';
  readonly presentation: TypePresentation | undefined;
};

/** Why there is no value at a path. A value is always an object, so no value reads like one of these. */
type Not = 'absent' | 'unknown' | 'hidden' | 'pending';

const DASH: Cell = Object.freeze({ kind: 'none' });
const SAID: Readonly<Record<Not, Cell>> = {
  absent: DASH,
  unknown: Object.freeze({ kind: 'none', state: 'unknown' }),
  hidden: HIDDEN_CELL,
  pending: PENDING_CELL,
};

const isHidden = (value: unknown): boolean => value === COVERED || value === HIDDEN;

/** The value at a pointer, through objects only: a list or a scalar on the way is another form than the view asks for. */
function walk(from: unknown, path: string): Value | Not {
  let at = from;
  for (const step of path.split('/').slice(1)) {
    if (isHidden(at)) {
      return 'hidden';
    }

    const kind = own(at, 'kind');
    if (at === undefined || kind === 'null') {
      return 'absent';
    }

    if (kind !== 'map') {
      return 'unknown';
    }

    at = own(own(at, 'value'), step.replaceAll('~1', '/').replaceAll('~0', '~'));
  }

  if (isHidden(at)) {
    return 'hidden';
  }

  return typeof at !== 'object' || at === null || own(at, 'kind') === 'null'
    ? 'absent'
    : (at as Value);
}

/** The text of a value that is one. A time is written as a text. */
function textOf(value: unknown): string | undefined {
  const kind = own(value, 'kind');
  const scalar = own(value, 'value');
  return (kind === 'string' || kind === 'timestamp') && typeof scalar === 'string'
    ? scalar
    : undefined;
}

/** The finite number of a value that is one. */
function numberOf(value: unknown): number | undefined {
  const kind = own(value, 'kind');
  const scalar = own(value, 'value');
  const number =
    kind === 'int64' || kind === 'uint64'
      ? Number(scalar)
      : kind === 'double' && typeof scalar === 'number'
        ? scalar
        : Number.NaN;
  return Number.isFinite(number) ? number : undefined;
}

const amountOf = (value: unknown, unit: UnitId | undefined): number | undefined => {
  const text = textOf(value);
  return text === undefined ? numberOf(value) : parseAmount(text, unit);
};

const textCell = (text: string): Cell =>
  text === '' ? DASH : { kind: 'text', text: clipText(text, CELL_LIMITS.text) };

/** Whether a cell can hold a number: beyond this it is said as words. */
const held = (number: number): boolean => Math.abs(number) <= Number.MAX_SAFE_INTEGER;

const amountCell = (value: number | undefined, unit: UnitId): Cell | undefined => {
  if (value === undefined) {
    return undefined;
  }

  return held(value) ? { kind: 'quantity', value, unit } : textCell(formatUnit(value, unit));
};

function roleOf(roles: ValueSpec['roles'], word: string): StatusRole {
  const role = own(roles, word);
  return typeof role === 'string' && isStatusRole(role) ? role : 'info';
}

/**
 * The tags of a list of texts, or of an object of texts, as a name and a value; `undefined` for any other form. No more are made than a cell holds, and `more` says how many were left.
 */
function tagsOf(value: unknown): { readonly tags: TagItem[]; readonly more: number } | undefined {
  const kind = own(value, 'kind');
  const members = own(value, 'value');
  if ((kind !== 'list' && kind !== 'map') || typeof members !== 'object' || members === null) {
    return undefined;
  }

  const tags: TagItem[] = [];
  let more = 0;
  for (const name of Object.keys(members)) {
    const item = own(members, name);
    const text = isHidden(item) ? HIDDEN_DOTS : textOf(item);
    if (text === undefined) {
      return undefined;
    }

    const key = kind === 'map' ? name : text;
    if (key === '') {
      continue;
    }

    if (tags.length === CELL_LIMITS.tags) {
      more += 1;
      continue;
    }

    tags.push(
      kind === 'map' && text !== ''
        ? { key: clipText(key, CELL_LIMITS.word), value: clipText(text, CELL_LIMITS.word) }
        : { key: clipText(key, CELL_LIMITS.word) },
    );
  }

  return { tags, more };
}

/** A value in the form the view asks for; `undefined` for another one. */
function drawn({ cell, unit, roles }: ValueSpec, value: Value): Cell | undefined {
  const text = textOf(value);
  switch (cell) {
    case undefined: {
      const kind = own(value, 'kind');
      if (text !== undefined) {
        return textCell(text);
      }

      return kind === 'bool' || numberOf(value) !== undefined
        ? textCell(String(own(value, 'value')))
        : undefined;
    }

    case 'text':
      return text === undefined ? undefined : textCell(text);
    case 'number': {
      const number = numberOf(value);
      if (number === undefined) {
        return undefined;
      }

      // A number a cell cannot hold is said by its digits.
      return held(number)
        ? { kind: 'number', value: number, ...(unit === undefined ? {} : { unit }) }
        : { kind: 'text', text: String(own(value, 'value')), mono: true };
    }

    case 'bool': {
      const said = own(value, 'kind') === 'bool' ? String(own(value, 'value')) : text;
      return said === 'true' || said === 'false'
        ? { kind: 'bool', value: said === 'true' }
        : undefined;
    }

    case 'age':
    case 'time': {
      const at = text === undefined ? undefined : parseTime(text);
      return at === undefined ? undefined : { kind: cell, at };
    }

    case 'duration': {
      // A number says no length of time unless the view states its unit.
      const seconds =
        text === undefined
          ? unit === 'seconds'
            ? numberOf(value)
            : undefined
          : parseDuration(text);
      return amountCell(seconds, 'seconds');
    }

    case 'quantity':
      return amountCell(amountOf(value, unit), unit ?? 'none');
    case 'status': {
      if (text === undefined) {
        return undefined;
      }

      return text === ''
        ? DASH
        : { kind: 'status', label: clipText(text, CELL_LIMITS.word), role: roleOf(roles, text) };
    }

    case 'tags': {
      const read = tagsOf(value);
      if (read === undefined) {
        return undefined;
      }

      const items = read.tags.map(({ key, value }): CellTag =>
        value === undefined ? { text: key } : { text: key, value },
      );
      // A cell that holds no more says it as every cell of a page does: in the place of its last tag.
      if (read.more > 0) {
        items[CELL_LIMITS.tags - 1] = { text: `${String(read.more + 1)} more` };
      }

      return items.length === 0 ? DASH : { kind: 'tags', items };
    }
  }
}

const cellOf = (spec: ValueSpec, at: Value | Not): Cell =>
  typeof at === 'string' ? SAID[at] : (drawn(spec, at) ?? SAID.unknown);

const formats = new Map<UnitId, (value: number) => string>();

/** One function for a unit, so that an item of a meter is the same while its amounts are. */
function formatOf(unit: UnitId): (value: number) => string {
  let format = formats.get(unit);
  if (format === undefined) {
    formats.set(unit, (format = (value) => formatUnit(value, unit)));
  }

  return format;
}

/** One amount and what it is an amount of. An amount that is not there is a dash, one that cannot be read says so under its bar, and no bar is drawn against a bound that is not known. */
function meterItem(
  { id, label, value, of, unit = 'none' }: Meter,
  body: Value | undefined,
  missing: 'pending' | 'unknown',
): MeterStripItem {
  const format = formatOf(unit);
  const item = { id, label, format };
  if (body === undefined) {
    return missing === 'pending' ? { ...item, pending: true } : { ...item, note: 'Not known' };
  }

  const at = walk(body, value);
  const amount = typeof at === 'string' ? undefined : amountOf(at, unit);
  const boundAt = of === undefined ? 'absent' : walk(body, of);
  const bound = typeof boundAt === 'string' ? undefined : amountOf(boundAt, unit);
  let note: string | undefined;
  // The word stands with the dots, for who hears the page.
  if (at === 'hidden') {
    note = `Hidden ${HIDDEN_DOTS}`;
  } else if (amount === undefined && at !== 'absent') {
    note = 'Not known';
  } else if (boundAt === 'hidden') {
    note = `Limit hidden ${HIDDEN_DOTS}`;
  } else if (bound === undefined && boundAt !== 'absent') {
    note = 'Limit not known';
  } else if (bound !== undefined && bound <= 0) {
    note = `Limit ${format(bound)}`;
  }

  return {
    ...item,
    ...(amount === undefined ? {} : { value: amount }),
    ...(bound === undefined
      ? {}
      : { references: [{ role: 'ceiling' as const, name: 'Limit', value: bound }] }),
    ...(note === undefined ? {} : { note }),
  };
}

type TableRow = { readonly key: string; readonly cells: readonly Cell[] };
/** A row past the most that a page draws: it is counted and never read. */
const CUT: TableRow = { key: '', cells: [] };
const rowKey = (row: TableRow): string => row.key;

/** A table of a view is as wide where its values are on their way as where they are drawn: each column has its room from the file alone, a column of tags twice as much. */
const columnsOf = (columns: readonly Column[]): ReadonlyArray<DetailTableColumn<TableRow>> =>
  columns.map(({ id, title, cell }, at) => {
    const column: DetailTableColumn<TableRow> = {
      id,
      header: title,
      cell: (row) => row.cells[at] ?? DASH,
    };
    COLUMN_ROOM.set(column, 'n'.repeat(cell === 'tags' ? 32 : 16));
    return column;
  });

/** The items of a table: a list of objects. An object that is covered is a row of dots. */
function itemsOf(at: Value | Not): readonly unknown[] | Not {
  if (typeof at === 'string') {
    return at;
  }

  const items = own(at, 'kind') === 'list' ? own(at, 'value') : undefined;
  if (!Array.isArray(items)) {
    return 'unknown';
  }

  const read = Array.from({ length: items.length }, (_, index) => own(items, String(index)));
  if (!read.every((item) => isHidden(item) || own(item, 'kind') === 'map')) {
    return 'unknown';
  }

  return read.length === 0 ? 'absent' : read;
}

/** Whether two pieces of a section say the same: plain data, and the one function of a unit. */
function same(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) {
    return true;
  }

  if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null) {
    return false;
  }

  const names = Object.keys(a);
  return (
    names.length === Object.keys(b).length &&
    names.every((name) =>
      same((a as Record<string, unknown>)[name], (b as Record<string, unknown>)[name]),
    )
  );
}

/**
 * Makes the sections of one page from a view and what was read of its object. It keeps what it drew: a row, an item or a line of a table that says what it said before is the same object, so an update of one field draws one row again. Conditions
 * are drawn also where a view does not place them: a view cannot leave out what is wrong. The trees of the fields are no section of cells: the page draws them after its own.
 */
export function createLowering(): (view: View, object: ViewObject) => readonly DetailSection[] {
  let before = new Map<string, unknown>();
  // A table keeps its columns: new ones are a new table.
  const tables = new WeakMap<Section, ReadonlyArray<DetailTableColumn<TableRow>>>();

  return (view, { address, displayName, body, missing, presentation }) => {
    const next = new Map<string, unknown>();
    const keep = <T>(section: string, part: string, made: T): T => {
      const key = `${section}\u0000${part}`;
      const was = before.get(key);
      const kept = same(was, made) ? (was as T) : made;
      next.set(key, kept);
      return kept;
    };

    const read = (path: string, from: unknown = body): Value | Not =>
      body === undefined ? missing : walk(from, path);
    const sections: DetailSection[] = [];
    const conditionsHere = () => {
      const hint = presentation?.conditionsField;
      const said =
        body === undefined || presentation === undefined || hint === undefined
          ? undefined
          : conditions(body, presentation, hint);
      if (view.file !== true) {
        if (said !== undefined) {
          sections.push(said);
        }
      } else if (hint !== undefined) {
        // In a file's view the section stands from the first frame, for an object that has no condition too: one row says so.
        const why =
          body === undefined
            ? SAID[missing]
            : said !== undefined && said.kind !== 'list'
              ? SAID.unknown
              : SAID.absent;
        sections.push(
          said?.kind === 'list' && said.rows.length > 0
            ? said
            : {
                id: 'conditions',
                kind: 'list',
                title: 'Conditions',
                rows: [{ id: 'why', title: why }],
              },
        );
      }
    };

    /** The id of a section of the view: that of a file's is told apart from the host's own, whatever the file wrote. */
    const ownId = (id: string): string => (view.file === true ? `view:${id}` : id);
    const stands = (rows: readonly DetailKvRow[]): readonly DetailKvRow[] => {
      if (view.file === true) {
        for (const row of rows) {
          ONE_LINE_ROWS.add(row);
        }
      }

      return rows;
    };

    // The host's own sections are drawn once, wherever a file places them again.
    const placed = new Set<Section['kind']>();
    for (const section of view.sections) {
      if (section.kind === 'identity' || section.kind === 'conditions') {
        if (placed.has(section.kind)) {
          continue;
        }

        placed.add(section.kind);
      }

      switch (section.kind) {
        case 'identity': {
          const said = identity(
            address,
            displayName,
            body,
            presentation,
            view.file === true ? SAID[missing] : undefined,
          );
          if (said.kind === 'kv') {
            stands(said.rows);
          }

          sections.push(said);
          break;
        }

        case 'conditions':
          conditionsHere();
          break;
        case 'facts':
          sections.push({
            id: ownId(section.id),
            kind: 'kv',
            title: section.title,
            rows: stands(
              section.rows.map((row) =>
                keep<DetailKvRow>(section.id, row.id, {
                  id: row.id,
                  label: row.label,
                  cell: cellOf(row, read(row.value)),
                }),
              ),
            ),
          });
          break;
        case 'meters':
          sections.push({
            id: ownId(section.id),
            kind: 'meters',
            title: section.title,
            items: section.meters.map((meter) =>
              keep(section.id, meter.id, meterItem(meter, body, missing)),
            ),
          });
          break;
        case 'tags': {
          const at = read(section.items);
          const listed = typeof at === 'string' ? undefined : tagsOf(at);
          let items = listed?.tags;
          // A set of tags that has nothing to list says why under its title, in the room of one line of tags, so that it is never an empty box. The one tag of the list is never drawn.
          if (items === undefined || items.length === 0) {
            const why = typeof at === 'string' ? at : listed === undefined ? 'unknown' : 'absent';
            items = [{ key: why }];
            TAGS_STATE.set(items, SAID[why]);
          } else if (listed !== undefined && listed.more > 0) {
            UNSHOWN_TAGS.set(items, listed.more);
          }

          sections.push({ id: ownId(section.id), kind: 'tags', title: section.title, items });

          break;
        }

        case 'table': {
          const at = read(section.items);
          const items = itemsOf(at);
          let columns = tables.get(section);
          if (columns === undefined) {
            tables.set(section, (columns = columnsOf(section.columns)));
          }

          // A table that has nothing to list stays a table, with one row that says why: its place on the page is the same before and after the body is judged.
          const rows =
            typeof items === 'string'
              ? [{ key: items, cells: section.columns.map(() => SAID[items]) }]
              : items.map((item, index): TableRow =>
                  index < SECTION_LIMITS.tableRows
                    ? keep(section.id, String(index), {
                        key: String(index),
                        cells: section.columns.map((column) =>
                          cellOf(column, walk(item, column.value)),
                        ),
                      })
                    : CUT,
                );
          // A list that is not there is not an empty one: it has no count.
          const count =
            typeof items !== 'string'
              ? items.length
              : items === 'absent' && typeof at !== 'string' && own(at, 'kind') === 'list'
                ? 0
                : undefined;
          sections.push({
            id: ownId(section.id),
            kind: 'table',
            title: section.title,
            ...(count === undefined ? {} : { count }),
            columns,
            rows,
            getRowKey: rowKey,
          });
          break;
        }

        case 'fields':
          break;
      }
    }

    if (!view.sections.some(({ kind }) => kind === 'conditions')) {
      conditionsHere();
    }

    before = next;
    return sections;
  };
}
