// Matching and ranking text against query words (ch16 SE1), based on the design lab's matcher (`shell-search.js`). Fold each field at most once.
//
// Every word of the query must match (AND). A word matches a field whole (100), as a prefix of it (88), at the start of one of its words or at a CamelCase hump (76) or as a
// substring (58); in the TITLE only, also loosely: by its letters in order inside ONE word ("dply" is Deployments) or by the first letters of consecutive words ("ei" is EC2
// Instances). Letters that wander across words match nothing, so a stray command never ranks (QA-SF-26). A title weighs 6, keywords 3 and the context 1.
//
// Aliases (C1e) are the one thing the mock's matcher does not have. An alias is another NAME for a row: the short name a tool gives the thing (`ws` for Workshops, `rk` for Racks), which the title does not
// hold. Ch16 SE1 ranks a name: "an exact or prefix match on an object name outranks a substring or loose match in a command or page title". So a word that is a whole alias scores what an exact title match
// does (100 x 6) and a word an alias begins with scores what a prefix of a title does (88 x 6); any other match of an alias (inside it, at the start of one of its parts) is a keyword's (x 3), and an alias
// never matches loosely. The mock's keywords keep their weight on purpose: a keyword is a word a row is found by, not a name, and many keywords the host writes are its own (a tab carries its plugin's name),
// which an exact keyword that ranked as a title would tie with the plugin's own home row.

/** An inclusive start and exclusive end, as UTF-16 string offsets. */
export type Range = readonly [start: number, end: number];
export type LabelPart = { readonly text: string; readonly match: boolean };

export type Match = { readonly score: number; readonly runs: readonly Range[] };

/** A separator of words: white space and `- _ . / : · › ( ) [ ]`. */
const SEPARATOR = /[\s\-_./:·›()[\]]/;
const EXACT_WORD_SCORE = 100;
const TITLE_WEIGHT = 6;

/** Bonus for matching multiple query words as a contiguous phrase. */
export const PHRASE_BONUS = 120;

/** A query that names the whole title, on the same scale as a whole alias. */
export function exactTitleScore(words: number): number {
  return EXACT_WORD_SCORE * TITLE_WEIGHT * words + (words > 1 ? PHRASE_BONUS : 0);
}

const LETTER = /[A-Za-z]/;
const WHITE = /\s/;

/** Maximum number of query words used for text matching. */
export const MAX_WORDS = 8;

const isSeparator = (character: string): boolean => SEPARATOR.test(character);

const ASCII = /^[\0-\x7f]*$/;
const ACCENTS = /[\u0300-\u036f]/g;

/** A text as it is compared. `at` is where each character of it stands in the text that was given, absent where that is the same. */
type Folded = { readonly text: string; readonly lower: string; readonly at?: readonly number[] };

/** The text without its accents, composed or not: a person who types "zurich" means Zürich. So it is for every script that has these marks, Greek and Cyrillic among them. Those of other scripts, as the voiced sounds of Japanese, make another letter and stay. */
function folded(text: string): Folded {
  if (ASCII.test(text)) {
    return { text, lower: text.toLowerCase() };
  }

  let plain = '';
  const at: number[] = [];
  for (let index = 0; index < text.length; index += 1) {
    const unit = text.charAt(index);
    const base = unit.normalize('NFD').replace(ACCENTS, '');
    if (base !== '') {
      plain += base.length === 1 ? base : unit;
      at.push(index);
    }
  }

  return { text: plain, lower: fold(plain), at };
}

/** A match as it is in the text that was given. A mark goes with its letter. */
const placedIn = (hit: Match, { at }: Folded, length: number): Match =>
  at === undefined
    ? hit
    : {
        score: hit.score,
        runs: hit.runs.map(([start, end]): Range => [at[start] ?? length, at[end] ?? length]),
      };

/**
 * The text in lower case, as long as the text. `toLowerCase` can make a character two (`İ`), and a range found in the lower-cased text would then point past the character it names in
 * the text the row draws; such a text is folded one code unit at a time and a unit that would grow is left as it is.
 */
function fold(text: string): string {
  const lower = text.toLowerCase();
  if (lower.length === text.length) {
    return lower;
  }

  let out = '';
  for (let index = 0; index < text.length; index += 1) {
    const unit = text.charAt(index);
    const small = unit.toLowerCase();
    out += small.length === 1 ? small : unit;
  }

  return out;
}

/** Lower-case words without accents, split on white space. Only the first `most` narrow the search. */
export function wordsOf(query: string, most = MAX_WORDS): string[] {
  const words: string[] = [];
  for (const part of query.trim().split(/\s+/)) {
    const word = folded(part).lower;
    if (word !== '') {
      words.push(word);
      if (words.length === most) {
        break;
      }
    }
  }

  return words;
}

/** Where a word of a text starts: the first character, one after a separator, or a capital after a lower-case letter. */
function boundary(text: string, index: number): boolean {
  if (index === 0) {
    return true;
  }

  const previous = text.charAt(index - 1);
  if (isSeparator(previous)) {
    return true;
  }

  const current = text.charAt(index);
  return (
    previous === previous.toLowerCase() &&
    current !== current.toLowerCase() &&
    LETTER.test(previous)
  );
}

export function mergeRuns(runs: readonly Range[]): Range[] {
  const sorted = [...runs].sort((a, b) => a[0] - b[0] || a[1] - b[1]);
  const out: Array<[number, number]> = [];
  for (const [start, end] of sorted) {
    const last = out.at(-1);
    if (last !== undefined && start <= last[1]) {
      last[1] = Math.max(last[1], end);
    } else {
      out.push([start, end]);
    }
  }

  return out;
}

/** The letters of `word`, in order, inside `lower[from, to)`; the window may be no wider than twice the word plus two, so a long word never strings far-apart letters together. */
function lettersIn(
  word: string,
  text: string,
  lower: string,
  from: number,
  to: number,
): Match | undefined {
  let found = 0;
  let end = -1;
  for (let index = from; index < to && found < word.length; index += 1) {
    if (lower.charAt(index) === word.charAt(found)) {
      found += 1;
      end = index;
    }
  }

  if (found < word.length) {
    return undefined;
  }

  // The tightest window that ends where the first pass ended: walk back from there.
  const at: number[] = [];
  for (let index = end, left = word.length - 1; index >= from && left >= 0; index -= 1) {
    if (lower.charAt(index) === word.charAt(left)) {
      at.push(index);
      left -= 1;
    }
  }

  at.reverse();
  const first = at[0] ?? 0;
  const span = (at.at(-1) ?? 0) - first + 1;
  if (span > word.length * 2 + 2) {
    return undefined;
  }

  const bonus = Math.min(12, at.filter((index) => boundary(text, index)).length * 3);
  return {
    score: 24 + Math.min(18, Math.round((18 * word.length) / span)) + bonus,
    runs: at.map((index): Range => [index, index + 1]),
  };
}

/** The first letters of consecutive words of the text: "ei" is the E of EC2 and the I of Instances. */
function initialsOf(word: string, text: string, lower: string): Match | undefined {
  const starts: number[] = [];
  for (let index = 0; index < text.length; index += 1) {
    if (boundary(text, index) && !isSeparator(text.charAt(index))) {
      starts.push(index);
    }
  }

  for (let from = 0; from + word.length <= starts.length; from += 1) {
    let all = true;
    for (let k = 0; k < word.length; k += 1) {
      if (lower.charAt(starts[from + k] ?? -1) !== word.charAt(k)) {
        all = false;
        break;
      }
    }

    if (all) {
      return {
        score: 34 + Math.min(8, word.length * 2),
        runs: Array.from({ length: word.length }, (_, k): Range => [
          starts[from + k] ?? 0,
          (starts[from + k] ?? 0) + 1,
        ]),
      };
    }
  }

  return undefined;
}

/** True when the letters of `word` come in order somewhere in `lower`: what both loose matches need, checked without making anything. */
function holdsLetters(word: string, lower: string): boolean {
  let at = 0;
  for (let index = 0; index < word.length; index += 1) {
    at = lower.indexOf(word.charAt(index), at);
    if (at < 0) {
      return false;
    }

    at += 1;
  }

  return true;
}

/** The inside of a word of the lower-cased text, one after another, as `[from, to)`. */
function* tokens(lower: string): Generator<readonly [number, number]> {
  let start = -1;
  for (let index = 0; index < lower.length; index += 1) {
    if (isSeparator(lower.charAt(index))) {
      if (start >= 0) {
        yield [start, index];
        start = -1;
      }
    } else if (start < 0) {
      start = index;
    }
  }

  if (start >= 0) {
    yield [start, lower.length];
  }
}

function matchFolded(word: string, text: string, lower: string, loose: boolean): Match | undefined {
  const at = lower.indexOf(word);
  if (at >= 0) {
    let best = at;
    if (!boundary(text, at)) {
      for (
        let next = lower.indexOf(word, at + 1);
        next >= 0;
        next = lower.indexOf(word, next + 1)
      ) {
        if (boundary(text, next)) {
          best = next;
          break;
        }
      }
    }

    let score = 58;
    if (word.length === lower.length) {
      score = EXACT_WORD_SCORE;
    } else if (best === 0) {
      score = 88;
    } else if (boundary(text, best)) {
      score = 76;
    }

    return { score, runs: [[best, best + word.length]] };
  }

  if (!loose || word.length < 2 || !holdsLetters(word, lower)) {
    return undefined;
  }

  let best: Match | undefined;
  for (const [from, to] of tokens(lower)) {
    const hit = lettersIn(word, text, lower, from, to);
    if (hit !== undefined && (best === undefined || hit.score > best.score)) {
      best = hit;
    }
  }

  return best ?? initialsOf(word, text, lower);
}

/** One word against one text: its score and the ranges it matched, or `undefined`. Only a title may match loosely: keywords and context match whole text. */
export function matchWord(word: string, text: string, loose = true): Match | undefined {
  const of = folded(text);
  const hit = matchFolded(word, of.text, of.lower, loose);
  return hit === undefined ? undefined : placedIn(hit, of, text.length);
}

/**
 * What a word is to a list of aliases (lower case, apart by white space): 100 when it is a whole alias, 88 when an alias begins with it, else 0. An occurrence of the word that does not start an alias
 * (inside one, or at the end of one) is not one: that is a keyword's match, which the caller scores.
 */
function aliasScore(word: string, lower: string): number {
  let best = 0;
  for (let at = lower.indexOf(word); at >= 0; at = lower.indexOf(word, at + 1)) {
    if (at > 0 && !WHITE.test(lower.charAt(at - 1))) {
      continue;
    }

    const after = at + word.length;
    if (after >= lower.length || WHITE.test(lower.charAt(after))) {
      return EXACT_WORD_SCORE;
    }

    best = 88;
  }

  return best;
}

export type Fields = {
  /** Primary text, eligible for loose matching and weighted above the other fields. */
  readonly title: string;
  /** Related text, weighted below the title and keywords. */
  readonly context?: string | undefined;
  /** Searchable words that are not displayed. */
  readonly keywords?: string | undefined;
  /** Alternate names separated by white space. A whole alias ranks as an exact title match; an alias prefix ranks as a title prefix. */
  readonly aliases?: string | undefined;
  /** Text to search instead of the displayed context. */
  readonly matchContext?: string | undefined;
};

/** The score of a candidate for the words of a query, or `undefined` when a word matches no field. No words: `0`, nothing to rank. */
export function scoreCandidate(words: readonly string[], fields: Fields): number | undefined {
  if (words.length === 0) {
    return 0;
  }

  const { text: title, lower: titleLower } = folded(fields.title);
  const context = fields.matchContext ?? fields.context ?? '';
  const keywords = fields.keywords ?? '';
  const aliases = fields.aliases ?? '';
  // Made at most once, and only when a word reaches them.
  let foldedContext: Folded | undefined;
  let foldedKeywords: Folded | undefined;
  let foldedAliases: Folded | undefined;
  let total = 0;
  for (const word of words) {
    let best = 0;
    const inTitle = matchFolded(word, title, titleLower, true);
    if (inTitle !== undefined) {
      best = inTitle.score * TITLE_WEIGHT;
    }

    if (keywords !== '') {
      foldedKeywords ??= folded(keywords);
      const { text, lower } = foldedKeywords;
      const inKeywords = matchFolded(word, text, lower, false);
      if (inKeywords !== undefined && inKeywords.score * 3 > best) {
        best = inKeywords.score * 3;
      }
    }

    if (aliases !== '') {
      foldedAliases ??= folded(aliases);
      const { text, lower } = foldedAliases;
      const named = aliasScore(word, lower) * TITLE_WEIGHT;
      if (named > best) {
        best = named;
      } else if (named === 0) {
        // Not the start of an alias: whatever else of it the word matches is a keyword's.
        const inAliases = matchFolded(word, text, lower, false);
        if (inAliases !== undefined && inAliases.score * 3 > best) {
          best = inAliases.score * 3;
        }
      }
    }

    if (context !== '') {
      foldedContext ??= folded(context);
      const { text, lower } = foldedContext;
      const inContext = matchFolded(word, text, lower, false);
      if (inContext !== undefined && inContext.score > best) {
        best = inContext.score;
      }
    }

    if (best === 0) {
      return undefined;
    }

    total += best;
  }

  if (words.length > 1) {
    const phrase = words.join(' ');
    if (titleLower === phrase) {
      return exactTitleScore(words.length);
    }

    if (titleLower.includes(phrase)) {
      total += PHRASE_BONUS;
    }
  }

  return total;
}

/**
 * The ranges to draw, word by word: the title where it matches the word, the context for a word the title does not hold. A word that matched only a keyword is drawn nowhere: the
 * user cannot see a keyword, and a run that points at nothing is noise.
 */
export function highlight(
  words: readonly string[],
  title: string,
  context: string,
  loose = true,
): { readonly title: Range[]; readonly context: Range[] } {
  const inTitle: Range[] = [];
  const inContext: Range[] = [];
  const foldedTitle = folded(title);
  const foldedContext = folded(context);
  for (const word of words) {
    const hit = matchFolded(word, foldedTitle.text, foldedTitle.lower, loose);
    if (hit !== undefined) {
      inTitle.push(...placedIn(hit, foldedTitle, title.length).runs);
      continue;
    }

    const other =
      context === ''
        ? undefined
        : matchFolded(word, foldedContext.text, foldedContext.lower, false);
    if (other !== undefined) {
      inContext.push(...placedIn(other, foldedContext, context.length).runs);
    }
  }

  return { title: mergeRuns(inTitle), context: mergeRuns(inContext) };
}

/** A text cut at its ranges: what a view draws, the matched parts in weight 600. Ranges that run past the text are clipped; empty ones are dropped. */
export function partsOf(text: string, ranges: readonly Range[]): LabelPart[] {
  const clipped: Range[] = [];
  for (const [start, end] of ranges) {
    const from = Math.max(0, start);
    const to = Math.min(text.length, end);
    if (to > from) {
      clipped.push([from, to]);
    }
  }

  const parts: LabelPart[] = [];
  let at = 0;
  for (const [start, end] of mergeRuns(clipped)) {
    if (start > at) {
      parts.push({ text: text.slice(at, start), match: false });
    }

    parts.push({ text: text.slice(start, end), match: true });
    at = end;
  }

  if (at < text.length) {
    parts.push({ text: text.slice(at), match: false });
  }

  return parts;
}

/**
 * A unique DOM id for an active descendant. Anything outside letters, digits and hyphen is encoded as its UTF-16 code unit,
 * so for example a space cannot collide with an underscore or a hyphen, and distinct emoji never share an id.
 */
export const domId = (prefix: string, id: string): string =>
  `${prefix}-${id.replace(/[^A-Za-z0-9-]/g, (unit) => `_${unit.charCodeAt(0).toString(16).padStart(4, '0')}`)}`;
