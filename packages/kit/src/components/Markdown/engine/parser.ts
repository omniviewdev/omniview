// The one place that hands text to the Markdown parser, whose time takes the square of what it is given. Whatever a caller asks for, what goes
// in is within the limits, with everything that is written in front of the text for the parser's sake. Nothing else in the part imports it.
import type { Code, Root, RootContent } from 'mdast';
import { fromMarkdown } from 'mdast-util-from-markdown';
import { gfmFromMarkdown } from 'mdast-util-gfm';
import { gfm } from 'micromark-extension-gfm';
import type { BlockKind } from './blocks';
import { isPhrasing, weave, type DocumentNode } from './html';
import {
  LONGEST,
  marksIn,
  MOST_DRAWN_AT_ONCE,
  MOST_MARKS,
  MOST_READ_AT_ONCE,
  MOST_TIMES,
  SPARE,
} from './limits';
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
  /** How much of the text stands in the document here, and is not repeated for the parser. */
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

/**
 * The parser of one document. Whatever it is asked, all it parses for one version of the text is at most `MOST_TIMES` as long as the text, and
 * `SPARE` more: what is repeated with each unit cannot make a short text a long one. The rest is drawn as it is written.
 */
export class DocumentParser {
  #spare = SPARE;
  #atOnce = MOST_READ_AT_ONCE;

  /** The text is another one, and only what is parsed from here on counts. */
  renew() {
    this.#spare = SPARE;
    this.#atOnce = MOST_READ_AT_ONCE;
  }

  /** Something is about to be drawn, in a step of its own. */
  begin() {
    this.#atOnce = MOST_DRAWN_AT_ONCE;
  }

  /** The nodes of each unit. One that is past the limits is a paragraph of the text that is written. */
  parse(units: readonly Unit[]): ReadonlyArray<readonly DocumentNode[]> {
    const parsed: Array<readonly DocumentNode[]> = [];
    let batch = new Batch();
    const finish = () => {
      // What a text takes beyond its own share comes out of what is spare, so that no part of a document can use up that of another.
      const beyond = Math.max(batch.size - batch.own * MOST_TIMES, 0);
      if (beyond > this.#spare || batch.size > this.#atOnce) {
        parsed.push(...batch.units.map(({ text }) => asWritten(text)));
      } else if (batch.units.length > 0) {
        this.#spare -= beyond;
        this.#atOnce -= batch.size;
        parsed.push(...batch.parse());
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
}
