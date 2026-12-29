import type { ListFilterCatalog, ListFilterField } from '@omniviewdev/runtime/ui/pages/v1';
import { standingOf, type SlotRow } from './core/slots';
import type { Row } from './core/types';
import { FILTERS, SLOTS } from './core/words';
import { NO_MARK, visualOf, type PluginMark } from './marks';
import { compareText } from '../core/values';

// How the list is searched and filtered: the fields of the filter bar, as the host's list page takes them (`ListFilterCatalog`), the same bar the plugins' resource lists have. A field is a question about a row: a closed choice where the answers are
// known (state, kind, use) and the values the rows hold where they are not (type). A reader answers `undefined` for a row the question does not apply to, which an applied filter leaves out. The Plugin filter is a closed choice of the plugins the rows
// are of, each drawn with its mark (`marks.tsx`), so it is made of the rows: `filtersOf` and `slotFiltersOf`.

const STATE_ROLES: readonly string[] = ['healthy', 'progress', 'attention', 'error', 'stopped'];

const state: ListFilterField<Row> = {
  id: 'state',
  label: FILTERS.state.label,
  visual: { icon: 'activity', tone: 'purple' },
  kind: 'choice',
  options: [
    { value: 'healthy', label: FILTERS.state.healthy, visual: { role: 'healthy' } },
    { value: 'progress', label: FILTERS.state.progress, visual: { role: 'progress' } },
    { value: 'attention', label: FILTERS.state.attention, visual: { role: 'attention' } },
    { value: 'error', label: FILTERS.state.error, visual: { role: 'error' } },
    { value: 'stopped', label: FILTERS.state.stopped, visual: { role: 'stopped' } },
  ],
  read: (row) => (STATE_ROLES.includes(row.face.role) ? row.face.role : undefined),
};

const kind: ListFilterField<Row> = {
  id: 'kind',
  label: FILTERS.kind.label,
  visual: { icon: 'layers', tone: 'blue' },
  kind: 'choice',
  options: [
    { value: 'entered', label: FILTERS.kind.entered },
    { value: 'issued', label: FILTERS.kind.issued },
  ],
  read: (row) => (row.kind === 'stored' ? 'entered' : row.kind === 'issued' ? 'issued' : undefined),
};

/** A plugin the rows are of, with the mark the rail draws for it: one option of the Plugin filter. */
export type PluginChoice = { readonly name: string; readonly mark: PluginMark };

/** The plugins the rows are of, once each by the name a row says, in the order of their names, each with the mark of the first plugin of that name. */
export function pluginChoicesOf(
  rows: ReadonlyArray<{ readonly plugin: string; readonly pluginName: string }>,
  marks: ReadonlyMap<string, PluginMark>,
): readonly PluginChoice[] {
  const byName = new Map<string, PluginChoice>();
  for (const row of rows) {
    if (row.pluginName !== '' && !byName.has(row.pluginName)) {
      byName.set(row.pluginName, { name: row.pluginName, mark: marks.get(row.plugin) ?? NO_MARK });
    }
  }

  return [...byName.values()].sort((a, b) => compareText(a.name, b.name));
}

/**
 * The Plugin filter: one option for each plugin the rows are of, by the name a row says (which is what a saved filter holds), drawn with the plugin's mark. Until a row is there (the list is loading) there is no option to offer, and a choice with
 * none is not a field: the filter takes the values the rows hold, as it did.
 */
function pluginField<TRow extends { readonly pluginName: string }>(
  plugins: readonly PluginChoice[],
): ListFilterField<TRow> {
  const base = {
    id: 'plugin',
    label: FILTERS.plugin.label,
    visual: { icon: 'puzzle', tone: 'teal' },
  } as const;
  return plugins.length === 0
    ? { ...base, kind: 'string', suggest: 'observed', read: (row) => row.pluginName }
    : {
        ...base,
        kind: 'choice',
        options: plugins.map(({ name, mark }) => ({
          value: name,
          label: name,
          visual: visualOf(mark),
        })),
        read: (row) => row.pluginName,
      };
}

const type: ListFilterField<Row> = {
  id: 'type',
  label: FILTERS.type.label,
  visual: { icon: 'key-round', tone: 'orange' },
  kind: 'string',
  suggest: 'observed',
  read: (row) => (row.typeWord !== '' ? row.typeWord : undefined),
};

const use: ListFilterField<Row> = {
  id: 'use',
  label: FILTERS.use.label,
  visual: { icon: 'network', tone: 'green' },
  kind: 'choice',
  options: [
    { value: 'used', label: FILTERS.use.used },
    { value: 'unused', label: FILTERS.use.unused },
  ],
  read: (row) =>
    row.form === 'credential'
      ? row.usedBy.length + row.readBy.length > 0
        ? 'used'
        : 'unused'
      : undefined,
};

/** The catalog made for the plugins it was last made for, again while they are the same: the list page keeps what a person chose against the catalog it is given, so the same plugins give the same catalog, not an equal one. */
function memoOf<TRow>(
  make: (plugins: readonly PluginChoice[]) => ListFilterCatalog<TRow>,
): (plugins: readonly PluginChoice[]) => ListFilterCatalog<TRow> {
  let last: { readonly signature: string; readonly catalog: ListFilterCatalog<TRow> } | undefined;
  return (plugins) => {
    const signature = JSON.stringify(plugins);
    if (last?.signature !== signature) {
      last = { signature, catalog: make(plugins) };
    }

    return last.catalog;
  };
}

export const filtersOf = memoOf<Row>((plugins) => ({
  primary: 'state',
  pinned: ['state', 'kind', 'plugin'],
  fields: [state, kind, pluginField<Row>(plugins), type, use],
}));

/** Everything a person can read in a row, in lower case: what the search looks in. Never a key of a connection, never anything a credential holds. */
export const searchTextOf = (row: Row): string =>
  [
    row.label,
    row.pluginName,
    row.typeWord,
    row.type,
    row.kindWord,
    row.face.word,
    row.id,
    ...row.usedBy.map((use_) => use_.name),
    ...row.readBy.map((reader) => reader.label),
    ...row.inputs.map((input) => input.label),
  ]
    .join(' ')
    .toLowerCase();

// The connections' list: where a slot stands is the question a person comes with (which slots need a credential, which are in trouble), then which plugin and which slot.

const standing: ListFilterField<SlotRow> = {
  id: 'standing',
  label: SLOTS.filter.label,
  visual: { icon: 'activity', tone: 'purple' },
  kind: 'choice',
  options: [
    { value: 'needs-binding', label: SLOTS.filter.needs, visual: { role: 'stopped' } },
    { value: 'problem', label: SLOTS.filter.problem, visual: { role: 'attention' } },
    { value: 'ready', label: SLOTS.filter.ready, visual: { role: 'healthy' } },
  ],
  read: (row) => standingOf(row),
};

const slotName: ListFilterField<SlotRow> = {
  id: 'slot',
  label: SLOTS.facts.slot,
  visual: { icon: 'plug', tone: 'blue' },
  kind: 'string',
  suggest: 'observed',
  read: (row) => (row.slot === '' ? undefined : row.slotTitle),
};

export const slotFiltersOf = memoOf<SlotRow>((plugins) => ({
  primary: 'standing',
  pinned: ['standing', 'plugin'],
  fields: [standing, pluginField<SlotRow>(plugins), slotName],
}));

/** Everything a person can read in a slot's row, in lower case: what the search looks in. Never the key of a connection. */
export const slotSearchTextOf = (row: SlotRow): string =>
  [row.name, row.pluginName, row.slot, row.slotTitle, row.label, row.face.word]
    .join(' ')
    .toLowerCase();
