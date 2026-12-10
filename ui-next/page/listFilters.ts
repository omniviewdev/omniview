import { isIconName, type FacetVisual, type StatusRole } from '@omniviewdev/kit';
import { isTone } from '../shell/core/palette/types';
import { fitsUtf8, isPlainObject, jsonBytes } from '../shell/core/tabs/json';
import { LIMITS } from '../shell/core/tabs/types';
import type { ListFilterCatalog, ListFilterDefinition, ListFilterField, ListFilterSource } from './definition';
import { keptSearch, SEARCH_KEPT_MAX } from './kept';
import { normalizeSearch } from './view';

const FILTER_MEMBER = 'listFilters';
const MEMBER_MAX_BYTES = 8 * 1024;
const MAX_CLAUSES = 32;
const MAX_CHOICES = 32;
const MAX_HINTS = 50;
const WORK_PER_TURN = 256;
const EMPTY: readonly never[] = Object.freeze([]);

type FilterInput<TRow> = Pick<ListFilterSource<TRow>, 'rows' | 'filtering'>;
type ChoiceField<TRow> = Extract<ListFilterField<TRow>, { readonly kind: 'choice' }>;
type KeyedField<TRow> = Extract<ListFilterField<TRow>, { readonly kind: 'keyed' }>;
type ScalarField<TRow> = Extract<ListFilterField<TRow>, { readonly kind: 'choice' | 'string' }>;
type KeyMode = ReturnType<KeyedField<never>['keyMode']>;
type KeyOperator = 'exists' | 'absent' | 'oneOf';

type AppliedClause =
  | { readonly field: string; readonly values: readonly string[] }
  | { readonly field: string; readonly key: string; readonly op: KeyOperator; readonly values: readonly string[] };

export type AppliedListFilter = {
  readonly version: 1;
  readonly text: string;
  /** AND across slots; OR across exact values within a slot. */
  readonly clauses: readonly AppliedClause[];
};

export const EMPTY_LIST_FILTER: AppliedListFilter = Object.freeze({ version: 1, text: '', clauses: EMPTY });

/** Display an exact operand without changing what the filter matches. */
export function listFilterValueLabel<TRow>(field: ListFilterField<TRow>, value: string): string {
  if (field.kind === 'choice') {
    return field.options.find(option => option.value === value)?.label ?? value;
  }

  if (field.kind === 'provider-choice') {
    const option = field.options.find(candidate => candidate.value === value);
    if (option !== undefined) {
      return option.label;
    }
  }

  if (value === '') {
    return '"" (empty string)';
  }

  // Quoted names reserve their own prefix. Escape whitespace that an accessible name would collapse or trim.
  return value.startsWith('"') || /^\s|\s$| {2}|[^\S ]/u.test(value)
    ? JSON.stringify(value).replace(/\s/gu, (space) => `\\u${space.charCodeAt(0).toString(16).padStart(4, '0')}`)
    : value;
}

const isText = (value: unknown): value is string => typeof value === 'string' && value.trim() !== '';
const hasMembers = (value: Record<string, unknown>, ...members: string[]): boolean =>
  Object.keys(value).length === members.length && members.every(member => Object.hasOwn(value, member));

// A JSON string adds two quotes and uses at most six bytes per UTF-16 unit.
function fitsOperand(value: string, maxBytes = MEMBER_MAX_BYTES): boolean {
  return value.length * 6 + 2 <= maxBytes ||
    (value.length + 2 <= maxBytes && fitsUtf8(JSON.stringify(value), maxBytes));
}

function keyModeFor<TRow>(field: KeyedField<TRow>, key: string): KeyMode | undefined {
  try {
    const mode = field.keyMode(key);
    return mode === 'hidden' || mode === 'presence' || mode === 'values' ? mode : undefined;
  } catch {
    return undefined;
  }
}

function isKeyOperator(op: unknown): op is KeyOperator {
  return op === 'exists' || op === 'absent' || op === 'oneOf';
}

function allowsKeyOperator(mode: KeyMode | undefined, op: KeyOperator): boolean {
  return mode === 'values' || (mode === 'presence' && op !== 'oneOf');
}

const facetStatusRoles = {
  healthy: true, running: true, progress: true, attention: true, error: true, stopped: true, info: true,
} satisfies Record<StatusRole, true>;

function hasDataMember(value: Record<string, unknown> | readonly unknown[], member: PropertyKey): boolean {
  const descriptor = Object.getOwnPropertyDescriptor(value, member);
  return descriptor?.enumerable === true && Object.hasOwn(descriptor, 'value');
}

function hasDataMembers(value: Record<string, unknown>, members: readonly string[]): boolean {
  return Reflect.ownKeys(value).length === members.length && members.every(member => hasDataMember(value, member));
}

/** Admission and later array operations must see the same indexed data. */
function isDataArray(value: unknown): value is readonly unknown[] {
  if (!Array.isArray(value) || Object.getPrototypeOf(value) !== Array.prototype ||
      Reflect.ownKeys(value).length !== value.length + 1) {
    return false;
  }

  for (let index = 0; index < value.length; index++) {
    if (!hasDataMember(value, index)) {
      return false;
    }
  }

  return true;
}

function isFacetVisual(value: unknown): value is FacetVisual {
  if (!isPlainObject(value)) {
    return false;
  }

  // A plugin's filter carries no `image`: the host draws a plugin's mark by the rail's own rule (the image the host serves for it), and an image that a plugin named would be drawn as a plugin's mark, its own or another's.
  if (Object.hasOwn(value, 'icon')) {
    const tinted = Object.hasOwn(value, 'tone');
    return hasDataMembers(value, tinted ? ['icon', 'tone'] : ['icon']) &&
      typeof value.icon === 'string' && isIconName(value.icon) &&
      (!tinted || value.tone === undefined || isTone(value.tone));
  }

  const queued = Object.hasOwn(value, 'queued');
  return hasDataMembers(value, queued ? ['role', 'queued'] : ['role']) &&
    typeof value.role === 'string' && Object.hasOwn(facetStatusRoles, value.role) &&
    (!queued || value.queued === undefined || (value.role === 'progress' && typeof value.queued === 'boolean'));
}

function hasFacetMembers(value: Record<string, unknown>, ...members: string[]): boolean {
  const described = Object.hasOwn(value, 'description');
  const illustrated = Object.hasOwn(value, 'visual');
  if (described) {
    members.push('description');
  }

  if (illustrated) {
    members.push('visual');
  }

  return hasDataMembers(value, members) &&
    (!described || value.description === undefined || isText(value.description)) &&
    (!illustrated || value.visual === undefined || isFacetVisual(value.visual));
}

/** Inspect only the static declaration. Admission never invokes a row reader. */
export function isListFilterCatalog(value: unknown): boolean {
  if (!isPlainObject(value)) {
    return false;
  }

  const catalogMembers = ['fields'];
  for (const member of ['primary', 'pinned', 'legacy']) {
    if (Object.hasOwn(value, member)) {
      catalogMembers.push(member);
    }
  }

  if (!hasDataMembers(value, catalogMembers) || !isDataArray(value.fields)) {
    return false;
  }

  const domains = new Map<string, ReadonlySet<string> | 'string' | 'keyed'>();
  let providerField: string | undefined;
  for (const field of value.fields) {
    if (!isPlainObject(field) || !hasDataMember(field, 'kind')) {
      return false;
    }

    const provider = field.kind === 'provider-choice';
    const members = field.kind === 'string' ? ['suggest'] : field.kind === 'choice' || provider ? ['options'] :
      field.kind === 'keyed' ? ['keys', 'keyMode'] : undefined;
    if (members === undefined) {
      return false;
    }

    const hasAliases = Object.hasOwn(field, 'aliases');
    if (hasAliases) {
      members.push('aliases');
    }

    if (!provider) {
      members.push('read');
    }

    if (!hasFacetMembers(field, 'id', 'label', 'kind', ...members) ||
        !isText(field.id) || !isText(field.label) || (!provider && typeof field.read !== 'function') || domains.has(field.id)) {
      return false;
    }

    if (hasAliases && (!isDataArray(field.aliases) || !field.aliases.every(isText))) {
      return false;
    }

    if (provider) {
      if (providerField !== undefined) {
        return false;
      }

      providerField = field.id;
    }

    if (field.kind === 'keyed') {
      if (typeof field.keys !== 'function' || typeof field.keyMode !== 'function') {
        return false;
      }

      domains.set(field.id, 'keyed');
    } else if (field.kind === 'string') {
      if (field.suggest !== 'observed') {
        return false;
      }

      domains.set(field.id, 'string');
    } else {
      // A provider field may leave every bucket label to the admitted response.
      if (!isDataArray(field.options) || (!provider && field.options.length === 0)) {
        return false;
      }

      const choices = new Set<string>();
      for (const option of field.options) {
        if (!isPlainObject(option) || !hasFacetMembers(option, 'value', 'label') || !isText(option.value) || !isText(option.label) || choices.has(option.value)) {
          return false;
        }

        choices.add(option.value);
      }

      domains.set(field.id, choices);
    }
  }

  if (value.primary !== undefined && (!isText(value.primary) || !domains.has(value.primary))) {
    return false;
  }

  if (value.pinned !== undefined) {
    if (!isDataArray(value.pinned)) {
      return false;
    }

    const pins = new Set<string>();
    for (const id of value.pinned) {
      if (typeof id !== 'string' || !domains.has(id) || pins.has(id)) {
        return false;
      }

      pins.add(id);
    }
  }

  if (value.legacy !== undefined) {
    if (!isPlainObject(value.legacy)) {
      return false;
    }

    const mappingMembers = ['field', 'value'];
    for (const id of Reflect.ownKeys(value.legacy)) {
      if (!isText(id) || !hasDataMember(value.legacy, id)) {
        return false;
      }

      const mapping = value.legacy[id];
      if (!isPlainObject(mapping) || !hasDataMembers(mapping, mappingMembers) ||
          typeof mapping.field !== 'string' || typeof mapping.value !== 'string') {
        return false;
      }

      const domain = domains.get(mapping.field);
      if (domain === undefined || mapping.field === providerField || domain === 'keyed' || (domain !== 'string' && !domain.has(mapping.value))) {
        return false;
      }
    }
  }

  return true;
}

type ScopedFilterRecord = Record<string, unknown> & { readonly contextKey: string };
type StoredListFilter = AppliedListFilter & { readonly contextKey: string };
type MemoryProblem = 'invalid' | 'limit';
type Restored =
  // A migrated, nonempty query is not bound in storage yet. The host binds it to its first readable context in memory.
  | { readonly kind: 'ready'; readonly query: AppliedListFilter; readonly legacy?: true }
  | { readonly kind: 'unavailable'; readonly reason: 'incompatible' | 'context' };
export type ListFilterMemoryChange = { readonly kind: 'ready'; readonly value: unknown } | { readonly kind: 'rejected'; readonly reason: MemoryProblem };
const INCOMPATIBLE = { kind: 'unavailable', reason: 'incompatible' } as const;

function scopedQuery(query: AppliedListFilter, contextKey: string): StoredListFilter {
  return { ...query, contextKey };
}

function queryShapeProblem<TRow>(query: Record<string, unknown>, catalog: ListFilterCatalog<TRow>, contextKey: string): MemoryProblem | undefined {
  if (query.version !== 1 || typeof query.text !== 'string' || !Array.isArray(query.clauses)) {
    return 'invalid';
  }

  if (query.text.length > SEARCH_KEPT_MAX || query.clauses.length > MAX_CLAUSES) {
    return 'limit';
  }

  // Bound work before encoding. Each UTF-16 unit costs at least one JSON byte.
  let size = contextKey.length + query.text.length;
  if (size > MEMBER_MAX_BYTES) {
    return 'limit';
  }

  if (query.clauses.length === 0) {
    return undefined;
  }

  const seen = new Map<string, Set<string> | null>();
  for (const clause of query.clauses as readonly unknown[]) {
    if (!isPlainObject(clause) || typeof clause.field !== 'string' || !Array.isArray(clause.values)) {
      return 'invalid';
    }

    if (clause.values.length > MAX_CHOICES) {
      return 'limit';
    }

    size += clause.field.length;
    if (size > MEMBER_MAX_BYTES) {
      return 'limit';
    }

    const field = catalog.fields.find(field => field.id === clause.field);
    if (field === undefined || field.kind === 'provider-choice') {
      return 'invalid';
    }

    const prior = seen.get(field.id);
    if (field.kind === 'keyed') {
      if (!hasMembers(clause, 'field', 'key', 'op', 'values') || typeof clause.key !== 'string' || !isKeyOperator(clause.op) ||
          (clause.op === 'oneOf') !== (clause.values.length > 0)) {
        return 'invalid';
      }

      size += clause.key.length;
      if (size > MEMBER_MAX_BYTES) {
        return 'limit';
      }

      if (prior === null || prior?.has(clause.key) === true) {
        return 'invalid';
      }

      if (prior === undefined) {
        seen.set(field.id, new Set([clause.key]));
      } else {
        prior.add(clause.key);
      }
    } else {
      if (!hasMembers(clause, 'field', 'values') || clause.values.length === 0 || prior !== undefined) {
        return 'invalid';
      }

      seen.set(field.id, null);
    }

    if (clause.values.length === 0) {
      continue;
    }

    const seenValues = clause.values.length > 1 ? new Set<string>() : undefined;
    for (const value of clause.values as readonly unknown[]) {
      if (typeof value !== 'string') {
        return 'invalid';
      }

      size += value.length;
      if (size > MEMBER_MAX_BYTES) {
        return 'limit';
      }

      if (seenValues?.has(value) === true || (field.kind === 'choice' && !field.options.some(option => option.value === value))) {
        return 'invalid';
      }

      seenValues?.add(value);
    }
  }

  return undefined;
}

function isScopedFilterRecord(value: unknown): value is ScopedFilterRecord {
  return isPlainObject(value) && hasMembers(value, 'version', 'text', 'clauses', 'contextKey') &&
    typeof value.contextKey === 'string' && value.contextKey !== '';
}

function storedFilter<TRow>(value: ScopedFilterRecord, catalog: ListFilterCatalog<TRow>): StoredListFilter | undefined {
  if (queryShapeProblem(value, catalog, value.contextKey) !== undefined || !fitsUtf8(JSON.stringify(value), MEMBER_MAX_BYTES)) {
    return undefined;
  }

  return value as StoredListFilter;
}

/** The owner may only see keys from a query already bound to the current scope. */
function keyPoliciesAllow<TRow>(query: AppliedListFilter, catalog: ListFilterCatalog<TRow>): boolean {
  for (const clause of query.clauses) {
    if ('key' in clause) {
      const field = catalog.fields.find(candidate => candidate.id === clause.field);
      if (field?.kind !== 'keyed' || !allowsKeyOperator(keyModeFor(field, clause.key), clause.op)) {
        return false;
      }
    }
  }

  return true;
}

function legacyQuery<TRow>(kept: Record<string, unknown>, catalog: ListFilterCatalog<TRow>, contextKey = ''): AppliedListFilter | undefined {
  const text = Object.hasOwn(kept, 'search') ? keptSearch(kept) : '';
  const preset = Object.hasOwn(kept, 'filter') ? kept.filter : undefined;
  let clauses: AppliedListFilter['clauses'] = EMPTY;
  if (preset !== undefined && preset !== null) {
    const migration = catalog.legacy;
    if (typeof preset !== 'string' || migration === undefined || !Object.hasOwn(migration, preset)) {
      return undefined;
    }

    const mapped = migration[preset];
    clauses = [{ field: mapped.field, values: [mapped.value] }];
  }

  if (text === '' && clauses.length === 0) {
    return EMPTY_LIST_FILTER;
  }

  const query: AppliedListFilter = { version: 1, text, clauses };
  return queryShapeProblem(query, catalog, contextKey) === undefined && fitsUtf8(JSON.stringify(scopedQuery(query, contextKey)), MEMBER_MAX_BYTES) ? query : undefined;
}

/** Gate both list kinds before their data hook runs, without asking owner code about saved keys. */
export function checkListFilterMemory<TRow>(kept: unknown, catalog?: ListFilterCatalog<TRow>): boolean {
  if (!isPlainObject(kept)) {
    return true;
  }

  const versioned = Object.hasOwn(kept, FILTER_MEMBER);
  // Legacy lists cannot verify the authority bound to a versioned member, even for text alone.
  if (catalog === undefined) {
    return !versioned;
  }

  if (!versioned) {
    return legacyQuery(kept, catalog) !== undefined;
  }

  const stored = kept[FILTER_MEMBER];
  return isScopedFilterRecord(stored) && storedFilter(stored, catalog) !== undefined;
}

/** Return accepted state without writing. Never return a previous context's values. */
export function restoreListFilterMemory<TRow>(kept: unknown, catalog: ListFilterCatalog<TRow>, contextKey: string): Restored {
  if (!isPlainObject(kept)) {
    return { kind: 'ready', query: EMPTY_LIST_FILTER };
  }

  if (!Object.hasOwn(kept, FILTER_MEMBER)) {
    const query = legacyQuery(kept, catalog, contextKey);
    if (query === undefined) {
      return INCOMPATIBLE;
    }

    return query === EMPTY_LIST_FILTER ? { kind: 'ready', query } : { kind: 'ready', query, legacy: true };
  }

  const saved = kept[FILTER_MEMBER];
  if (!isScopedFilterRecord(saved)) {
    return INCOMPATIBLE;
  }

  if (saved.contextKey !== contextKey) {
    return { kind: 'unavailable', reason: 'context' };
  }

  const stored = storedFilter(saved, catalog);
  if (stored === undefined || !keyPoliciesAllow(stored, catalog)) {
    return INCOMPATIBLE;
  }

  return { kind: 'ready', query: { version: 1, text: stored.text, clauses: stored.clauses } };
}

function withFilterMemory(kept: unknown, stored?: StoredListFilter): Record<string, unknown> | null {
  const next = isPlainObject(kept) ? { ...kept } : {};
  delete next.listFilters;
  delete next.search;
  delete next.filter;
  if (stored !== undefined) {
    next[FILTER_MEMBER] = stored;
  }

  return Object.keys(next).length === 0 ? null : next;
}

function boundedChange(value: Record<string, unknown> | null): ListFilterMemoryChange {
  try {
    return value !== null && !fitsUtf8(JSON.stringify(value), LIMITS.pageStateBytes)
      ? { kind: 'rejected', reason: 'limit' }
      : { kind: 'ready', value };
  } catch {
    // PageMemory normally contains plain JSON. A custom memory can still supply a value we cannot persist atomically.
    return { kind: 'rejected', reason: 'invalid' };
  }
}

/** Validate the complete replacement before callers change either PageMemory or their applied query. */
export function prepareListFilterMemory<TRow>(kept: unknown, catalog: ListFilterCatalog<TRow>, contextKey: string, query: AppliedListFilter): ListFilterMemoryChange {
  if (typeof contextKey !== 'string' || contextKey === '' || !isPlainObject(query) || !hasMembers(query, 'version', 'text', 'clauses')) {
    return { kind: 'rejected', reason: 'invalid' };
  }

  const problem = queryShapeProblem(query, catalog, contextKey);
  if (problem !== undefined) {
    return { kind: 'rejected', reason: problem };
  }

  if (query.text === '' && query.clauses.length === 0) {
    return clearListFilterMemory(kept);
  }

  if (!keyPoliciesAllow(query, catalog)) {
    return { kind: 'rejected', reason: 'invalid' };
  }

  const stored = scopedQuery(query, contextKey);
  if (!fitsUtf8(JSON.stringify(stored), MEMBER_MAX_BYTES)) {
    return { kind: 'rejected', reason: 'limit' };
  }

  return boundedChange(withFilterMemory(kept, stored));
}

/** Clear all representations together, so an old preset cannot reappear. */
export function clearListFilterMemory(kept: unknown): ListFilterMemoryChange {
  return boundedChange(withFilterMemory(kept));
}

type CompiledMembers = {
  readonly values: readonly string[];
  readonly members: ReadonlySet<string>;
};

type CompiledClause<TRow> =
  | (CompiledMembers & {
    readonly field: ScalarField<TRow>;
    readonly key?: undefined;
    readonly choices: ReadonlySet<string> | undefined;
  })
  | ({
    readonly field: KeyedField<TRow>;
    readonly key: string;
  } & (
    | (CompiledMembers & { readonly op: 'oneOf' })
    | { readonly op: 'exists' | 'absent'; readonly values?: undefined; readonly members?: undefined }
  ));

type FilterFault = {
  /** Field ID, or the empty string for a broken text reader. */
  readonly fault: string;
  /** Exact key of a failed slot. Omitted for scalar, text and key enumeration faults. */
  readonly faultKey?: string;
};

export type CompiledListFilter<TRow> = {
  readonly definition: ListFilterDefinition<TRow>;
  readonly text: string;
  readonly clauses: ReadonlyArray<CompiledClause<TRow>>;
  readonly fault?: FilterFault;
};

/** Compile an accepted query once for matching rows and for the open field's options. */
export function compileListFilter<TRow>(definition: ListFilterDefinition<TRow>, query: AppliedListFilter): CompiledListFilter<TRow> {
  const text = normalizeSearch(query.text);
  if (query.clauses.length === 0) {
    return { definition, text, clauses: EMPTY };
  }

  const clauses: Array<CompiledClause<TRow>> = [];
  for (const clause of query.clauses) {
    const field = definition.filters.fields.find(candidate => candidate.id === clause.field);
    if (field === undefined) {
      throw new Error('Cannot compile an unknown list filter field');
    }

    if ('key' in clause) {
      if (field.kind !== 'keyed' || typeof clause.key !== 'string' || !fitsOperand(clause.key) || !isKeyOperator(clause.op)) {
        const fault = typeof clause.key === 'string' ? { fault: field.id, faultKey: clause.key } : { fault: field.id };
        return { definition, text, clauses: EMPTY, fault };
      }

      const { key, op, values } = clause;
      clauses.push(op === 'oneOf'
        ? { field, key, op, values, members: new Set(values) }
        : { field, key, op });
      continue;
    }

    if (field.kind === 'keyed' || field.kind === 'provider-choice') {
      return { definition, text, clauses: EMPTY, fault: { fault: field.id } };
    }

    let choices: Set<string> | undefined;
    if (field.kind === 'choice') {
      choices = new Set();
      for (const option of field.options) {
        choices.add(option.value);
      }
    }

    clauses.push({ field, values: clause.values, members: new Set(clause.values), choices });
  }

  return { definition, text, clauses };
}

const BAD_PROJECTION = Symbol('bad list filter projection');
const SEARCH_FAULT = { fault: '' } as const;

function project<TRow>(field: ScalarField<TRow>, row: TRow): string | undefined | null | typeof BAD_PROJECTION {
  try {
    const read = field.read(row);
    return read === undefined || read === null || typeof read === 'string' ? read : BAD_PROJECTION;
  } catch {
    return BAD_PROJECTION;
  }
}

function projectKey<TRow>(field: KeyedField<TRow>, row: TRow, key: string): string | true | undefined | null | typeof BAD_PROJECTION {
  try {
    const read = field.read(row, key);
    return read === true || read === undefined || read === null || typeof read === 'string' ? read : BAD_PROJECTION;
  } catch {
    return BAD_PROJECTION;
  }
}

function planFault<TRow>(plan: CompiledListFilter<TRow>): FilterFault | undefined {
  if (plan.fault !== undefined) {
    return plan.fault;
  }

  for (const clause of plan.clauses) {
    if (clause.key !== undefined && !allowsKeyOperator(keyModeFor(clause.field, clause.key), clause.op)) {
      return { fault: clause.field.id, faultKey: clause.key };
    }
  }

  return undefined;
}

function rowMatch<TRow>(
  plan: CompiledListFilter<TRow>, row: TRow, exceptField?: ListFilterField<TRow>, exceptKey?: string,
): boolean | null | FilterFault {
  if (plan.text !== '') {
    try {
      const text = plan.definition.searchText(row);
      if (typeof text !== 'string') {
        return SEARCH_FAULT;
      }

      if (!text.includes(plan.text)) {
        return false;
      }
    } catch {
      return SEARCH_FAULT;
    }
  }

  let unavailable = false;
  for (const clause of plan.clauses) {
    if (clause.field === exceptField && clause.key === exceptKey) {
      continue;
    }

    if (clause.key !== undefined) {
      const value = projectKey(clause.field, row, clause.key);
      if (value === BAD_PROJECTION) {
        return { fault: clause.field.id, faultKey: clause.key };
      }

      if (value === null || (value === true && clause.op === 'oneOf')) {
        unavailable = true;
      } else if (clause.op === 'oneOf'
        ? typeof value !== 'string' || value.length > MEMBER_MAX_BYTES || !clause.members.has(value)
        : (value === undefined) !== (clause.op === 'absent')) {
        return false;
      }

      continue;
    }

    const { field, choices, members } = clause;
    const value = project(field, row);
    if (value === BAD_PROJECTION || (typeof value === 'string' && choices !== undefined && !choices.has(value))) {
      return { fault: field.id };
    }

    if (value === null) {
      unavailable = true;
    } else if (value === undefined || !members.has(value)) {
      return false;
    }
  }

  return unavailable ? null : true;
}

export type ListFilterMatch<TRow> = {
  readonly rows: readonly TRow[];
  /** Whether the source was enumerated, independent of field coverage. */
  readonly coverage: 'complete' | 'partial' | 'unknown';
  /** At least one potentially matching row could not answer an applied clause. */
  readonly unavailable: boolean;
} & Partial<FilterFault>;

const isReadable = (filtering: ListFilterSource<never>['filtering']): boolean =>
  filtering.access === 'readable' && (filtering.received === 'page' || filtering.received === 'snapshot');

/**
 * Matches the rows of a reply that holds some: a current one, and a stale one, whose rows the page keeps on screen with the saved filters applied but never acts on or counts. Their coverage is never complete: what is out of date is not all there is.
 * A refusal, and a reply that has not come, have no rows to read.
 */
export function matchListFilter<TRow>(source: FilterInput<TRow>, plan: CompiledListFilter<TRow>): ListFilterMatch<TRow> {
  const { rows, filtering } = source;
  if ((filtering.access !== 'readable' && filtering.access !== 'stale') || (filtering.received !== 'page' && filtering.received !== 'snapshot')) {
    return { rows: EMPTY, coverage: 'unknown', unavailable: false };
  }

  const coverage = filtering.access === 'stale' ? 'unknown' : filtering.enumeration === 'exhausted' ? 'complete' : filtering.enumeration === 'partial' ? 'partial' : 'unknown';
  const fault = planFault(plan);
  if (fault !== undefined) {
    return { rows: EMPTY, coverage, unavailable: false, ...fault };
  }

  if (plan.text === '' && plan.clauses.length === 0) {
    return { rows, coverage, unavailable: false };
  }

  let unavailable = false;
  let matches: TRow[] | undefined;
  let firstMiss = rows.length;
  let index = 0;
  for (const row of rows) {
    const match = rowMatch(plan, row);
    if (match === true) {
      if (index > firstMiss) {
        (matches ??= rows.slice(0, firstMiss)).push(row);
      }
    } else {
      if (match !== false && match !== null) {
        return { rows: EMPTY, coverage, unavailable, ...match };
      }

      if (match === null) {
        unavailable = true;
      }

      if (firstMiss === rows.length) {
        firstMiss = index;
      }
    }

    index += 1;
  }

  return { rows: firstMiss === rows.length ? rows : matches ?? (firstMiss === 0 ? EMPTY : rows.slice(0, firstMiss)), coverage, unavailable };
}

export type ListFilterOptions = {
  readonly options: ReadonlyArray<ChoiceField<never>['options'][number] & { readonly count?: number }>;
  readonly more: boolean;
  readonly partial: boolean;
  readonly total?: number;
} & Partial<FilterFault>;

type OptionsRequest<TRow> = {
  readonly source: FilterInput<TRow>;
  readonly plan: CompiledListFilter<TRow>;
  readonly contextKey: string;
  readonly field: ListFilterField<TRow> | null | undefined;
  readonly key?: string | undefined;
  readonly draft: string;
  readonly signal: AbortSignal;
  readonly onResult: (result: ListFilterOptions) => void;
};

const END_KEYS = Symbol('end of list filter keys');

const metadataHintCollator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

function nextKey(names: Iterator<string, unknown>): string | typeof END_KEYS | typeof BAD_PROJECTION {
  try {
    const next = names.next();
    if (next.done) {
      return END_KEYS;
    }

    const name: unknown = next.value;
    return typeof name === 'string' ? name : BAD_PROJECTION;
  } catch {
    return BAD_PROJECTION;
  }
}

function hintOperandBudget(field: string, contextKey: string, keyNames: boolean, key: string | undefined): number {
  if (field.length + contextKey.length + (key?.length ?? 0) > MEMBER_MAX_BYTES) {
    return 0;
  }

  const clause: AppliedClause = key !== undefined ? { field, key, op: 'oneOf', values: [''] }
    : keyNames ? { field, key: '', op: 'exists', values: EMPTY } : { field, values: [''] };
  const stored = scopedQuery({ ...EMPTY_LIST_FILTER, clauses: [clause] }, contextKey);
  // Replace the encoded empty operand (two quotes) with the encoded candidate.
  return MEMBER_MAX_BYTES - jsonBytes(stored) + 2;
}

/** Scan one open field or key. Abort on close or replacement of any request input. */
export function startListFilterOptions<TRow>({ source, plan, contextKey, field, key, draft, signal, onResult }: OptionsRequest<TRow>): void {
  if (field == null || field.kind === 'provider-choice' || signal.aborted || !isReadable(source.filtering) || !plan.definition.filters.fields.includes(field)) {
    return;
  }

  const rows = source.rows;
  const keyed = field.kind === 'keyed' ? field : undefined;
  const keyNames = keyed !== undefined && key === undefined;
  const keyFits = key === undefined || fitsOperand(key);
  const active = keyNames || field.kind === 'choice' ? undefined : plan.clauses.find(clause => clause.field === field && clause.key === key);
  let activeKeys: Set<string> | undefined;
  if (keyNames) {
    for (const clause of plan.clauses) {
      if (clause.field === field && clause.key !== undefined) {
        (activeKeys ??= new Set()).add(clause.key);
      }
    }
  }

  const term = field.kind !== 'choice' && draft.length <= MEMBER_MAX_BYTES ? normalizeSearch(draft) : undefined;
  const counts = field.kind === 'choice' ? new Map<string, number>() : undefined;
  if (field.kind === 'choice') {
    for (const option of field.options) {
      counts!.set(option.value, 0);
    }
  }

  const scan = counts !== undefined || term !== undefined;

  let hints: Set<string> | undefined;
  let operandBudget: number | undefined;
  let partial = source.filtering.enumeration !== 'exhausted';
  let overflow: string | undefined;
  let total = 0;
  let cursor = 0;
  let names: Iterator<string, unknown> | undefined;
  const closeNames = () => {
    const iterator = names;
    names = undefined;
    try {
      iterator?.return?.();
    } catch {
      // Cleanup must not replace a result or reopen a cancelled request.
    }
  };

  const cancel = () => {
    clearTimeout(timer);
    closeNames();
  };

  const finish = (result: ListFilterOptions) => {
    signal.removeEventListener('abort', cancel);
    if (!signal.aborted) {
      onResult(result);
    }
  };

  const fail = (fault: FilterFault) => {
    closeNames();
    finish({ options: EMPTY, more: false, partial: true, ...fault });
  };

  const requestFault = (): FilterFault | undefined => {
    const fault = planFault(plan);
    if (fault !== undefined || key === undefined) {
      return fault;
    }

    if (!keyFits || keyed === undefined || keyModeFor(keyed, key) !== 'values') {
      return keyed === undefined ? { fault: field.id } : { fault: field.id, faultKey: key };
    }

    return undefined;
  };

  const offer = (value: string): boolean => {
    if (value.length > MEMBER_MAX_BYTES || active?.members?.has(value) === true || activeKeys?.has(value) === true || hints?.has(value) === true) {
      return true;
    }

    if (term !== undefined && term !== '' && !value.toLowerCase().includes(term)) {
      const label = listFilterValueLabel(field, value);
      if (label === value || !label.toLowerCase().includes(term)) {
        return true;
      }
    }

    if (!fitsOperand(value, operandBudget ??= hintOperandBudget(field.id, contextKey, keyNames, key))) {
      return true;
    }

    if (keyed !== undefined && key === undefined) {
      const mode = keyModeFor(keyed, value);
      if (mode === undefined || mode === 'hidden') {
        return mode === 'hidden';
      }
    }

    if (hints?.size === MAX_HINTS) {
      overflow = value;
    } else {
      (hints ??= new Set()).add(value);
    }

    return true;
  };

  const work = (): void => {
    const fault = requestFault();
    if (fault !== undefined) {
      fail(fault);
      return;
    }

    // A row or a single iterator step uses one unit, even for hidden or nonmatching names.
    for (let remaining = scan ? WORK_PER_TURN : 0; remaining > 0 && overflow === undefined && !signal.aborted; remaining -= 1) {
      if (names !== undefined) {
        const iterator = names;
        // If the owner aborts during next(), wait for it to unwind before closing the iterator.
        names = undefined;
        const name = nextKey(iterator);
        if (name === END_KEYS) {
          continue;
        }

        names = iterator;
        if (signal.aborted) {
          closeNames();
          return;
        }

        if (name === BAD_PROJECTION || !offer(name)) {
          fail({ fault: field.id });
          return;
        }

        continue;
      }

      if (cursor === rows.length) {
        break;
      }

      const row = rows[cursor++];
      // Scalar observed hints stay unscoped. Adding a key replaces no clause; editing values replaces only their slot.
      if (field.kind !== 'string') {
        const match = rowMatch(plan, row, field, key);
        if (match === false) {
          continue;
        }

        if (match === null) {
          partial = true;
          continue;
        }

        if (match !== true) {
          fail(match);
          return;
        }

        if (counts !== undefined) {
          total += 1;
        }
      }

      if (signal.aborted) {
        return;
      }

      let value: string | true | null | undefined | typeof BAD_PROJECTION;
      if (field.kind === 'keyed') {
        if (key === undefined) {
          try {
            const projection = field.keys(row);
            if (projection === null) {
              partial = true;
            } else {
              const complete = projection.complete;
              if (typeof complete !== 'boolean') {
                throw new TypeError('Invalid list filter key coverage');
              }

              names = projection.names[Symbol.iterator]();
              if (typeof names?.next !== 'function') {
                throw new TypeError('Invalid list filter keys iterator');
              }

              partial ||= !complete;
            }
          } catch {
            fail({ fault: field.id });
            return;
          }

          continue;
        }

        value = projectKey(field, row, key);
      } else {
        value = project(field, row);
      }

      if (value === BAD_PROJECTION) {
        fail(key === undefined ? { fault: field.id } : { fault: field.id, faultKey: key });
        return;
      }

      if (value === null || value === true) {
        partial = true;
        continue;
      }

      if (value === undefined) {
        continue;
      }

      if (counts !== undefined) {
        const count = counts.get(value);
        if (count === undefined) {
          fail({ fault: field.id });
          return;
        }

        counts.set(value, count + 1);
      } else if (!offer(value)) {
        fail({ fault: field.id });
        return;
      }
    }

    if (signal.aborted) {
      closeNames();
      return;
    }

    if (scan && overflow === undefined && (cursor < rows.length || names !== undefined)) {
      timer = setTimeout(work, 0);
      return;
    }

    // Owner code can withdraw policy in a projection or while closing the iterator.
    closeNames();
    if (signal.aborted) {
      return;
    }

    const publishFault = requestFault();
    if (publishFault !== undefined) {
      fail(publishFault);
      return;
    }

    if (field.kind === 'choice') {
      finish({ options: field.options.map(option => ({ ...option, count: counts!.get(option.value)! })), total, partial, more: false });
    } else {
      const options = [];
      for (const value of activeKeys ?? active?.values ?? EMPTY) {
        options.push({ value, label: listFilterValueLabel(field, value) });
      }

      if (hints !== undefined) {
        if (keyed !== undefined && key === undefined) {
          for (const name of hints) {
            if (!allowsKeyOperator(keyModeFor(keyed, name), 'exists')) {
              hints.delete(name);
            }
          }

          if (overflow !== undefined) {
            if (!allowsKeyOperator(keyModeFor(keyed, overflow), 'exists')) {
              overflow = undefined;
            } else if (hints.size < MAX_HINTS) {
              hints.add(overflow);
              overflow = undefined;
            }
          }
        }

        const offered = keyed !== undefined && hints.size > 1
          ? [...hints].sort((a, b) => metadataHintCollator.compare(a, b) || (a < b ? -1 : a > b ? 1 : 0))
          : hints;
        for (const value of offered) {
          options.push({ value, label: listFilterValueLabel(field, value) });
        }
      }

      finish({ options, partial, more: overflow !== undefined });
    }
  };

  signal.addEventListener('abort', cancel, { once: true });
  let timer = setTimeout(work, 0);
}
