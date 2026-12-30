import {
  admitSubject,
  dataOf,
  lengthOf,
  subjectKey,
  type SubjectV1,
} from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { PAGE_CONTEXT_LIMITS } from './limits';
import type { SelectionV1 } from './types';

// Where data enters the page context: what a page writes into the per-tab store and what the host gathers for the deriver. Everything here reads own data members once (no getter, no inherited member, no iterator), looks at no more entries
// of a list than its bound allows, and answers a draft: what the caller adopts (and freezes) only when it is not what it already holds.

/** A subject that fits the record, as a frozen copy, or `undefined`: it is not a subject, or it has no `subjectKey`, or its text alone is more than the whole record could hold (a unit is at least one byte, so such a subject is refused before any text is made of it). */
export function admitSubjectForRecord(value: unknown): SubjectV1 | undefined {
  return admitSubject(value, PAGE_CONTEXT_LIMITS.bytes);
}

const keys = new WeakMap<SubjectV1, string | undefined>();

/** The key of a subject `admitSubject` made, made once: such a subject is frozen, so its key cannot change. */
function keyOf(subject: SubjectV1): string | undefined {
  if (keys.has(subject)) {
    return keys.get(subject);
  }

  const key = subjectKey(subject);
  keys.set(subject, key);
  return key;
}

/** Whether two admitted subjects are the same thing with the same label: the key does not hold a label, and a label is held in the record. */
export function sameLabelled(a: SubjectV1 | undefined, b: SubjectV1 | undefined): boolean {
  if (a === b) {
    return true;
  }

  if (a === undefined || b === undefined || a.label !== b.label) {
    return false;
  }

  const key = keyOf(a);
  return key !== undefined && key === keyOf(b);
}

/** The first entries of an array that are plain data, and the whole length it declares. */
export type OwnList = { readonly items: readonly unknown[]; readonly length: number };

/**
 * The first `limit` entries of an array that are plain data, in order, and the length it declares. The length is read once, as the own data it is (a Proxy that says -1 is not an empty array: it is refused), at most `limit` places are looked at, and a
 * hole, an accessor or a member that is only inherited is skipped, so an array of a million entries costs `limit` reads and an array that is hooked (an iterator, an accessor) is never run. `undefined` for what is not an array, for a length that is not
 * one, and for an array that throws when it is read (a Proxy, a revoked one): nothing that reads page data can throw.
 */
export function ownList(value: unknown, limit: number): OwnList | undefined {
  const length = lengthOf(value);
  if (length === undefined) {
    return undefined;
  }

  try {
    const items: unknown[] = [];
    for (let at = 0; at < length && at < limit; at += 1) {
      const held = Object.getOwnPropertyDescriptor(value, at);
      if (held !== undefined && 'value' in held) {
        items.push(held.value);
      }
    }

    return { items, length };
  } catch {
    return undefined;
  }
}

/** Text cut at `units` UTF-16 units, before the lead of a surrogate pair rather than through it. */
export function cut(text: string, units: number): string {
  if (text.length <= units) {
    return text;
  }

  const last = text.charCodeAt(units - 1);
  return text.slice(0, last >= 0xd800 && last <= 0xdbff ? units - 1 : units);
}

/** A selection as a draft: the whole count, and the first of `PAGE_CONTEXT_LIMITS.subjects` places that hold a resource subject. `undefined` for what is not a selection, whose count is not a whole number or is under the subjects it holds, and for one that is cleared (a count of nothing and no subject). */
export function admitSelection(value: unknown): SelectionV1 | undefined {
  const members = dataOf(value, ['count', 'subjects']);
  if (members === undefined) {
    return undefined;
  }

  const [count, listed] = members;
  const entries = ownList(listed, PAGE_CONTEXT_LIMITS.subjects);
  // A list longer than the count says more rows are selected than are, whatever is cut from it: that is refused before the list is cut.
  if (
    typeof count !== 'number' ||
    !Number.isSafeInteger(count) ||
    count < 0 ||
    entries === undefined ||
    entries.length > count
  ) {
    return undefined;
  }

  const subjects: SubjectV1[] = [];
  for (const entry of entries.items) {
    const subject = admitSubjectForRecord(entry);
    if (subject?.kind === 'resource') {
      subjects.push(subject);
    }
  }

  return count === 0 ? undefined : { count, subjects };
}

export function sameSelection(a: SelectionV1 | undefined, b: SelectionV1 | undefined): boolean {
  if (a === b) {
    return true;
  }

  return (
    a !== undefined &&
    b !== undefined &&
    a.count === b.count &&
    a.subjects.length === b.subjects.length &&
    a.subjects.every((subject, at) => sameLabelled(subject, b.subjects[at]))
  );
}

export function freezeSelection(selection: SelectionV1): SelectionV1 {
  return Object.freeze({
    count: selection.count,
    subjects: Object.freeze([...selection.subjects]),
  });
}
