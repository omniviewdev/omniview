// Which columns a table draws, and in what order, from the columns it declares and the layout the person kept (T-17, MNR-T10): a hidden
// column never mounts, and a column the person has not seen yet joins their choice without resetting it. The function is pure and reads
// the order and the hidden list only: a width is not a reason to draw a different list (the rows would render again for nothing).
import { describe, expect, it } from 'vitest';
import { resolveColumns } from './resolveColumns';
import type { DataTableColumn, DataTableLayout } from './types';

type Row = { readonly key: string };

const column = (id: string, more: Partial<DataTableColumn<Row>> = {}): DataTableColumn<Row> => ({
  id,
  header: id,
  fit: 'flex',
  cell: () => id,
  ...more,
});
const ids = (list: ReadonlyArray<DataTableColumn<Row>>) => list.map((entry) => entry.id);

const name = column('name', { fit: 'id' });
const status = column('status', { fit: 'fixed', width: 80 });
const node = column('node', { defaultHidden: true });
const age = column('age', { fit: 'fixed', width: 60 });
const actions = column('actions', { fit: 'fixed', width: 40, hideHeader: true });
const declared: ReadonlyArray<DataTableColumn<Row>> = [name, status, node, age, actions];

describe('without a layout', () => {
  it("is the declared list itself when every column is shown by default: the caller's own array, so that nothing downstream changes", () => {
    const everything = [name, status, age, actions];
    expect(resolveColumns(everything, undefined)).toBe(everything);
    expect(resolveColumns(everything, {})).toBe(everything);
    expect(resolveColumns(everything, { widths: { name: 300 } })).toBe(everything);
  });

  it('leaves out a column that is hidden by default and keeps the rest as declared', () => {
    expect(ids(resolveColumns(declared, undefined))).toEqual(['name', 'status', 'age', 'actions']);
  });

  it('applies the hidden list to nothing: a column the person has not seen has its default, whatever the list says (the list is of seen ids)', () => {
    expect(ids(resolveColumns(declared, { hidden: ['status', 'node'] }))).toEqual([
      'name',
      'status',
      'age',
      'actions',
    ]);
  });
});

describe('the order the person chose', () => {
  it('lists the columns they have seen in their order', () => {
    const layout: DataTableLayout = { order: ['name', 'age', 'node', 'status', 'actions'] };
    expect(ids(resolveColumns(declared, layout))).toEqual([
      'name',
      'age',
      'node',
      'status',
      'actions',
    ]);
  });

  it('keeps the identity first, whatever the order says: nothing moves past the column that names the row', () => {
    const layout: DataTableLayout = { order: ['age', 'status', 'name', 'node', 'actions'] };
    expect(ids(resolveColumns(declared, layout))).toEqual([
      'name',
      'age',
      'status',
      'node',
      'actions',
    ]);
  });

  it('keeps the commands column last, whatever the order says: the buttons of a row stay at the end of it', () => {
    const layout: DataTableLayout = { order: ['name', 'actions', 'status', 'age', 'node'] };
    expect(ids(resolveColumns(declared, layout))).toEqual([
      'name',
      'status',
      'age',
      'node',
      'actions',
    ]);
  });

  it('does not take a header-less column that can be sorted for the commands: it has a word to show and a key to sort by', () => {
    const sortable = column('sortable', {
      fit: 'fixed',
      width: 40,
      hideHeader: true,
      sortKey: () => 1,
    });
    const list = [name, sortable, status];
    expect(ids(resolveColumns(list, { order: ['name', 'sortable', 'status'] }))).toEqual([
      'name',
      'sortable',
      'status',
    ]);
    expect(ids(resolveColumns(list, { order: ['name', 'status', 'sortable'] }))).toEqual([
      'name',
      'status',
      'sortable',
    ]);
  });

  it('keeps the columns declared before the identity in front of it, in their declared order: they are its lead, the plan pins them with it', () => {
    const lead = column('mark', { fit: 'fixed', width: 24 });
    const list = [lead, name, status, age];
    expect(ids(resolveColumns(list, { order: ['age', 'name', 'status', 'mark'] }))).toEqual([
      'mark',
      'name',
      'age',
      'status',
    ]);
  });

  it("is a list of the caller's own column objects, not copies of them", () => {
    const resolved = resolveColumns(declared, {
      order: ['name', 'age', 'status', 'node', 'actions'],
      hidden: ['status'],
    });
    expect(resolved).toEqual([name, age, node, actions]);
    expect(resolved[0]).toBe(name);
    expect(resolved[1]).toBe(age);
    expect(resolved[2]).toBe(node);
    expect(resolved[3]).toBe(actions);
  });

  it('ignores ids that name no declared column and ids that come twice', () => {
    const layout: DataTableLayout = {
      order: ['ghost', 'age', 'name', 'age', 'status', 'actions', 'node', 'gone'],
      hidden: ['ghost', 'gone'],
    };
    expect(ids(resolveColumns(declared, layout))).toEqual([
      'name',
      'age',
      'status',
      'node',
      'actions',
    ]);
  });
});

describe('the columns the person hid', () => {
  const seen = ['name', 'status', 'node', 'age', 'actions'];

  it('are not in the list: a hidden column is not a column the table draws (T-17)', () => {
    expect(ids(resolveColumns(declared, { order: seen, hidden: ['status', 'age'] }))).toEqual([
      'name',
      'node',
      'actions',
    ]);
  });

  it('are a choice among the columns they have seen: a column that is not in the order has its default, hidden list or not', () => {
    // `status` is new to this person: the hidden list names it, but they never saw it, so it is shown as it declares.
    expect(
      ids(
        resolveColumns(declared, { order: ['name', 'age', 'actions'], hidden: ['status', 'age'] }),
      ),
    ).toEqual(['name', 'status', 'actions']);
  });

  it('never include the identity, a required column or the commands column', () => {
    const owner = column('owner', { required: true });
    const list = [name, status, owner, age, actions];
    const order = ['name', 'status', 'owner', 'age', 'actions'];
    expect(
      ids(resolveColumns(list, { order, hidden: ['name', 'owner', 'actions', 'status'] })),
    ).toEqual(['name', 'owner', 'age', 'actions']);
  });

  it('may be shown again: a seen column that is not hidden is shown, a default-hidden one included', () => {
    expect(ids(resolveColumns(declared, { order: seen, hidden: [] }))).toEqual([
      'name',
      'status',
      'node',
      'age',
      'actions',
    ]);
  });
});

describe('a column that is new to the person (T-17: declared columns the person has not seen join their choice without resetting it)', () => {
  it('stays hidden when it is hidden by default: a plugin that adds a column after the person saved a layout does not widen their table', () => {
    const saved: DataTableLayout = {
      order: ['name', 'age', 'status', 'actions'],
      hidden: ['status'],
    };
    expect(ids(resolveColumns(declared, saved))).toEqual(['name', 'age', 'actions']);
  });

  it('appears in its declared place when it is shown by default: after the column declared before it, wherever the person put that one', () => {
    const zone = column('zone');
    const list = [name, status, zone, age, actions];
    const saved: DataTableLayout = { order: ['name', 'age', 'status', 'actions'] };
    expect(ids(resolveColumns(list, saved))).toEqual(['name', 'age', 'status', 'zone', 'actions']);
  });

  it('joins in declared order when several are new, each after the one declared before it', () => {
    const zone = column('zone');
    const region = column('region');
    const list = [name, status, zone, region, age, actions];
    expect(ids(resolveColumns(list, { order: ['name', 'age', 'status', 'actions'] }))).toEqual([
      'name',
      'age',
      'status',
      'zone',
      'region',
      'actions',
    ]);
  });

  it('joins after the identity when it is declared first among the others', () => {
    const zone = column('zone');
    const list = [name, zone, status, age, actions];
    expect(ids(resolveColumns(list, { order: ['name', 'age', 'status', 'actions'] }))).toEqual([
      'name',
      'zone',
      'age',
      'status',
      'actions',
    ]);
  });

  it('goes after the column declared before it even when the person hid that one: a hidden column keeps its place in their order', () => {
    const zone = column('zone');
    const list = [name, status, node, zone, age, actions];
    // The person saw everything but `zone`, put `node` second and hid it, and put `status` after `age`.
    const saved: DataTableLayout = {
      order: ['name', 'node', 'age', 'status', 'actions'],
      hidden: ['node'],
    };
    expect(ids(resolveColumns(list, saved))).toEqual(['name', 'zone', 'age', 'status', 'actions']);
    // When they show `node` it is where they put it, and `zone` follows it.
    expect(ids(resolveColumns(list, { ...saved, hidden: [] }))).toEqual([
      'name',
      'node',
      'zone',
      'age',
      'status',
      'actions',
    ]);
  });
});

describe('identity of the list (rows draw again when it changes)', () => {
  const order = ['name', 'age', 'status', 'node', 'actions'];

  it('is the previous list when the members are the same, for a new layout object of the same content', () => {
    const first = resolveColumns(declared, { order, hidden: ['status'] });
    const again = resolveColumns(declared, { order: [...order], hidden: ['status'] }, first);
    expect(again).toBe(first);
  });

  it('is the previous list when only the widths differ: a width is not a reason to draw another list', () => {
    const first = resolveColumns(declared, { order, hidden: ['status'] });
    expect(
      resolveColumns(declared, { order, hidden: ['status'], widths: { name: 300 } }, first),
    ).toBe(first);
    expect(
      resolveColumns(
        declared,
        { order, hidden: ['status'], widths: { name: 301, age: 90 } },
        first,
      ),
    ).toBe(first);
  });

  it('reads the order and the hidden list and nothing else', () => {
    const layout: DataTableLayout = {
      order,
      hidden: [],
      get widths(): never {
        throw new Error('a width was read');
      },
    };
    expect(ids(resolveColumns(declared, layout))).toEqual([
      'name',
      'age',
      'status',
      'node',
      'actions',
    ]);
  });

  it('is a new list when the members change, the order included', () => {
    const first = resolveColumns(declared, { order, hidden: ['status'] });
    const shown = resolveColumns(declared, { order, hidden: [] }, first);
    const moved = resolveColumns(
      declared,
      { order: ['name', 'node', 'age', 'status', 'actions'], hidden: ['status'] },
      first,
    );
    expect(shown).not.toBe(first);
    expect(ids(shown)).toEqual(['name', 'age', 'status', 'node', 'actions']);
    expect(moved).not.toBe(first);
    expect(ids(moved)).toEqual(['name', 'node', 'age', 'actions']);
  });

  it('is the previous list when the layout moves only a column that is not drawn', () => {
    const first = resolveColumns(declared, { order, hidden: ['status'] });
    for (const moved of [
      ['name', 'status', 'age', 'node', 'actions'],
      ['name', 'age', 'node', 'actions', 'status'],
    ]) {
      expect(resolveColumns(declared, { order: moved, hidden: ['status'] }, first)).toBe(first);
    }
  });

  it('is the previous list when the layout goes back to nothing and the previous list was nothing: no layout is the declared list', () => {
    const everything = [name, status, age, actions];
    expect(resolveColumns(everything, undefined, everything)).toBe(everything);
  });

  it("is the caller's array again when the layout brings every column back in the declared order, unless the previous list holds the same members", () => {
    const everything = [name, status, age, actions];
    const hidden = resolveColumns(everything, {
      order: ['name', 'status', 'age', 'actions'],
      hidden: ['status'],
    });
    expect(hidden).not.toBe(everything);
    expect(
      resolveColumns(
        everything,
        { order: ['name', 'status', 'age', 'actions'], hidden: [] },
        hidden,
      ),
    ).toBe(everything);
  });
});
