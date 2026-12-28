import { isIconName, type VisualRef } from '@omniviewdev/kit';

// What a plugin hands over about a visual (a sidebar entry's key, a palette row's subject) before the host draws it: keys the window's visual store knows and a glyph of the kit's registry. The host makes every key from its
// own identifiers (`resourceVisualKey`, `typeVisualKey`, ...) and the store, fed by the backend, says what one looks like: a key that is not in the store draws the fallback, so this checks the shape only. Pure.

/** The longest key taken, in UTF-8 bytes: the host follows no longer key. A resource's key holds its whole address, which a provider's long ids can make long. */
export const VISUAL_KEY_LIMIT = 4096;

/** One of the store's five kinds of key, on one line. */
const KEY = /^(?:res|like|type|conn|folder):[^\p{Cc}\u2028\u2029]+$/u;

const encoder = new TextEncoder();

/** A key of the store the host takes (a UTF-16 unit is at most three bytes of UTF-8, so only a long key is measured). */
export function isVisualKey(value: unknown): value is string {
  return (
    typeof value === 'string' &&
    (value.length * 3 <= VISUAL_KEY_LIMIT ||
      encoder.encode(value).byteLength <= VISUAL_KEY_LIMIT) &&
    KEY.test(value)
  );
}

const isRecord = (value: unknown): value is Readonly<Record<string, unknown>> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

/**
 * A reference a plugin handed over, read member by member once and copied into a frozen object, or the problem with it: `visual` any key, `type` a type's key (`type:`), `fallback` a glyph the kit has, `marked` whether that glyph stays in the corner of a picture. `at` names it in the problem.
 * A reference that holds none of the three is `undefined`.
 */
export function visualRefOf(raw: unknown, at: string): VisualRef | string | undefined {
  if (!isRecord(raw)) {
    return `${at} is not an object`;
  }

  const { visual, type, fallback, marked } = raw;
  if (visual !== undefined && !isVisualKey(visual)) {
    return `${at}.visual is not a visual key (res:, like:, type:, conn: or folder:, at most ${String(VISUAL_KEY_LIMIT)} bytes on one line)`;
  }

  if (type !== undefined && !(isVisualKey(type) && type.startsWith('type:'))) {
    return `${at}.type is not the key of a type (type:<provider>/<type>)`;
  }

  if (fallback !== undefined && !(typeof fallback === 'string' && isIconName(fallback))) {
    return `${at}.fallback is not a glyph the kit has`;
  }

  if (marked !== undefined && typeof marked !== 'boolean') {
    return `${at}.marked is not true or false`;
  }

  if (visual === undefined && type === undefined && fallback === undefined) {
    return undefined;
  }

  return Object.freeze({
    ...(visual === undefined ? {} : { visual }),
    ...(type === undefined ? {} : { type }),
    ...(fallback === undefined ? {} : { fallback }),
    ...(marked === true ? { marked } : {}),
  });
}
