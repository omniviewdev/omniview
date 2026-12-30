import { describe, expect, it, vi } from 'vitest';
import type { SubjectV1 } from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { admitSubject } from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { derivePageContext } from './derive';
import { PAGE_CONTEXT_LIMITS } from './limits';
import type { PageContextV1, PageInput, PageKindV1 } from './types';

// The deriver: the bounded record of the page on screen, from what the host gathered. It bounds every member where it enters, chooses what a record may hold by the page's kind, and answers the same object while nothing the record holds changed.

const route = { connection: 'c1' };
const resource = (id: string, label?: string, incarnation?: string): SubjectV1 => ({
  kind: 'resource',
  route,
  reference: {
    address: { provider: 'widgets', authority: 'acme', type: 'gadgets', scope: [], id },
    ...(incarnation === undefined ? {} : { incarnation }),
  },
  ...(label === undefined ? {} : { label }),
});
const connection = (label?: string): SubjectV1 => ({
  kind: 'connection',
  route,
  ...(label === undefined ? {} : { label }),
});
const typeOf = (label?: string): SubjectV1 => ({
  kind: 'type',
  route,
  plugin: 'acme-plugin',
  provider: 'widgets',
  type: 'gadgets',
  ...(label === undefined ? {} : { label }),
});

const bytes = (value: unknown): number => new TextEncoder().encode(JSON.stringify(value)).length;

function input(kind: PageKindV1, rest: Partial<PageInput> = {}): PageInput {
  return {
    visit: 3,
    page: {
      plugin: 'acme-plugin',
      contribution: 'gadgets',
      kind,
      title: 'Gadgets',
      crumbs: ['Acme', 'Gadgets'],
    },
    unsaved: false,
    connection: 'c1',
    ...rest,
  };
}

const derive = (value: PageInput | undefined, before?: PageContextV1): PageContextV1 | undefined =>
  derivePageContext(value, before);
const must = (value: PageContextV1 | undefined): PageContextV1 => {
  expect(value).toBeDefined();
  return value!;
};

/** Every page kind, with the members the host gathers for it (the table of the design) and the members it must not hold. */
const SELECTION = {
  count: 2,
  subjects: [resource('g-1', 'Gadget one', 'uid-1'), resource('g-2', 'Gadget two')],
};
const PANEL = { tool: 'logs' as const, subject: resource('g-9', 'Gadget nine') };

describe('derivePageContext, by page kind', () => {
  it('holds a type subject, a focus and a selection for a list, and the same for a filter list', () => {
    for (const kind of ['list', 'filter-list'] as const) {
      const record = must(
        derive(
          input(kind, {
            connection: 'c1',
            subject: typeOf('Gadgets'),
            focus: resource('g-1', 'Gadget one'),
            selection: SELECTION,
          }),
        ),
      );

      expect(record.v).toBe(1);
      expect(record.visit).toBe(3);
      expect(record.page).toEqual({
        plugin: 'acme-plugin',
        contribution: 'gadgets',
        kind,
        title: 'Gadgets',
        crumbs: ['Acme', 'Gadgets'],
      });
      expect(record.connection).toBe('c1');
      expect(record.subject).toEqual(typeOf('Gadgets'));
      expect(record.focus).toEqual(resource('g-1', 'Gadget one'));
      expect(record.selection).toEqual(SELECTION);
      expect(record.unsaved).toBe(false);
    }
  });

  it('holds a resource subject and a focus for a detail page, and no selection', () => {
    const record = must(
      derive(
        input('detail', {
          subject: resource('g-1', 'Gadget one', 'uid-1'),
          focus: resource('g-1', 'Gadget one', 'uid-1'),
          selection: SELECTION,
        }),
      ),
    );

    expect(record.subject).toEqual(resource('g-1', 'Gadget one', 'uid-1'));
    expect(record.focus).toEqual(resource('g-1', 'Gadget one', 'uid-1'));
    expect(record.selection).toBeUndefined();
  });

  it('holds a connection subject and a focus for an overview', () => {
    const record = must(
      derive(
        input('overview', {
          connection: 'c1',
          subject: connection('Production'),
          focus: resource('g-1'),
        }),
      ),
    );

    expect(record.subject).toEqual(connection('Production'));
    expect(record.focus).toEqual(resource('g-1'));
  });

  it('holds a focus and no subject for a custom page, whatever the page says its subject is', () => {
    const record = must(
      derive(input('custom', { subject: resource('g-1'), focus: resource('g-2') })),
    );

    expect(record.subject).toBeUndefined();
    expect(record.focus).toEqual(resource('g-2'));
  });

  it('holds a resource subject and a focus for the graph page', () => {
    const record = must(
      derive(
        input('graph', { connection: 'c1', subject: resource('g-1'), focus: resource('g-2') }),
      ),
    );

    expect(record.subject).toEqual(resource('g-1'));
    expect(record.focus).toEqual(resource('g-2'));
  });

  it('holds a connection subject and no focus for an extension view', () => {
    const record = must(
      derive(
        input('extension-view', {
          connection: 'c1',
          subject: connection(),
          focus: resource('g-1'),
          selection: SELECTION,
        }),
      ),
    );

    expect(record.subject).toEqual(connection());
    expect(record.focus).toBeUndefined();
    expect(record.selection).toBeUndefined();
  });

  it('holds only the page for another page of the host', () => {
    const record = must(
      derive(
        input('host', { subject: connection(), focus: resource('g-1'), selection: SELECTION }),
      ),
    );

    expect(record.subject).toBeUndefined();
    expect(record.focus).toBeUndefined();
    expect(record.selection).toBeUndefined();
    expect(record.page.kind).toBe('host');
  });

  it('holds the panel of the bottom panel for every kind, with its subject', () => {
    const kinds: PageKindV1[] = [
      'list',
      'filter-list',
      'detail',
      'overview',
      'custom',
      'graph',
      'extension-view',
      'host',
    ];
    for (const kind of kinds) {
      const record = must(derive(input(kind, { panel: PANEL })));
      expect(record.panel, kind).toEqual(PANEL);
    }

    expect(must(derive(input('host', { panel: { tool: 'terminal' } }))).panel).toEqual({
      tool: 'terminal',
    });
  });

  it('drops a subject of an arm the page kind does not hold, and keeps the rest', () => {
    expect(derive(input('list', { subject: resource('g-1') }))?.subject).toBeUndefined();
    expect(derive(input('detail', { subject: typeOf() }))?.subject).toBeUndefined();
    expect(derive(input('detail', { subject: connection() }))?.subject).toBeUndefined();
    expect(derive(input('overview', { subject: resource('g-1') }))?.subject).toBeUndefined();
    expect(derive(input('graph', { subject: connection() }))?.subject).toBeUndefined();
    expect(derive(input('extension-view', { subject: resource('g-1') }))?.subject).toBeUndefined();
    expect(
      derive(input('list', { subject: resource('g-1'), focus: resource('g-2') }))?.focus,
    ).toEqual(resource('g-2'));
  });

  it('holds a selection of resources only', () => {
    const record = must(
      derive(
        input('list', {
          selection: {
            count: 4,
            subjects: [resource('g-1'), connection(), typeOf(), resource('g-2')],
          },
        }),
      ),
    );

    expect(record.selection?.count).toBe(4);
    expect(record.selection?.subjects).toEqual([resource('g-1'), resource('g-2')]);
  });

  it('is none for no input', () => {
    expect(derive(undefined)).toBeUndefined();
    const before = must(derive(input('host')));
    expect(derive(undefined, before)).toBeUndefined();
  });

  it('is none for an input that is not a page: another kind, a visit that is not a count, a page of other types', () => {
    const base = input('host');
    const refused: unknown[] = [
      { ...base, page: { ...base.page, kind: 'dashboard' } },
      { ...base, visit: -1 },
      { ...base, visit: 1.5 },
      { ...base, visit: Number.NaN },
      { ...base, page: { ...base.page, plugin: 7 } },
      { ...base, page: { ...base.page, contribution: undefined } },
      { ...base, page: { ...base.page, title: 7 } },
      { ...base, page: undefined },
      null,
      'page',
    ];
    for (const value of refused) {
      expect(derive(value as PageInput), JSON.stringify(value)).toBeUndefined();
    }
  });

  it('holds a connection when it is text and has something in it', () => {
    expect(derive(input('list', { connection: 'c1' }))?.connection).toBe('c1');
    expect(derive(input('list', { connection: '' }))).not.toHaveProperty('connection');
    expect(derive(input('list', { connection: undefined }))).not.toHaveProperty('connection');
  });

  it('holds the scope as dimensions and their values, and `unsaved`', () => {
    const record = must(
      derive(
        input('detail', {
          scope: [{ dimension: 'zone', values: ['north', 'south'] }],
          unsaved: true,
        }),
      ),
    );

    expect(record.scope).toEqual([{ dimension: 'zone', values: ['north', 'south'] }]);
    expect(record.unsaved).toBe(true);
  });

  it('holds a dimension that chose nothing, which is not the same as one that chose all', () => {
    expect(derive(input('list', { scope: [{ dimension: 'zone', values: [] }] }))?.scope).toEqual([
      { dimension: 'zone', values: [] },
    ]);
  });

  it('leaves the input as it found it, and makes a record that is frozen all the way down', () => {
    const given = input('list', {
      subject: typeOf('Gadgets'),
      focus: resource('g-1', 'Gadget one'),
      selection: SELECTION,
      scope: [{ dimension: 'zone', values: ['north'] }],
      panel: PANEL,
    });
    const text = JSON.stringify(given);
    const record = must(derive(given));

    expect(JSON.stringify(given)).toBe(text);
    for (const value of [
      record,
      record.page,
      record.page.crumbs,
      record.selection,
      record.selection?.subjects,
      record.scope,
      record.scope?.[0],
      record.scope?.[0]?.values,
      record.panel,
      record.subject,
      record.focus,
    ]) {
      expect(Object.isFrozen(value)).toBe(true);
    }
  });

  it('survives a round trip through JSON equal to itself', () => {
    const record = must(
      derive(
        input('list', {
          connection: 'c1',
          subject: typeOf('Gadgets'),
          focus: resource('g-1', 'Gadget one', 'uid-1'),
          selection: SELECTION,
          scope: [{ dimension: 'zone', values: ['north'] }],
          panel: PANEL,
          unsaved: true,
        }),
      ),
    );

    expect(JSON.parse(JSON.stringify(record))).toEqual(record);
  });
});

describe('derivePageContext, structural reuse', () => {
  const full = () =>
    input('list', {
      connection: 'c1',
      subject: typeOf('Gadgets'),
      focus: resource('g-1', 'Gadget one'),
      selection: SELECTION,
      scope: [{ dimension: 'zone', values: ['north'] }],
      panel: PANEL,
    });

  it('answers the record it was given for an input that holds the same, built again', () => {
    const before = must(derive(full()));

    expect(derive(full(), before)).toBe(before);
  });

  it('answers the record it was given for an input that differs only in a member the record does not hold', () => {
    const before = must(derive(full()));
    const wider: Record<string, unknown> = {
      ...full(),
      sort: 'name',
      scrolled: 400,
      filter: 'gad',
      page: { ...full().page, tab: 'events' },
    };

    expect(derive(wider as PageInput, before)).toBe(before);
  });

  it('answers the record for a member that was cut: an input the bounds make equal', () => {
    const before = must(
      derive(
        input('host', {
          page: {
            plugin: 'acme-plugin',
            contribution: 'gadgets',
            kind: 'host',
            title: 'x'.repeat(120),
            crumbs: [],
          },
        }),
      ),
    );

    expect(
      derive(
        input('host', {
          page: {
            plugin: 'acme-plugin',
            contribution: 'gadgets',
            kind: 'host',
            title: 'x'.repeat(500),
            crumbs: [],
          },
        }),
        before,
      ),
    ).toBe(before);
  });

  it('answers the record when a subject differs only in what the record does not hold: a spare member and a key order', () => {
    const before = must(derive(full()));
    const reordered: Record<string, unknown> = {
      ...full(),
      focus: {
        label: 'Gadget one',
        reference:
          resource('g-1').kind === 'resource'
            ? (resource('g-1') as { reference: unknown }).reference
            : undefined,
        route: { connection: 'c1' },
        kind: 'resource',
        extra: 1,
      },
    };

    expect(derive(reordered as PageInput, before)).toBe(before);
  });

  it('answers a new record for each member that changes, and reuses every member that did not', () => {
    const before = must(derive(full()));
    const changes: Array<[string, Partial<PageInput>]> = [
      ['visit', { visit: 4 }],
      ['page', { page: { ...full().page, title: 'Other' } }],
      ['connection', { connection: 'c2' }],
      ['subject', { subject: typeOf('Other') }],
      ['focus label', { focus: resource('g-1', 'Renamed') }],
      ['focus incarnation', { focus: resource('g-1', 'Gadget one', 'uid-1') }],
      ['selection count', { selection: { ...SELECTION, count: 3 } }],
      [
        'selection subject',
        {
          selection: {
            count: 2,
            subjects: [SELECTION.subjects[0] ?? resource('g-9'), resource('g-3')],
          },
        },
      ],
      ['scope', { scope: [{ dimension: 'zone', values: ['south'] }] }],
      ['panel tool', { panel: { ...PANEL, tool: 'terminal' } }],
      ['panel subject', { panel: { tool: 'logs', subject: resource('g-8') } }],
      ['unsaved', { unsaved: true }],
    ];
    for (const [name, change] of changes) {
      const next = must(derive({ ...full(), ...change }, before));
      expect(next, name).not.toBe(before);
      expect(next, name).not.toEqual(before);
    }

    // What did not change is the same object, so a reader of that member is told nothing.
    const moved = must(derive({ ...full(), visit: 4 }, before));
    expect(moved.page).toBe(before.page);
    expect(moved.selection).toBe(before.selection);
    expect(moved.scope).toBe(before.scope);
    expect(moved.panel).toBe(before.panel);
    expect(moved.focus).toBe(before.focus);
    expect(moved.subject).toBe(before.subject);

    const renamed = must(derive({ ...full(), focus: resource('g-1', 'Renamed') }, before));
    expect(renamed.selection).toBe(before.selection);
    expect(renamed.page).toBe(before.page);
  });

  it('answers a new record when a member goes, and when it comes back', () => {
    const before = must(derive(full()));
    const without = must(derive({ ...full(), focus: undefined, panel: undefined }, before));
    expect(without).not.toBe(before);
    expect(without.focus).toBeUndefined();
    expect(derive({ ...full(), focus: undefined, panel: undefined }, without)).toBe(without);
    expect(derive(full(), without)).not.toBe(without);
  });

  it('answers the record it was given for an input that is oversized in the same way each time', () => {
    const big = () =>
      input('list', {
        selection: {
          count: 20,
          subjects: Array.from({ length: 20 }, (_, at) =>
            resource(`g-${at}${'a'.repeat(400)}`, 'x'.repeat(120)),
          ),
        },
      });
    const before = must(derive(big()));

    expect(before.selection?.subjects.length).toBeLessThan(20);
    expect(derive(big(), before)).toBe(before);
  });

  it('makes nothing for a change that changes no member: no record, and no copy of a subject it has admitted', () => {
    // The host holds subjects the per-tab store admitted, which are frozen copies; the same objects come back each time.
    const admitted = {
      type: admitSubject(typeOf('Gadgets')),
      focus: admitSubject(resource('g-1', 'Gadget one')),
      selection: SELECTION.subjects.map((subject) => admitSubject(subject)),
    };
    const again = () =>
      input('list', {
        connection: 'c1',
        subject: admitted.type,
        focus: admitted.focus,
        selection: { count: 2, subjects: admitted.selection as SubjectV1[] },
        scope: [{ dimension: 'zone', values: ['north'] }],
        unsaved: false,
      });
    const before = must(derive(again()));

    const freeze = vi.spyOn(Object, 'freeze');
    const same = derive(again(), before);
    const frozen = freeze.mock.calls.length;
    freeze.mockRestore();

    expect(same).toBe(before);
    expect(frozen).toBe(0);
  });
});

describe('derivePageContext, bounds', () => {
  const list = (rest: Partial<PageInput>) => must(derive(input('list', rest)));

  it('cuts a title at 120 units and a crumb at 80, and holds at most 8 crumbs', () => {
    const record = must(
      derive(
        input('list', {
          page: {
            plugin: 'acme-plugin',
            contribution: 'gadgets',
            kind: 'list',
            title: 'T'.repeat(121),
            crumbs: Array.from({ length: 9 }, (_, at) => (at === 0 ? 'c'.repeat(81) : `c${at}`)),
          },
        }),
      ),
    );

    expect(record.page.title).toBe('T'.repeat(120));
    expect(record.page.crumbs).toHaveLength(8);
    expect(record.page.crumbs[0]).toBe('c'.repeat(80));
    expect(record.page.crumbs.slice(1)).toEqual(['c1', 'c2', 'c3', 'c4', 'c5', 'c6', 'c7']);
  });

  it('keeps what is within a bound as it is', () => {
    const record = must(
      derive(
        input('list', {
          page: {
            plugin: 'acme-plugin',
            contribution: 'gadgets',
            kind: 'list',
            title: 'T'.repeat(120),
            crumbs: Array.from({ length: 8 }, () => 'c'.repeat(80)),
          },
        }),
      ),
    );

    expect(record.page.title).toBe('T'.repeat(120));
    expect(record.page.crumbs).toEqual(Array.from({ length: 8 }, () => 'c'.repeat(80)));
  });

  it('never cuts through a surrogate pair', () => {
    const pair = '😀';
    const record = must(
      derive(
        input('list', {
          page: {
            plugin: 'acme-plugin',
            contribution: 'gadgets',
            kind: 'list',
            title: `${'a'.repeat(119)}${pair}`,
            crumbs: [`${'b'.repeat(79)}${pair}`],
          },
        }),
      ),
    );

    expect(record.page.title).toBe('a'.repeat(119));
    expect(record.page.crumbs).toEqual(['b'.repeat(79)]);
    expect(() => encodeURIComponent(record.page.title)).not.toThrow();
  });

  it('skips a crumb that is not text, and walks at most 8 entries of a long list without using its iterator', () => {
    let reads = 0;
    const crumbs = new Array<string>(1_000_000);
    const hook = (at: number) =>
      Object.defineProperty(crumbs, at, {
        get: () => {
          reads += 1;
          return `c${at}`;
        },
        enumerable: true,
      });
    for (let at = 0; at < 12; at += 1) {
      hook(at);
    }

    Object.defineProperty(crumbs, Symbol.iterator, {
      value: () => {
        throw new Error('iterator used');
      },
    });

    const record = must(
      derive(
        input('list', {
          page: {
            plugin: 'acme-plugin',
            contribution: 'gadgets',
            kind: 'list',
            title: 'Gadgets',
            crumbs,
          },
        }),
      ),
    );
    // An accessor is not data: none is read, and the walk stops at the bound.
    expect(reads).toBe(0);
    expect(record.page.crumbs).toEqual([]);
    expect(
      must(
        derive(
          input('list', {
            page: {
              plugin: 'p',
              contribution: 'c',
              kind: 'list',
              title: 't',
              crumbs: ['a', 7 as unknown as string, 'b'],
            },
          }),
        ),
      ).page.crumbs,
    ).toEqual(['a', 'b']);
  });

  it('cuts a label at 120 units', () => {
    const record = list({
      focus: resource('g-1', 'x'.repeat(121)),
      subject: typeOf('y'.repeat(121)),
    });

    expect(record.focus?.label).toBe('x'.repeat(120));
    expect(record.subject?.label).toBe('y'.repeat(120));
  });

  it('holds at most 20 selection subjects and the whole count', () => {
    const subjects = Array.from({ length: 21 }, (_, at) => resource(`g-${at}`, `Gadget ${at}`));
    const record = list({ selection: { count: 21, subjects } });

    expect(record.selection?.count).toBe(21);
    expect(record.selection?.subjects).toHaveLength(20);
    expect(record.selection?.subjects[19]).toEqual(subjects[19]);
  });

  it('refuses a selection whose count is under its subjects, or not a count, and holds none that is cleared', () => {
    const one = resource('g-1');
    for (const selection of [
      { count: 0, subjects: [one] },
      { count: -1, subjects: [] },
      { count: 1.5, subjects: [one] },
      { count: Number.NaN, subjects: [] },
      { count: 1, subjects: 'g-1' },
      null,
      'g-1',
    ]) {
      expect(
        derive(input('list', { selection: selection as unknown as PageInput['selection'] }))
          ?.selection,
        JSON.stringify(selection),
      ).toBeUndefined();
    }

    expect(
      derive(input('list', { selection: { count: 0, subjects: [] } }))?.selection,
    ).toBeUndefined();
    // Rows that cannot be named still count.
    expect(derive(input('list', { selection: { count: 4, subjects: [] } }))?.selection).toEqual({
      count: 4,
      subjects: [],
    });
  });

  it('holds at most 16 values of a dimension and says how many it left out', () => {
    const record = list({
      scope: [
        { dimension: 'a', values: Array.from({ length: 20 }, (_, at) => `v${at}`) },
        { dimension: 'b', values: ['x'] },
      ],
    });

    expect(record.scope).toHaveLength(2);
    expect(record.scope?.[0]?.values).toHaveLength(16);
    expect(record.scope?.[0]?.values[15]).toBe('v15');
    expect(record.scope?.[0]?.omitted).toBe(4);
    expect(record.scope?.[1]).toEqual({ dimension: 'b', values: ['x'] });
    expect(record.scope?.[1]).not.toHaveProperty('omitted');
    expect(JSON.parse(JSON.stringify(record))).toEqual(record);
  });

  it('has no record for a page scoped in more than 2 dimensions: a third would read as unscoped', () => {
    const scope = [
      { dimension: 'a', values: ['x'] },
      { dimension: 'b', values: ['x'] },
      { dimension: 'c', values: ['y'] },
    ];

    expect(derive(input('list', { scope }))).toBeUndefined();
    expect(derive(input('list', { scope: scope.slice(0, 2) }))?.scope).toHaveLength(2);
  });

  it('holds a value of 121 and of 253 units, the most the host allows, and never turns one into an empty choice', () => {
    const record = list({
      scope: [{ dimension: 'zone', values: ['north', 'v'.repeat(121), 'w'.repeat(253)] }],
    });

    expect(record.scope).toEqual([
      { dimension: 'zone', values: ['north', 'v'.repeat(121), 'w'.repeat(253)] },
    ]);

    // Over what the host allows, a value is not held and is counted: a dimension whose values all went says so, it does not read as a choice of nothing.
    const over = list({
      scope: [
        { dimension: 'zone', values: ['north', 'v'.repeat(254)] },
        { dimension: 'region', values: ['z'.repeat(254)] },
      ],
    });
    expect(over.scope).toEqual([
      { dimension: 'zone', values: ['north'], omitted: 1 },
      { dimension: 'region', values: [], omitted: 1 },
    ]);
  });

  it('holds a dimension that chose nothing as chose nothing, without a count of omitted values', () => {
    expect(derive(input('list', { scope: [{ dimension: 'zone', values: [] }] }))?.scope).toEqual([
      { dimension: 'zone', values: [] },
    ]);
  });

  it('has no record for a scope that is not a scope: a dimension that is empty, too long or repeated, values that are not a list or not text', () => {
    const malformed: unknown[] = [
      [{ dimension: '', values: ['x'] }],
      [{ dimension: 'd'.repeat(254), values: ['x'] }],
      [
        { dimension: 'zone', values: ['x'] },
        { dimension: 'zone', values: ['y'] },
      ],
      [{ dimension: 'zone', values: 'x' }],
      [{ dimension: 'zone', values: ['x', 7] }],
      [{ dimension: 7, values: ['x'] }],
      ['zone'],
      'zone',
    ];
    for (const scope of malformed) {
      expect(
        derive(input('list', { scope: scope as PageInput['scope'] })),
        JSON.stringify(scope),
      ).toBeUndefined();
    }

    expect(derive(input('list', { scope: [] }))).not.toHaveProperty('scope');
    expect(derive(input('list', { scope: undefined }))).not.toHaveProperty('scope');
  });

  it('drops a panel whose tool is not one of the six, and keeps the rest', () => {
    const record = list({
      panel: { tool: 'terminals' as unknown as 'logs', subject: resource('g-1') },
    });

    expect(record.panel).toBeUndefined();
    expect(record.page.kind).toBe('list');
    for (const tool of [
      'logs',
      'terminal',
      'problems',
      'operations',
      'activity',
      'ports',
    ] as const) {
      expect(list({ panel: { tool } }).panel?.tool).toBe(tool);
    }
  });

  it('drops a subject that has no key, rather than holding what Go refuses', () => {
    const empty: SubjectV1 = {
      kind: 'resource',
      route,
      reference: {
        address: { provider: 'widgets', authority: 'acme', type: 'gadgets', scope: [], id: '' },
      },
    };
    const record = list({
      focus: empty,
      selection: { count: 2, subjects: [empty, resource('g-2')] },
      panel: { tool: 'logs', subject: empty },
    });

    expect(record.focus).toBeUndefined();
    expect(record.selection).toEqual({ count: 2, subjects: [resource('g-2')] });
    expect(record.panel).toEqual({ tool: 'logs' });
  });

  it('refuses an identifier over its bound rather than cutting it to another name', () => {
    expect(
      derive(
        input('list', {
          page: {
            plugin: 'p'.repeat(513),
            contribution: 'c',
            kind: 'list',
            title: 't',
            crumbs: [],
          },
        }),
      ),
    ).toBeUndefined();
    expect(
      derive(
        input('list', {
          page: {
            plugin: 'p',
            contribution: 'c'.repeat(513),
            kind: 'list',
            title: 't',
            crumbs: [],
          },
        }),
      ),
    ).toBeUndefined();
    expect(derive(input('list', { connection: 'c'.repeat(513) }))).toBeUndefined();
    expect(derive(input('list', { connection: 'c'.repeat(512) }))?.connection).toBe(
      'c'.repeat(512),
    );
  });

  it('drops a subject of more than the whole record before it makes any text of it', () => {
    const stringify = vi.spyOn(JSON, 'stringify');
    const huge = resource(`g-${'a'.repeat(5_000_000)}`);
    const record = must(
      derive(
        input('list', {
          focus: huge,
          selection: { count: 3, subjects: [huge, resource('g-2'), huge] },
          panel: { tool: 'logs', subject: huge },
        }),
      ),
    );
    const longest = Math.max(
      0,
      ...stringify.mock.results.map((result) =>
        typeof result.value === 'string' ? result.value.length : 0,
      ),
    );
    stringify.mockRestore();

    expect(record.focus).toBeUndefined();
    expect(record.selection).toEqual({ count: 3, subjects: [resource('g-2')] });
    expect(record.panel).toEqual({ tool: 'logs' });
    expect(longest).toBeLessThan(PAGE_CONTEXT_LIMITS.bytes * 2);
  });
});

describe('derivePageContext, the size of the record', () => {
  const sized = (id: number, label = 'L'.repeat(120)) =>
    resource(`g-${id}-${'a'.repeat(250)}`, label, 'uid-incarnation-1234567890');

  it('is at most 8 KiB with 20 selected subjects that have the longest labels and long addresses, and drops from the end of the selection first', () => {
    const subjects = Array.from({ length: 20 }, (_, at) => sized(at));
    const given = input('list', {
      connection: 'c1',
      subject: typeOf('Gadgets'),
      focus: sized(100),
      selection: { count: 20, subjects },
      panel: { tool: 'logs', subject: sized(200) },
    });
    const record = must(derive(given));

    expect(bytes(record)).toBeLessThanOrEqual(PAGE_CONTEXT_LIMITS.bytes);
    expect(record.selection?.count).toBe(20);
    const kept = record.selection?.subjects.length ?? -1;
    expect(kept).toBeGreaterThan(0);
    expect(kept).toBeLessThan(20);
    expect(record.selection?.subjects).toEqual(subjects.slice(0, kept));
    // Those that went are the last ones, and one more would not have fit.
    expect(
      bytes({ ...record, selection: { count: 20, subjects: subjects.slice(0, kept + 1) } }),
    ).toBeGreaterThan(PAGE_CONTEXT_LIMITS.bytes);
    // What the person is on stays.
    expect(record.subject).toEqual(typeOf('Gadgets'));
    expect(record.focus).toEqual(sized(100));
    expect(record.panel?.subject).toEqual(sized(200));
    expect(JSON.parse(JSON.stringify(record))).toEqual(record);
  });

  it('keeps the count when every selection subject has gone', () => {
    const record = must(
      derive(
        input('list', {
          focus: sized(100),
          selection: {
            count: 7,
            subjects: Array.from({ length: 7 }, (_, at) => resource(`g-${at}-${'a'.repeat(7000)}`)),
          },
          panel: { tool: 'logs', subject: sized(200) },
        }),
      ),
    );

    expect(record.selection).toEqual({ count: 7, subjects: [] });
    expect(bytes(record)).toBeLessThanOrEqual(PAGE_CONTEXT_LIMITS.bytes);
  });

  it("then drops the panel's subject, then the focus, then the subject", () => {
    const big = (name: string, size: number) => resource(`${name}-${'a'.repeat(size)}`);
    const withSizes = (size: number) =>
      input('detail', {
        subject: big('s', size),
        focus: big('f', size),
        panel: { tool: 'logs', subject: big('p', size) },
      });

    // Three of them do not fit, two do not, one does: each step takes the panel's, then the focus.
    const none = must(derive(withSizes(1000)));
    expect(none.subject && none.focus && none.panel?.subject).toBeTruthy();

    const noPanelSubject = must(derive(withSizes(2800)));
    expect(noPanelSubject.panel).toEqual({ tool: 'logs' });
    expect(noPanelSubject.focus).toBeDefined();
    expect(noPanelSubject.subject).toBeDefined();

    const noFocus = must(derive(withSizes(4100)));
    expect(noFocus.panel).toEqual({ tool: 'logs' });
    expect(noFocus.focus).toBeUndefined();
    expect(noFocus.subject).toEqual(big('s', 4100));
    for (const record of [none, noPanelSubject, noFocus]) {
      expect(bytes(record)).toBeLessThanOrEqual(PAGE_CONTEXT_LIMITS.bytes);
    }
  });

  it('drops the subject last, and keeps nothing of a record that does not fit without it', () => {
    const subjectOnly = must(
      derive(input('detail', { subject: resource(`s-${'a'.repeat(8100)}`) })),
    );
    expect(subjectOnly.subject).toBeUndefined();
    expect(subjectOnly.page.title).toBe('Gadgets');

    // Text that JSON writes as two bytes a unit, in every member that can be long, is more than 8 KiB without a subject.
    const quote = '"';
    const loud = input('list', {
      connection: quote.repeat(512),
      page: {
        plugin: quote.repeat(512),
        contribution: quote.repeat(512),
        kind: 'list',
        title: quote.repeat(120),
        crumbs: Array.from({ length: 8 }, () => quote.repeat(80)),
      },
      scope: [
        {
          dimension: quote.repeat(120),
          values: Array.from({ length: 16 }, () => quote.repeat(120)),
        },
        {
          dimension: quote.repeat(119),
          values: Array.from({ length: 16 }, () => quote.repeat(253)),
        },
      ],
    });
    expect(derive(loud)).toBeUndefined();
  });

  it('is within the bound for every record it makes, and is the record it would be with no bound when that fits', () => {
    const small = input('detail', {
      subject: resource('g-1', 'Gadget one'),
      focus: resource('g-1', 'Gadget one'),
    });

    expect(derive(small)?.subject).toEqual(resource('g-1', 'Gadget one'));
    expect(bytes(derive(small))).toBeLessThan(PAGE_CONTEXT_LIMITS.bytes);
  });
});

describe('derivePageContext, evidence that is of the page', () => {
  const elsewhere = (id: string): SubjectV1 => ({ ...resource(id), route: { connection: 'c2' } });
  const otherType: SubjectV1 = {
    kind: 'type',
    route,
    plugin: 'other-plugin',
    provider: 'widgets',
    type: 'gadgets',
  };

  it('refuses a type, a focus and a selection of another connection than the page is read in', () => {
    const record = must(
      derive(
        input('list', {
          connection: 'c2',
          subject: typeOf('Gadgets'),
          focus: resource('g-1'),
          selection: { count: 2, subjects: [resource('g-1'), resource('g-2')] },
        }),
      ),
    );

    expect(record.connection).toBe('c2');
    expect(record.subject).toBeUndefined();
    expect(record.focus).toBeUndefined();
    expect(record.selection).toBeUndefined();
  });

  it('refuses the whole selection when one of its subjects is of another connection, and holds a count of subjects that cannot be named', () => {
    const mixed = must(
      derive(
        input('list', { selection: { count: 2, subjects: [resource('g-1'), elsewhere('g-2')] } }),
      ),
    );
    expect(mixed.selection).toBeUndefined();

    expect(
      must(derive(input('list', { connection: 'c2', selection: { count: 2, subjects: [] } })))
        .selection,
    ).toEqual({ count: 2, subjects: [] });
  });

  it("refuses a type of another plugin than the page's, and a page that is in no connection holds no subject of one", () => {
    expect(must(derive(input('list', { subject: otherType }))).subject).toBeUndefined();
    expect(must(derive(input('list', { subject: typeOf() }))).subject).toEqual(typeOf());
    expect(
      must(
        derive(input('list', { connection: undefined, subject: typeOf(), focus: resource('g-1') })),
      ).subject,
    ).toBeUndefined();
    expect(
      must(derive(input('list', { connection: undefined, focus: resource('g-1') }))).focus,
    ).toBeUndefined();
  });

  it("refuses a detail page's subject and focus, and an overview's, of another connection", () => {
    expect(
      must(derive(input('detail', { subject: elsewhere('g-1'), focus: elsewhere('g-1') }))).subject,
    ).toBeUndefined();
    expect(
      must(derive(input('detail', { subject: elsewhere('g-1'), focus: resource('g-2') }))).focus,
    ).toEqual(resource('g-2'));
    expect(
      must(
        derive(input('overview', { subject: { kind: 'connection', route: { connection: 'c2' } } })),
      ).subject,
    ).toBeUndefined();
    expect(
      must(
        derive(
          input('extension-view', { subject: { kind: 'connection', route: { connection: 'c2' } } }),
        ),
      ).subject,
    ).toBeUndefined();
    expect(must(derive(input('graph', { subject: elsewhere('g-1') }))).subject).toBeUndefined();
  });

  it('holds the focus of a graph page of another connection: the links of a graph reach across connections (named case)', () => {
    const record = must(
      derive(input('graph', { subject: resource('g-1'), focus: elsewhere('g-2') })),
    );

    expect(record.subject).toEqual(resource('g-1'));
    expect(record.focus).toEqual(elsewhere('g-2'));
    // No other kind has that reach.
    expect(must(derive(input('custom', { focus: elsewhere('g-2') }))).focus).toBeUndefined();
    expect(must(derive(input('detail', { focus: elsewhere('g-2') }))).focus).toBeUndefined();
  });

  it("holds the panel's subject whatever connection the page is in: the panel's context is the shown session's own (named case)", () => {
    const record = must(
      derive(
        input('list', { connection: 'c2', panel: { tool: 'logs', subject: resource('g-9') } }),
      ),
    );

    expect(record.panel).toEqual({ tool: 'logs', subject: resource('g-9') });
  });
});

describe('derivePageContext, input that throws when it is read', () => {
  const trap = () => {
    throw new Error('trap');
  };

  const hostile = () =>
    new Proxy({}, { getOwnPropertyDescriptor: trap, get: trap, has: trap, ownKeys: trap });
  const revoked = () => {
    const held = Proxy.revocable([], {});
    held.revoke();
    return held.proxy;
  };

  it('answers no record or a record without the member, and never throws', () => {
    const throwingLength = new Proxy([resource('g-1')], { getOwnPropertyDescriptor: trap });
    const negativeLength = new Proxy([resource('g-1')], {
      getOwnPropertyDescriptor: (held, key) =>
        key === 'length'
          ? { value: -1, writable: true, enumerable: false, configurable: false }
          : Reflect.getOwnPropertyDescriptor(held, key),
    });
    const members: Array<[string, Partial<PageInput> | Record<string, unknown>]> = [
      ['selection', { selection: hostile() as unknown as PageInput['selection'] }],
      ['selection subjects', { selection: { count: 1, subjects: throwingLength } }],
      ['selection length', { selection: { count: 1, subjects: negativeLength } }],
      [
        'selection revoked',
        { selection: { count: 1, subjects: revoked() as unknown as SubjectV1[] } },
      ],
      ['scope', { scope: hostile() as unknown as PageInput['scope'] }],
      ['scope list', { scope: throwingLength as unknown as PageInput['scope'] }],
      ['scope revoked', { scope: revoked() as unknown as PageInput['scope'] }],
      [
        'scope values',
        { scope: [{ dimension: 'zone', values: throwingLength as unknown as string[] }] },
      ],
      ['panel', { panel: hostile() as unknown as PageInput['panel'] }],
      ['focus', { focus: hostile() as unknown as SubjectV1 }],
      [
        'crumbs',
        {
          page: {
            plugin: 'acme-plugin',
            contribution: 'gadgets',
            kind: 'list',
            title: 'Gadgets',
            crumbs: throwingLength as unknown as string[],
          },
        },
      ],
      [
        'crumbs revoked',
        {
          page: {
            plugin: 'acme-plugin',
            contribution: 'gadgets',
            kind: 'list',
            title: 'Gadgets',
            crumbs: revoked() as unknown as string[],
          },
        },
      ],
    ];
    for (const [name, change] of members) {
      expect(() => derive({ ...input('list'), ...change }), name).not.toThrow();
    }

    // The page and its other members survive a member that cannot be read.
    expect(
      derive(
        input('list', {
          selection: hostile() as unknown as PageInput['selection'],
          focus: resource('g-1'),
        }),
      )?.focus,
    ).toEqual(resource('g-1'));
    expect(
      derive(input('list', { panel: hostile() as unknown as PageInput['panel'] }))?.page.title,
    ).toBe('Gadgets');
    expect(
      derive(input('list', { selection: { count: 1, subjects: negativeLength } }))?.selection,
    ).toBeUndefined();
  });

  it('refuses a page whose own members cannot be read', () => {
    expect(derive(hostile() as unknown as PageInput)).toBeUndefined();
    expect(derive({ ...input('list'), page: hostile() } as unknown as PageInput)).toBeUndefined();
  });

  it('refuses a selection whose list is longer than its count before it cuts the list to 20', () => {
    const subjects = Array.from({ length: 25 }, (_, at) => resource(`g-${at}`));

    expect(
      derive(input('list', { selection: { count: 22, subjects } }))?.selection,
    ).toBeUndefined();
    expect(
      derive(input('list', { selection: { count: 25, subjects } }))?.selection?.subjects,
    ).toHaveLength(20);
  });
});

describe('derivePageContext, what a page and a plugin can send', () => {
  it('refuses a subject that is a getter, inherited or a throwing proxy, as data that is not, and does not throw', () => {
    let calls = 0;
    const hooked = { kind: 'connection', route };
    Object.defineProperty(hooked, 'label', {
      get: () => ((calls += 1), 'Hooked'),
      enumerable: true,
    });
    const trap = () => {
      throw new Error('trap');
    };

    const attempts: unknown[] = [
      hooked,
      Object.create(connection()),
      new Proxy({}, { get: trap, getOwnPropertyDescriptor: trap, has: trap }),
    ];
    for (const focus of attempts) {
      expect(() => derive(input('list', { focus: focus as SubjectV1 }))).not.toThrow();
      expect(derive(input('list', { focus: focus as SubjectV1 }))?.focus).toBeUndefined();
    }

    expect(calls).toBe(0);
  });

  it('holds no text of a row, a log or a terminal: only the members it has', () => {
    const marked: Record<string, unknown> = {
      ...input('list', { focus: resource('g-1', 'Gadget one') }),
      rows: [{ name: 'SECRET-ROW' }],
      log: 'SECRET-LOG',
      terminal: 'SECRET-TERMINAL',
    };

    expect(JSON.stringify(derive(marked as PageInput))).not.toMatch(/SECRET/);
  });
});
