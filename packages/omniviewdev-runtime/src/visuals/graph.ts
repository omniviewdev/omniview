import { graphLenses, type GraphLens } from '../graph/lenses';
import type {
  GraphChipHint,
  GraphHints,
  GraphLineHint,
  GraphMissingHint,
  GraphRelationHint,
  GraphSelector,
  GraphTypeHint,
} from './types';

// Types() returns generated model instances; the topic carries ordinary JSON. Check the same closed data shapes
// for both, including bounds before iterating an array. Never recover part of a rule by dropping a bad selector.
type Check = (value: unknown) => boolean;
type Fields<T> = Record<keyof T, Check>;

function record(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function shape(fields: Readonly<Record<string, Check>>) {
  const checks = Object.entries(fields);
  return (value: unknown): value is Record<string, unknown> => {
    if (!record(value)) {
      return false;
    }
    for (const key in value) {
      // An optional field on a generated class can be explicitly undefined.
      if (value[key] !== undefined && !Object.hasOwn(fields, key)) {
        return false;
      }
    }
    for (const [key, check] of checks) {
      if (!check(value[key])) {
        return false;
      }
    }
    return true;
  };
}

const optional =
  (check: Check): Check =>
  (value) =>
    value === undefined || check(value);
const oneOf =
  (...choices: string[]): Check =>
  (value) =>
    typeof value === 'string' && choices.includes(value);
const flag: Check = (value) => typeof value === 'boolean';
const integer =
  (min: number, max: number): Check =>
  (value) =>
    typeof value === 'number' && Number.isInteger(value) && value >= min && value <= max;
const encoder = new TextEncoder();
const text =
  (bytes: number, empty = false): Check =>
  (value) =>
    typeof value === 'string' &&
    (empty || value !== '') &&
    value.length <= bytes &&
    (value.length * 3 <= bytes || encoder.encode(value).byteLength <= bytes);
const name: Check = (value) =>
  typeof value === 'string' && value.length <= 64 && /^[a-z][A-Za-z0-9.]*$/.test(value);
const field: Check = (value) =>
  typeof value === 'string' && value.length <= 64 && /^[A-Za-z][A-Za-z0-9._-]*$/.test(value);
const stringValue = text(256, true);
const scalar: Check = (value) => flag(value) || Number.isFinite(value) || stringValue(value);

function list(limit: number, check: Check, distinct?: true | 'id' | 'type'): Check {
  return (value) => {
    if (!Array.isArray(value) || value.length > limit) {
      return false;
    }
    const seen = distinct ? new Set<unknown>() : undefined;
    for (const item of value as readonly unknown[]) {
      if (!check(item)) {
        return false;
      }
      if (seen) {
        const key = typeof distinct === 'string' && record(item) ? item[distinct] : item;
        if (seen.has(key)) {
          return false;
        }
        seen.add(key);
      }
    }
    return true;
  };
}

const selectorFields = shape({
  field,
  key: optional(text(256)),
  op: oneOf('present', 'eq', 'in'),
  value: optional(scalar),
  values: optional(list(32, scalar)),
} satisfies Fields<GraphSelector>);
const selector: Check = (value) =>
  selectorFields(value) &&
  (value.op === 'eq' ? value.value !== undefined : value.value === undefined) &&
  (value.op === 'in'
    ? Array.isArray(value.values) && value.values.length > 0
    : value.values === undefined);

const role = oneOf('hierarchy', 'flow', 'placement', 'reference');
const relationType: Check = (value) =>
  typeof value === 'string' &&
  value.length <= 64 &&
  /^[a-z][a-z0-9]*(?:[-_][a-z0-9]+)*\.[a-z][a-z0-9]*(?:[-_][a-z0-9]+)*$/.test(value);
const relation = shape({
  type: relationType,
  role,
  first: oneOf('source', 'target'),
} satisfies Fields<GraphRelationHint>);
const chip = shape({
  fact: name,
  format: optional(
    oneOf(
      'none',
      'cores',
      'bytes',
      'seconds',
      'count',
      'ratio',
      'percent',
      'bytes_per_second',
      'count_per_second',
      'duration',
    ),
  ),
  attentionAbove: optional(Number.isFinite),
} satisfies Fields<GraphChipHint>);
const threshold = integer(2, 50);
const core = oneOf(
  'owns',
  'manages',
  'exposes',
  'selects',
  'backed_by',
  'runs_on',
  'member_of',
  'uses',
  'authenticates_with',
  'issued_by',
  'same_resource',
);
const relationship: Check = (value) => relationType(value) || core(value);
const label: Check = (value) =>
  typeof value === 'string' &&
  value.length <= 256 &&
  value.trim() !== '' &&
  !/\p{Cc}/u.test(value) &&
  [...value].length <= 128;
// Nor a character that draws nothing or turns the text: these labels stand alone beside a colour or a name.
const meaning: Check = (value) => label(value) && !/[\p{Cf}\p{Zl}\p{Zp}]/u.test(value as string);
const some =
  (check: Check): Check =>
  (value) =>
    list(16, check, true)(value) && (value as readonly unknown[]).length > 0;
const line = shape({
  tone: oneOf('neutral', 'orange', 'green', 'blue', 'purple', 'pink', 'red', 'teal'),
  label: meaning,
  relations: optional(some(relationship)),
} satisfies Fields<GraphLineHint>);
const missing = shape({
  fact: name,
  label: meaning,
  relations: some(relationship),
  types: some((value) => text(256)(value) && !(value as string).includes('*')),
} satisfies Fields<GraphMissingHint>);
const typeHint = shape({
  target: shape({ provider: text(128), type: text(256) }),
  when: optional(list(8, selector)),
  tier: optional(integer(0, 15)),
  fold: optional(shape({ atLeast: threshold })),
  form: optional(oneOf('card', 'dot')),
  groupBy: optional(shape({ fact: name })),
  chips: optional(list(4, chip)),
  line: optional(line),
  missing: optional(missing),
} satisfies Fields<GraphTypeHint>);

const scope = shape({ by: oneOf('scope'), dimension: (value) => value === '' || field(value) });
const factGroup = shape({ by: oneOf('fact'), name });
const relationGroup = shape({ by: oneOf('relation'), type: relationship });
const simpleGroup = shape({ by: oneOf('kind', 'connection', 'plugin') });
const group: Check = (value) =>
  scope(value) || factGroup(value) || relationGroup(value) || simpleGroup(value);
const relationships = list(256, relationship, true);
const lens = shape({
  id: (value) =>
    typeof value === 'string' &&
    /^[A-Za-z0-9._:/-]{1,128}$/.test(value) &&
    !Object.hasOwn(graphLenses, value),
  label,
  spine: list(4, role, true),
  groupBy: list(2, group),
  boundaries: optional(list(3, group)),
  keepTogether: optional(flag),
  lanes: flag,
  direction: oneOf('right', 'down'),
  fold: shape({ dock: flag, stackAt: threshold }),
  relations: (value) => value === 'all' || relationships(value),
} satisfies Fields<GraphLens>);

// Relations and lenses are the provider's. Conditional type hints may span several plugins, each with up to
// 4096 declarations and its own chip fact budget. Bound the merged wire independently of those pack limits.
const hints = shape({
  relations: optional(list(256, relation, 'type')),
  types: optional(list(65_536, typeHint)),
  lenses: optional(list(8, lens, 'id')),
} satisfies Fields<GraphHints>);

/** Copy only checked data. Reuse unchanged branches, including a whole graph resent in a different key order. */
function immutable(value: unknown, previous: unknown): unknown {
  if (Array.isArray(value)) {
    const held: readonly unknown[] | undefined = Array.isArray(previous) ? previous : undefined;
    let next: unknown[] | undefined = held?.length === value.length ? undefined : [];
    for (let i = 0; i < value.length; i++) {
      const item = immutable(value[i], held?.[i]);
      if (!next && item !== held?.[i]) {
        next = held?.slice(0, i);
      }
      next?.push(item);
    }
    return next ? Object.freeze(next) : held;
  }
  if (!record(value)) {
    return value;
  }
  const held = record(previous) ? previous : undefined;
  let next: Record<string, unknown> | undefined = held ? undefined : {};
  for (const key in value) {
    if (value[key] !== undefined) {
      const item = immutable(value[key], held?.[key]);
      if (item !== held?.[key]) {
        (next ??= { ...held })[key] = item;
      }
    }
  }
  for (const key in held) {
    if (value[key] === undefined) {
      delete (next ??= { ...held })[key];
    }
  }
  return next ? Object.freeze(next) : held;
}

/** Invalid advice is absent; it never prevents the visual's icon, image or tone from being read. */
export function graphHints(value: unknown, previous?: GraphHints): GraphHints | undefined {
  if (!hints(value)) {
    return undefined;
  }
  const graph = value as GraphHints;
  if (!graph.relations?.length && !graph.types?.length && !graph.lenses?.length) {
    return undefined;
  }
  return immutable(graph, previous) as GraphHints;
}
