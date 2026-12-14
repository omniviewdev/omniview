import { describe, expect, it, vi } from 'vitest';
import type { ListFilterCatalog, ListFilterField } from '@omniviewdev/runtime/ui/pages/v1';
import { isListFilterCatalog } from './listFilterCatalog.js';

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
