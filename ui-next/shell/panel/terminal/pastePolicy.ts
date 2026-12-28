// When a paste is asked about, and what the question shows (#697 step 5, the setting `multiLinePasteWarning`). Pure.
//
// A paste of more than one line is what runs commands the person did not type one at a time: at a prompt that has not asked for bracketed paste every line is run as it arrives. `never` never asks; `always` asks for such a paste; `auto`
// asks for it only when the program has NOT asked for bracketed paste, because a program that did tells a paste from typing and holds the lines (a shell with bracketed paste puts them on its edit line and runs none), so the question
// would be a second one about what is already guarded. One trailing newline does not make a paste of one line a paste of two (`echo hi` copied with its newline is one command, and a line of a file copied whole has one).

export const PREVIEW_LINES = 3;
export const PREVIEW_COLUMNS = 30;

/** The line breaks a paste may hold: CRLF, CR and LF (the emulator turns each into the Enter key), and the two Unicode separators. */
const BREAK = /\r\n|[\r\n\u2028\u2029]/;
const BREAKS = /\r\n|[\r\n\u2028\u2029]/g;

/** The text without ONE trailing line break. */
function withoutTrailingBreak(text: string): string {
  if (text.endsWith('\r\n')) {
    return text.slice(0, -2);
  }

  const last = text.at(-1);
  return last !== undefined && /[\r\n\u2028\u2029]/.test(last) ? text.slice(0, -1) : text;
}

/** Whether the paste has more than one line, not counting one trailing line break. */
export function isMultiLine(text: string): boolean {
  return BREAK.test(withoutTrailingBreak(text));
}

export type MultiLineWarning = 'auto' | 'always' | 'never';

/** Whether this paste is asked about, for the setting and for whether the program asked for bracketed paste. */
export function needsWarning(setting: MultiLineWarning, text: string, bracketed: boolean): boolean {
  if (setting === 'never' || (setting === 'auto' && bracketed)) {
    return false;
  }

  return isMultiLine(text);
}

/** What the dialog shows of a paste: the first lines, cut, how many lines there are more, and how many in all. */
export type PastePreview = {
  readonly lines: readonly string[];
  readonly more: number;
  readonly total: number;
};

/** The characters a control makes visible: a pasted line must never be drawn as something other than what it is (an ESC, a tab, a bell). Each becomes its picture in the Control Pictures block. */
const CONTROLS = /[\u0000-\u001f\u007f]/g;
const picture = (character: string): string =>
  character === '\u007f' ? '␡' : String.fromCodePoint(0x2400 + character.charCodeAt(0));

/** One line, cut at `PREVIEW_COLUMNS` characters (code points: an emoji is not split) with an ellipsis, its controls drawn as pictures. */
function cut(line: string): string {
  const shown = line.replace(CONTROLS, picture);
  const characters = Array.from(
    shown.length > PREVIEW_COLUMNS * 2 + 2 ? shown.slice(0, PREVIEW_COLUMNS * 2 + 2) : shown,
  );
  return characters.length > PREVIEW_COLUMNS
    ? `${characters.slice(0, PREVIEW_COLUMNS).join('')}…`
    : characters.join('');
}

/**
 * The preview of a paste: the first `PREVIEW_LINES` lines, each cut at `PREVIEW_COLUMNS` characters, and the number of lines. Bounded by the size of the preview and by one pass of the text to count its lines, whatever the paste
 * is (a megabyte of 20,000 lines is a count and three short strings): nothing of the rest is copied, split or laid out.
 */
export function previewOf(text: string): PastePreview {
  const body = withoutTrailingBreak(text);
  const lines: string[] = [];
  let from = 0;
  let total = 1;
  for (const found of body.matchAll(BREAKS)) {
    total += 1;
    if (lines.length < PREVIEW_LINES) {
      lines.push(cut(body.slice(from, found.index)));
      from = found.index + found[0].length;
    }
  }

  if (lines.length < PREVIEW_LINES) {
    lines.push(cut(body.slice(from)));
  }

  return { lines, more: Math.max(0, total - lines.length), total };
}

/** The paste as one line: the lines joined by a space, the one trailing break dropped, and an empty line leaves no run of spaces. */
export function oneLineOf(text: string): string {
  return withoutTrailingBreak(text)
    .split(BREAK)
    .filter((line, index, all) => line !== '' || (all.length === 1 && index === 0))
    .join(' ');
}
