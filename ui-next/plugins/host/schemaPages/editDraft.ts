import {
  exactBody,
  jsonToValue,
  valueToJSON,
  type FieldPath,
  type HostRecord,
  type ResourceType,
  type Value,
} from '@omniviewdev/runtime/ui/v2';
import type { CodeEditorMarker } from '@omniviewdev/kit';
import { Lexer, LineCounter, parseDocument, stringify } from 'yaml';
import { pointerOf } from '../../../shell/core/actions/pointer';
import { withheldOf, withholdWriteOnly } from './withheld';

// The draft of an edit, as data: what the person typed read into an exact value, the places they changed, and those places put onto the latest record. Only the changed places travel, so that a draft based on an older revision takes what
// changed elsewhere, and a place that changed underneath is a conflict the person answers against the value they were shown. The typed text is read and never written. No sentence here holds a value of the object.

/** The most characters of YAML a draft holds. */
export const DRAFT_TEXT_LIMIT = 1 << 20;
const DEPTH = 64;
const NODES = 100_000;
/** The most characters of a path a person is shown. */
const PATH_AT = 200;
const UNPRINTABLE = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu;
const INSTANT = /^\d{4}-\d{2}-\d{2}T/;

export type Parsed = { readonly value: Value } | { readonly refusal: string };

/** The YAML a record is read and edited as. A string stays on its line: a fold would read as a break the value does not have. */
export const yamlTextOf = (value: Value): string =>
  stringify(valueToJSON(value), { lineWidth: 0, aliasDuplicateObjects: false });

class Unreadable extends Error {}

/** The typed text as an object of exact values: whole numbers by their digits, any other number as a double. */
export function parseYaml(text: string): Parsed {
  if (text.length > DRAFT_TEXT_LIMIT) {
    return { refusal: 'The text is too long to edit here.' };
  }

  let plain: unknown;
  try {
    const document = parseDocument(text, { intAsBigInt: true, uniqueKeys: true });
    const problem = document.errors[0] ?? document.warnings[0];
    if (problem !== undefined) {
      const line = problem.linePos?.[0].line;
      return {
        refusal: `The text could not be read as one YAML document${line === undefined ? '' : ` (line ${String(line)})`}.`,
      };
    }

    plain = document.toJS({ mapAsMap: true, maxAliasCount: 0 });
  } catch {
    // The parser's own words quote the text.
    return { refusal: 'The text could not be read as YAML. Aliases are not accepted.' };
  }

  if (!(plain instanceof Map)) {
    return { refusal: 'The text must be an object: names with their values.' };
  }

  let nodes = 0;
  const read = (item: unknown, depth: number): Value => {
    nodes += 1;
    if (nodes > NODES || depth > DEPTH) {
      throw new Unreadable('The text holds more values, or deeper ones, than can be edited here.');
    }

    if (typeof item === 'number') {
      if (!Number.isFinite(item)) {
        throw new Unreadable('The text holds a number that is not finite.');
      }

      return { kind: 'double', value: item };
    }

    if (
      item === null ||
      typeof item === 'boolean' ||
      typeof item === 'string' ||
      typeof item === 'bigint'
    ) {
      try {
        return jsonToValue(item);
      } catch {
        throw new Unreadable(
          'The text holds a whole number that does not fit in 64 bits, or text that is not valid Unicode.',
        );
      }
    }

    if (Array.isArray(item)) {
      return { kind: 'list', value: item.map((element: unknown) => read(element, depth + 1)) };
    }

    if (item instanceof Map) {
      return {
        kind: 'map',
        value: Object.fromEntries(
          [...item].map(([key, member]: [unknown, unknown]) => {
            if (typeof key !== 'string') {
              throw new Unreadable('A name in the text is not text. Write it in quotes.');
            }

            return [key, read(member, depth + 1)];
          }),
        ),
      };
    }

    throw new Unreadable('The text holds a tagged value that cannot be sent.');
  };

  try {
    return { value: read(plain, 0) };
  } catch (error) {
    return {
      refusal: error instanceof Unreadable ? error.message : 'The text could not be read as YAML.',
    };
  }
}

export const member = (value: Value | undefined, name: string): Value | undefined =>
  value?.kind === 'map' && Object.hasOwn(value.value, name) ? value.value[name] : undefined;

export const at = (value: Value, path: FieldPath): Value | undefined =>
  path.reduce<Value | undefined>(member, value);

/** Whether two values say the same. Whole numbers are compared by their digits, whichever of the two kinds holds them. */
export function same(a: Value | undefined, b: Value | undefined): boolean {
  if (a === b) {
    return true;
  }

  if (a === undefined || b === undefined) {
    return false;
  }

  switch (a.kind) {
    case 'null':
      return b.kind === 'null';
    case 'int64':
    case 'uint64':
      return (b.kind === 'int64' || b.kind === 'uint64') && a.value === b.value;
    case 'double':
      return b.kind === 'double' && Object.is(a.value, b.value);
    case 'list':
      return (
        b.kind === 'list' &&
        a.value.length === b.value.length &&
        a.value.every((item, index) => same(item, b.value[index]))
      );
    case 'map': {
      if (b.kind !== 'map') {
        return false;
      }

      const names = Object.keys(a.value);
      return (
        names.length === Object.keys(b.value).length &&
        names.every((name) => Object.hasOwn(b.value, name) && same(a.value[name], b.value[name]))
      );
    }

    case 'bool':
    case 'string':
    case 'timestamp':
      return a.kind === b.kind && a.value === b.value;
  }
}

/** A value as its text reads, whatever kinds it has: two values that read alike are written alike, and a map's members are in one order. */
export function readingOf(value: Value): string {
  switch (value.kind) {
    case 'null':
      return 'null';
    case 'bool':
      return `b${String(value.value)}`;
    case 'int64':
    case 'uint64':
      return `n${value.value}`;
    case 'double':
      return `n${Number.isInteger(value.value) ? BigInt(value.value).toString() : String(value.value)}`;
    case 'string':
    case 'timestamp':
      return `s${JSON.stringify(value.value)}`;
    case 'list':
      return `[${value.value.map(readingOf).join(',')}]`;
    case 'map':
      return `{${Object.entries(value.value)
        .sort(([a], [b]) => (a < b ? -1 : 1))
        .map(([name, item]) => `${JSON.stringify(name)}:${readingOf(item)}`)
        .join(',')}}`;
  }
}

/**
 * The elements of a typed list with the kinds of the record: an element that reads as a stored one is that one. One that stands where it did is taken for itself first, so that two that read alike keep their own kinds; then each that moved is
 * found among the rest.
 */
function keepElements(old: readonly Value[], next: readonly Value[]): Value[] {
  const readings = next.map(readingOf);
  const stayed = readings.map((reading, index) => {
    const item = old[index];
    return item !== undefined && readingOf(item) === reading ? item : undefined;
  });
  const moved = new Map<string, Value[]>();
  for (const [index, item] of old.entries()) {
    if (stayed[index] === undefined) {
      const reading = readingOf(item);
      const alike = moved.get(reading);
      if (alike === undefined) {
        moved.set(reading, [item]);
      } else {
        alike.push(item);
      }
    }
  }

  return next.map(
    (item, index) =>
      stayed[index] ?? moved.get(readings[index])?.shift() ?? keepKind(old[index], item),
  );
}

/** A typed value with the kind the record held at its place, where the text cannot say it: what was not changed is the stored value itself. */
function keepKind(old: Value | undefined, next: Value): Value {
  if (old === undefined) {
    return next;
  }

  if (readingOf(old) === readingOf(next)) {
    return old;
  }

  if (old.kind === 'double' && next.kind === 'int64' && Number.isSafeInteger(Number(next.value))) {
    return { kind: 'double', value: Number(next.value) };
  }

  if (old.kind === 'uint64' && next.kind === 'int64' && !next.value.startsWith('-')) {
    return { kind: 'uint64', value: next.value };
  }

  if (old.kind === 'timestamp' && next.kind === 'string' && INSTANT.test(next.value)) {
    return { kind: 'timestamp', value: next.value };
  }

  if (old.kind === 'list' && next.kind === 'list') {
    return { kind: 'list', value: keepElements(old.value, next.value) };
  }

  if (old.kind === 'map' && next.kind === 'map') {
    return {
      kind: 'map',
      value: Object.fromEntries(
        Object.entries(next.value).map(([name, item]) => [name, keepKind(member(old, name), item)]),
      ),
    };
  }

  return next;
}

/** One place the person changed, and what they put there. `undefined`: they took the member away. A list is one place. */
export type Edit = { readonly path: FieldPath; readonly value: Value | undefined };

export function editsOf(before: Value, after: Value): readonly Edit[] {
  const edits: Edit[] = [];
  const walk = (old: Value, next: Value, path: FieldPath): void => {
    if (old.kind !== 'map' || next.kind !== 'map') {
      if (!same(old, next)) {
        edits.push({ path, value: next });
      }

      return;
    }

    for (const [name, value] of Object.entries(old.value)) {
      const changed = member(next, name);
      if (changed === undefined) {
        edits.push({ path: [...path, name], value: undefined });
      } else {
        walk(value, changed, [...path, name]);
      }
    }

    for (const [name, value] of Object.entries(next.value)) {
      if (!Object.hasOwn(old.value, name)) {
        edits.push({ path: [...path, name], value });
      }
    }
  };

  walk(before, after, []);
  return edits;
}

/** A text with each control or formatting character as its escape, so that nothing in it reorders or hides what is read. A line break is a mark, or stays where `lines` says so. */
export const printable = (text: string, lines = false): string =>
  text.replaceAll(UNPRINTABLE, (character) => {
    if (character === '\n' || (lines && character === '\t')) {
      return lines ? character : '\u21b5';
    }

    return `\\u{${(character.codePointAt(0) ?? 0).toString(16)}}`;
  });

/** A path as a person is shown it, its names one after the other: names a plugin wrote, so a control or formatting character is its escape, and a long one is cut. */
export function shownPath(
  pointer: string,
  say?: (names: readonly string[]) => readonly string[],
): string {
  const written = pointer
    .split('/')
    .slice(1)
    .map((name) => name.replaceAll('~1', '/').replaceAll('~0', '~'));
  const names = (say?.(written) ?? written).join(' \u203a ');
  const cut = names.length > PATH_AT ? `${names.slice(0, PATH_AT)}…` : names;
  return cut.replaceAll(
    UNPRINTABLE,
    (character) => `\\u{${(character.codePointAt(0) ?? 0).toString(16)}}`,
  );
}

/**
 * Why the object of a record cannot be edited, or nothing. It is read before an edit is offered and again of the latest record before one is sent: what the host's apply refuses (no update declared, no one whole form, no revision), and what
 * would make the draft a copy of something else (another form, a part of the object, no identity that outlives a replacement).
 */
export function editRefusal(type: ResourceType, { record }: HostRecord): string | undefined {
  const update = type.capabilities.find(({ operation }) => operation === 'mutationUpdate');
  if (update === undefined) {
    return 'This plugin does not declare that it can update objects of this type, so it cannot be edited here.';
  }

  if (type.writeOnly?.everything === true) {
    return 'The host cannot list where the write-only values of this type are, so it cannot be edited here.';
  }

  if (type.writeOnly === undefined) {
    return 'The host cannot say which values of this type are write-only, so it cannot be saved now.';
  }

  // A plugin that takes the whole object would be sent values the page does not show as if the person had put them there.
  if (
    update.patch !== true &&
    withholdWriteOnly(exactBody(record), withheldOf(type.writeOnly)).held
  ) {
    return 'This object holds a write-only value and its plugin takes only the whole object, so it cannot be edited here.';
  }

  const whole =
    type.defaultRepresentation ??
    (type.representations.length === 1 ? type.representations[0]?.id : undefined);
  const declared = type.representations.find(({ id }) => id === whole);
  if (declared === undefined) {
    return 'This type has no one whole form to save, so it cannot be edited here.';
  }

  if (
    record.representation.id !== declared.id ||
    record.representation.revision !== declared.revision
  ) {
    return 'This object was read in another form than an edit saves, so it cannot be edited here.';
  }

  if (record.coverage.kind !== 'complete' || exactBody(record).kind !== 'map') {
    return 'Only part of this object was read, so it cannot be edited here.';
  }

  if (record.sourceRevision === undefined || record.sourceRevision === '') {
    return 'This object reports no revision, so it cannot be edited here.';
  }

  return record.reference.incarnation === undefined
    ? 'This object has no identity that would tell it from a replacement, so it cannot be edited here.'
    : undefined;
}

/** What the person was shown of a place that had changed underneath, when they kept their value: it holds against that and no later change. */
export type Seen = { readonly current: Value | undefined; readonly orphaned: boolean };
export type Kept = ReadonlyMap<string, Seen>;

export type Conflict = {
  readonly path: FieldPath;
  readonly pointer: string;
  /** What the latest record holds there, and what the person typed. */
  readonly current: Value | undefined;
  readonly mine: Value | undefined;
  /** What held the place in the record the draft began from is gone. */
  readonly orphaned: boolean;
};

function put(value: Value | undefined, path: FieldPath, next: Value | undefined): Value {
  const [name = '', ...rest] = path;
  const members = value?.kind === 'map' ? value.value : {};
  if (rest.length > 0) {
    return { kind: 'map', value: { ...members, [name]: put(member(value, name), rest, next) } };
  }

  if (next !== undefined) {
    return { kind: 'map', value: { ...members, [name]: next } };
  }

  const { [name]: _removed, ...others } = members;
  return { kind: 'map', value: others };
}

/** `draft` with what `latest` holds at `path` in the place of what the person typed there. */
export const taken = (draft: Value, latest: Value, path: FieldPath): Value =>
  put(draft, path, at(latest, path));

/** What stands where a value is not drawn. */
/** Whether `stored` holds all that `sent` does. A member that only the stored object has is the server's to add. */
function keptAll(sent: Value | undefined, stored: Value | undefined): boolean {
  if (sent?.kind === 'map' && stored?.kind === 'map') {
    return Object.entries(sent.value).every(([name, value]) =>
      keptAll(value, member(stored, name)),
    );
  }

  if (sent?.kind === 'list' && stored?.kind === 'list') {
    return (
      sent.value.length === stored.value.length &&
      sent.value.every((value, index) => keptAll(value, stored.value[index]))
    );
  }

  return same(sent, stored);
}

/** The places of `edits` where the server stored something else than the object that was sent. */
export const storedElsewise = (
  edits: readonly Edit[],
  sent: Value,
  stored: Value,
): readonly string[] =>
  edits
    .filter(({ path }) => !keptAll(at(sent, path), at(stored, path)))
    .map(({ path }) => pointerOf(path));

export const HIDDEN_SIDE: Value = { kind: 'string', value: 'Hidden' };

/** Whether `record` holds `value` at `path`. */
export const holds = (record: Value, path: FieldPath, value: Value | undefined): boolean =>
  same(at(record, path), value);

/** `latest` with what the person typed at every place in conflict. */
export const withMine = (latest: Value, conflicts: readonly Conflict[]): Value =>
  conflicts.reduce((record, { path, mine }) => put(record, path, mine), latest);

/** What a drawing of a record holds at `path`: what is hidden there, or above it, or nothing for a member that is not there. */
export function drawnAt(drawing: Value, path: FieldPath): Value | undefined {
  let value: Value | undefined = drawing;
  for (const name of path) {
    if (value === undefined || value === HIDDEN_SIDE) {
      break;
    }

    value = member(value, String(name));
  }

  return value;
}

/** Whether what held a place in `base` still holds it in `latest`. */
function held(base: Value, latest: Value, path: FieldPath): boolean {
  for (let length = 1; length < path.length; length += 1) {
    const above = path.slice(0, length);
    if (at(base, above)?.kind === 'map' && at(latest, above)?.kind !== 'map') {
      return false;
    }
  }

  return true;
}

/** The latest record with the edits that do not conflict put onto it, and the conflicts. A place the latest already holds as typed is neither. */
export function rebase(
  base: Value,
  latest: Value,
  edits: readonly Edit[],
  kept: Kept,
): { readonly document: Value; readonly conflicts: readonly Conflict[] } {
  let document = latest;
  const conflicts: Conflict[] = [];
  for (const { path, value } of edits) {
    const read = at(base, path);
    const current = at(latest, path);
    const mine = value === undefined ? undefined : keepKind(current ?? read, value);
    const orphaned = !held(base, latest, path);
    if (same(current, mine) && (mine !== undefined || !orphaned)) {
      continue;
    }

    if (mine === undefined && current === undefined) {
      continue;
    }

    const pointer = pointerOf(path);
    const seen = kept.get(pointer) ?? { current: read, orphaned: false };
    if (orphaned !== seen.orphaned || !same(current, seen.current)) {
      conflicts.push({ path, pointer, current, mine, orphaned });
    } else {
      document = put(document, path, mine);
    }
  }

  return { document, conflicts };
}

/** Whether the text holds a comment, which no save keeps. A `#` in a quoted or block text is none. */
export function holdsComment(text: string): boolean {
  if (!text.includes('#')) {
    return false;
  }

  let block = false;
  for (const token of new Lexer().lex(text)) {
    if (!block && token.startsWith('#')) {
      return true;
    }

    // The lexer's mark before the text of a block scalar.
    block = token === '\u001f';
  }

  return false;
}

/** The places of the text that a refusal (`spec.replicas: must be 0 or more`) and each conflict are about. A place the text does not hold has no mark. */
export function markersOf(
  text: string,
  refusal: string | undefined,
  conflicts: readonly Conflict[],
): readonly CodeEditorMarker[] | undefined {
  const named = /^([\w.[\]-]+):\s/u
    .exec(refusal ?? '')?.[1]
    ?.split(/[.[\]]+/u)
    .filter((part) => part !== '');
  const places = [
    ...(named === undefined
      ? []
      : [{ path: named, severity: 'error' as const, message: refusal ?? '' }]),
    ...conflicts.map(({ path }) => ({
      path,
      severity: 'warning' as const,
      message: 'Changed in the cluster.',
    })),
  ];
  if (places.length === 0) {
    return undefined;
  }

  const lines = new LineCounter();
  const document = parseDocument(text, { lineCounter: lines });
  const marks = places.flatMap(({ path, severity, message }) => {
    const node = document.getIn(path, true) as { readonly range?: readonly number[] } | undefined;
    const start = node?.range?.[0];
    if (start === undefined) {
      return [];
    }

    const { line, col } = lines.linePos(start);
    return [{ startLineNumber: line, startColumn: col, severity, message }];
  });
  return marks.length === 0 ? undefined : marks;
}
