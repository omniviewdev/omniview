// What the Columns chooser says to a table, as pure functions: which columns it lists and in what order, and the layout each change writes. The table's own `resolveColumns` is the oracle: a person's change must draw
// what the chooser showed they would get, whatever the layout held before (a column they had not seen, an id the table does not declare now, a column that is required, the identity and the commands).
import { describe, expect, it } from 'vitest';
import { resolveColumns } from '../DataTable/resolveColumns';
import type { DataTableColumn, DataTableLayout } from '../DataTable/types';
import {
  canReset,
  chosenOnly,
  moved,
  readChoices,
  reset,
  sized,
  toggled,
  withOffered,
  type Choices,
} from './columnChoices';

type Row = { readonly key: string };

const column = (id: string, more: Partial<DataTableColumn<Row>> = {}): DataTableColumn<Row> => ({
  id,
  header: id,
  fit: 'flex',
  cell: () => id,
  ...more,
});

const kind = column('kind', { fit: 'fixed', width: 24 });
const name = column('name', { fit: 'id' });
const ready = column('ready', { fit: 'fixed', width: 59 });
const status = column('status');
const node = column('node', { defaultHidden: true });
const age = column('age', { fit: 'fixed', width: 59 });
const actions = column('actions', { fit: 'fixed', width: 40, hideHeader: true });
const declared: ReadonlyArray<DataTableColumn<Row>> = [
  kind,
  name,
  ready,
  status,
  node,
  age,
  actions,
];

const ids = (list: ReadonlyArray<{ readonly id: string }>) => list.map((entry) => entry.id);
const tableIds = (
  columns: ReadonlyArray<DataTableColumn<Row>>,
  layout: DataTableLayout | undefined,
) => ids(resolveColumns(columns, layout));

describe('readChoices', () => {
  it('lists the columns in the order the table keeps them, the lead and the identity first, and not the commands column', () => {
    const choices = readChoices(declared, undefined);

    expect(choices.rows.map((row) => [row.id, row.kind])).toEqual([
      ['kind', 'lead'],
      ['name', 'identity'],
      ['ready', 'movable'],
      ['status', 'movable'],
      ['node', 'movable'],
      ['age', 'movable'],
    ]);
  });

  it('draws a column the person has not seen as its declaration says, and the identity and the required ones always', () => {
    const choices = readChoices([name, ready, { ...status, required: true }, node], {
      order: ['name'],
      hidden: ['name', 'status', 'ready'],
    });

    // `ready` is unseen (not in `order`), so `hidden` does not apply to it; `status` is required; `node` is unseen and hidden by default.
    expect(choices.rows.map((row) => [row.id, row.shown, row.required])).toEqual([
      ['name', true, true],
      ['ready', true, false],
      ['status', true, true],
      ['node', false, false],
    ]);
  });

  it('draws a column the person has seen unless `hidden` names it, whatever its default is', () => {
    const choices = readChoices(declared, {
      order: ['name', 'node', 'ready', 'status', 'age'],
      hidden: ['ready'],
    });

    expect(choices.rows.filter((row) => !row.shown).map((row) => row.id)).toEqual(['ready']);
    expect(choices.rows.find((row) => row.id === 'node')?.shown).toBe(true);
  });

  it('places the columns the person has not seen after the column declared before them, and lists what they chose in their order', () => {
    const choices = readChoices(declared, { order: ['name', 'age', 'ready'], hidden: ['ready'] });

    expect(choices.rows.map((row) => row.id)).toEqual([
      'kind',
      'name',
      'age',
      'ready',
      'status',
      'node',
    ]);
  });

  it('lists an id the person has seen that the table does not declare now, last, and keeps it in the order it writes where it was', () => {
    const choices = readChoices(declared, {
      order: ['name', 'labels:app', 'ready', 'status', 'age', 'node'],
      hidden: ['node'],
    });

    expect(choices.rows.map((row) => [row.id, row.kind])).toEqual([
      ['kind', 'lead'],
      ['name', 'identity'],
      ['ready', 'movable'],
      ['status', 'movable'],
      ['age', 'movable'],
      ['node', 'movable'],
      ['labels:app', 'missing'],
    ]);
    expect(choices.rows.at(-1)).toMatchObject({ name: 'labels:app', shown: true, required: false });
    expect(choices.order).toEqual(['kind', 'name', 'labels:app', 'ready', 'status', 'age', 'node']);
  });

  it("leaves the commands column out of what it writes, wherever the person's list had it", () => {
    const choices = readChoices(declared, { order: ['name', 'actions', 'ready'] });

    expect(choices.order).not.toContain('actions');
    expect(choices.rows.map((row) => row.id)).not.toContain('actions');
  });

  it('takes a column that can be sorted, though it has no word to show, for a column and not for the commands', () => {
    const sortable = column('sortable', {
      fit: 'fixed',
      width: 40,
      hideHeader: true,
      sortKey: () => 1,
    });

    expect(readChoices([name, sortable], undefined).rows.map((row) => row.id)).toEqual([
      'name',
      'sortable',
    ]);
  });

  it('names the groups in the order the columns declare them', () => {
    const grouped = [
      { ...name, group: 'Fields' },
      { ...ready, group: 'Tags' },
      { ...status, group: 'Fields' },
      age,
    ];

    expect(readChoices(grouped, undefined).groups).toEqual(['Fields', 'Tags']);
    expect(readChoices(declared, undefined).groups).toEqual([]);
  });
});

describe('toggled', () => {
  it('writes the whole choice on the first change, so that a column the person has not seen keeps its default', () => {
    const next = toggled(readChoices(declared, undefined), undefined, 'status');

    expect(next).toEqual({
      order: ['kind', 'name', 'ready', 'status', 'node', 'age'],
      hidden: ['status', 'node'],
    });
    // Hiding `status` did not show `node`, which was hidden by default: the table agrees.
    expect(tableIds(declared, next)).toEqual(['kind', 'name', 'ready', 'age', 'actions']);
  });

  it('shows a column that is hidden, and a column added later does not undo it', () => {
    const first = toggled(readChoices(declared, undefined), undefined, 'node');
    expect(first).toEqual({
      order: ['kind', 'name', 'ready', 'status', 'node', 'age'],
      hidden: [],
    });

    // A plugin adds a column hidden by default, and one drawn by default, after the person chose.
    const plugin = [
      kind,
      name,
      ready,
      column('queue'),
      status,
      column('owner', { defaultHidden: true }),
      node,
      age,
      actions,
    ];
    expect(tableIds(plugin, first)).toEqual([
      'kind',
      'name',
      'ready',
      'queue',
      'status',
      'node',
      'age',
      'actions',
    ]);
    const second = toggled(readChoices(plugin, first), first, 'age');
    expect(tableIds(plugin, second)).toEqual([
      'kind',
      'name',
      'ready',
      'queue',
      'status',
      'node',
      'actions',
    ]);
  });

  it('keeps the widths, and any other key, of the layout it is given', () => {
    const next = toggled(
      readChoices(declared, { widths: { status: 200 } }),
      { widths: { status: 200 } },
      'age',
    );

    expect(next?.widths).toEqual({ status: 200 });
  });

  it('writes the very lists the layout holds when it holds what it would write, so that nothing that compares them sees a change', () => {
    const layout: DataTableLayout = {
      order: ['kind', 'name', 'ready', 'status', 'node', 'age'],
      hidden: ['node', 'status'],
    };
    // `status` is hidden by the layout; showing it leaves `order` as it is, and `hidden` is new.
    const next = toggled(readChoices(declared, layout), layout, 'status');

    expect(next?.order).toBe(layout.order);
    expect(next?.hidden).toEqual(['node']);
    expect(next?.hidden).not.toBe(layout.hidden);
  });

  it('changes nothing for the identity, a required column, the commands column and an id the table has no row for', () => {
    const required = [name, { ...status, required: true }, age];

    expect(toggled(readChoices(declared, undefined), undefined, 'name')).toBeUndefined();
    expect(toggled(readChoices(required, undefined), undefined, 'status')).toBeUndefined();
    expect(toggled(readChoices(declared, undefined), undefined, 'actions')).toBeUndefined();
    expect(toggled(readChoices(declared, undefined), undefined, 'nowhere')).toBeUndefined();
  });

  it('hides a column that is not offered now and shown, and cannot show one that is not offered and hidden', () => {
    const layout: DataTableLayout = {
      order: ['name', 'gone', 'dropped', 'ready'],
      hidden: ['dropped'],
    };
    const choices = readChoices(declared, layout);

    const hidden = toggled(choices, layout, 'gone');
    expect(hidden?.hidden).toContain('gone');
    expect(hidden?.order).toContain('gone');
    expect(toggled(choices, layout, 'dropped')).toBeUndefined();
  });
});

describe('moved', () => {
  const choices = readChoices(declared, undefined);

  it('moves a column before another, and the unseen defaults come along', () => {
    const next = moved(choices, undefined, 'age', { before: 'ready' });

    expect(next).toEqual({
      order: ['kind', 'name', 'age', 'ready', 'status', 'node'],
      hidden: ['node'],
    });
    expect(tableIds(declared, next)).toEqual(['kind', 'name', 'age', 'ready', 'status', 'actions']);
  });

  it('moves a column after another, which is how a drop past the last row of a group is said', () => {
    const next = moved(choices, undefined, 'ready', { after: 'status' });

    expect(next?.order).toEqual(['kind', 'name', 'status', 'ready', 'node', 'age']);
  });

  it('does not move the identity, what is declared before it, an id that is not offered or a column that is not in the list', () => {
    const layout: DataTableLayout = { order: ['name', 'gone', 'ready'] };
    const withGone = readChoices(declared, layout);

    expect(moved(choices, undefined, 'name', { before: 'ready' })).toBeUndefined();
    expect(moved(choices, undefined, 'kind', { after: 'age' })).toBeUndefined();
    expect(moved(withGone, layout, 'gone', { after: 'age' })).toBeUndefined();
    expect(moved(choices, undefined, 'nowhere', { before: 'ready' })).toBeUndefined();
    expect(moved(choices, undefined, 'actions', { before: 'ready' })).toBeUndefined();
  });

  it('never puts a column before the identity or between it and what is declared before it, and never past a place that is not in the list', () => {
    expect(moved(choices, undefined, 'ready', { before: 'name' })).toBeUndefined();
    expect(moved(choices, undefined, 'ready', { before: 'kind' })).toBeUndefined();
    expect(moved(choices, undefined, 'ready', { after: 'kind' })).toBeUndefined();
    expect(moved(choices, undefined, 'ready', { before: 'actions' })).toBeUndefined();
    // After the identity is the first place there is.
    expect(moved(choices, undefined, 'age', { after: 'name' })?.order).toEqual([
      'kind',
      'name',
      'age',
      'ready',
      'status',
      'node',
    ]);
  });

  it('changes nothing for a move that leaves the column where it is', () => {
    expect(moved(choices, undefined, 'ready', { before: 'status' })).toBeUndefined();
    expect(moved(choices, undefined, 'ready', { before: 'ready' })).toBeUndefined();
    expect(moved(choices, undefined, 'ready', { after: 'name' })).toBeUndefined();
    expect(moved(choices, undefined, 'age', { after: 'node' })).toBeUndefined();
  });

  it('keeps an id the table does not declare now where it was, between the columns it was between', () => {
    const layout: DataTableLayout = {
      order: ['name', 'ready', 'gone', 'status', 'age', 'node'],
      hidden: ['node'],
    };
    const next = moved(readChoices(declared, layout), layout, 'age', { before: 'ready' });

    expect(next?.order).toEqual(['kind', 'name', 'age', 'ready', 'gone', 'status', 'node']);
    expect(next?.hidden).toBe(layout.hidden);
  });

  it('keeps the widths', () => {
    expect(moved(choices, { widths: { age: 90 } }, 'age', { before: 'ready' })?.widths).toEqual({
      age: 90,
    });
  });
});

describe('sized', () => {
  it('writes the whole choice with the widths, as a toggle does: the first width of a layout with no choice writes the declared order, and what is hidden by default hidden', () => {
    const next = sized(readChoices(declared, undefined), undefined, { status: 200 });

    expect(next).toEqual({
      order: ['kind', 'name', 'ready', 'status', 'node', 'age'],
      hidden: ['node'],
      widths: { status: 200 },
    });
    expect(tableIds(declared, next)).toEqual(tableIds(declared, undefined));
  });

  it('keeps what the person chose, and writes the very lists the layout holds when they say what it would write', () => {
    const layout: DataTableLayout = {
      order: ['kind', 'name', 'age', 'ready', 'status', 'node'],
      hidden: ['status'],
      widths: { age: 90 },
    };
    const next = sized(readChoices(declared, layout), layout, { age: 90, ready: 100 });

    expect(next.order).toBe(layout.order);
    expect(next.hidden).toBe(layout.hidden);
    expect(next.widths).toEqual({ age: 90, ready: 100 });
  });

  it("puts the widths it is given in place of the layout's, which is how a width is dropped", () => {
    const layout: DataTableLayout = {
      order: ['kind', 'name', 'ready', 'status', 'node', 'age'],
      hidden: ['node'],
      widths: { age: 90, ready: 100 },
    };

    expect(sized(readChoices(declared, layout), layout, { ready: 100 }).widths).toEqual({
      ready: 100,
    });
  });

  it('keeps an id the table does not declare now where it was, hidden or not, as a move does', () => {
    const layout: DataTableLayout = {
      order: ['name', 'gone', 'ready', 'status', 'age', 'node'],
      hidden: ['gone', 'node'],
    };
    const next = sized(readChoices(declared, layout), layout, { status: 120 });

    expect(next.order).toEqual(['kind', 'name', 'gone', 'ready', 'status', 'age', 'node']);
    expect(next.hidden).toEqual(['gone', 'node']);
  });
});

describe('reset', () => {
  it("forgets what is drawn and in which order, and keeps the widths, as the mock's reset does: the widths are written with the declared order and what is hidden by default, hidden", () => {
    expect(reset(declared, { order: ['name'], hidden: ['age'], widths: { name: 200 } })).toEqual({
      order: ['kind', 'name', 'ready', 'status', 'node', 'age'],
      hidden: ['node'],
      widths: { name: 200 },
    });
  });

  it('says nothing when there is no width to keep', () => {
    expect(reset(declared, { order: ['name'] })).toEqual({});
    expect(reset(declared, { order: ['name'], widths: {} })).toEqual({});
    expect(reset(declared, undefined)).toEqual({});
  });

  it('has something to reset only when the layout draws, or orders, anything but what the declarations say', () => {
    expect(canReset(declared, undefined)).toBe(false);
    expect(canReset(declared, {})).toBe(false);
    expect(canReset(declared, { order: [], hidden: [], widths: { name: 200 } })).toBe(false);
    expect(canReset(declared, { order: ['name', 'age'], hidden: ['age'] })).toBe(true);
    expect(canReset(declared, { order: ['name', 'node'], hidden: [] })).toBe(true);
    expect(canReset(declared, { order: ['name', 'gone'] })).toBe(true);
  });

  it('has nothing to reset in the choice a width writes: the declared order and what is hidden by default, with the widths', () => {
    const written = sized(readChoices(declared, undefined), undefined, { status: 200 });

    expect(canReset(declared, written)).toBe(false);
    expect(
      canReset(
        declared,
        reset(declared, { order: ['name', 'age'], hidden: ['age'], widths: { status: 200 } }),
      ),
    ).toBe(false);
  });

  it('draws what the declarations say afterwards, and no width brings a column back or moves one', () => {
    const layout: DataTableLayout = {
      order: ['name', 'age'],
      hidden: ['age'],
      widths: { name: 200, node: 90 },
    };

    expect(tableIds(declared, layout)).not.toContain('age');
    expect(tableIds(declared, reset(declared, layout))).toEqual([
      'kind',
      'name',
      'ready',
      'status',
      'age',
      'actions',
    ]);
    // `node` is hidden by default and has a width the person gave it when it was shown: the width does not show it.
    expect(
      readChoices(declared, reset(declared, layout)).rows.find((row) => row.id === 'node')?.shown,
    ).toBe(false);
  });
});

// The same reading as the table's, on columns and layouts no one wrote by hand: for every seed, what the chooser lists as drawn, in order, is what `resolveColumns` draws, and so is what each change it makes says.
describe('agreement with the table', () => {
  /** A small deterministic generator (mulberry32): the same columns and layouts on every run. */
  function random(seed: number): () => number {
    let state = seed >>> 0;
    return () => {
      state = (state + 0x6d2b79f5) >>> 0;
      let t = state;
      t = Math.imul(t ^ (t >>> 15), t | 1);
      t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  const pick = <T>(next: () => number, list: readonly T[]): T | undefined =>
    list[Math.floor(next() * list.length)];

  function world(next: () => number) {
    const count = 2 + Math.floor(next() * 7);
    const identityAt = next() < 0.85 ? Math.floor(next() * Math.min(count, 3)) : -1;
    const columns: Array<DataTableColumn<Row>> = Array.from({ length: count }, (_, index) =>
      column(`c${String(index)}`, {
        fit: index === identityAt ? 'id' : next() < 0.3 ? 'fixed' : 'flex',
        width: 60,
        required: next() < 0.15 ? true : undefined,
        defaultHidden: next() < 0.3 ? true : undefined,
      }),
    );
    const commands = next() < 0.5;
    if (commands) {
      columns.push(column('actions', { fit: 'fixed', width: 40, hideHeader: true }));
    }

    const every = [...columns.map((one) => one.id), 'gone-1', 'gone-2'];
    const kept = every.filter(() => next() < 0.6);
    const order = kept
      .map((id) => ({ id, at: next() }))
      .sort((a, b) => a.at - b.at)
      .map((entry) => entry.id);
    const hidden = [...order, 'c-unseen'].filter(() => next() < 0.4);
    const layout: DataTableLayout | undefined = next() < 0.15 ? undefined : { order, hidden };
    return { columns, commands, layout };
  }

  const expectedDrawn = (choices: Choices, commands: boolean, flip?: string) => [
    ...choices.rows
      .filter((row) => row.kind !== 'missing' && (row.id === flip ? !row.shown : row.shown))
      .map((row) => row.id),
    ...(commands ? ['actions'] : []),
  ];

  it('lists as drawn, in order, the columns the table draws', () => {
    for (let seed = 0; seed < 400; seed += 1) {
      const { columns, commands, layout } = world(random(seed));
      const choices = readChoices(columns, layout);
      expect(expectedDrawn(choices, commands), `seed ${String(seed)}`).toEqual(
        tableIds(columns, layout),
      );
    }
  });

  it('writes, with a width, a layout that draws what it drew: a width changes no column and moves none, and keeps every id the person had chosen', () => {
    for (let seed = 0; seed < 400; seed += 1) {
      const next = random(seed + 20_000);
      const { columns, layout } = world(next);
      const id = pick(next, [...columns.map((one) => one.id), 'gone-1']);
      const after = sized(readChoices(columns, layout), layout, {
        ...layout?.widths,
        ...(id === undefined ? {} : { [id]: 120 }),
      });
      const label = `seed ${String(seed)}`;
      expect(tableIds(columns, after), label).toEqual(tableIds(columns, layout));
      // What the person had chosen about an id the table does not declare now is kept (the commands column, which is never in an order, is the one id that goes).
      for (const kept of layout?.order ?? []) {
        if (kept !== 'actions') {
          expect(after.order, label).toContain(kept);
        }
      }

      // Written twice, it says the same: a second width changes nothing about the choice.
      const again = sized(readChoices(columns, after), after, after.widths ?? {});
      expect(again.order, label).toBe(after.order);
      expect(again.hidden, label).toBe(after.hidden);
    }
  });

  it('writes, for a change of the person, the layout that draws what the chooser showed: a toggle flips one column, a move changes the order, and neither touches the rest', () => {
    for (let seed = 0; seed < 400; seed += 1) {
      const next = random(seed + 10_000);
      const { columns, commands, layout: start } = world(next);
      let layout = start;
      for (let step = 0; step < 4; step += 1) {
        const choices = readChoices(columns, layout);
        const label = `seed ${String(seed)} step ${String(step)}`;
        const movable = choices.rows.filter((row) => row.kind === 'movable');
        const row = next() < 0.5 ? pick(next, choices.rows) : pick(next, movable);
        const anchor = pick(next, movable);
        const before = next() < 0.5;
        let after: DataTableLayout | undefined;
        let expected: string[];
        if (row === undefined) {
          continue;
        }

        if (row.kind !== 'movable' || anchor === undefined || next() < 0.5) {
          after = toggled(choices, layout, row.id);
          // A column without a switch, or one that is not offered and hidden, cannot be toggled: the layout does not change.
          const flips = !row.required && !(row.kind === 'missing' && !row.shown);
          expect(after !== undefined, label).toBe(flips);
          expected = expectedDrawn(choices, commands, flips ? row.id : undefined);
        } else {
          after = moved(
            choices,
            layout,
            row.id,
            before ? { before: anchor.id } : { after: anchor.id },
          );
          const listed = choices.rows.filter((one) => one.kind !== 'missing');
          const rest = listed.filter((one) => one.id !== row.id);
          const target =
            row.id === anchor.id
              ? -1
              : rest.findIndex((one) => one.id === anchor.id) + (before ? 0 : 1);
          const arranged =
            target < 0 ? listed : [...rest.slice(0, target), row, ...rest.slice(target)];
          expected = [
            ...arranged.filter((one) => one.shown).map((one) => one.id),
            ...(commands ? ['actions'] : []),
          ];
          // A move that leaves the order as it is writes nothing.
          expect(after === undefined, label).toBe(ids(arranged).join() === ids(listed).join());
        }

        if (after !== undefined) {
          expect(tableIds(columns, after), label).toEqual(expected);
          // What the person had chosen about an id the table does not declare now is kept.
          for (const id of layout?.order ?? []) {
            if (id !== 'actions') {
              expect(after.order, label).toContain(id);
            }
          }

          layout = after;
        }
      }
    }
  });
});

describe('withOffered', () => {
  const team = { id: 'tags:team', header: 'team', group: 'Tags' };
  const env = { id: 'tags:env', header: 'env', group: 'Tags' };

  it('puts the offered columns after the declared ones and before the commands column, hidden by default, once each, and names them', () => {
    const { columns, extra } = withOffered(declared, [
      team,
      env,
      team,
      { id: 'status', header: 'again' },
    ]);
    expect(ids(columns)).toEqual([
      'kind',
      'name',
      'ready',
      'status',
      'node',
      'age',
      'tags:team',
      'tags:env',
      'actions',
    ]);
    expect(
      columns.filter((one) => extra.has(one.id)).every((one) => one.defaultHidden === true),
    ).toBe(true);
    expect([...extra]).toEqual(['tags:team', 'tags:env']);
  });

  it('is the declared list itself when nothing is offered, or everything offered is declared', () => {
    expect(withOffered(declared, undefined).columns).toBe(declared);
    expect(withOffered(declared, []).columns).toBe(declared);
    expect(withOffered(declared, [{ id: 'age', header: 'Age' }]).columns).toBe(declared);
  });
});

describe('chosenOnly', () => {
  const extra = new Set(['tags:team', 'tags:env']);
  const offered = withOffered(declared, [
    { id: 'tags:team', header: 'team' },
    { id: 'tags:env', header: 'env' },
  ]).columns;

  it('keeps the offered column the person showed and leaves out the ones they did not choose', () => {
    const choices = readChoices(offered, undefined);
    const next = chosenOnly(toggled(choices, undefined, 'tags:team')!, extra, undefined);
    expect(next).toEqual({
      order: ['kind', 'name', 'ready', 'status', 'node', 'age', 'tags:team'],
      hidden: ['node'],
    });
  });

  it('keeps an offered column the layout named already, shown or hidden', () => {
    const layout: DataTableLayout = {
      order: ['kind', 'name', 'ready', 'status', 'node', 'age', 'tags:team', 'tags:env'],
      hidden: ['node', 'tags:env'],
    };
    const next = chosenOnly(toggled(readChoices(offered, layout), layout, 'ready')!, extra, layout);
    expect(next).toEqual({ order: layout.order, hidden: ['ready', 'node', 'tags:env'] });
  });

  it('says nothing for a change that leaves the layout as it was once the unchosen columns are out', () => {
    const layout: DataTableLayout = {
      order: ['kind', 'name', 'ready', 'status', 'node', 'age', 'tags:team'],
      hidden: ['node'],
    };
    const choices = readChoices(offered, layout);
    const next = moved(choices, layout, 'tags:team', { after: 'tags:env' })!;
    expect(next.order?.at(-1)).toBe('tags:team');
    expect(chosenOnly(next, extra, layout)).toBeUndefined();
  });
});

describe('reset', () => {
  it('keeps the row buttons of the layout: they are not columns', () => {
    expect(
      reset([{ id: 'a', header: 'A' }], { order: ['a'], hidden: ['a'], rowButtons: ['x'] }),
    ).toEqual({ rowButtons: ['x'] });
  });
});
