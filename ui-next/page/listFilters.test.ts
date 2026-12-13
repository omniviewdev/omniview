import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { jsonBytes } from '../shell/core/tabs/json';
import type { ListFilterCatalog, ListFilterDefinition, ListFilterField, ListFilterSource } from '@omniviewdev/runtime/ui/pages/v1';
import {
  EMPTY_LIST_FILTER,
  checkListFilterMemory,
  clearListFilterMemory,
  compileListFilter,
  isListFilterCatalog,
  matchListFilter,
  prepareListFilterMemory,
  restoreListFilterMemory,
  startListFilterOptions,
  type AppliedListFilter,
  type ListFilterOptions,
} from './listFilters';

type Item = {
  readonly name: string;
  readonly state?: string | null;
  readonly site?: string | null;
  readonly labels?: Readonly<Record<string, string | true>> | null;
  readonly annotations?: Readonly<Record<string, string>> | null;
};

const state: ListFilterField<Item> = {
  id: 'state', label: 'State', kind: 'choice',
  options: [
    { value: 'ready', label: 'Ready', visual: { role: 'healthy' }, description: 'Ready to accept work.' },
    { value: 'waiting', label: 'Waiting', visual: { role: 'progress', queued: true }, description: 'Waiting for work to begin.' },
    { value: 'failed', label: 'Failed' },
  ],
  read: row => row.state,
};
const site: ListFilterField<Item> = { id: 'site', label: 'Site', kind: 'string', suggest: 'observed', read: row => row.site };
const catalog: ListFilterCatalog<Item> = { primary: 'state', fields: [state, site], legacy: { 'needs-attention': { field: 'state', value: 'failed' } } };
const definition: ListFilterDefinition<Item> = {
  title: 'Items', nouns: { one: 'Item', other: 'Items' }, lines: 1, columns: [], filters: catalog,
  getRowKey: row => row.name, searchText: row => row.name.toLowerCase(),
};
type KeyedField = Extract<ListFilterField<Item>, { readonly kind: 'keyed' }>;

function* ownKeys(metadata: Readonly<Record<string, unknown>>): Iterable<string> {
  for (const name in metadata) {
    if (Object.hasOwn(metadata, name)) {
      yield name;
    }
  }
}

const labels: KeyedField = {
  id: 'labels', label: 'Labels', kind: 'keyed', aliases: ['Tags'],
  keys: row => row.labels == null ? null : { names: ownKeys(row.labels), complete: true },
  read: (row, key) => row.labels == null ? null : Object.hasOwn(row.labels, key) ? row.labels[key] : undefined,
  keyMode: key => key === 'hidden.test/key' ? 'hidden' : 'values',
};
const annotations: KeyedField = {
  id: 'annotations', label: 'Annotations', kind: 'keyed',
  keys: row => row.annotations == null ? null : { names: ownKeys(row.annotations), complete: true },
  read: (row, key) => row.annotations == null ? null : Object.hasOwn(row.annotations, key) ? true : undefined,
  keyMode: () => 'presence',
};
const keyedCatalog: ListFilterCatalog<Item> = { ...catalog, pinned: ['state', 'labels', 'annotations'], fields: [state, site, labels, annotations] };
const keyedDefinition = { ...definition, filters: keyedCatalog };
const context = 'item-owner/catalog-one/scope-one';
const sourceOf = (rows: readonly Item[], filtering: Partial<ListFilterSource<Item>['filtering']> = {}): ListFilterSource<Item> => ({
  rows, state: { kind: 'ready' }, complete: true, refreshing: false, refresh: async () => undefined,
  filtering: { contextKey: context, received: 'snapshot', enumeration: 'exhausted', access: 'readable', ...filtering },
});
const query = (text: string, ...clauses: AppliedListFilter['clauses']): AppliedListFilter => ({ version: 1, text, clauses });
type KeyClause = Extract<AppliedListFilter['clauses'][number], { readonly key: string }>;
const keyClause = (field: string, key: string, op: KeyClause['op'], values: readonly string[] = []): KeyClause => ({ field, key, op, values });
const remember = (applied: AppliedListFilter, prior?: unknown, declared = catalog) => {
  const kept = prepareListFilterMemory(prior, declared, context, applied);
  if (kept.kind !== 'ready') {
    throw new Error('Fixture query must fit');
  }

  return kept.value;
};

describe('list filter catalog', () => {
  it('admits exact choice and observed fields with explicit migration', () => {
    expect(isListFilterCatalog(catalog)).toBe(true);
  });

  it('admits frozen dense catalog arrays', () => {
    const fields = Object.freeze([{ ...state, options: Object.freeze([...state.options]) }, site]);
    expect(isListFilterCatalog({ ...catalog, fields, pinned: Object.freeze(['state']) })).toBe(true);
  });

  it('admits nonblank lookup aliases on both field variants', () => {
    const aliased: ListFilterCatalog<Item> = {
      ...catalog,
      fields: [{ ...state, aliases: ['Status', 'Health'] }, { ...site, aliases: ['Placement'] }],
    };
    expect(isListFilterCatalog(aliased)).toBe(true);
  });

  it('admits keyed fields and recommended pins without reading keys, values or policies', () => {
    const field = { ...labels, keys: vi.fn(labels.keys), read: vi.fn(labels.read), keyMode: vi.fn(labels.keyMode) };
    expect(isListFilterCatalog({ ...keyedCatalog, fields: [state, site, field, annotations] })).toBe(true);
    expect(field.keys).not.toHaveBeenCalled();
    expect(field.read).not.toHaveBeenCalled();
    expect(field.keyMode).not.toHaveBeenCalled();
  });

  it('admits plain descriptions and registered visuals on field and choice declarations', () => {
    const described: ListFilterCatalog<Item> = {
      ...keyedCatalog,
      fields: [
        { ...state, visual: { icon: 'activity', tone: 'blue' }, description: 'Filter by status.' },
        { ...site, description: 'Filter by site.' },
        { ...labels, visual: { icon: 'bookmark' } },
        { ...annotations, visual: { role: 'progress', queued: false } },
      ],
    };
    expect(isListFilterCatalog(described)).toBe(true);
  });

  it.each([
    ['a raw style string', { visual: 'color: red' }],
    ['a visual callback', { visual: () => ({ icon: 'box' }) }],
    ['an unregistered icon', { visual: { icon: 'unlisted-glyph' } }],
    ['an unregistered tone', { visual: { icon: 'box', tone: 'rebeccapurple' } }],
    ['an unregistered role', { visual: { role: 'constructor' } }],
    ['mixed visual variants', { visual: { icon: 'box', role: 'running' } }],
    ['a tone on a status role', { visual: { role: 'error', tone: 'red' } }],
    ['a queued flag on a non-progress role', { visual: { role: 'running', queued: false } }],
    ['a non-boolean queued flag', { visual: { role: 'progress', queued: 'yes' } }],
    ['an extra visual member', { visual: { icon: 'box', style: { color: 'red' } } }],
    // A plugin's filter carries no image: the host draws a plugin's mark by the rail's own rule, and an image a plugin named would be drawn as a plugin's mark, its own or another's.
    ['an image of the plugin\'s own icon route', { visual: { icon: 'box', image: '/_/plugins/atlas/icon?v=1' } }],
    ['an image of another plugin\'s icon route', { visual: { icon: 'box', image: '/_/plugins/borealis/icon?v=1' } }],
    ['an image path of the window', { visual: { icon: 'box', image: '/index.html' } }],
    ['an image with a tone', { visual: { icon: 'box', tone: 'teal', image: '/_/plugins/atlas/icon?v=1' } }],
    ['an image that is no text', { visual: { icon: 'box', image: 42 } }],
    ['an image on a status role', { visual: { role: 'error', image: '/_/plugins/atlas/icon' } }],
    ['an extra declaration member', { style: { color: 'red' } }],
    ['an HTML object instead of a text description', { description: { __html: '<b>description</b>' } }],
    ['a description callback', { description: () => 'Filter by site.' }],
    ['a blank description', { description: '  ' }],
  ] as const)('rejects %s on both fields and choices', (_name, metadata) => {
    expect(isListFilterCatalog({ fields: [{ ...site, ...metadata }] })).toBe(false);
    expect(isListFilterCatalog({
      fields: [{ ...state, options: [{ value: 'ready', label: 'Ready', ...metadata }] }],
    })).toBe(false);
  });

  it('does not invoke accessor metadata', () => {
    const visual = vi.fn(() => ({ icon: 'box' }));
    const tone = vi.fn(() => 'blue');
    const field = {
      ...site,
      get visual() {
        return visual();
      },
    };
    const tile = {
      icon: 'box',
      get tone() {
        return tone();
      },
    };
    expect(isListFilterCatalog({ fields: [field] })).toBe(false);
    expect(isListFilterCatalog({
      fields: [{ ...state, options: [{ value: 'ready', label: 'Ready', visual: tile }] }],
    })).toBe(false);
    expect(visual).not.toHaveBeenCalled();
    expect(tone).not.toHaveBeenCalled();
  });

  it.each(['id', 'label', 'kind', 'read'])('rejects an accessor for field %s without invoking it', member => {
    const get = vi.fn(() => {
      throw new Error('Field getter was invoked');
    });
    const field = Object.defineProperty({ ...site }, member, { get });
    expect(isListFilterCatalog({ fields: [field] })).toBe(false);
    expect(get).not.toHaveBeenCalled();
  });

  it('rejects hidden or accessor preset mappings before migration can read them', () => {
    const get = vi.fn(() => {
      throw new Error('Preset getter was invoked');
    });
    const mapping = { field: 'site', value: 'West' };
    for (const legacy of [
      Object.defineProperty({}, 'retired', { value: undefined }),
      Object.defineProperty({}, 'retired', { enumerable: true, get }),
      { retired: Object.defineProperty({ ...mapping }, 'field', { get }) },
      { retired: Object.defineProperty({ ...mapping }, 'value', { get }) },
      { [Symbol('retired')]: mapping },
    ]) {
      expect(isListFilterCatalog({ ...catalog, legacy })).toBe(false);
    }

    expect(get).not.toHaveBeenCalled();
  });

  it('rejects non-data choice arrays without running their iterator or reading an accessor slot', () => {
    const indexed = { value: 'ready', label: 'Ready' };
    const iterator = vi.fn(function* () {
      yield indexed;
    });
    const read = vi.fn(() => indexed);
    const decorated = Object.defineProperty([{ ...indexed, visual: { icon: 'unlisted-glyph' } }], Symbol.iterator, { value: iterator });
    const accessor = Object.defineProperty([indexed], 0, { get: read });
    class ChoiceArray extends Array<typeof indexed> {}
    for (const options of [decorated, accessor, new ChoiceArray(indexed), new Array<unknown>(1)]) {
      expect(isListFilterCatalog({ fields: [{ ...state, options }] })).toBe(false);
    }

    expect(iterator).not.toHaveBeenCalled();
    expect(read).not.toHaveBeenCalled();
  });

  it.each([
    ['a duplicate field ID', { ...catalog, fields: [state, { ...site, id: 'state' }] }],
    ['a duplicate choice value', { fields: [{ ...state, options: [{ value: 'ready', label: 'Ready' }, { value: 'ready', label: 'Other' }] }] }],
    ['a non-function reader', { fields: [{ ...site, read: 'metadata.site' }] }],
    ['an undeclared primary', { ...catalog, primary: 'missing' }],
    ['pins declared as plain text', { ...catalog, pinned: 'state' }],
    ['an undeclared pin', { ...catalog, pinned: ['missing'] }],
    ['a duplicate pin', { ...catalog, pinned: ['state', 'state'] }],
    ['a keyed field without a key reader', { fields: [{ ...labels, keys: null }] }],
    ['a keyed field without a policy', { fields: [{ ...labels, keyMode: 'values' }] }],
    ['a scalar migration to a keyed field', { ...keyedCatalog, legacy: { retired: { field: 'labels', value: 'unknown' } } }],
    ['a migration to an undeclared choice', { ...catalog, legacy: { retired: { field: 'state', value: 'unknown' } } }],
    ['an unsupported suggestion provider', { fields: [{ ...site, suggest: 'remote' }] }],
    ['aliases declared as plain text', { fields: [{ ...site, aliases: 'Placement' }] }],
    ['an array with a non-text alias', { fields: [{ ...state, aliases: ['Status', 5] }] }],
    ['an array with a blank alias', { fields: [{ ...site, aliases: ['  '] }] }],
    ['a different extra field member alongside aliases', { fields: [{ ...site, aliases: ['Placement'], operators: ['equals'] }] }],
  ])('rejects %s', (_label, candidate) => {
    expect(isListFilterCatalog(candidate)).toBe(false);
  });
});

describe('applied list filter', () => {
  it('matches literal folded text, ORs values within a field and ANDs fields without folding operands', () => {
    const rows = [
      { name: 'alpha x:y[1]', state: 'waiting', site: 'West' },
      { name: 'bravo x:y[1]', state: 'failed', site: 'West' },
      { name: 'charlie x:y[1]', state: 'failed', site: 'west' },
      { name: 'delta x:y[1]', state: 'ready', site: 'West' },
      { name: 'echo x:y1', state: 'waiting', site: 'West' },
    ];
    const plan = compileListFilter(definition, query(' X:Y[1] ', { field: 'state', values: ['failed', 'waiting'] }, { field: 'site', values: ['West'] }));
    const view = matchListFilter(sourceOf(rows), plan);
    expect(view.rows).toEqual([rows[0], rows[1]]);
    expect(view.rows[0]).toBe(rows[0]);
    expect(view.rows[1]).toBe(rows[1]);
  });

  it('keeps the source array for an empty query or one that matches every row', () => {
    const source = sourceOf([{ name: 'Alpha' }, { name: 'Bravo' }]);
    const searchText = vi.fn(definition.searchText);
    const declared = { ...definition, searchText };
    expect(matchListFilter(source, compileListFilter(declared, EMPTY_LIST_FILTER)).rows).toBe(source.rows);
    expect(searchText).not.toHaveBeenCalled();
    expect(matchListFilter(source, compileListFilter(declared, query('a'))).rows).toBe(source.rows);
  });

  it('combines exact operands within opaque key slots without enumerating keys', () => {
    const role = 'app.example/role';
    const read = vi.fn(labels.read);
    const keys = vi.fn(labels.keys);
    const field = { ...labels, read, keys };
    const declared = { ...keyedDefinition, filters: { fields: [state, field] } };
    const rows: readonly Item[] = [
      { name: 'Prod one', state: 'ready', labels: { ['__proto__']: '', [role]: 'Worker' } },
      { name: 'Prod two', state: 'ready', labels: { ['__proto__']: 'team', [role]: 'Worker' } },
      { name: 'Prod three', state: 'ready', labels: { ['__proto__']: 'team', [role]: 'worker' } },
      { name: 'Prod four', state: 'ready', labels: { [role]: 'Worker' } },
      { name: 'Test', state: 'ready', labels: { ['__proto__']: '', [role]: 'Worker' } },
    ];
    expect(matchListFilter(sourceOf(rows), compileListFilter(declared, EMPTY_LIST_FILTER)).rows).toBe(rows);
    expect(read).not.toHaveBeenCalled();
    const applied = query('prod', keyClause('labels', '__proto__', 'oneOf', ['', 'team']),
      keyClause('labels', role, 'oneOf', ['Worker']), { field: 'state', values: ['ready'] });
    expect(matchListFilter(sourceOf(rows), compileListFilter(declared, applied)).rows).toEqual(rows.slice(0, 2));
    expect(keys).not.toHaveBeenCalled();
  });

  it('proves existence and absence only from known evidence, including empty strings', () => {
    const name = 'app.example/role';
    const empty = { name: 'Empty', labels: { [name]: '' } };
    const knownPresent = { name: 'Known present', labels: { [name]: true as const } };
    const knownAbsent = { name: 'Known absent', labels: {} };
    const source = sourceOf([empty, knownPresent, knownAbsent, { name: 'Unknown', labels: null }]);
    for (const [op, values, matches] of [
      ['exists', [], [empty, knownPresent]],
      ['absent', [], [knownAbsent]],
      ['oneOf', [''], [empty]],
    ] as const) {
      const plan = compileListFilter(keyedDefinition, query('', keyClause('labels', name, op, values)));
      expect(matchListFilter(source, plan)).toEqual({ rows: matches, coverage: 'complete', unavailable: true });
    }

    const undisclosed = sourceOf([empty, knownPresent, knownAbsent]);
    const exact = compileListFilter(keyedDefinition, query('', keyClause('labels', name, 'oneOf', [''])));
    expect(matchListFilter(undisclosed, exact)).toMatchObject({ rows: [empty], unavailable: true });
  });

  it('does not read a compiled key whose policy no longer allows it', () => {
    const read = vi.fn(labels.read);
    let mode: 'values' | 'hidden' = 'values';
    const field = { ...labels, read, keyMode: () => mode };
    const declared = { ...keyedDefinition, filters: { fields: [field] } };
    const plan = compileListFilter(declared, query('', keyClause('labels', 'role', 'oneOf', ['Worker'])));
    mode = 'hidden';
    expect(matchListFilter(sourceOf([{ name: 'Prod', labels: { role: 'Worker' } }]), plan))
      .toMatchObject({ rows: [], fault: 'labels', faultKey: 'role' });
    expect(read).not.toHaveBeenCalled();
  });

  it('distinguishes known absence, a known empty value and relevant unavailable evidence', () => {
    const plan = compileListFilter(definition, query('', { field: 'site', values: [''] }, { field: 'state', values: ['ready'] }));
    const empty = { name: 'Reported empty', site: '', state: 'ready' };
    const rows = [empty, { name: 'Not reported', state: 'ready' }, { name: 'Excluded', site: null, state: 'failed' }];
    expect(matchListFilter(sourceOf(rows, { enumeration: 'unknown' }), plan)).toEqual({ rows: [empty], coverage: 'unknown', unavailable: false });
    expect(matchListFilter(sourceOf([...rows, { name: 'Withheld', site: null, state: 'ready' }]), plan))
      .toEqual({ rows: [empty], coverage: 'complete', unavailable: true });
  });

  it('withholds results if an active row reader throws after an earlier row matched', () => {
    const filters = { fields: [{ ...site, read: (row: Item) => {
      if (row.site === 'broken') {
        throw new Error('cannot project');
      }

      return row.site;
    } }] };
    const rows = [{ name: 'First', site: 'West' }, { name: 'Next', site: 'broken' }];
    const plan = compileListFilter({ ...definition, filters }, query('', { field: 'site', values: ['West'] }));
    expect(matchListFilter(sourceOf(rows), plan)).toMatchObject({ rows: [], fault: 'site' });
  });

  it.each(['denied', 'unavailable'] as const)('does not read retained %s rows', access => {
    const searchText = vi.fn(definition.searchText);
    const plan = compileListFilter({ ...definition, searchText }, query('first', { field: 'site', values: ['West'] }));
    const view = matchListFilter(sourceOf([{ name: 'First', site: 'West' }], { access }), plan);
    expect(view).toEqual({ rows: [], coverage: 'unknown', unavailable: false });
    expect(searchText).not.toHaveBeenCalled();
  });

  it('reads the last rows of a stale reply, so that the applied criteria hold on screen, and never calls them complete', () => {
    const searchText = vi.fn(definition.searchText);
    const plan = compileListFilter({ ...definition, searchText }, query('first', { field: 'site', values: ['West'] }));
    const rows = [{ name: 'First', site: 'West' }, { name: 'First east', site: 'East' }, { name: 'Other', site: 'West' }];
    const view = matchListFilter(sourceOf(rows, { access: 'stale', enumeration: 'exhausted' }), plan);
    expect(view).toEqual({ rows: [rows[0]], coverage: 'unknown', unavailable: false });
    expect(searchText).toHaveBeenCalled();
    // A current reply of the same rows, exhausted, is complete.
    expect(matchListFilter(sourceOf(rows, { enumeration: 'exhausted' }), plan).coverage).toBe('complete');
    // A stale reply that never held rows has none to read.
    expect(matchListFilter(sourceOf(rows, { access: 'stale', received: 'none' }), plan)).toEqual({ rows: [], coverage: 'unknown', unavailable: false });
  });

  it('never shows retained rows before the first authorized publication', () => {
    const view = matchListFilter(sourceOf([{ name: 'First' }], { received: 'none' }), compileListFilter(definition, EMPTY_LIST_FILTER));
    expect(view.rows).toEqual([]);
    expect(view.coverage).toBe('unknown');
  });
});

describe('list filter memory', () => {
  it('migrates only an explicit preset, leaving the old document untouched until a commit', () => {
    const kept = Object.freeze({ search: ' Alpha ', filter: 'needs-attention', sort: { column: 'name', direction: 'desc' }, scroll: { top: 80 } });
    const applied = query(' Alpha ', { field: 'state', values: ['failed'] });
    expect(restoreListFilterMemory(kept, catalog, context)).toEqual({ kind: 'ready', query: applied, legacy: true });
    expect(kept.filter).toBe('needs-attention');
    const written = remember(applied, kept);
    expect(written).toEqual({ sort: kept.sort, scroll: kept.scroll, listFilters: { ...applied, contextKey: context } });
    expect(restoreListFilterMemory(written, catalog, context)).toEqual({ kind: 'ready', query: applied });
  });

  it('marks literal legacy search for scope binding but not an empty view', () => {
    expect(restoreListFilterMemory({ search: ' x:y ' }, catalog, context))
      .toEqual({ kind: 'ready', query: query(' x:y '), legacy: true });
    expect(restoreListFilterMemory({ search: '', scroll: { top: 80 } }, catalog, context))
      .toEqual({ kind: 'ready', query: EMPTY_LIST_FILTER });
  });

  it.each(['failed', 'constructor'])('does not guess an unmapped legacy preset %s', filter => {
    expect(checkListFilterMemory({ filter })).toBe(true);
    expect(checkListFilterMemory({ filter }, catalog)).toBe(false);
    expect(restoreListFilterMemory({ filter }, catalog, context)).toEqual({ kind: 'unavailable', reason: 'incompatible' });
  });

  it('fails closed on rollback, removed fields, or changed authority without returning old operands', () => {
    const applied = query('Alpha', { field: 'site', values: ['Unobserved-West'] });
    const kept = remember(applied);
    expect(checkListFilterMemory(kept)).toBe(false);
    expect(checkListFilterMemory(kept, { fields: [state] })).toBe(false);
    expect(restoreListFilterMemory(kept, catalog, context)).toEqual({ kind: 'ready', query: applied });
    expect(restoreListFilterMemory(kept, catalog, 'different-authority')).toEqual({ kind: 'unavailable', reason: 'context' });
  });

  it('round-trips independent slots while keeping keyed state unavailable after rollback or rescope', () => {
    const applied = query('Prod', keyClause('labels', '__proto__', 'oneOf', ['']),
      keyClause('labels', 'app.example/key', 'absent'), keyClause('annotations', '__proto__', 'exists'));
    const scroll = { top: 80 };
    const kept: unknown = JSON.parse(JSON.stringify(remember(applied, { scroll }, keyedCatalog)));
    expect(checkListFilterMemory(kept, keyedCatalog)).toBe(true);
    expect(restoreListFilterMemory(kept, keyedCatalog, context)).toEqual({ kind: 'ready', query: applied });
    expect(checkListFilterMemory(kept)).toBe(false);
    expect(checkListFilterMemory(kept, { fields: [{ ...site, id: 'labels' }, annotations] })).toBe(false);
    expect(restoreListFilterMemory(kept, keyedCatalog, 'different-authority')).toEqual({ kind: 'unavailable', reason: 'context' });
    expect(clearListFilterMemory(kept)).toEqual({ kind: 'ready', value: { scroll } });
  });

  it('does not send prior-scope keys to owner policy during preflight or a mismatched restore', () => {
    const keyMode = vi.fn(labels.keyMode);
    const declared = { fields: [{ ...labels, keyMode }] };
    const saved = query('', keyClause('labels', 'scope-a.test/key', 'exists'));
    const kept = { listFilters: { ...saved, contextKey: context } };
    expect(checkListFilterMemory(kept, declared)).toBe(true);
    expect(restoreListFilterMemory(kept, declared, 'different-authority')).toEqual({ kind: 'unavailable', reason: 'context' });
    expect(keyMode).not.toHaveBeenCalled();
    expect(restoreListFilterMemory(kept, declared, context)).toEqual({ kind: 'ready', query: saved });
    expect(keyMode.mock.calls).toEqual([['scope-a.test/key']]);
  });

  it('does not accept or restore hidden, throwing or presence-only operands', () => {
    const field: KeyedField = { ...labels, keyMode: key => {
      if (key === 'broken.test/key') {
        throw new Error('policy unavailable');
      }

      return labels.keyMode(key);
    } };
    const declared = { ...keyedCatalog, fields: [state, site, field, annotations] };
    const priorQuery = query('', keyClause('annotations', 'opaque.test/key', 'exists'));
    const kept = remember(priorQuery, { scroll: { top: 80 } }, declared);
    for (const [clause, structurallyValid] of [
      [keyClause('labels', 'hidden.test/key', 'exists'), true],
      [keyClause('labels', 'broken.test/key', 'absent'), true],
      [keyClause('annotations', 'opaque.test/key', 'oneOf', ['private value']), true],
      [keyClause('annotations', 'opaque.test/key', 'exists', ['private value']), false],
      [keyClause('labels', 'public.test/key', 'oneOf'), false],
    ] as const) {
      const applied = query('', clause);
      expect(prepareListFilterMemory(kept, declared, context, applied)).toEqual({ kind: 'rejected', reason: 'invalid' });
      const persisted = { listFilters: { ...applied, contextKey: context } };
      expect(checkListFilterMemory(persisted, declared)).toBe(structurallyValid);
      expect(restoreListFilterMemory(persisted, declared, context)).toEqual({ kind: 'unavailable', reason: 'incompatible' });
    }

    expect(restoreListFilterMemory(kept, declared, context)).toEqual({ kind: 'ready', query: priorQuery });
  });

  it('keeps versioned text scoped and lets legacy pages resume after an explicit clear', () => {
    const prior = { search: 'old literal', scroll: { top: 80 } };
    expect(checkListFilterMemory(prior)).toBe(true);
    const applied = query(' x:y ');
    const kept = remember(applied, prior);
    expect(checkListFilterMemory(kept)).toBe(false);
    expect(checkListFilterMemory(kept, catalog)).toBe(true);
    expect(restoreListFilterMemory(kept, catalog, context)).toEqual({ kind: 'ready', query: applied });
    expect(restoreListFilterMemory(kept, catalog, 'different-authority')).toEqual({ kind: 'unavailable', reason: 'context' });
    expect(clearListFilterMemory(kept)).toEqual({ kind: 'ready', value: { scroll: prior.scroll } });
  });

  it.each([
    { version: 2, text: '', clauses: [] },
    { version: 1, text: '', clauses: [{ field: 'site', op: 'notOneOf', values: ['West'] }] },
    { version: 1, text: '', clauses: [{ field: 'state', values: ['Undeclared'] }] },
  ])('keeps malformed or incompatible structured state unavailable until an explicit clear', listFilters => {
    const kept = { search: 'previous', filter: 'needs-attention', scroll: { top: 80 }, listFilters: { ...listFilters, contextKey: context } };
    expect(restoreListFilterMemory(kept, catalog, context)).toEqual({ kind: 'unavailable', reason: 'incompatible' });
    expect(clearListFilterMemory(kept)).toEqual({ kind: 'ready', value: { scroll: kept.scroll } });
  });

  it('rejects duplicate clauses or members instead of rewriting their meaning', () => {
    const first = { field: 'site', values: ['West'] };
    for (const applied of [query('', first, first), query('', { field: 'site', values: ['West', 'West'] })]) {
      expect(prepareListFilterMemory(undefined, catalog, context, applied)).toEqual({ kind: 'rejected', reason: 'invalid' });
    }
  });

  it('rejects two operators for one slot and enforces storage limits on opaque keys', () => {
    const duplicate = query('', keyClause('labels', '__proto__', 'exists'), keyClause('labels', '__proto__', 'absent'));
    expect(prepareListFilterMemory(undefined, keyedCatalog, context, duplicate)).toEqual({ kind: 'rejected', reason: 'invalid' });
    for (const applied of [
      query('', ...Array.from({ length: 33 }, (_, index) => keyClause('labels', `key-${index}`, 'exists'))),
      query('', keyClause('labels', '界'.repeat(2800), 'exists')),
      query('', keyClause('labels', 'short', 'oneOf', ['界'.repeat(2800)])),
    ]) {
      expect(prepareListFilterMemory(undefined, keyedCatalog, context, applied)).toEqual({ kind: 'rejected', reason: 'limit' });
      expect(checkListFilterMemory({ listFilters: { ...applied, contextKey: context } }, keyedCatalog)).toBe(false);
    }
  });

  it('bounds text, clause count, set size and encoded member bytes even without tab memory', () => {
    const fields = Array.from({ length: 33 }, (_, index) => ({ ...site, id: `field-${index}` }));
    expect(prepareListFilterMemory(undefined, { fields }, context, query('', ...fields.map(field => ({ field: field.id, values: ['value'] })))))
      .toEqual({ kind: 'rejected', reason: 'limit' });
    for (const applied of [
      query('😀'.repeat(1025)),
      query('', { field: 'site', values: Array.from({ length: 33 }, (_, index) => `site-${index}`) }),
      query('', { field: 'site', values: ['界'.repeat(2800)] }),
    ]) {
      expect(prepareListFilterMemory(undefined, catalog, context, applied)).toEqual({ kind: 'rejected', reason: 'limit' });
    }
  });

  it('rejects a valid member that would exceed total tab bytes without replacing earlier filters or unrelated state', () => {
    const prior = query('old');
    const kept = remember(prior, { scroll: { top: 80 }, note: '界'.repeat(5400) });
    expect(prepareListFilterMemory(kept, catalog, context, query('new'.repeat(100)))).toEqual({ kind: 'rejected', reason: 'limit' });
    expect(restoreListFilterMemory(kept, catalog, context)).toEqual({ kind: 'ready', query: prior });
  });
});

describe('open filter options', () => {
  beforeEach(() => {
    vi.useFakeTimers(); 
  });
  afterEach(() => {
    vi.useRealTimers(); 
  });

  function options(source: ListFilterSource<Item>, applied: AppliedListFilter, field: ListFilterField<Item> | undefined, draft = '', key?: string, declared = keyedDefinition) {
    const onResult = vi.fn<(result: ListFilterOptions) => void>();
    startListFilterOptions({ source, plan: compileListFilter(declared, applied), contextKey: source.filtering.contextKey,
      field, draft, key, signal: new AbortController().signal, onResult });
    vi.runAllTimers();
    return onResult.mock.calls[0]?.[0];
  }

  it('keeps choice metadata and zero counts after applying text and other clauses, never its own', () => {
    const rows = [
      { name: 'alpha-one', state: 'ready', site: 'West' },
      { name: 'alpha-two', state: 'waiting', site: 'West' },
      { name: 'bravo', state: 'failed', site: 'West' },
      { name: 'alpha-three', state: 'failed', site: 'East' },
    ];
    const applied = query('alpha', { field: 'state', values: ['failed'] }, { field: 'site', values: ['West'] });
    const result = options(sourceOf(rows, { received: 'page', enumeration: 'partial' }), applied, state);
    expect(result).toEqual({ total: 2, partial: true, more: false, options: [
      { value: 'ready', label: 'Ready', count: 1, visual: { role: 'healthy' }, description: 'Ready to accept work.' },
      { value: 'waiting', label: 'Waiting', count: 1, visual: { role: 'progress', queued: true }, description: 'Waiting for work to begin.' },
      { value: 'failed', label: 'Failed', count: 0 },
    ] });
    expect(options(sourceOf([]), applied, state)).toMatchObject({ total: 0, partial: false, options: [
      { value: 'ready', count: 0, visual: { role: 'healthy' }, description: 'Ready to accept work.' },
      { value: 'waiting', count: 0, visual: { role: 'progress', queued: true }, description: 'Waiting for work to begin.' },
      { value: 'failed', count: 0 },
    ] });
  });

  it('does not assign a definitive zero when a relevant row has no projection', () => {
    const known = [{ name: 'Known missing' }];
    expect(options(sourceOf(known), EMPTY_LIST_FILTER, state)).toMatchObject({ total: 1, partial: false });
    expect(options(sourceOf([...known, { name: 'Withheld', state: null }]), EMPTY_LIST_FILTER, state)).toMatchObject({ total: 2, partial: true });
  });

  it('offers a reported empty string by an accessible label and pins the same exact operand after selection', () => {
    const empty = { value: '', label: '"" (empty string)' };
    const rows = [{ name: 'Reported empty', site: '' }, { name: 'Not reported' }, { name: 'Withheld', site: null }];
    expect(options(sourceOf(rows), EMPTY_LIST_FILTER, site, 'empty string')).toMatchObject({ options: [empty], partial: true });
    const applied = query('', { field: 'site', values: [empty.value] });
    expect(restoreListFilterMemory(remember(applied), catalog, context)).toEqual({ kind: 'ready', query: applied });
    expect(options(sourceOf([{ name: 'East', site: 'East' }]), applied, site, 'east')?.options)
      .toEqual([empty, { value: 'East', label: 'East' }]);
  });

  it('searches past the cap case-insensitively and pins checked values without changing their case', () => {
    const rows = Array.from({ length: 55 }, (_, index) => ({ name: `row-${index}`, site: `Site-${index}` }));
    const applied = query('', { field: 'site', values: ['No-Longer-Observed', 'Site-0'] });
    const opened = options(sourceOf(rows), applied, site);
    expect(opened?.more).toBe(true);
    expect(opened?.options).toHaveLength(52);
    expect(opened?.options.slice(0, 2).map(option => option.value)).toEqual(['No-Longer-Observed', 'Site-0']);
    const found = options(sourceOf(rows), applied, site, 'site-53');
    expect(found?.options.map(option => option.value)).toEqual(['No-Longer-Observed', 'Site-0', 'Site-53']);
    expect(found?.more).toBe(false);
  });

  it('suggests from the authorized source, not just the rows that pass the applied query', () => {
    const applied = query('alpha', { field: 'state', values: ['ready'] });
    const rows = [{ name: 'Alpha', state: 'ready', site: 'West' }, { name: 'Bravo', state: 'failed', site: 'East' }];
    expect(options(sourceOf(rows), applied, site, 'east')?.options).toEqual([{ value: 'East', label: 'East' }]);
  });

  it('only claims more options when another distinct matching value exists', () => {
    const rows = Array.from({ length: 75 }, (_, index) => ({ name: `row-${index}`, site: `Place-${index % 50}` }));
    expect(options(sourceOf(rows), EMPTY_LIST_FILTER, site)?.more).toBe(false);
    expect(options(sourceOf(rows), EMPTY_LIST_FILTER, site, 'missing')).toMatchObject({ options: [], more: false, partial: false });
  });

  it('discovers new keys only after applying text and every existing slot', () => {
    const field = { ...labels, read: vi.fn(labels.read), keys: vi.fn(labels.keys) };
    const declared = { ...keyedDefinition, filters: { fields: [state, field] } };
    const rows: readonly Item[] = [
      { name: 'Prod one', state: 'ready', labels: { ['__proto__']: '', 'public.test/key': 'Worker', 'hidden.test/key': 'secret' } },
      { name: 'Prod excluded', state: 'failed', labels: { 'wrong-state': '' } },
      { name: 'Test excluded', state: 'ready', labels: { 'wrong-text': '' } },
      { name: 'Prod wrong sibling', state: 'ready', labels: { selected: '', 'wrong-key': '' } },
      { name: 'Prod unknown', state: 'ready', labels: null },
    ];
    const applied = query('prod', { field: 'state', values: ['ready'] }, keyClause('labels', 'selected', 'absent'));
    expect(options(sourceOf(rows), applied, field, '', undefined, declared)).toEqual({
      options: ['selected', '__proto__', 'public.test/key'].map(value => ({ value, label: value })),
      partial: true, more: false,
    });
    expect(field.keys.mock.calls).toEqual([[rows[0]]]);
    expect(field.read.mock.calls).toEqual([[rows[0], 'selected'], [rows[3], 'selected'], [rows[4], 'selected']]);
  });

  it('naturally sorts metadata hints after applied keys and exact values regardless of row order', () => {
    const rows: readonly Item[] = [
      { name: 'One', labels: { zone: 'zone-10', 'label-10': '', 'Zulu-label': '' }, annotations: { 'annotation-10': '', 'Zulu-annotation': '' } },
      { name: 'Two', labels: { zone: 'zone-2', 'label-2': '', 'Alpha-label': '' }, annotations: { 'annotation-2': '', 'Alpha-annotation': '' } },
      { name: 'Three', labels: { zone: 'Zone-2', 'Label-2': '' }, annotations: { 'Annotation-2': '' } },
      { name: 'Four', labels: { zone: 'zone-02' }, annotations: {} },
      { name: 'Five', labels: { zone: '' }, annotations: {} },
      { name: 'Six', labels: { zone: ' ' }, annotations: {} },
      { name: 'Seven', labels: { zone: 'zone-1' }, annotations: {} },
    ];
    const labelKeys = query('', keyClause('labels', 'z-unseen', 'absent'), keyClause('labels', 'a-unseen', 'absent'));
    const annotationKeys = query('', keyClause('annotations', 'z-unseen', 'absent'), keyClause('annotations', 'a-unseen', 'absent'));
    const values = query('', keyClause('labels', 'zone', 'oneOf', ['zone-99', 'zone-1']));

    for (const order of [rows, [...rows].reverse()]) {
      const source = sourceOf(order);
      expect(options(source, labelKeys, labels)?.options.map(({ value }) => value))
        .toEqual(['z-unseen', 'a-unseen', 'Alpha-label', 'Label-2', 'label-2', 'label-10', 'zone', 'Zulu-label']);
      expect(options(source, annotationKeys, annotations)?.options.map(({ value }) => value))
        .toEqual(['z-unseen', 'a-unseen', 'Alpha-annotation', 'Annotation-2', 'annotation-2', 'annotation-10', 'Zulu-annotation']);
      expect(options(source, values, labels, '', 'zone')?.options.map(({ value }) => value))
        .toEqual(['zone-99', 'zone-1', '', ' ', 'Zone-2', 'zone-02', 'zone-2', 'zone-10']);
    }
  });

  it('suggests key values after other fields and sibling slots, excluding only the exact selected key', () => {
    const field = { ...labels, read: vi.fn(labels.read), keys: vi.fn(labels.keys) };
    const declared = { ...keyedDefinition, filters: { fields: [site, field] } };
    const rows = [
      { name: 'Alpha', site: 'West', labels: { tier: 'web', role: 'Worker' } },
      { name: 'Alpha empty', site: 'West', labels: { tier: 'web', role: '' } },
      { name: 'Alpha hidden value', site: 'West', labels: { tier: 'web', role: true as const } },
      { name: 'Alpha wrong sibling', site: 'West', labels: { tier: 'jobs', role: 'Excluded' } },
      { name: 'Alpha wrong field', site: 'East', labels: { tier: 'web', role: 'Excluded' } },
      { name: 'Bravo wrong text', site: 'West', labels: { tier: 'web', role: 'Excluded' } },
    ];
    const applied = query('alpha', { field: 'site', values: ['West'] },
      keyClause('labels', 'role', 'oneOf', ['Former']), keyClause('labels', 'tier', 'oneOf', ['web']));
    expect(options(sourceOf(rows), applied, field, '', 'role', declared)).toEqual({
      options: [{ value: 'Former', label: 'Former' }, { value: '', label: '"" (empty string)' }, { value: 'Worker', label: 'Worker' }],
      partial: true, more: false,
    });
    expect(field.read.mock.calls.filter(([, key]) => key === 'role')).toEqual(rows.slice(0, 3).map(row => [row, 'role']));
    expect(field.keys).not.toHaveBeenCalled();
  });

  it('identifies a broken opaque slot during matching, scoped suggestions and its own value scan', () => {
    const emptyKey = '';
    const field: KeyedField = { ...labels, read: (row, key) => {
      if (key === emptyKey) {
        throw new Error('cannot read empty key');
      }

      return labels.read(row, key);
    } };
    const declared = { ...keyedDefinition, filters: { fields: [field] } };
    const source = sourceOf([{ name: 'One', labels: { tenant: 'team', [emptyKey]: 'value' } }]);
    const applied = query('', keyClause('labels', 'tenant', 'exists'), keyClause('labels', emptyKey, 'oneOf', ['value']));
    const fault = { fault: 'labels', faultKey: emptyKey };
    expect(matchListFilter(source, compileListFilter(declared, applied))).toMatchObject({ rows: [], ...fault });
    const failure = { options: [], partial: true, more: false, ...fault };
    expect(options(source, applied, field, '', 'tenant', declared)).toEqual(failure);
    expect(options(source, applied, field, '', emptyKey, declared)).toEqual(failure);
  });

  it('offers presence-only names but never tries to project their values', () => {
    const field = { ...annotations, read: vi.fn(annotations.read) };
    const declared = { ...keyedDefinition, filters: { fields: [field] } };
    const name = 'opaque.test/payload';
    const row = {
      name: 'One',
      annotations: {
        get [name](): string {
          throw new Error('private payload');
        },
      },
    };
    expect(options(sourceOf([row]), EMPTY_LIST_FILTER, field, '', undefined, declared)?.options)
      .toEqual([{ value: name, label: name }]);
    expect(options(sourceOf([row]), EMPTY_LIST_FILTER, field, '', name, declared))
      .toEqual({ options: [], partial: true, more: false, fault: 'annotations', faultKey: name });
    expect(field.read).not.toHaveBeenCalled();
    const plan = compileListFilter(declared, query('', keyClause('annotations', name, 'exists')));
    expect(matchListFilter(sourceOf([row]), plan).rows).toEqual([row]);
  });

  it('keeps known names from a partial row even when the source is exhausted', () => {
    const field: KeyedField = { ...labels, keys: () => ({ names: new Set(['visible.test/key']), complete: false }) };
    const declared = { ...keyedDefinition, filters: { fields: [field] } };
    expect(options(sourceOf([{ name: 'Partial row' }]), EMPTY_LIST_FILTER, field, '', undefined, declared)).toEqual({
      options: [{ value: 'visible.test/key', label: 'visible.test/key' }], partial: true, more: false,
    });
  });

  it('discards tentative names and closes an iterator when extracting a name throws', () => {
    const next = vi.fn<() => IteratorResult<string, undefined>>()
      .mockReturnValueOnce({ done: false, value: 'known' })
      .mockReturnValueOnce({
        done: false,
        get value(): string {
          throw new Error('cannot read next key');
        },
      });
    const close = vi.fn(() => ({ done: true as const, value: undefined }));
    const field: KeyedField = {
      ...labels,
      keys: () => ({ names: { [Symbol.iterator]: () => ({ next, return: close }) }, complete: true }),
    };
    const declared = { ...keyedDefinition, filters: { fields: [field] } };
    expect(options(sourceOf([{ name: 'Broken row' }]), EMPTY_LIST_FILTER, field, '', undefined, declared))
      .toEqual({ options: [], partial: true, more: false, fault: 'labels' });
    expect(close).toHaveBeenCalledTimes(1);
  });

  it('closes the cursor at the hint cap and searches beyond it on a new request', () => {
    const names = Array.from({ length: 60 }, (_, index) => `Label-${59 - index}`);
    const close = vi.fn<() => void>();
    const field: KeyedField = {
      ...labels,
      keys: () => ({
        complete: true,
        names: (function* () {
          try {
            yield* names;
          } finally {
            close();
          }
        })(),
      }),
    };
    const declared = { ...keyedDefinition, filters: { fields: [field] } };
    const source = sourceOf([{ name: 'Many keys' }]);
    const result = options(source, EMPTY_LIST_FILTER, field, '', undefined, declared);
    expect(result?.more).toBe(true);
    expect(result?.options.map(({ value }) => value)).toEqual(names.slice(0, 50).reverse());
    expect(close).toHaveBeenCalledTimes(1);
    expect(options(source, EMPTY_LIST_FILTER, field, 'label-0', undefined, declared))
      .toEqual({ options: [{ value: 'Label-0', label: 'Label-0' }], partial: false, more: false });
  });

  it('drops names revoked during iterator cleanup, including the name behind the more indicator', () => {
    const publicKeys = Array.from({ length: 49 }, (_, index) => `public-${index}`);
    let closed = false;
    const field: KeyedField = { ...labels, keys: () => ({
      complete: true,
      names: (function* () {
        try {
          yield 'withdrawn';
          yield* publicKeys;
          yield 'overflow';
        } finally {
          closed = true;
        }
      })(),
    }), keyMode: key => !closed ? 'values' : key === 'withdrawn' || key === 'overflow' ? 'hidden' : 'presence' };
    const declared = { ...keyedDefinition, filters: { fields: [field] } };
    expect(options(sourceOf([{ name: 'Many keys' }]), EMPTY_LIST_FILTER, field, '', undefined, declared)).toEqual({
      options: publicKeys.map(value => ({ value, label: value })), partial: false, more: false,
    });
  });

  it.each(['scalar value', 'key name', 'key value'] as const)('only suggests a %s that fits a minimal saved query', role => {
    const contextKey = `${context}/"界"\\`;
    const key = 'role/"界"\\';
    const field = role === 'scalar value' ? site : labels;
    const clause = (operand: string) => role === 'scalar value' ? { field: field.id, values: [operand] }
      : role === 'key name' ? keyClause(field.id, operand, 'exists') : keyClause(field.id, key, 'oneOf', [operand]);
    const row = (operand: string): Item => role === 'scalar value' ? { name: operand, site: operand }
      : { name: operand, labels: role === 'key name' ? { [operand]: '' } : { [key]: operand } };
    const escaped = '界"\n';
    const available = 8 * 1024 - jsonBytes({ ...query('', clause(escaped)), contextKey });
    const fits = escaped + 'x'.repeat(available);
    const oversized = `${fits}x`;

    expect(prepareListFilterMemory(undefined, keyedCatalog, contextKey, query('', clause(fits))).kind).toBe('ready');
    expect(prepareListFilterMemory(undefined, keyedCatalog, contextKey, query('', clause(oversized))))
      .toEqual({ kind: 'rejected', reason: 'limit' });
    expect(options(sourceOf([row(oversized), row(fits)], { contextKey }), EMPTY_LIST_FILTER, field, '',
      role === 'key value' ? key : undefined)?.options.map(({ value }) => value)).toEqual([fits]);
  });

  it('schedules nothing when closed, not yet published, stale, or denied', () => {
    const read = vi.fn(site.read);
    const field = { ...site, read };
    const plan = compileListFilter({ ...definition, filters: { fields: [field] } }, EMPTY_LIST_FILTER);
    const retained = [{ name: 'Retained', site: 'Withheld' }];
    const onResult = vi.fn<(result: ListFilterOptions) => void>();
    const signal = new AbortController().signal;
    startListFilterOptions({ source: sourceOf(retained), plan, contextKey: context, field: undefined, draft: '', signal, onResult });
    for (const filtering of [{ received: 'none' }, { access: 'denied' }, { access: 'stale' }, { access: 'unavailable' }] as const) {
      startListFilterOptions({ source: sourceOf(retained, filtering), plan, contextKey: context, field, draft: 'Withheld', signal, onResult });
    }

    expect(vi.getTimerCount()).toBe(0);
    expect(read).not.toHaveBeenCalled();
    expect(onResult).not.toHaveBeenCalled();
  });

  it('yields between chunks and never publishes an aborted publication over its replacement', () => {
    const read = vi.fn(site.read);
    const field = { ...site, read };
    const plan = compileListFilter({ ...definition, filters: { fields: [field] } }, EMPTY_LIST_FILTER);
    const rows = Array.from({ length: 1000 }, (_, index) => ({ name: `row-${index}`, site: 'Old' }));
    const first = new AbortController();
    const onResult = vi.fn<(result: ListFilterOptions) => void>();
    startListFilterOptions({ source: sourceOf(rows), plan, contextKey: context, field, draft: '', signal: first.signal, onResult });
    vi.advanceTimersToNextTimer();
    const inspected = read.mock.calls.length;
    expect(inspected).toBeGreaterThan(0);
    expect(inspected).toBeLessThan(rows.length);
    expect(onResult).not.toHaveBeenCalled();
    first.abort();
    startListFilterOptions({ source: sourceOf([{ name: 'New', site: 'New' }]), plan, contextKey: context, field, draft: '', signal: new AbortController().signal, onResult });
    vi.runAllTimers();
    expect(read).toHaveBeenCalledTimes(inspected + 1);
    expect(onResult).toHaveBeenCalledTimes(1);
    expect(onResult).toHaveBeenCalledWith(expect.objectContaining({ options: [{ value: 'New', label: 'New' }] }));
  });

  it('yields while inspecting one huge map and never resumes it after cancellation', () => {
    const size = 1000;
    let index = 0;
    const next = vi.fn<() => IteratorResult<string, undefined>>(() => index < size
      ? { done: false, value: `key-${index++}` }
      : { done: true, value: undefined });
    const close = vi.fn(() => ({ done: true as const, value: undefined }));
    const names: Iterable<string> = { [Symbol.iterator]: () => ({ next, return: close }) };
    const field: KeyedField = {
      ...labels,
      keys: row => row.name === 'Old' ? { names, complete: true } : labels.keys(row),
      keyMode: key => key === 'New' ? 'values' : 'hidden',
    };
    const declared = { ...keyedDefinition, filters: { fields: [field] } };
    const plan = compileListFilter(declared, EMPTY_LIST_FILTER);
    const stale = new AbortController();
    const onResult = vi.fn<(result: ListFilterOptions) => void>();
    startListFilterOptions({ source: sourceOf([{ name: 'Old' }]), plan, contextKey: context, field, draft: '', signal: stale.signal, onResult });
    vi.advanceTimersToNextTimer();
    const inspected = next.mock.calls.length;
    expect(inspected).toBeGreaterThan(0);
    expect(inspected).toBeLessThan(size);
    expect(onResult).not.toHaveBeenCalled();
    stale.abort();
    expect(close).toHaveBeenCalledTimes(1);
    startListFilterOptions({ source: sourceOf([{ name: 'New', labels: { New: 'visible' } }]), plan, contextKey: context, field, draft: '', signal: new AbortController().signal, onResult });
    vi.runAllTimers();
    expect(next).toHaveBeenCalledTimes(inspected);
    expect(onResult).toHaveBeenCalledTimes(1);
    expect(onResult).toHaveBeenCalledWith({ options: [{ value: 'New', label: 'New' }], partial: false, more: false });
  });

  it('drops an unapplied name discovered before policy changes between chunks', () => {
    let hidden = false;
    const field: KeyedField = { ...labels, keyMode: key => hidden && key === 'role' ? 'hidden' : 'values' };
    const declared = { ...keyedDefinition, filters: { fields: [field] } };
    const source = sourceOf(Array.from({ length: 300 }, (_, index) => ({ name: `Row ${index}`, labels: { role: 'worker', public: 'yes' } })));
    const plan = compileListFilter(declared, EMPTY_LIST_FILTER);
    const onResult = vi.fn<(result: ListFilterOptions) => void>();
    startListFilterOptions({ source, plan, contextKey: context, field, draft: '', signal: new AbortController().signal, onResult });
    vi.advanceTimersToNextTimer();
    expect(onResult).not.toHaveBeenCalled();
    hidden = true;
    vi.runAllTimers();
    expect(onResult.mock.calls).toEqual([[{ options: [{ value: 'public', label: 'public' }], partial: false, more: false }]]);
  });

  it('withholds exact values when the final projection withdraws permission', () => {
    let valuesAllowed = true;
    const field: KeyedField = { ...labels, keyMode: () => valuesAllowed ? 'values' : 'presence', read: (row, key) => {
      valuesAllowed = false;
      return labels.read(row, key);
    } };
    const declared = { ...keyedDefinition, filters: { fields: [field] } };
    const source = sourceOf([{ name: 'One', labels: { role: 'worker' } }]);
    const applied = query('', keyClause('labels', 'role', 'exists'));
    expect(options(source, applied, field, '', 'role', declared))
      .toEqual({ options: [], partial: true, more: false, fault: 'labels', faultKey: 'role' });
  });

  it('withholds pending hints and identifies the active slot if its policy changes between chunks', () => {
    let mode: 'values' | 'hidden' = 'values';
    const field = { ...labels, keyMode: () => mode };
    const declared = { ...keyedDefinition, filters: { fields: [field] } };
    const source = sourceOf(Array.from({ length: 300 }, (_, index) => ({ name: `Row ${index}`, labels: { tenant: 'team', role: 'worker' } })));
    const plan = compileListFilter(declared, query('', keyClause('labels', 'tenant', 'exists')));
    const onResult = vi.fn<(result: ListFilterOptions) => void>();
    startListFilterOptions({ source, plan, contextKey: context, field, draft: '', signal: new AbortController().signal, onResult });
    vi.advanceTimersToNextTimer();
    expect(onResult).not.toHaveBeenCalled();
    mode = 'hidden';
    vi.runAllTimers();
    expect(onResult.mock.calls).toEqual([[{ options: [], partial: true, more: false, fault: 'labels', faultKey: 'tenant' }]]);
  });
});
