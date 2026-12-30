import type { absent as Absent, notKnown as NotKnown, PanelRead, Selected } from '@omniviewdev/kit';
import type { HostRecord } from '../resource/v2/host';
import type { PlainValue } from '../resource/v2/value';
import type { LinkedRowV2, LinkedV2 } from '../ui/extensions/v2';

// What a view reads of a record or of what is linked, as `PanelBody` takes it: the value, that there is none, or that it cannot be said. The three are told apart here, so that what was held back is never shown as none.

// The kit's two words for a value that is not shown, by the names it registers them under: the scripts of this package import nothing of the kit, which carries a stylesheet.
const absent: typeof Absent = Symbol.for('omniview.absent') as typeof Absent;
const notKnown: typeof NotKnown = Symbol.for('omniview.notKnown') as typeof NotKnown;

const pointer = (path: readonly string[]): string =>
  path.map((name) => `/${name.replaceAll('~', '~0').replaceAll('/', '~1')}`).join('');

/**
 * The value at `path` of a record's body, given to `map` where there is one. `absent` where the data says it is not there (a missing member of a record read whole, or a null). `notKnown` where it cannot be said: there is no record, the value
 * or a part of it was held back or cut, the record was not read whole and lacks it, or `map` could not tell (`undefined`).
 *
 * Where it is used: `select={pool => readField(pool, ['spec', 'limits'], limitsOf)}` of a `PanelBody`.
 */
export function readField<Value = PlainValue>(
  record: HostRecord | undefined,
  path: readonly string[],
  map?: (value: PlainValue) => Selected<Value>,
): Selected<Value> {
  if (record === undefined) {
    return notKnown;
  }

  const {
    body,
    coverage: { kind, paths, projectedFrom },
  } = record.record;
  const whole = (projectedFrom ?? kind) === 'complete';
  const at = pointer(path);
  // What the host held back, and, of a record that was not read whole, what it says was limited: the value, what holds it, or a part of it.
  const held = [...(record.covered ?? []), ...(whole ? [] : paths)];
  if (
    held.some((other) => other === at || at.startsWith(`${other}/`) || other.startsWith(`${at}/`))
  ) {
    return notKnown;
  }

  let value: PlainValue | undefined = body;
  for (const name of path) {
    value =
      typeof value === 'object' &&
      value !== null &&
      !Array.isArray(value) &&
      Object.hasOwn(value, name)
        ? (value as Readonly<Record<string, PlainValue>>)[name]
        : undefined;
    if (value === undefined) {
      break;
    }
  }

  if (value === null) {
    return absent;
  }

  if (value === undefined) {
    // A view that names its fields cuts the others away, and a record that was not read whole may not have said why.
    return whole && projectedFrom === undefined ? absent : notKnown;
  }

  if (map === undefined) {
    return value as Value;
  }

  return map(value) ?? notKnown;
}

const NOT_SHARED = Object.freeze({
  code: 'GRANT_DENIED',
  reason: 'not_lent',
  message: 'This is not shared with this plugin.',
});
const NO_ACCESS = Object.freeze({
  code: 'FORBIDDEN',
  message: 'Links are not read in this window.',
});

/**
 * The linked resources of one exact type, as a read that `PanelBody` takes: `<PanelBody read={linkedRead(linked, claims)} empty="No NodeClaims">`. "None" is drawn only where all there is was read; a type that is not shared says so, a window that may not read links says no access, and a link
 * history that is off or a list that was cut says that not all of it was read.
 */
export function linkedRead(
  linked: LinkedV2,
  type: string | { readonly type: string },
): PanelRead<readonly LinkedRowV2[] | undefined> {
  if (linked.state === 'unavailable') {
    return { data: undefined, state: { phase: 'denied', error: NO_ACCESS } };
  }

  if (linked.state !== 'ready') {
    return {
      data: undefined,
      state: { phase: linked.state === 'loading' ? 'loading' : 'unavailable' },
    };
  }

  const wanted = typeof type === 'string' ? type : type.type;
  if (linked.notLent?.includes(wanted)) {
    return { data: undefined, state: { phase: 'denied', error: NOT_SHARED } };
  }

  return {
    data: linked.rows.filter((row) => row.type === wanted),
    state: {
      phase: 'ready',
      freshness: 'live',
      coverage: linked.coverage.partial ? 'partial' : 'complete',
      ...(linked.truncated ? { truncated: 'rows' } : {}),
    },
  };
}
