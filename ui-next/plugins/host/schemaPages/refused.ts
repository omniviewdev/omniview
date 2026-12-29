import type { Value } from '@omniviewdev/runtime/ui/v2';
import { own } from './cells';
import { pointerOf } from '../../../shell/core/actions/pointer';
import { member, readingOf, same } from './editDraft';
import { reader, VALUE_DEPTH, type Node } from './typeSchema';

// What the editor says at the fields of a form once its draft was refused as not valid: the limits of the schema that the draft breaks, and where the first of them is. A refusal names a place at most, never its limit, so both are read in the
// window. It is loaded at the first such refusal.

/** A control a person types or chooses in. */
const FIELD = 'input, textarea, select, [contenteditable="true"]';

/** The control of the first field the form marks as wrong. A list or a group has none of its own: its first field, or else its Add. */
export function markedControl(root: HTMLElement | null): HTMLElement | undefined {
  const mark = root?.querySelector<HTMLElement>(
    'form [aria-invalid="true"], form fieldset > [role="alert"]',
  );
  if (mark?.matches('[role="alert"]') !== true) {
    return mark ?? undefined;
  }

  const group = mark.parentElement;
  return (
    group?.querySelector<HTMLElement>(FIELD) ??
    [...(group?.querySelectorAll('button') ?? [])].at(-1)
  );
}

/** The strictest of what the nodes of a place say under `name`. */
function boundOf(
  nodes: readonly unknown[],
  name: string,
  strictest: (a: number, b: number) => number,
): number | undefined {
  let found: number | undefined;
  for (const node of nodes) {
    const bound = own(node, name);
    if (typeof bound === 'number') {
      found = found === undefined ? bound : strictest(found, bound);
    }
  }

  return found;
}

const counted = (count: number, noun: string): string =>
  `${String(count)} ${noun}${count === 1 ? '' : 's'}`;

function sizeLimit(
  nodes: readonly unknown[],
  size: number,
  most: string,
  least: string,
  noun: string,
): string | undefined {
  const max = boundOf(nodes, most, Math.min);
  if (max !== undefined && size > max) {
    return `At most ${counted(max, noun)}.`;
  }

  const min = boundOf(nodes, least, Math.max);
  return min !== undefined && size < min ? `At least ${counted(min, noun)}.` : undefined;
}

function numberLimit(nodes: readonly unknown[], number: number): string | undefined {
  const max = boundOf(nodes, 'maximum', Math.min);
  if (max !== undefined && number > max) {
    return `At most ${String(max)}.`;
  }

  const below = boundOf(nodes, 'exclusiveMaximum', Math.min);
  if (below !== undefined && number >= below) {
    return `Less than ${String(below)}.`;
  }

  const min = boundOf(nodes, 'minimum', Math.max);
  if (min !== undefined && number < min) {
    return `At least ${String(min)}.`;
  }

  const above = boundOf(nodes, 'exclusiveMinimum', Math.max);
  return above !== undefined && number <= above ? `More than ${String(above)}.` : undefined;
}

/** The limit of its place that a changed value breaks, in the words for its field. A list or an object is counted only where its size changed. */
function brokenLimit(
  nodes: readonly unknown[],
  before: Value | undefined,
  after: Value,
): string | undefined {
  switch (after.kind) {
    case 'int64':
    case 'uint64':
    case 'double':
      return numberLimit(nodes, Number(after.value));
    // The schema counts characters, not UTF-16 code units.
    case 'string':
      return sizeLimit(nodes, [...after.value].length, 'maxLength', 'minLength', 'character');
    case 'list':
      return before?.kind === 'list' && before.value.length === after.value.length
        ? undefined
        : sizeLimit(nodes, after.value.length, 'maxItems', 'minItems', 'row');
    case 'map': {
      const size = Object.keys(after.value).length;
      return before?.kind === 'map' && Object.keys(before.value).length === size
        ? undefined
        : sizeLimit(nodes, size, 'maxProperties', 'minProperties', 'member');
    }

    case 'null':
    case 'bool':
    case 'timestamp':
      return undefined;
  }
}

/**
 * What the changed places of `next` break of the limits the schema states, by JSON Pointer: the reason a refusal of the edit can be said at its field. A limit stated in one way of a union only is not one the value must keep, and a pattern is not
 * said at all.
 */
export function brokenLimits(
  document: unknown,
  stored: Value,
  next: Value,
): Readonly<Record<string, string>> {
  const read = reader(own(document, 'definitions'));
  const found: Record<string, string> = {};
  const walk = (
    nodes: readonly Node[],
    before: Value | undefined,
    after: Value,
    path: ReadonlyArray<string | number>,
  ): void => {
    if (nodes.length === 0 || path.length > VALUE_DEPTH || same(before, after)) {
      return;
    }

    const place = read(nodes);
    const broken = brokenLimit(place.stated, before, after);
    if (broken !== undefined) {
      found[pointerOf(path)] = broken;
    }

    if (after.kind === 'map') {
      for (const [name, value] of Object.entries(after.value)) {
        walk(place.properties.get(name) ?? place.additional, member(before, name), value, [
          ...path,
          name,
        ]);
      }
    } else if (after.kind === 'list') {
      // A row that reads as a stored one is not the person's, wherever the removal of a row above it left it.
      const rows = before?.kind === 'list' ? before.value : [];
      let stored: Set<string> | undefined;
      for (const [index, value] of after.value.entries()) {
        if (
          !same(rows[index], value) &&
          !(stored ??= new Set(rows.map(readingOf))).has(readingOf(value))
        ) {
          walk(place.items, rows[index], value, [...path, index]);
        }
      }
    }
  };

  walk([{ node: document, branch: false }], stored, next, []);
  return found;
}
