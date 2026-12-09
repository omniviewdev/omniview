import type { ListFilterCatalog, ListFilterField } from '../../page';
import { standingOf, type SlotRow } from './core/slots';
import type { Row } from './core/types';
import { FILTERS, SLOTS } from './core/words';

// How the list is searched and filtered: the fields of the filter bar, as the host's list page takes them (`ListFilterCatalog`), the same bar the plugins' resource lists have. A field is a question about a row: a closed choice where the answers are
// known (state, kind, use) and the values the rows hold where they are not (plugin, type). A reader answers `undefined` for a row the question does not apply to, which an applied filter leaves out.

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

const plugin: ListFilterField<Row> = {
  id: 'plugin',
  label: FILTERS.plugin.label,
  visual: { icon: 'puzzle', tone: 'teal' },
  kind: 'string',
  suggest: 'observed',
  read: (row) => row.pluginName,
};

const type: ListFilterField<Row> = {
  id: 'type',
  label: FILTERS.type.label,
  visual: { icon: 'key-round', tone: 'orange' },
  kind: 'string',
  suggest: 'observed',
  read: (row) => (row.typeWord !== '' ? row.typeWord : row.type !== '' ? row.type : undefined),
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
  read: (row) => (row.form === 'credential' ? (row.usedBy.length + row.readBy.length > 0 ? 'used' : 'unused') : undefined),
};

export const filters: ListFilterCatalog<Row> = { primary: 'state', pinned: ['state', 'kind', 'plugin'], fields: [state, kind, plugin, type, use] };

/** Everything a person can read in a row, in lower case: what the search looks in. Never a key of a connection, never anything a credential holds. */
export const searchTextOf = (row: Row): string =>
  [row.label, row.pluginName, row.typeWord, row.type, row.kindWord, row.face.word, row.id, ...row.usedBy.map((use_) => use_.name), ...row.readBy.map((reader) => reader.label), ...row.inputs.map((input) => input.label)].join(' ').toLowerCase();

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

const slotPlugin: ListFilterField<SlotRow> = {
  id: 'plugin',
  label: FILTERS.plugin.label,
  visual: { icon: 'puzzle', tone: 'teal' },
  kind: 'string',
  suggest: 'observed',
  read: (row) => row.pluginName,
};

const slotName: ListFilterField<SlotRow> = {
  id: 'slot',
  label: SLOTS.facts.slot,
  visual: { icon: 'plug', tone: 'blue' },
  kind: 'string',
  suggest: 'observed',
  read: (row) => (row.slot === '' ? undefined : row.slot),
};

export const slotFilters: ListFilterCatalog<SlotRow> = { primary: 'standing', pinned: ['standing', 'plugin'], fields: [standing, slotPlugin, slotName] };

/** Everything a person can read in a slot's row, in lower case: what the search looks in. Never the key of a connection. */
export const slotSearchTextOf = (row: SlotRow): string => [row.name, row.pluginName, row.slot, row.label, row.face.word].join(' ').toLowerCase();
