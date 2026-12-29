// The one place that hands text to the Markdown parser, whose time takes the square of what it is given. Whatever a caller asks for, what goes
// in is within the limits, with everything that is written in front of the text for the parser's sake. Nothing else in the part imports it.
import type { Code, Root, RootContent } from 'mdast';
import { fromMarkdown } from 'mdast-util-from-markdown';
import { gfmFromMarkdown } from 'mdast-util-gfm';
import { gfm } from 'micromark-extension-gfm';
import type { BlockKind } from './blocks';
import { isPhrasing, weave, type DocumentNode } from './html';
import { LONGEST, marksIn, MOST_MARKS, MOST_READ_AT_ONCE, MOST_TIMES, SPARE } from './limits';
import { page } from './page';
import { walk } from './parse';

// The parser finds bare addresses itself. The transforms look for them once more in the finished text, and can take the square of its length.
const options = {
  extensions: [gfm()],
  mdastExtensions: [gfmFromMarkdown().map((extension) => ({ ...extension, transforms: [] }))],
};

/** A text that is parsed on its own terms. */
export type Unit = {
  readonly kind: BlockKind;
  readonly text: string;
  /**
   * The names in it that the document defines. The parser reads `[name]` as a link and `[^name]` as a note only where the name is defined, so
   * they are defined again in front of the text. The ones for which there is no room are not, and are drawn as they are written.
   */
  readonly names: readonly string[];
  /** How much of the text stands in the document here and has not been parsed before. */
  readonly own: number;
};

const openCode = new WeakSet<DocumentNode>();
/** Whether the marks that close a fenced code are there. */
export const isClosed = (code: Code) => !openCode.has(code);

/** Whether a fenced code in a list or a quote ends without the marks that close it. */
function isOpen(source: string, { position }: Code): boolean {
  const start = position?.start.offset ?? 0;
  const end = position?.end.offset ?? 0;
  const mark = source[start];
  if (mark !== '`' && mark !== '~') {
    return false;
  }

  let opening = start;
  while (source[opening] === mark) {
    opening += 1;
  }

  let closing = end;
  while (closing > opening && source[closing - 1] === mark) {
    closing -= 1;
  }

  // What stands in front of the closing marks is only what the line of a quote or an item begins with.
  const line = source.lastIndexOf('\n', closing - 1) + 1;
  return (
    end - closing < opening - start || line <= start || /[^ \t>]/.test(source.slice(line, closing))
  );
}

/** Each part of the block, with the tags among them turned into elements. */
function woven(nodes: readonly DocumentNode[], inline: boolean): DocumentNode[] {
  for (const node of nodes) {
    if ('children' in node) {
      // A node that holds text holds nothing else.
      const children = woven(
        node.children,
        isPhrasing(node) ||
          node.type === 'paragraph' ||
          node.type === 'heading' ||
          node.type === 'tableCell',
      );
      (node as { children: DocumentNode[] }).children = children;
    }
  }

  return nodes.some((node) => node.type === 'html') ? weave(nodes, inline) : [...nodes];
}

/** A definition draws nothing, and ends a list or a note that would take in the block after it. */
const BETWEEN = '\n\n[ov]: x\n\n';
/** Units that are parsed in one go. To start the parser costs as much as a short paragraph does, and many at once cost more than each. */
const TOGETHER = 48;
const takesIn = ({ kind }: Unit) => kind === 'list' || kind === 'note' || kind === 'indented';
/** Code in a list that nothing closes would take in the empty line between two units. */
const standsAlone = ({ kind, text }: Unit) => kind !== 'paragraph' && /```|~~~/.test(text);

/** Units that go to the parser as one text. It answers whether it has room for one more. */
class Batch {
  readonly units: Unit[] = [];
  readonly #names = new Set<string>();
  #size = 0;
  #marks = 0;

  /** The characters that the parser is given. */
  get size(): number {
    return this.#size;
  }

  /** How many of them are the document's own. */
  get own(): number {
    return this.units.reduce((own, unit) => own + unit.own, 0);
  }

  add(unit: Unit): boolean {
    const size = unit.text.length + BETWEEN.length;
    const marks = marksIn(unit.text) + 2;
    if (this.units.length > 0) {
      let more = marks;
      let length = size;
      for (const name of unit.names) {
        more += this.#names.has(name) ? 0 : marksIn(name) + 2;
        length += this.#names.has(name) ? 0 : name.length + 7;
      }

      if (
        this.units.length >= TOGETHER ||
        standsAlone(unit) ||
        this.#size + length > LONGEST ||
        this.#marks + more > MOST_MARKS
      ) {
        return false;
      }
    }

    this.units.push(unit);
    this.#size += size;
    this.#marks += marks;
    for (const name of unit.names) {
      const length = name.length + 7;
      const more = marksIn(name) + 2;
      if (
        !this.#names.has(name) &&
        this.#size + length <= LONGEST &&
        this.#marks + more <= MOST_MARKS
      ) {
        this.#names.add(name);
        this.#size += length;
        this.#marks += more;
      }
    }

    return true;
  }

  parse(): ReadonlyArray<readonly DocumentNode[]> {
    let source = '';
    for (const name of this.#names) {
      source = name.startsWith('^') ? `[${name}]: x\n\n${source}` : `${source}[${name}]: x\n`;
    }

    const ends: number[] = [];
    for (const [at, unit] of this.units.entries()) {
      const before = this.units[at - 1];
      const isApart =
        before === undefined
          ? source === ''
          : !takesIn(before) || (!takesIn(unit) && !/^[ \t]/.test(unit.text));
      source += isApart ? (source === '' ? '' : '\n\n') : BETWEEN;
      source += unit.text;
      ends.push(source.length);
    }

    const { children }: Root = fromMarkdown(source, options);
    for (const node of walk(children)) {
      if (node.type === 'code' && isOpen(source, node)) {
        openCode.add(node);
      }
    }

    let at = 0;
    return this.units.map(({ text }, index) => {
      const end = ends[index]!;
      const nodes: RootContent[] = [];
      for (; at < children.length; at += 1) {
        const node = children[at]!;
        const start = node.position?.start.offset ?? 0;
        if (start >= end) {
          break;
        }

        if (start >= end - text.length) {
          nodes.push(node);
        }
      }

      return woven(nodes, false);
    });
  }
}

const isWithin = ({ text }: Unit) => text.length <= LONGEST && marksIn(text) <= MOST_MARKS;
/** A text that is drawn as it is written. */
export const asWritten = (text: string): readonly DocumentNode[] => [
  { type: 'written', value: text },
];

/** What stands in the place of the nodes of a unit that can be parsed later: in another step, or when the text no longer grows. */
export type Later = 'step' | 'rest';
export type Parsed = readonly DocumentNode[] | Later;

/**
 * The parser of one document. Whatever it is asked, all it parses is at most `MOST_TIMES` as long as the text, and `SPARE` more: what is
 * repeated with each unit, or parsed again for a name that is defined later, cannot make a short text a long one.
 */
export class DocumentParser {
  #spare = SPARE;
  /** What may still be parsed while the text is read, or undefined when it is drawn. */
  #reading: number | undefined;

  /** The text is another one, or has `added` characters. */
  renew(added = Infinity) {
    this.#spare = Math.min(this.#spare + added * MOST_TIMES, SPARE);
  }

  /** Does what is parsed for the outline and the notes, which has budgets of its own. */
  whileReading(read: () => void) {
    this.#reading = MOST_READ_AT_ONCE;
    try {
      read();
    } finally {
      this.#reading = undefined;
    }
  }

  /** The nodes of each unit. One that is past the limits is drawn as it is written. */
  parse(units: readonly Unit[]): readonly Parsed[] {
    const parsed: Parsed[] = [];
    const isFresh = page.isFresh;
    let batch = new Batch();
    const finish = () => {
      if (batch.units.length === 0) {
        return;
      }

      // What a text takes beyond its own share comes out of what is spare, so that no part of a document can use up that of another.
      const beyond = Math.max(batch.size - batch.own * MOST_TIMES, 0);
      if (beyond > this.#spare) {
        parsed.push(...batch.units.map(({ text, own }) => (own === 0 ? 'rest' : asWritten(text))));
      } else if (this.#takes(batch.size)) {
        this.#spare -= beyond;
        parsed.push(...batch.parse());
      } else {
        const isNever = isFresh && this.#reading === undefined;
        parsed.push(...batch.units.map(({ text }) => (isNever ? asWritten(text) : 'step')));
      }

      batch = new Batch();
    };

    for (const unit of units) {
      if (!isWithin(unit)) {
        finish();
        parsed.push(asWritten(unit.text));
      } else if (!batch.add(unit)) {
        finish();
        batch.add(unit);
      }

      if (standsAlone(unit)) {
        finish();
      }
    }

    finish();
    return parsed;
  }

  #takes(size: number): boolean {
    if (this.#reading === undefined) {
      return page.draws(size);
    }

    if (size > this.#reading) {
      return false;
    }

    this.#reading -= size;
    page.read(size);
    return true;
  }
}
