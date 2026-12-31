// Where a tab's title is cut when it does not fit (ch16 S17, ch12 section 7), as the mock's strip does it (`splitTitle` in shell-tabs.js): the title is drawn in two parts, a head that
// gives way with an ellipsis and a tail that keeps its end, so `{name} · {Kind}` and a long name still show what they end with. CSS decides where the cut falls (nothing is measured);
// this decides only where the two parts meet. Framework-free.

const segmenter =
  typeof Intl !== 'undefined' && 'Segmenter' in Intl
    ? new Intl.Segmenter(undefined, { granularity: 'grapheme' })
    : undefined;

/** The grapheme clusters of a text, so an emoji or an accented letter is never split. */
const graphemes = (text: string): string[] =>
  segmenter === undefined
    ? Array.from(text)
    : Array.from(segmenter.segment(text), (part) => part.segment);

/** A title of this many graphemes or fewer is one part, where the rule says no other. */
const WHOLE = 12;
/** The longest tail the midpoint rule makes, in graphemes. */
const MAX_TAIL = 10;

/**
 * Where a title may be cut at a separator: the separators in the order they are tried, each with the longest tail it may leave (the separator included), and how many characters a title has
 * before a separator counts (`past`: the separator must come after that many, so a title that starts with one is not cut at it). `whole`: how many graphemes are one part.
 */
export type SplitRule = {
  readonly marks: ReadonlyArray<readonly [mark: string, longest: number]>;
  readonly past: number;
  readonly whole?: number;
};

/** The document tab's: the last `/`, else the last `:`, with a tail of at most 18 characters, the separator after the first character. */
export const DOCUMENT_RULE: SplitRule = {
  marks: [
    ['/', 18],
    [':', 18],
  ],
  past: 0,
};

/**
 * The session tab's (the mock's `splitEnd`, shell-panel.js): the same separators and a hyphen after them, for a generated suffix (`-f8q4m`) kept whole when the tail from it is 12 characters or
 * fewer, and a separator only after the fourth character.
 */
export const SESSION_RULE: SplitRule = {
  marks: [
    ['/', 18],
    [':', 18],
    ['-', 12],
  ],
  past: 3,
};

/** The name of a place, a connection: a short one keeps its end too, since that is where `eks-prod-eu` and `eks-prod-us` differ. */
export const PLACE_RULE: SplitRule = { ...DOCUMENT_RULE, whole: 6 };

/**
 * The head and the tail of a title. A short title is all head. Otherwise the cut is the last separator of the rule that leaves a short enough tail (the separator stays in the tail), else the
 * title's midpoint, with a tail of at most ten graphemes.
 */
export function splitTitle(
  text: string,
  rule: SplitRule = DOCUMENT_RULE,
): readonly [head: string, tail: string] {
  const parts = graphemes(text);
  if (parts.length <= (rule.whole ?? WHOLE)) {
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

// How much of a long end is kept: enough to tell siblings apart, so that the beginning, which says which app it is, has the rest of the room.
const NAME_KEPT = 4;

/** A resource's name as the head that gives way and the end that stays whole, the last four characters of a longer one: all head where it has no such end, or where the head would be under three characters. */
export function splitName(name: string): readonly [head: string, tail: string] {
  const at = name.search(NAME_END);
  if (at < 3) {
    return [name, ''];
  }

  const cut = Math.max(at, name.length - NAME_KEPT);
  return [name.slice(0, cut), name.slice(cut)];
}

// How much of a name's beginning still says which one it is: names with this much in common are siblings.
const SIBLINGS = 4;
// How far before the first difference a word may begin that is drawn whole.
const WORD = 12;
/** How many characters of the code of a key are said, at first and where those of two keys are the same. */
export const CODE = 4;
export const LONG_CODE = 8;

/** A code of a key (FNV-1a, mixed so that keys that differ in one character have codes that differ in most), so that it is the same in every list and says nothing of the key, which may hold an address or worse. */
export function codeOf(key: string): string {
  let hash = 0x81_1c_9d_c5;
  for (let at = 0; at < key.length; at += 1) {
    hash = Math.imul(hash ^ key.charCodeAt(at), 0x01_00_01_93);
  }

  hash = Math.imul(hash ^ (hash >>> 16), 0x85_eb_ca_6b);
  hash = Math.imul(hash ^ (hash >>> 13), 0xc2_b2_ae_35);
  hash ^= hash >>> 16;
  return (hash >>> 0).toString(16).padStart(LONG_CODE, '0');
}

/** Where the word begins that holds the character `at`, at most `most` before it: after a `/`, a `:` or a space, else after a hyphen or a dot. At the very end, the last few characters: `least` of them. */
function wordAt(parts: readonly string[], at: number, most: number, least: number): number {
  const from = Math.max(0, Math.min(at, parts.length - least));
  for (const mark of [/[/:\s]/u, /[-_.]/u]) {
    for (let start = from; start > 0 && from - start <= most; start -= 1) {
      if (mark.test(parts[start - 1])) {
        return start;
      }
    }
  }

  return Math.max(0, from - Math.min(4, most));
}

/** Where a part of a name begins that is cut at both its ends: at the word that holds the character `at`, and where only a hyphen or a dot is before that, with the words before it that fit (`west-1`, since a digit alone says little). */
function partAt(parts: readonly string[], at: number, most: number, least: number): number {
  const near = wordAt(parts, at, most, least);
  if (/[/:\s]/u.test(parts[near - 1] ?? '')) {
    return near;
  }

  for (let start = Math.max(1, at - most); start < near; start += 1) {
    if (/[-_.]/u.test(parts[start - 1])) {
      return start;
    }
  }

  return near;
}

/** The ways to cut a name where it first differs from another (`same` characters in common), the best first, each in the parts of `cutNames`. */
function waysOf(
  parts: readonly string[],
  same: number,
  max: number,
  least: number,
): ReadonlyArray<readonly string[]> {
  const said = (from: number, to = parts.length): string => parts.slice(from, to).join('');
  // The room beside two ellipses, most of it for the part that differs.
  const end = Math.floor((max - 2) * 0.4);
  const middle = max - 2 - end;
  const tail = [said(parts.length - end)];
  if (same === 0) {
    return [[said(0, middle + 1), said(middle + 1, parts.length - end), ...tail]];
  }

  const ways: Array<readonly string[]> = [];
  const whole = [WORD, Math.floor(middle / 2)]
    .map((most) => wordAt(parts, same, most, least))
    .find((from) => from > 0 && parts.length - from < max);
  if (whole !== undefined) {
    ways.push(['', said(0, whole), said(whole)]);
  }

  // An end of a few characters says little: the part that differs has its room too where it does without.
  if (end < 4) {
    const from = partAt(parts, same, max - 3, least);
    if (from > 0 && from + max - 2 < parts.length) {
      ways.push(['', said(0, from), said(from, from + max - 2), said(from + max - 2)]);
    }
  }

  const start = partAt(parts, same, Math.floor(middle / 2), least);
  if (start > 0 && start + middle < parts.length - end) {
    ways.push([
      '',
      said(0, start),
      said(start, start + middle),
      said(start + middle, parts.length - end),
      ...tail,
    ]);
  }

  return ways;
}

/** The name with the code of its key at its end. Where there is no room to say anything beside the code, the part that differs is what is left out last. */
function codedOf(
  parts: readonly string[],
  same: number,
  max: number,
  code: string,
): readonly string[] {
  const mark = `(${code})`;
  const room = Math.max(0, max - 2 - mark.length);
  const start = same === 0 ? 0 : partAt(parts, same, Math.floor(Math.max(room, max) / 2), 1);
  const said = (from: number, to = parts.length): string => parts.slice(from, to).join('');
  if (room < 4) {
    return ['', said(start), mark];
  }

  return start === 0
    ? [said(0, room), said(room), mark]
    : ['', said(0, start), said(start, start + room), said(start + room), mark];
}

/** The code of the key where the name, a connection's label, ends with it, and the name before it. A code says nothing in part, so it is never cut. */
function labelledOf(
  name: string,
  key: string,
): { readonly name: string; readonly code: string } | undefined {
  const found = /^(.*) \((?:.*, )?([\da-f]+)\)$/su.exec(name);
  return found !== null && found[2].length >= CODE && codeOf(key).startsWith(found[2])
    ? { name: found[1], code: found[2] }
    : undefined;
}

/** What is drawn of a name in parts: an ellipsis for each that is left out. */
export const drawnText = (parts: readonly string[]): string =>
  parts.map((part, at) => (at % 2 === 0 ? part : '…')).join('');

/** Whether what is drawn can be read as `name`: what stands between its ellipses, one of the name's own or not, is in it in order, the first at its start and the last at its end. */
function readsAs(drawn: string, name: string): boolean {
  const parts = drawn.split('…');
  let at = 0;
  for (let i = 0; i < parts.length; i += 1) {
    const part = parts[i];
    if (i === parts.length - 1) {
      return name.length - part.length >= at && name.endsWith(part);
    }

    const found = i === 0 ? (name.startsWith(part) ? 0 : -1) : name.indexOf(part, at);
    if (found === -1) {
      return false;
    }

    at = found + part.length;
  }

  return true;
}

/** How many characters each long name shares with the others, the most first, and at last none: where it can be cut. */
function sharedOf(
  names: readonly string[],
  long: ReadonlyMap<string, readonly string[]>,
): ReadonlyMap<string, readonly number[]> {
  const shared = new Map<string, readonly number[]>();
  for (const [name, parts] of long) {
    const counts = new Set<number>();
    for (const other of names) {
      if (other !== name) {
        let units = 0;
        let same = 0;
        while (same < parts.length && other.startsWith(parts[same], units)) {
          units += parts[same].length;
          same += 1;
        }

        counts.add(same < SIBLINGS ? 0 : same);
      }
    }

    shared.set(
      name,
      [...counts, 0].sort((a, b) => b - a),
    );
  }

  return shared;
}

/**
 * How the names of a list that are longer than `max` characters are cut: the beginning that a name shares with its siblings goes first, up to the word in which they differ, and then the middle. A name alone keeps its beginning and its end. The
 * answer has the parts of each name that is cut, in turn drawn and left out (the first is empty where the beginning is left out). `names` gives each name the key of what it names, and `least` is how few characters may stand alone at the end.
 *
 * What is drawn stands for one name. A cut that could be read as another name of the list is none: a name that has no other cut is drawn with the code of its key, which is the same in every list. So no two are drawn alike, and what was drawn
 * of one is not drawn of another that was in the list with it, whatever the order is and whichever leave. Once one has left, another that comes later may be drawn as it was: only a memory of all that was ever drawn could tell.
 */
export function cutNames(
  names: ReadonlyMap<string, string>,
  limit: number | ((name: string) => number),
  least = 4,
): ReadonlyMap<string, readonly string[]> {
  const maxOf = typeof limit === 'number' ? () => limit : limit;
  const long = new Map<string, readonly string[]>();
  for (const name of names.keys()) {
    const max = maxOf(name);
    const parts = name.length <= max ? undefined : graphemes(name);
    if (parts !== undefined && parts.length > max) {
      long.set(name, parts);
    }
  }

  const cut = new Map<string, readonly string[]>();
  if (long.size === 0) {
    return cut;
  }

  const all = [...names.keys()];
  const codes = new Map<string, Set<string>>();
  for (const key of names.values()) {
    const short = codeOf(key).slice(0, CODE);
    codes.set(short, (codes.get(short) ?? new Set<string>()).add(key));
  }

  const shared = sharedOf(all, long);
  for (const [name, parts] of long) {
    const max = maxOf(name);
    const key = names.get(name) ?? '';
    const counts = shared.get(name) ?? [0];
    const another = (way: readonly string[]): boolean => {
      const drawn = drawnText(way);
      return all.some((other) => other !== name && readsAs(drawn, other));
    };

    const own = labelledOf(name, key);
    const way =
      own === undefined
        ? counts.flatMap((same) => waysOf(parts, same, max, least)).find((one) => !another(one))
        : undefined;
    if (way !== undefined) {
      cut.set(name, way);
      continue;
    }

    const said = own === undefined ? parts : graphemes(own.name);
    const same = counts.filter((count) => count > 0).at(-1) ?? 0;
    const code = codeOf(key);
    const short = codedOf(said, same, max, own?.code ?? code.slice(0, CODE));
    // The whole code where another key has the same beginning, or another name reads as this one with it.
    cut.set(
      name,
      codes.get(code.slice(0, CODE))?.size === 1 && !another(short)
        ? short
        : codedOf(said, same, max, code),
    );
  }

  return cut;
}

/**
 * The names of a list (`cutNames`) that the usual cut would draw alike, in the parts of the cut that keeps what differs. `ends` says what is surely drawn of a name that is cut as usual, or nothing where that says too little to be drawn at all. A
 * name whose ends no other has is not in the answer: it is cut as it is where it stands alone.
 */
export function cutAlike(
  names: ReadonlyMap<string, string>,
  max: number,
  ends: (name: string) => string | undefined,
): ReadonlyMap<string, readonly string[]> {
  const like = new Map<string | undefined, number>();
  for (const name of names.keys()) {
    const said = ends(name);
    like.set(said, (like.get(said) ?? 0) + 1);
  }

  return new Map(
    [...cutNames(names, max)].filter(([name]) => {
      const said = ends(name);
      return said === undefined || like.get(said) !== 1;
    }),
  );
}

/** A title that says `{name} · {Kind}` as its two parts. */
export function kindOf(title: string): readonly [name: string, kind: string] {
  const at = title.lastIndexOf(' · ');
  return at > 0 ? [title.slice(0, at), title.slice(at)] : [title, ''];
}

/** What a tab surely draws of a name: its first letters and its end, of a resource's name the one that `splitName` keeps. */
export function tabEnds(name: string): string {
  const [head, tail] = splitName(name);
  const [start, end] = tail === '' ? splitTitle(name) : [head, tail];
  return `${start.slice(0, SIBLINGS)}\u0000${end}`;
}

/** What the row of places and its header surely draw of a name: its first letters and its end. */
export function placeEnds(name: string): string {
  const [head, tail] = splitTitle(name, PLACE_RULE);
  return `${head.slice(0, SIBLINGS)}\u0000${tail}`;
}

/** The names in at most `max` characters, as a text: the middle of a long one is left out, and what differs stays (`cutAlike`). `names` gives each name the key of what it names. */
export function shortNames(
  names: ReadonlyMap<string, string>,
  max: number,
): ReadonlyMap<string, string> {
  const middle = (name: string): string => {
    const parts = name.length <= max ? [] : graphemes(name);
    return parts.length <= max
      ? name
      : `${parts.slice(0, Math.ceil(max / 2) - 1).join('')}…${parts.slice(-Math.floor(max / 2)).join('')}`;
  };

  const cut = cutAlike(names, max, middle);
  return new Map(
    [...names.keys()].map((name) => {
      const parts = cut.get(name);
      return [name, parts === undefined ? middle(name) : drawnText(parts)];
    }),
  );
}

const JOINT = ' · ';

/** Where a tab is, as its words say it: the parts of a place are joined by a dot. `connection`: the one it is in, by its key and what it is called, whose name may say its app after the same dot. */
export type Place = {
  readonly text: string;
  readonly connection?: { readonly id: string; readonly names: readonly string[] } | undefined;
};

/** The parts of two names with the dot between them, in the parts of `cutNames`. */
function joined(before: readonly string[], after: readonly string[]): readonly string[] {
  const [first, ...rest] = after;
  return before.length % 2 === 0
    ? [...before, JOINT + first, ...rest]
    : [...before.slice(0, -1), `${before[before.length - 1]}${JOINT}${first}`, ...rest];
}

/**
 * How the places of a strip are cut, part by part (`cutNames`), so that a connection is drawn with one code, its own, whatever stands beside it, and a group is read beside it. `limit` says how long a part may be, by how many parts its place
 * has and whether it is the connection's; a place that is no longer than one part may be alone is left whole.
 */
export function cutPlaces(
  places: Iterable<Place>,
  limit: (count: number, own: boolean) => number,
  least = 4,
): ReadonlyMap<string, readonly string[]> {
  const split = new Map<string, readonly string[]>();
  const keys = new Map<string, string>();
  const owned = new Set<string>();
  const most = new Map<string, number>();
  for (const { text, connection } of places) {
    const parts = text.split(JOINT);
    split.set(text, parts);
    const called = connection?.names.map((name) => name.split(JOINT)[0]) ?? [];
    for (const part of parts) {
      const own = called.includes(part);
      // Two connections of one name have one text, and what stands beside it tells them apart.
      if (
        connection !== undefined &&
        own &&
        (!owned.has(part) || connection.id < (keys.get(part) ?? ''))
      ) {
        keys.set(part, connection.id);
        owned.add(part);
      } else if (!keys.has(part)) {
        keys.set(part, part);
      }

      most.set(part, Math.min(most.get(part) ?? Infinity, limit(parts.length, own)));
    }
  }

  const cut = cutNames(keys, (part) => most.get(part) ?? 0, least);
  const whole = limit(1, false);
  const out = new Map<string, readonly string[]>();
  for (const [text, parts] of split) {
    if (text.length > whole && parts.some((part) => cut.has(part))) {
      out.set(text, parts.map((part) => cut.get(part) ?? [part]).reduce(joined));
    }
  }

  return out;
}
