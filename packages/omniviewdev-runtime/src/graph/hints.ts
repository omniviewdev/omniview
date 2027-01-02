import type { GraphChip } from '@omniviewdev/kit';
import { typeVisualKey } from '../visuals/keys';
import type {
  GraphChipHint,
  GraphHints,
  GraphLineHint,
  GraphMissingHint,
  GraphSelector,
  GraphTypeHint,
  VisualReader,
} from '../visuals/types';
import type { GraphKit } from './kit';
import {
  ATTRIBUTE_LIMIT,
  graphAttributes,
  graphLenses,
  isStatusFact,
  STATUS_SINCE,
  type GraphLens,
} from './lenses';
import { NAME_FACT } from './names';
import type { ReadNeighbourhood, ReadNode } from './read';

const CHIP_LIMIT = 4;
const NONE: readonly never[] = [];
const builtIns = Object.freeze(Object.values(graphLenses));

type Facts = ReadNode['attributes'];

/** Only the fields that matched this node. Keep signal declarations separate from chips with recorded values. */
export type NodeHint = Pick<GraphTypeHint, 'tier' | 'fold' | 'form' | 'groupBy'> & {
  /** Of every entry that matched, in order: for a relationship the first that covers it counts (`lineHintOf`). */
  readonly lines?: readonly GraphLineHint[];
  /** Of every entry that matched, in order: the first whose fact names something counts. */
  readonly missing?: readonly GraphMissingHint[];
  readonly chips?: readonly GraphChip[];
  readonly signalAlerts?: ReadonlyMap<string, GraphChipHint>;
};

export const fact = (facts: Facts, name: string): unknown =>
  facts !== undefined && Object.hasOwn(facts, name) ? facts[name] : undefined;

// The facts the host says by name as chips (`graphChips`), in the order in which they fill the places that a request has left.
const hostChipFacts = ['restarts', 'readyReplicas', 'desiredReplicas', 'createdAt'] as const;

function accepts(selector: GraphSelector, value: string | number | boolean): boolean {
  switch (selector.op) {
    case 'present':
      return true;
    case 'eq':
      return value === selector.value;
    case 'in':
      return selector.values?.includes(value) === true;
  }
}

// The selectors of derived/compile.go: a key reads a string map, a list matches any string, and scalar types never coerce.
function matches(selector: GraphSelector, facts: Facts): boolean {
  const value = fact(facts, selector.field);
  if (typeof value === 'object' && value !== null && !Array.isArray(value)) {
    if (!selector.key && selector.op !== 'present') {
      return false;
    }
    const map = value as Readonly<Record<string, unknown>>;
    for (const key in map) {
      if (Object.hasOwn(map, key) && typeof map[key] !== 'string') {
        return false;
      }
    }
    if (!selector.key) {
      return true;
    }
    const entry = fact(map, selector.key);
    return typeof entry === 'string' && accepts(selector, entry);
  }
  if (selector.key) {
    return false;
  }
  if (Array.isArray(value)) {
    let hit = selector.op === 'present';
    for (const item of value as readonly unknown[]) {
      if (typeof item !== 'string') {
        return false;
      }
      hit ||= accepts(selector, item);
    }
    return hit;
  }
  return (
    (typeof value === 'string' ||
      typeof value === 'boolean' ||
      (typeof value === 'number' && Number.isFinite(value))) &&
    accepts(selector, value)
  );
}

function hasThreshold(
  hint: GraphChipHint,
): hint is GraphChipHint & { readonly attentionAbove: number } {
  return typeof hint.attentionAbove === 'number' && Number.isFinite(hint.attentionAbove);
}

function chipOf(
  hint: GraphChipHint,
  value: unknown,
  format: GraphKit['formatUnit'],
): GraphChip | undefined {
  let text: string | undefined;
  if (typeof value === 'number' && Number.isFinite(value)) {
    text =
      hint.format === 'duration'
        ? format?.(value / 1000, 'seconds')
        : format?.(value, hint.format ?? 'none');
  } else if (hint.format === undefined || hint.format === 'none') {
    if (typeof value === 'boolean' || (typeof value === 'string' && value.trim() !== '')) {
      text = String(value);
    }
  }
  if (!text) {
    return undefined;
  }

  // A threshold is in the recorded unit, before scaling or rounding for display.
  return typeof value === 'number' && hasThreshold(hint) && value > hint.attentionAbove
    ? { id: hint.fact, text, tone: 'warning' }
    : { id: hint.fact, text };
}

/** The host already matched the type. In its projection order the first matching declaration of each field and chip fact wins. */
export function nodeHint(
  graph: GraphHints | undefined,
  facts: Facts,
  format?: GraphKit['formatUnit'],
  collectAlerts = false,
): NodeHint | undefined {
  if (!graph?.types?.length) {
    return undefined;
  }
  let tier: GraphTypeHint['tier'];
  let fold: GraphTypeHint['fold'];
  let form: GraphTypeHint['form'];
  let groupBy: GraphTypeHint['groupBy'];
  let lines: GraphLineHint[] | undefined;
  let missing: GraphMissingHint[] | undefined;
  let claimed: Set<string> | undefined;
  let chips: GraphChip[] | undefined;
  let signalAlerts: Map<string, GraphChipHint> | undefined;
  for (const type of graph.types) {
    if (type.when && !type.when.every((selector) => matches(selector, facts))) {
      continue;
    }
    tier ??= type.tier;
    fold ??= type.fold;
    form ??= type.form;
    groupBy ??= type.groupBy;
    if (type.line) {
      (lines ??= []).push(type.line);
    }
    if (type.missing) {
      (missing ??= []).push(type.missing);
    }
    if ((facts || collectAlerts) && type.chips) {
      for (const hint of type.chips) {
        if (chips?.length === CHIP_LIMIT && !collectAlerts) {
          break;
        }
        if (claimed?.has(hint.fact)) {
          continue;
        }
        // Resolve precedence before formatting, including a measure whose value is not in history.
        (claimed ??= new Set()).add(hint.fact);
        if (collectAlerts && hasThreshold(hint)) {
          (signalAlerts ??= new Map()).set(hint.fact, hint);
        }
        if (chips?.length === CHIP_LIMIT) {
          continue;
        }
        const value = fact(facts, hint.fact);
        if (value === undefined) {
          continue;
        }
        const chip = chipOf(hint, value, format);
        if (chip) {
          (chips ??= []).push(chip);
        }
      }
    }
  }
  if (
    tier === undefined &&
    !fold &&
    !form &&
    !groupBy &&
    !lines &&
    !missing &&
    !chips &&
    !signalAlerts
  ) {
    return undefined;
  }
  return {
    ...(tier === undefined ? {} : { tier }),
    ...(fold && { fold }),
    ...(form && { form }),
    ...(groupBy && { groupBy }),
    ...(lines && { lines }),
    ...(missing && { missing }),
    ...(chips && { chips }),
    ...(signalAlerts && { signalAlerts }),
  };
}

/** The line of a relationship that begins at the resource: the first that names its type, or that names none. */
export const lineHintOf = (
  hint: NodeHint | undefined,
  relationship: string,
): GraphLineHint | undefined =>
  hint?.lines?.find(({ relations }) => relations?.includes(relationship) ?? true);

function typeOf(node: ReadNode): string | undefined {
  const address = node.resource.reference?.address;
  return node.stub || node.unresolved || !address
    ? undefined
    : typeVisualKey(address.provider, address.type);
}

/** The built-ins and the presets of the requested centre only. Never promote a neighbour in place of an unavailable centre. */
export function graphLensChoices(
  read?: ReadNeighbourhood,
  visuals?: Pick<VisualReader, 'get'>,
): readonly GraphLens[] {
  const centre = read?.nodes[0];
  const key = visuals && centre ? typeOf(centre) : undefined;
  const lenses = key === undefined ? undefined : visuals?.get(key)?.graph?.lenses;
  return lenses?.length ? [...builtIns, ...lenses] : builtIns;
}

function projectionsOf(
  read: ReadNeighbourhood,
  visuals: Pick<VisualReader, 'get'>,
): ReadonlySet<readonly GraphTypeHint[]> {
  const keys = new Set<string>();
  for (const node of read.nodes) {
    const key = typeOf(node);
    if (key !== undefined) {
      keys.add(key);
    }
  }
  // A change in read order must not evict a different chip. Several types can share one interned wildcard projection.
  const projections = new Set<readonly GraphTypeHint[]>();
  for (const key of [...keys].sort()) {
    const types = visuals.get(key)?.graph?.types;
    if (types?.length) {
      projections.add(types);
    }
  }
  return projections;
}

/**
 * Reserve status and lens facts, then every declared predicate, group, chip and name of something missing in priority order. What the resource is called (`NAME_FACT`), the host facts of its own
 * chips, and last the time of the status when status is asked for, fill the places that are left and take none from a plugin's
 * explicit projection. Neither a missing value nor a predicate result can change the next request. Omit both the visual
 * reader and host facts for rings. A type's own grouping decides the frames only where no lens and no choice of the person does, even a choice
 * of none: otherwise its fact would be read for nothing.
 */
export function graphHintAttributes(
  lens: GraphLens | Pick<GraphLens, 'groupBy' | 'boundaries'> | undefined,
  status: boolean,
  read?: ReadNeighbourhood,
  visuals?: Pick<VisualReader, 'get'>,
  hostFacts = false,
): readonly string[] {
  const base = graphAttributes(lens, status);
  if (base.length === ATTRIBUTE_LIMIT) {
    return base;
  }
  const projections = read && visuals ? projectionsOf(read, visuals) : undefined;
  if (!projections?.size && !hostFacts) {
    return base;
  }

  const names = [...base];
  function fullAfter(name: string): boolean {
    if (!isStatusFact(name) && !names.includes(name)) {
      names.push(name);
    }
    return names.length === ATTRIBUTE_LIMIT;
  }
  for (const types of projections ?? NONE) {
    for (const type of types) {
      for (const selector of type.when ?? NONE) {
        if (fullAfter(selector.field)) {
          return names;
        }
      }
    }
  }
  for (const types of lens?.groupBy === undefined ? (projections ?? NONE) : NONE) {
    for (const type of types) {
      if (type.groupBy && fullAfter(type.groupBy.fact)) {
        return names;
      }
    }
  }
  for (const types of projections ?? NONE) {
    for (const type of types) {
      for (const chip of type.chips ?? NONE) {
        if (fullAfter(chip.fact)) {
          return names;
        }
      }
      if (type.missing && fullAfter(type.missing.fact)) {
        return names;
      }
    }
  }
  if (hostFacts) {
    // What a card is called comes before what the host says on it.
    for (const name of [NAME_FACT, ...hostChipFacts]) {
      if (fullAfter(name)) {
        return names;
      }
    }
    if (status) {
      names.push(STATUS_SINCE);
    }
  }
  return names;
}
