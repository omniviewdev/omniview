import { isIconName, type FacetVisual, type KindTileTone, type StatusRole } from '@omniviewdev/kit';

// The static check of a list page's filter catalog, as admission reads it: only the declaration is inspected, and no row reader is ever invoked. The host's compile, match and memory code for the same catalog lives in the host (`ui-next/page/listFilters.ts`).

const TONES = { neutral: true, orange: true, green: true, blue: true, purple: true, pink: true, red: true, teal: true } satisfies Record<KindTileTone, true>;
const isTone = (value: unknown): boolean => typeof value === 'string' && Object.hasOwn(TONES, value);

const isObject = (value: unknown): value is Record<string, unknown> => value !== null && typeof value === 'object';

function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (!isObject(value) || Array.isArray(value)) {
    return false;
  }

  const prototype: unknown = Object.getPrototypeOf(value);
  return prototype === Object.prototype || prototype === null;
}

const isText = (value: unknown): value is string => typeof value === 'string' && value.trim() !== '';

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
  for (const field of value.fields) {
    if (!isPlainObject(field) || !hasDataMember(field, 'kind')) {
      return false;
    }

    const members = field.kind === 'string' ? ['suggest'] : field.kind === 'choice' ? ['options'] :
      field.kind === 'keyed' ? ['keys', 'keyMode'] : undefined;
    if (members === undefined) {
      return false;
    }

    const hasAliases = Object.hasOwn(field, 'aliases');
    if (hasAliases) {
      members.push('aliases');
    }

    if (!hasFacetMembers(field, 'id', 'label', 'kind', 'read', ...members) ||
        !isText(field.id) || !isText(field.label) || typeof field.read !== 'function' || domains.has(field.id)) {
      return false;
    }

    if (hasAliases && (!isDataArray(field.aliases) || !field.aliases.every(isText))) {
      return false;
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
      if (!isDataArray(field.options) || field.options.length === 0) {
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
      if (domain === undefined || domain === 'keyed' || (domain !== 'string' && !domain.has(mapping.value))) {
        return false;
      }
    }
  }

  return true;
}
