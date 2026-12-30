import { unsafeKey } from './json.js';

// What the parameters of a view may be: the host's rule for a tab's address, which the double of a view (`createViewDouble`) holds a test to.

/** What a plugin may hand over as the parameters of what it opens: how many, and how long each name and each value is. */
export const MAX_PARAMS = 16;
export const MAX_PARAM = 1024;
/** The most that the address of a view may be, encoded, parameters and all. */
export const VIEW_ADDRESS_BYTES = 8 * 1024;

// Control characters, and a surrogate that stands alone, which no address can carry.
const UNFIT = /[\p{Cc}\p{Cs}]/u;

export type ViewParams = Readonly<Record<string, string>>;

/**
 * The parameters of a view as they are kept (own keys, text, in the order of their names, the empty values left out), or why they are not taken. Plugin data and data from outside the window, read as such: nothing is cut and nothing is mended,
 * since a value cut short can name another object. One entry that does not fit refuses them all.
 */
export function readViewParams(
  input: unknown,
): { readonly params: ViewParams } | { readonly problem: string } {
  const prototype: unknown =
    typeof input === 'object' && input !== null ? Object.getPrototypeOf(input) : undefined;
  if (prototype !== Object.prototype && prototype !== null) {
    return { problem: 'the parameters are not an object of text values' };
  }

  const entries = Object.entries(input as object);
  if (entries.length > MAX_PARAMS) {
    return { problem: `the parameters are more than ${String(MAX_PARAMS)}` };
  }

  const kept: Array<readonly [string, string]> = [];
  for (const [name, value] of entries.sort(([a], [b]) => (a < b ? -1 : 1))) {
    const named = JSON.stringify(name.slice(0, 64));
    if (name === 'connection') {
      return {
        problem:
          'the parameters hold "connection", which is not a parameter: it is the connection the view is read in, and a call never changes it',
      };
    }

    if (name === '' || unsafeKey(name) || UNFIT.test(name)) {
      return { problem: `${named} cannot name a parameter` };
    }

    if (typeof value !== 'string') {
      return { problem: `the parameter ${named} is not text` };
    }

    if (name.length > MAX_PARAM || value.length > MAX_PARAM) {
      return { problem: `the parameter ${named} is longer than ${String(MAX_PARAM)} characters` };
    }

    if (UNFIT.test(value)) {
      return { problem: `the parameter ${named} holds a control character or half of a character` };
    }

    if (value !== '') {
      kept.push([name, value]);
    }
  }

  return { params: Object.freeze(Object.fromEntries(kept)) };
}
