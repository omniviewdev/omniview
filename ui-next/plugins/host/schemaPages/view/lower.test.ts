import type { Cell } from '@omniviewdev/kit';
import type {
  DetailKvSection,
  DetailListSection,
  DetailMetersSection,
  DetailSection,
  DetailTableSection,
  DetailTagsSection,
} from '@omniviewdev/runtime/ui/pages/v1';
import { jsonToValue, type TypePresentation, type Value } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';

import {
  ONE_LINE_ROWS,
  PENDING_CELL,
  TAGS_STATE,
  UNSHOWN_TAGS,
} from '../../../../page/sectionClip';
import { limitSections } from '../../../../page/sectionLimits';
import { cover, COVERED } from '../conceal';
import { HIDDEN, WITHHELD } from '../withheld';
import { createLowering, type ViewObject } from './lower';
import type { Row, View } from './view';

const DASH: Cell = { kind: 'none' };
const UNKNOWN: Cell = { kind: 'none', state: 'unknown' };
const DOTS: Cell = { kind: 'text', text: '••••••••', tip: 'Hidden' };

const address = { provider: 'acme', authority: 'a1', type: 'pools', scope: [], id: 'general' };
const object = (body: Value | undefined, more: Partial<ViewObject> = {}): ViewObject => ({
  address,
  displayName: undefined,
  body,
  missing: 'pending',
  presentation: undefined,
  ...more,
});
const draw = (
  view: View,
  body: Value | undefined,
  more: Partial<ViewObject> = {},
): readonly DetailSection[] => createLowering()(view, object(body, more));

const facts = (...rows: Array<Omit<Row, 'id' | 'label' | 'value'> & { value?: string }>): View => ({
  sections: [
    {
      id: 'facts',
      kind: 'facts',
      title: 'Facts',
      rows: rows.map(({ value = '/v', ...row }, at) => ({
        id: `r${String(at)}`,
        label: 'Label',
        value,
        ...row,
      })),
    },
  ],
});
const cellsOf = (view: View, body: Value | undefined, more: Partial<ViewObject> = {}) =>
  (draw(view, body, more)[0] as DetailKvSection).rows.map(({ cell }) => cell);
/** The cell of one row over the body `{v: value}`. */
const cellFor = (value: unknown, row: Omit<Row, 'id' | 'label' | 'value'> = {}) =>
  cellsOf(facts(row), jsonToValue({ v: value }))[0];

describe('what a value of a view says', () => {
  it.each<[string, unknown, Omit<Row, 'id' | 'label' | 'value'>, Cell]>([
    ['a text with no cell', 'm7i', {}, { kind: 'text', text: 'm7i' }],
    ['a number with no cell, as it stands', 8080, {}, { kind: 'text', text: '8080' }],
    ['a boolean with no cell', false, {}, { kind: 'text', text: 'false' }],
    ['a text', 'm7i', { cell: 'text' }, { kind: 'text', text: 'm7i' }],
    [
      'a number',
      10,
      { cell: 'number', unit: 'percent' },
      { kind: 'number', value: 10, unit: 'percent' },
    ],
    [
      'a number no cell holds exactly',
      9223372036854775807n,
      { cell: 'number' },
      { kind: 'text', text: '9223372036854775807', mono: true },
    ],
    ['a boolean in words', 'true', { cell: 'bool' }, { kind: 'bool', value: true }],
    [
      'an age',
      '2026-11-17T02:08:43Z',
      { cell: 'age' },
      { kind: 'age', at: Date.parse('2026-11-17T02:08:43Z') },
    ],
    [
      'a time',
      '2026-11-17T02:08:43Z',
      { cell: 'time' },
      { kind: 'time', at: Date.parse('2026-11-17T02:08:43Z') },
    ],
    [
      'a length of time',
      '1h30m',
      { cell: 'duration' },
      { kind: 'quantity', value: 5400, unit: 'seconds' },
    ],
    [
      'a length of time in seconds',
      30,
      { cell: 'duration', unit: 'seconds' },
      { kind: 'quantity', value: 30, unit: 'seconds' },
    ],
    [
      'a status with a role',
      'Ready',
      { cell: 'status', roles: { Ready: 'healthy' } },
      { kind: 'status', label: 'Ready', role: 'healthy' },
    ],
    [
      'a status with no role',
      'constructor',
      { cell: 'status', roles: {} },
      { kind: 'status', label: 'constructor', role: 'info' },
    ],
    [
      'an amount',
      '384Gi',
      { cell: 'quantity', unit: 'bytes' },
      { kind: 'quantity', value: 412316860416, unit: 'bytes' },
    ],
    [
      'an amount that is a number',
      1.5,
      { cell: 'quantity', unit: 'cores' },
      { kind: 'quantity', value: 1.5, unit: 'cores' },
    ],
    ['tags', ['a', 'b'], { cell: 'tags' }, { kind: 'tags', items: [{ text: 'a' }, { text: 'b' }] }],
    ['an empty text', '', { cell: 'text' }, DASH],
    ['no tags', [], { cell: 'tags' }, DASH],
  ])('draws %s', (_, value, row, cell) => {
    expect(cellFor(value, row)).toEqual(cell);
  });

  it('draws a dash only for what is proven not there', () => {
    expect(
      cellsOf(
        facts(
          { value: '/gone' },
          { value: '/none' },
          { value: '/none/under' },
          { value: '/in/gone' },
        ),
        jsonToValue({ none: null, in: {} }),
      ),
    ).toEqual([DASH, DASH, DASH, DASH]);
  });

  it.each<[string, unknown, Omit<Row, 'id' | 'label' | 'value'>]>([
    ['a number where a text is asked', 1, { cell: 'text' }],
    ['a text where a number is asked', '1', { cell: 'number' }],
    ['a word where a boolean is asked', 'yes', { cell: 'bool' }],
    ['a word where a time is asked', 'Never', { cell: 'time' }],
    ['a number with no unit where a length of time is asked', 30, { cell: 'duration' }],
    ['a text that is no amount', 'many', { cell: 'quantity' }],
    ['an amount no number holds', '1e400', { cell: 'quantity' }],
    ['a suffix in seconds', '1m', { cell: 'quantity', unit: 'seconds' }],
    ['a number where a status is asked', 1, { cell: 'status' }],
    ['a list with a number in it', ['a', 1], { cell: 'tags' }],
    ['an object with no cell', { a: 'b' }, {}],
    ['a list with no cell', ['a'], {}],
  ])('says %s is not known', (_, value, row) => {
    expect(cellFor(value, row)).toEqual(UNKNOWN);
  });

  it('says a value behind a list or a scalar is not known', () => {
    expect(
      cellsOf(
        facts({ value: '/list/0' }, { value: '/word/more' }),
        jsonToValue({ list: ['a'], word: 'w' }),
      ),
    ).toEqual([UNKNOWN, UNKNOWN]);
  });

  it('reads a path by the rules of a pointer and finds no member of a prototype', () => {
    const body = jsonToValue({ annotations: { 'acme.example/owner~team': 'sre' } });
    expect(
      cellsOf(
        facts(
          { value: '/annotations/acme.example~1owner~0team' },
          { value: '/constructor' },
          { value: '/__proto__' },
        ),
        body,
      ),
    ).toEqual([{ kind: 'text', text: 'sre' }, DASH, DASH]);
  });

  it('draws dots for a covered or write-only value, and under one, and for no value that only reads like one', () => {
    const covered = cover(
      jsonToValue({ token: 'canary-token', auth: { user: 'canary-user' }, list: ['canary-item'] }),
      [['token'], ['auth'], ['list', '0']],
      COVERED,
    );
    const body: Value = {
      kind: 'map',
      value: {
        ...(covered.kind === 'map' ? covered.value : {}),
        key: HIDDEN,
        said: { kind: 'string', value: WITHHELD },
      },
    };
    const view = facts(
      { value: '/token' },
      { value: '/token', cell: 'number' },
      { value: '/auth/user' },
      { value: '/key', cell: 'quantity' },
      { value: '/list', cell: 'tags' },
      { value: '/said' },
    );
    const cells = cellsOf(view, body);
    expect(cells).toEqual([
      DOTS,
      DOTS,
      DOTS,
      DOTS,
      { kind: 'tags', items: [{ text: '••••••••' }] },
      { kind: 'text', text: WITHHELD },
    ]);
    expect(JSON.stringify(cells)).not.toContain('canary');
  });

  it('has still bars for a body on its way, and says not known of one that cannot be drawn', () => {
    expect(cellsOf(facts({}), undefined)[0]).toBe(PENDING_CELL);
    expect(cellsOf(facts({}), undefined, { missing: 'unknown' })).toEqual([UNKNOWN]);
  });
});

describe('the meters of a view', () => {
  const view: View = {
    sections: [
      {
        id: 'limits',
        kind: 'meters',
        title: 'Limits',
        meters: [{ id: 'cpu', label: 'CPU', value: '/used', of: '/limit', unit: 'cores' }],
      },
    ],
  };
  const item = (body: unknown, more: Partial<ViewObject> = {}) => {
    const [{ format, ...rest }] = (
      draw(view, body === undefined ? undefined : jsonToValue(body), more)[0] as DetailMetersSection
    ).items;
    expect(format(40)).toBe('40 cores');

    return rest;
  };

  const limit = (value: number) => [{ role: 'ceiling', name: 'Limit', value }];
  const cpu = { id: 'cpu', label: 'CPU' };

  it('reads an amount against its limit', () => {
    expect(item({ used: '1500m', limit: 96 })).toEqual({
      ...cpu,
      value: 1.5,
      references: limit(96),
    });
  });

  it('draws the amount alone where there is nothing to read it against', () => {
    expect(item({ used: '40' })).toEqual({ ...cpu, value: 40 });
    expect(item({ used: '40', limit: 'lots' })).toEqual({
      ...cpu,
      value: 40,
      note: 'Limit not known',
    });
    expect(item({ used: '40', limit: 0 })).toEqual({
      ...cpu,
      value: 40,
      references: limit(0),
      note: 'Limit 0 m',
    });
  });

  it('has no value and never a zero for an amount that is not there or cannot be read', () => {
    expect(item({ limit: '96' })).toEqual({ ...cpu, references: limit(96) });
    expect(item({})).toEqual(cpu);
    expect(item({ used: 'many', limit: '96' })).toEqual({
      ...cpu,
      references: limit(96),
      note: 'Not known',
    });
    expect(item({ used: '1e400' })).toEqual({ ...cpu, note: 'Not known' });
    expect(item(undefined)).toEqual({ ...cpu, pending: true });
    expect(item(undefined, { missing: 'unknown' })).toEqual({ ...cpu, note: 'Not known' });
  });

  it('draws dots for a covered amount and a covered limit', () => {
    const covered = cover(jsonToValue({ used: 'canary', limit: 'canary' }), [['used']], COVERED);
    expect((draw(view, covered)[0] as DetailMetersSection).items[0]?.note).toBe('Hidden ••••••••');
    const bound = draw(
      view,
      cover(jsonToValue({ used: '40', limit: 'canary' }), [['limit']], COVERED),
    )[0] as DetailMetersSection;
    expect(bound.items[0]).toMatchObject({ value: 40, note: 'Limit hidden ••••••••' });
  });
});

describe('a table and tags of a view', () => {
  const view: View = {
    sections: [
      {
        id: 'needs',
        kind: 'table',
        title: 'Requirements',
        items: '/needs',
        columns: [
          { id: 'key', title: 'Key', value: '/key' },
          { id: 'values', title: 'Values', value: '/values', cell: 'tags' },
        ],
      },
      { id: 'labels', kind: 'tags', title: 'Labels', items: '/labels' },
    ],
  };
  const table = (sections: readonly DetailSection[]) =>
    sections[0] as DetailTableSection<{ readonly key: string }>;
  const tableCells = (section: DetailTableSection<{ readonly key: string }>) =>
    section.rows.map((row) => section.columns.map((column) => column.cell(row)));
  /** Why each lists nothing: the table says it in every column of one row, so that it stays a table, and the tags in the room of one line of tags, with no second title. */
  const why = (sections: readonly DetailSection[]) => {
    expect(sections.map(({ kind }) => kind)).toEqual(['table', 'tags']);
    expect(table(sections).rows).toHaveLength(1);
    const [needs] = tableCells(table(sections));
    expect(needs?.[1]).toBe(needs?.[0]);
    return [needs?.[0], TAGS_STATE.get((sections[1] as DetailTagsSection).items)];
  };

  it('draw a row for each object of the list and a tag for each label', () => {
    const [needs, labels] = draw(
      view,
      jsonToValue({
        needs: [{ key: 'family', values: ['m7i', 'c7i'] }, { key: 'zone' }],
        labels: { tier: 'web', empty: '' },
      }),
    );
    expect(tableCells(needs as DetailTableSection<{ readonly key: string }>)).toEqual([
      [
        { kind: 'text', text: 'family' },
        { kind: 'tags', items: [{ text: 'm7i' }, { text: 'c7i' }] },
      ],
      [{ kind: 'text', text: 'zone' }, DASH],
    ]);
    expect((labels as DetailTagsSection).items).toEqual([
      { key: 'tier', value: 'web' },
      { key: 'empty' },
    ]);
  });

  it('say in one row why they list nothing', () => {
    expect(why(draw(view, jsonToValue({ needs: [] })))).toEqual([DASH, DASH]);
    expect(why(draw(view, jsonToValue({ needs: [{ key: 'a' }, 'b'], labels: 'web' })))).toEqual([
      UNKNOWN,
      UNKNOWN,
    ]);
    expect(
      why(
        draw(
          view,
          cover(
            jsonToValue({ needs: 'canary', labels: 'canary' }),
            [['needs'], ['labels']],
            COVERED,
          ),
        ),
      ),
    ).toEqual([DOTS, DOTS]);
    expect(why(draw(view, undefined))).toEqual([PENDING_CELL, PENDING_CELL]);
  });

  it('say how many a table lists, so that an empty one is not read as one item with no values', () => {
    const count = (body: unknown) =>
      table(draw(view, body === undefined ? undefined : jsonToValue(body))).count;
    expect([count({ needs: [{}] }), count({ needs: [] }), count({})]).toEqual([1, 0, undefined]);
    expect([count({ needs: 'none' }), count(undefined)]).toEqual([undefined, undefined]);
    expect(
      table(draw(view, cover(jsonToValue({ needs: [{}] }), [['needs']], COVERED))).count,
    ).toBeUndefined();
  });

  it('draw a covered item as a row of dots', () => {
    const body = cover(jsonToValue({ needs: [{ key: 'canary' }] }), [['needs', '0']], COVERED);
    expect(tableCells(table(draw(view, body)))).toEqual([[DOTS, DOTS]]);
  });

  it('count 10,000 items and read no more than a page draws', () => {
    const many = Array.from({ length: 10_000 }, (_, index) => ({
      key: `k${String(index)}`,
      values: [],
    }));
    const section = table(
      draw(
        view,
        jsonToValue({ needs: many, labels: Object.fromEntries(many.map(({ key }) => [key, 'v'])) }),
      ),
    );
    expect(section.rows).toHaveLength(10_000);
    expect(section.columns[0]?.cell(section.rows[500])).toEqual(DASH);
    const { sections, cuts } = limitSections([section]);
    expect(cuts.get(sections[0])?.hiddenRows).toBe(9500);
    const tags = draw(
      view,
      jsonToValue({ labels: Object.fromEntries(many.map(({ key }) => [key, 'v'])) }),
    )[1] as DetailTagsSection;
    // Every tag is a tag of the object: how many were left is said beside them and by none of them.
    expect(tags.items.map(({ key }) => key)).toEqual(many.slice(0, 64).map(({ key }) => key));
    expect(UNSHOWN_TAGS.get(tags.items)).toBe(9936);
  });
});

describe('a view drawn again', () => {
  const view: View = {
    sections: [
      {
        id: 'facts',
        kind: 'facts',
        title: 'Facts',
        rows: [
          { id: 'a', label: 'A', value: '/a' },
          { id: 'b', label: 'B', value: '/b', cell: 'tags' },
        ],
      },
      {
        id: 'limits',
        kind: 'meters',
        title: 'Limits',
        meters: [{ id: 'cpu', label: 'CPU', value: '/a', of: '/a' }],
      },
      {
        id: 'needs',
        kind: 'table',
        title: 'Needs',
        items: '/needs',
        columns: [{ id: 'key', title: 'Key', value: '/key' }],
      },
    ],
  };
  const read = (a: string, key: string) =>
    object(jsonToValue({ a, b: ['x'], needs: [{ key: 'same' }, { key }] }));

  it('makes a new cell for what changed alone, and keeps the columns of a table', () => {
    const lower = createLowering();
    const [facts1, meters1, table1] = lower(view, read('1', 'one')) as [
      DetailKvSection,
      DetailMetersSection,
      DetailTableSection<{ readonly key: string }>,
    ];
    const [facts2, meters2, table2] = lower(view, read('2', 'one')) as [
      DetailKvSection,
      DetailMetersSection,
      DetailTableSection<{ readonly key: string }>,
    ];
    expect(facts2.rows[0]).not.toBe(facts1.rows[0]);
    expect(facts2.rows[1]).toBe(facts1.rows[1]);
    expect(meters2.items[0]).not.toBe(meters1.items[0]);
    expect(table2.columns).toBe(table1.columns);
    expect(table2.rows[0]).toBe(table1.rows[0]);
    expect(table2.rows[1]).toBe(table1.rows[1]);
    const [, meters3, table3] = lower(view, read('2', 'two')) as [
      DetailKvSection,
      DetailMetersSection,
      DetailTableSection<{ readonly key: string }>,
    ];
    expect(meters3.items[0]).toBe(meters2.items[0]);
    expect(table3.rows[0]).toBe(table2.rows[0]);
    expect(table3.rows[1]).not.toBe(table2.rows[1]);
  });

  it('runs no getter of the body', () => {
    const trap = (on: Record<string, unknown> | unknown[], name: string) =>
      Object.defineProperty(on, name, {
        enumerable: true,
        get: () => {
          throw new Error('a getter ran');
        },
      });
    const body = {
      kind: 'map',
      value: {
        a: trap({}, 'value'),
        b: { kind: 'list', value: trap([], '0') },
        needs: trap({}, 'kind'),
      },
    } as unknown as Value;
    expect(() => draw(view, body)).not.toThrow();
  });
});

describe('the conditions of an object with a view of its own', () => {
  const presentation: TypePresentation = {
    conditionsField: { path: ['checks'], type: 'name', status: 'ok' },
  };
  const body = jsonToValue({ checks: [{ name: 'Ready', ok: 'False' }] });
  const ids = (view: View) => draw(view, body, { presentation }).map(({ id }) => id);

  it('are where the view places them, and at the end where it places none: a view cannot leave them out', () => {
    expect(
      ids({ sections: [{ id: 'conditions', kind: 'conditions' }, ...facts({}).sections] }),
    ).toEqual(['conditions', 'facts']);
    expect(ids(facts({}))).toEqual(['facts', 'conditions']);
    expect(ids({ sections: [{ id: 'fields', kind: 'fields' }] })).toEqual(['conditions']);
  });

  it('are drawn once, and so is what identifies the object, wherever a file places them again', () => {
    expect(
      ids({
        sections: [
          { id: 'a', kind: 'identity' },
          { id: 'b', kind: 'conditions' },
          { id: 'c', kind: 'conditions' },
          { id: 'd', kind: 'identity' },
        ],
      }),
    ).toEqual(['identity', 'conditions']);
  });
});

describe('a view of a file, which stands from the first frame', () => {
  const presentation: TypePresentation = {
    createdField: ['made'],
    statusField: ['phase'],
    statusConditions: [{ type: 'Ready', true: 'Ready' }],
    conditionsField: { path: ['checks'], type: 'name', status: 'ok' },
    columns: [
      { id: 'phase', title: 'Phase', path: ['phase'], cell: 'text', priority: 0 },
      { id: 'made', title: 'Made', path: ['made'], cell: 'time', priority: 0 },
    ],
  };
  const view: View = {
    file: true,
    sections: [
      { id: 'identity', kind: 'identity' },
      {
        id: 'conditions',
        kind: 'facts',
        title: 'Named alike',
        rows: [{ id: 'a', label: 'A', value: '/a' }],
      },
      {
        id: 'limits',
        kind: 'meters',
        title: 'Limits',
        meters: [{ id: 'cpu', label: 'CPU', value: '/a' }],
      },
      { id: 'labels', kind: 'tags', title: 'Labels', items: '/labels' },
    ],
  };
  /** What stands where: the sections, their kinds and the rows and items of each. */
  const shape = (sections: readonly DetailSection[]) =>
    sections.map((section) => [
      section.id,
      section.kind,
      section.kind === 'kv'
        ? section.rows.map(({ id }) => id)
        : section.kind === 'meters'
          ? section.items.map(({ id }) => id)
          : [],
    ]);
  const whole = [
    ['identity', 'kv', ['name', 'age', 'status', 'field:phase']],
    ['view:conditions', 'kv', ['a']],
    ['view:limits', 'meters', ['cpu']],
    ['view:labels', 'tags', []],
    ['conditions', 'list', []],
  ];

  it('has the same sections, rows and items whatever the object holds, and before it is read', () => {
    const bodies = [
      undefined,
      jsonToValue({}),
      jsonToValue({
        a: 'x',
        phase: 'Up',
        made: '2026-11-17T02:08:43Z',
        checks: [
          { name: 'Ready', ok: 'True' },
          { name: 'Other', ok: 'False' },
        ],
        labels: { tier: 'web' },
      }),
      jsonToValue({ a: { b: 'c' }, checks: 'none', labels: 'web', phase: null }),
      jsonToValue({ checks: [] }),
    ];
    for (const body of bodies) {
      expect(shape(draw(view, body, { presentation }))).toEqual(whole);
    }

    const covered = cover(
      jsonToValue({ a: 'x', phase: 'Up', checks: [{ name: 'Ready' }] }),
      [['phase'], ['a']],
      COVERED,
    );
    expect(shape(draw(view, covered, { presentation }))).toEqual(whole);
  });

  it('says in one row why it lists no condition', () => {
    const why = (body: Value | undefined, missing: 'pending' | 'unknown' = 'pending') =>
      (draw(view, body, { presentation, missing }).at(-1) as DetailListSection).rows[0]?.title;
    expect(why(undefined)).toBe(PENDING_CELL);
    expect(why(undefined, 'unknown')).toEqual(UNKNOWN);
    expect(why(jsonToValue({}))).toEqual(DASH);
    expect(why(jsonToValue({ checks: [] }))).toEqual(DASH);
    expect(why(jsonToValue({ checks: 'none' }))).toEqual(UNKNOWN);
  });

  it('keeps its rows of facts to one line, and the host\u2019s own view does not', () => {
    const rows = (of: View) =>
      (draw(of, jsonToValue({ a: 'x' }), { presentation })[of === view ? 1 : 0] as DetailKvSection)
        .rows;
    expect(rows(view).every((row) => ONE_LINE_ROWS.has(row))).toBe(true);
    expect(
      rows({ sections: [{ id: 'identity', kind: 'identity' }] }).some((row) =>
        ONE_LINE_ROWS.has(row),
      ),
    ).toBe(false);
  });
});
