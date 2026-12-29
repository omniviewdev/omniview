// How wide a name is at the most, by arithmetic: each character times a factor of the font size. A table judges a column's stems by it,
// before anything is drawn and with nothing measured, so the answer is the same whatever face has arrived. The factors lie above the
// advances of the UI face and its fallbacks in regular and semibold: a name may be said to be wider than it is, never narrower.

/**
 * Printable ASCII, from the space to the tilde, in hundredths of an em: the widest advance of each in the UI face in both engines,
 * regular or semibold, rounded up.
 */
const ASCII = [
  29, 32, 41, 65, 66, 85, 67, 23, 40, 40, 55, 68, 30, 48, 30, 39, 68, 68, 68, 68, 68, 68, 68, 68,
  68, 68, 30, 30, 68, 68, 68, 55, 101, 73, 67, 75, 73, 62, 60, 76, 75, 28, 57, 69, 58, 92, 76, 78,
  65, 79, 66, 66, 67, 75, 73, 102, 70, 71, 66, 40, 34, 40, 49, 48, 51, 58, 64, 59, 64, 60, 39, 64,
  62, 27, 27, 58, 27, 91, 62, 62, 63, 63, 41, 56, 39, 62, 59, 85, 57, 59, 57, 40, 37, 40, 68,
];
/** Every character of a code face. */
const CODE = 0.62;

/** Takes no room of its own: a combining mark over its letter, a joiner, a variation selector. */
const NOTHING = /[\p{Mn}\p{Me}\u200B-\u200F\u2060\uFE00-\uFE0F]/u;
/** Drawn as a pictograph, which at a small size is half as wide again as the size. */
const PICTOGRAPH = /[\u{1F000}-\u{1FAFF}\p{Extended_Pictographic}\p{Regional_Indicator}]/u;
/** Two columns: East Asian wide and fullwidth. */
const WIDE =
  /[\u1100-\u115F\u2E80-\u303E\u3041-\u33FF\u3400-\u4DBF\u4E00-\u9FFF\uA000-\uA4CF\uAC00-\uD7A3\uF900-\uFAFF\uFE30-\uFE4F\uFF00-\uFF60\uFFE0-\uFFE6\u{20000}-\u{3FFFD}]/u;
/** Letters and signs far wider than their fellows. */
const BROAD = /[ÆŒæœǄǅǆЮЩЖШФющжшфыЫΦΨΩ—‱№‰‰⁂※™©®→←↔]/u;
const HEBREW = /\p{Script=Hebrew}/u;
const THAI = /\p{Script=Thai}/u;
const CAPITAL = /[\p{Lu}\p{Lt}]/u;
const SMALL = /\p{Ll}/u;
const SPACING_MARK = /\p{Mc}/u;

function beyond(character: string): number {
  if (PICTOGRAPH.test(character)) {
    return 1.5;
  }

  if (WIDE.test(character)) {
    return 1.25;
  }

  if (BROAD.test(character)) {
    return 1.35;
  }

  if (CAPITAL.test(character)) {
    return 0.95;
  }

  if (SMALL.test(character)) {
    return 0.85;
  }

  if (SPACING_MARK.test(character)) {
    return 0.9;
  }

  if (HEBREW.test(character)) {
    return 0.82;
  }

  if (THAI.test(character)) {
    return 0.86;
  }

  // Arabic, Devanagari and every other script, and signs.
  return 1.12;
}

/** The width of `text` in ems of its font size, at the most. `code`: it is set in a code face. */
export function nameEms(text: string, code = false): number {
  let width = 0;
  // A mark over a letter takes no room; one with no letter before it is drawn beside a ring of its own.
  let bare = true;
  for (let index = 0; index < text.length; index += 1) {
    const unit = text.charCodeAt(index);
    if (unit < 128) {
      width += code ? CODE : (ASCII[unit - 32] ?? 0) / 100;
      bare = unit === 32;
      continue;
    }

    const character = String.fromCodePoint(text.codePointAt(index)!);
    index += character.length - 1;
    if (NOTHING.test(character)) {
      width += bare ? 0.6 : 0;
    } else {
      width += beyond(character);
    }

    bare = false;
  }

  return width;
}
