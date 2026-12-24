import type { ScopeDimensionV1, ScopeSelectionV1 } from '@omniviewdev/runtime/ui/pages/v1';

// What a scope face says of what is chosen (SC1): at most 24 characters (`ShellScopeFace.text`), in the plugin's words.

/** The most characters of a face's text (ch16 S10). */
export const FACE_LIMIT = 24;

/**
 * Every value: the dimension's `all`. One or two values: the values, joined by ", ", when that fits in 24 characters. Otherwise how many: its number and the dimension's `other` ("3 zones"). One value that does not fit alone
 * is cut with an ellipsis, since "1 zones" is not a count a person can read.
 */
export function faceText(dimension: ScopeDimensionV1, selection: ScopeSelectionV1): string {
  if (selection.match === 'any' || selection.values.length === 0) {
    return dimension.words.all;
  }

  const { values } = selection;
  if (values.length <= 2) {
    const joined = values.join(', ');
    if (joined.length <= FACE_LIMIT) {
      return joined;
    }

    if (values.length === 1) {
      return `${joined.slice(0, FACE_LIMIT - 1)}…`;
    }
  }

  return `${String(values.length)} ${dimension.words.other}`;
}
