/**
 * The advice about a part, as its page shows it. The text (`content/*.ts`) is editorial and plain: no markup and no links. This reads
 * what is in it: the sentences that send the reader to another part ("Use DataView when the table needs…") become related parts, and
 * the names of parts, of props and of attributes become links and code. Pure: no DOM.
 */

export type Related = {
  part: string;
  /** Why to go there, from the sentence that named it. */ note?: string;
};

export type Segment =
  | { kind: 'text'; text: string }
  | { kind: 'code'; text: string }
  | { kind: 'part'; text: string; part: string };

/** How many bullets the page shows before it folds the rest. */
export const SHOWN_BULLETS = 5;
/** How many related parts it lists. */
const MAX_RELATED = 6;

const escapeRegExp = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

// Words that look like an identifier and are not one.
const NOT_CODE = [
  'WebKit',
  'vCPU',
  'macOS',
  'iOS',
  'iPhone',
  'JavaScript',
  'TypeScript',
  'GitHub',
  'OpenAPI',
];

/** A name written in camel case twice or more (`DataTable`) is a part's; a single word (`Button`, `Link`) is also an English one. */
const isCompound = (name: string) => /[a-z0-9][A-Z]/.test(name);

/** The text before a match ends a sentence (or a quotation) there, so that a capital is a capital, not a name. */
const startsSentence = (before: string) => before === '' || /(?:[.!?]\s+|[“"(]\s*)$/.test(before);

const splitSentences = (text: string) => text.split(/(?<=[.!?])\s+(?=[A-Z“"`])/);

function alternation(parts: ReadonlySet<string>) {
  // The longest first, so that `DataTableColumn` is not read as `DataTable`.
  return [...parts]
    .sort((a, b) => b.length - a.length)
    .map(escapeRegExp)
    .join('|');
}

/** The names a sentence sends the reader to: "Use X for…", and "…, or Y when…" after it. Nothing if it does not, or if it is about the part itself. */
function referrals(
  sentence: string,
  parts: ReadonlySet<string>,
  self: string,
): Related[] | undefined {
  if (parts.size === 0) return;
  const lead = new RegExp(
    `(?:^Use |,? (?:or|and) )(${alternation(parts)})\\b\\s+(?=(?:(?:instead|directly) )*(?:for|when|to|if)\\b)`,
    'g',
  );
  const found = [...sentence.matchAll(lead)];
  if (found.length === 0 || found[0]!.index !== 0 || found.some((match) => match[1] === self))
    return;
  return found.map((match, index): Related => {
    const start = match.index + match[0].length;
    const end = found[index + 1]?.index ?? sentence.length;
    const note = sentence
      .slice(start, end)
      .replace(/^(?:(?:instead|directly) )+/, '')
      .replace(/[\s,;.]+$/, '');
    return { part: match[1]!, ...(note ? { note } : {}) };
  });
}

/** Cut a text into text, code and links to parts. `self` is the part the text is about: it is never a link. */
export function tokenize(text: string, parts: ReadonlySet<string>, self: string): Segment[] {
  const pattern = new RegExp(
    [
      '`([^`]+)`',
      '(\\b[a-z][A-Za-z0-9]*=(?:"[^"]*"|\\{[^}]*\\}))',
      ...(parts.size ? [`\\b(${alternation(parts)})\\b`] : []),
      '(\\b[a-z]+(?:[A-Z][a-z0-9]*)+\\b)',
      '(\\b(?:aria|data)(?:-[a-z0-9]+)+\\b)',
      '(\\b(?:[A-Z][a-z0-9]+){2,}\\b)',
    ].join('|'),
    'g',
  );
  const segments: Segment[] = [];
  let last = 0;
  const push = (segment: Segment) => {
    const previous = segments.at(-1);
    if (segment.kind === 'text' && previous?.kind === 'text') previous.text += segment.text;
    else if (segment.text !== '') segments.push(segment);
  };
  for (const match of text.matchAll(pattern)) {
    const [whole, ticked] = match;
    const name = parts.size ? match[3] : undefined;
    const before = text.slice(last, match.index);
    push({ kind: 'text', text: before });
    last = match.index + whole.length;
    if (ticked !== undefined) {
      push(
        parts.has(ticked) && ticked !== self
          ? { kind: 'part', text: ticked, part: ticked }
          : { kind: 'code', text: ticked },
      );
    } else if (name !== undefined) {
      const linked =
        name !== self && (isCompound(name) || !startsSentence(text.slice(0, match.index)));
      push(linked ? { kind: 'part', text: name, part: name } : { kind: 'text', text: whole });
    } else {
      push(
        NOT_CODE.includes(whole) ? { kind: 'text', text: whole } : { kind: 'code', text: whole },
      );
    }
  }
  push({ kind: 'text', text: text.slice(last) });
  return segments;
}

export type UsageReading = {
  /** What is left of the advice once the sentences that point at other parts are out of it. */
  bullets: string[];
  related: Related[];
};

/**
 * Split the advice into what stays a bullet and what is a related part: a sentence that sends the reader to another part moves out
 * of its bullet (a bullet it empties goes), and the parts the bullets that stay name follow it.
 */
export function readUsage(
  usage: readonly string[],
  parts: ReadonlySet<string>,
  self: string,
): UsageReading {
  const related: Related[] = [];
  const bullets: string[] = [];
  for (const bullet of usage) {
    const kept = splitSentences(bullet).filter((sentence) => {
      const moved = referrals(sentence, parts, self);
      if (moved) related.push(...moved);
      return !moved;
    });
    if (kept.length) bullets.push(kept.join(' '));
  }
  for (const bullet of bullets) {
    for (const segment of tokenize(bullet, parts, self))
      if (segment.kind === 'part') related.push({ part: segment.part });
  }
  // A part named twice keeps its first mention, which is the one with the reason.
  const first = new Map<string, Related>();
  for (const entry of related) if (!first.has(entry.part)) first.set(entry.part, entry);
  return { bullets, related: [...first.values()].slice(0, MAX_RELATED) };
}
