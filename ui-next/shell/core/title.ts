// Where a tab's title is cut when it does not fit (ch16 S17, ch12 section 7), as the mock's strip does it (`splitTitle` in shell-tabs.js): the title is drawn in two parts, a head that
// gives way with an ellipsis and a tail that keeps its end, so `{name} · {Kind}` and a long name still show what they end with. CSS decides where the cut falls (nothing is measured);
// this decides only where the two parts meet. Framework-free.

const segmenter = typeof Intl !== 'undefined' && 'Segmenter' in Intl ? new Intl.Segmenter(undefined, { granularity: 'grapheme' }) : undefined;

/** The grapheme clusters of a text, so an emoji or an accented letter is never split. */
const graphemes = (text: string): string[] => (segmenter === undefined ? Array.from(text) : Array.from(segmenter.segment(text), (part) => part.segment));

/** A title of this many graphemes or fewer is one part. */
const WHOLE = 12;
/** The longest tail the midpoint rule makes, in graphemes. */
const MAX_TAIL = 10;

/**
 * Where a title may be cut at a separator: the separators in the order they are tried, each with the longest tail it may leave (the separator included), and how many characters a title has
 * before a separator counts (`past`: the separator must come after that many, so a title that starts with one is not cut at it).
 */
export type SplitRule = { readonly marks: ReadonlyArray<readonly [mark: string, longest: number]>; readonly past: number };

/** The document tab's: the last `/`, else the last `:`, with a tail of at most 18 characters, the separator after the first character. */
export const DOCUMENT_RULE: SplitRule = { marks: [['/', 18], [':', 18]], past: 0 };

/**
 * The session tab's (the mock's `splitEnd`, shell-panel.js): the same separators and a hyphen after them, for a generated suffix (`-f8q4m`) kept whole when the tail from it is 12 characters or
 * fewer, and a separator only after the fourth character.
 */
export const SESSION_RULE: SplitRule = { marks: [['/', 18], [':', 18], ['-', 12]], past: 3 };

/**
 * The head and the tail of a title. A short title is all head. Otherwise the cut is the last separator of the rule that leaves a short enough tail (the separator stays in the tail), else the
 * title's midpoint, with a tail of at most ten graphemes.
 */
export function splitTitle(text: string, rule: SplitRule = DOCUMENT_RULE): readonly [head: string, tail: string] {
  const parts = graphemes(text);
  if (parts.length <= WHOLE) {
    return [text, ''];
  }

  for (const [mark, longest] of rule.marks) {
    const at = text.lastIndexOf(mark);
    if (at > rule.past && at < text.length - 1 && text.length - at <= longest) {
      return [text.slice(0, at), text.slice(at)];
    }
  }

  const tail = Math.min(MAX_TAIL, Math.ceil(parts.length / 2));
  return [parts.slice(0, parts.length - tail).join(''), parts.slice(parts.length - tail).join('')];
}

// The end of a resource's name that tells it from its siblings: a last part of at most six characters (`-x2kqp`, `-0`), or a longer one with a digit in it, as a generated suffix has. A last word is none.
const NAME_END = /[-/:](?:[^-/:]{1,6}|(?=[^-/:]*\d)[^-/:]{7,10})$/u;

/** A resource's name as the head that gives way and the end that stays whole: all head where it has no such end, or where the head would be under three characters. */
export function splitName(name: string): readonly [head: string, tail: string] {
  const at = name.search(NAME_END);
  return at < 3 ? [name, ''] : [name.slice(0, at), name.slice(at)];
}

// The first word of a generated name, which says which app it is: a word of two to ten characters with more of the name after it. A path's first part says where a thing is, not what it is, and is none.
const NAME_LEAD = /^[^-_/:]{2,10}(?=[-_][^/:]*$)/u;

/** The head of a resource's name as the first word, which stays whole, and what follows it, which gives way first; all of it gives way where it has no such word. */
export function splitLead(head: string): readonly [lead: string, rest: string] {
  const lead = NAME_LEAD.exec(head)?.[0] ?? '';
  return [lead, head.slice(lead.length)];
}
