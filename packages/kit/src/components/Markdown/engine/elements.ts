import { markEnd, type BlockKind } from './blocks';
import { MOST_IN_LINE, MOST_PIECES } from './limits';

/** The box of a code: its scroller, its language, its button and the glyph on it. */
const CODE_BOX = 12;
/** A link that leaves the app shows its host and a glyph, and says what became of a press. */
const LINK = 5;

const isWord = (code: number) =>
  (code >= 48 && code <= 57) ||
  (code >= 65 && code <= 90) ||
  code === 36 ||
  code === 95 ||
  (code >= 97 && code <= 122);

/** At most how many pieces code is coloured in: a colour never begins within a word. */
function piecesIn(source: string, start: number, end: number): number {
  let pieces = 0;
  let inLine = 0;
  let inWord = false;
  for (let at = start; at < end && pieces < MOST_PIECES; at += 1) {
    const code = source.charCodeAt(at);
    const word = isWord(code);
    if (code === 10) {
      inLine = 0;
    } else if (code > 32 && !(word && inWord) && inLine < MOST_IN_LINE) {
      pieces += 1;
      inLine += 1;
    }

    inWord = word;
  }

  return pieces;
}

/** What the marks between two places are drawn with. */
function marksOf(source: string, start: number, end: number, tag: number): number {
  let elements = 0;
  for (let at = start; at < end; at += 1) {
    switch (source.charCodeAt(at)) {
      case 91: // [
      case 47: // /
      case 87: // W
      case 119: {
        // w
        const character = source[at];
        if (
          character === '[' ||
          (character === '/' && source[at + 1] === '/' && source[at - 1] === ':') ||
          (/^w$/i.test(character ?? '') && /^ww\.$/i.test(source.slice(at + 1, at + 4)))
        ) {
          elements += LINK;
        }

        break;
      }

      case 60: {
        // <
        elements += tag;
        break;
      }

      case 42: // *
      case 95: // _
      case 96: // `
      case 124: // |
      case 126: {
        // ~
        elements += 1;
        break;
      }

      default: {
        break;
      }
    }
  }

  return elements;
}

/**
 * About how many elements a block is drawn with. It may be too many, but never less than half of what is drawn: this number is what keeps a
 * short text from filling the page.
 */
export function elementsOf(
  source: string,
  {
    kind,
    start,
    end,
    plain,
    table,
  }: {
    readonly kind: BlockKind;
    readonly start: number;
    readonly end: number;
    readonly plain: boolean;
    readonly table?: { readonly columns: number } | undefined;
  },
): number {
  if (plain || kind === 'rule') {
    return 1;
  }

  if (kind === 'fence' || kind === 'indented') {
    const code = kind === 'fence' ? source.indexOf('\n', start) : -1;
    return CODE_BOX + (code < 0 ? 0 : piecesIn(source, code, end));
  }

  // A link that is open is drawn again in each paragraph and cell within it.
  const link = /<a\s/i.test(source.slice(start, end)) ? LINK : 0;
  if (kind === 'html') {
    return 2 + marksOf(source, start, end, 2 + link);
  }

  // Each part of a table has the heading.
  let elements = kind === 'note' || kind === 'table' ? 6 + (table?.columns ?? 0) : 1;
  let isInCode = false;
  for (let line = start; line < end;) {
    const next = source.indexOf('\n', line) + 1 || source.length;
    // A line can be a paragraph, a row or a break.
    elements += 2 + link;
    let at = line;
    for (;;) {
      let text = at;
      while (source[text] === ' ' || source[text] === '\t') {
        text += 1;
      }

      if (text - at > 4 || source.slice(at, text).includes('\t')) {
        // It can be code by its indentation.
        elements += CODE_BOX / 2;
      }

      const mark = markEnd(source, text);
      if (mark === undefined || mark > next) {
        at = text;
        break;
      }

      elements += 3;
      at = mark;
    }

    if (source.startsWith('```', at) || source.startsWith('~~~', at)) {
      isInCode = !isInCode;
      elements += CODE_BOX;
    }

    elements += marksOf(source, at, next, 3 + link);
    if (isInCode) {
      elements += piecesIn(source, at, next);
    }

    line = next;
  }

  return elements;
}
