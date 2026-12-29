// A Markdown text as blocks that are parsed when they are drawn. A text that grows at its end is read again from its last block only, and
// every block before that one is the same object as before, so nothing that shows it renders again.
import type { FootnoteDefinition, FootnoteReference, Table, TableRow } from 'mdast';
import { cutAt, type BlockKind, type Cut, type OpenMark } from './blocks';
import { elementsOf } from './elements';
import { decode, elementNamesIn, openAfter, weave, type DocumentNode, isPhrasing } from './html';
import {
  DEEPEST_DRAWN,
  LONGEST,
  LONGEST_ADDRESS,
  marksIn,
  MOST_ELEMENTS,
  MOST_IN_BLOCK,
  MOST_MARKS,
  MOUNTED_WHOLE,
  READ_DEFINITIONS,
  READ_TITLES,
  weightOf,
} from './limits';
import { definedIn, identifierOf, namesIn, noteReferencesIn, textOf, walk, wordsOf } from './parse';
import { page } from './page';
import { asWritten, DocumentParser, type Later, type Parsed, type Unit } from './parser';
import type { MarkdownHeading } from '../types';
import { settle } from './settle';
import { cutAt as cutText, isForeign, isInvolved, withoutLooseSkin } from './tangle';
import { slugOf, Slugs } from './slug';

/** The levels of a heading. */
type Level = MarkdownHeading['level'];

export type Block = {
  /** The place among the blocks of the document. */
  readonly id: number;
  readonly kind: BlockKind;
  readonly text: string;
  /** The heading of the table that this is a later part of. */
  readonly head: string;
  readonly marks: number;
  readonly plain: boolean;
  readonly ordinal: number | undefined;
  /** A part of a table that has others: its columns have the width of theirs. */
  readonly split: boolean;
  /** A part of a list that goes on from the one before it. */
  readonly follows: boolean;
  /** The list has empty lines between its items, in this part or another. */
  readonly loose: boolean;
  /** A note whose name another one has. It is drawn where it stands. */
  isExtra?: boolean;
  /** The ids of its headings, in order. */
  readonly slugs: readonly string[];
  /** The names in brackets that another block may define. One that begins with `^` is that of a note. */
  names: readonly string[];
  /** What this block was parsed to, and which of its names were defined then. */
  parsed?: { readonly key: string; readonly nodes: readonly DocumentNode[] };
  /** It could not be parsed when it was last asked for, and what it waits for. */
  waits?: Later;
  /** What its names stood for when that was last asked. */
  named?: Named;
  /** The parsed rows of a table, a few at a time, by their text. */
  rows?: ReadonlyMap<string, readonly DocumentNode[]>;
};

type Named = {
  /** That of the definitions it was read from. */
  readonly version: number;
  /** The names that are defined, and their places among the names of the block. */
  readonly names: readonly string[];
  readonly key: string;
  /** Those and the number of what each stands for. */
  readonly stamp: string;
};

/** Blocks that stand inside HTML tags which span them, such as a `<details>`. */
export type Region = {
  readonly id: number;
  readonly kind: 'region';
  readonly members: readonly Block[];
};
export type Item = Block | Region;

export type Note = {
  readonly identifier: string;
  readonly number: number;
  readonly references: number;
  /** The block that defines it. */
  readonly block: Block;
  /** What it names, as in `stampOf`. */
  readonly stamp: string;
};

/** The items that are mounted together. */
export type Group = {
  /** The place of its first block. */
  readonly id: number;
  readonly items: readonly Item[];
  readonly notes?: readonly Note[];
  /** About how high it is, in px, until it has been measured. */
  readonly height: number;
};

export type Snapshot = {
  /** Another number for another text, and the same one for a text that grew. */
  readonly text: number;
  /** Only what is near the view is mounted. A document that is mounted whole stays so while it grows. */
  readonly isWindowed: boolean;
  /** About how many elements all of it is drawn with. */
  readonly elements: number;
  readonly groups: readonly Group[];
  readonly headings: readonly MarkdownHeading[];
};

export type NotePlace = { readonly number: number; readonly occurrence: number };
/** Where a `#link` leads: the end of the id of the element, and the block that has it. */
export type Place = { readonly key: string; readonly block: number };

const GROUP_HEIGHT = 600;
const REGION_SIZE = 64 * 1024;
const REGION_BLOCKS = 400;
const ROWS = 16;
/** The words of an HTML block that has more than Latin letters. */
const MOST_FOREIGN = 64 * 1024;
/** The characters of a word of letters that join, stack or turn. */
const ENDLESS_WORD = 1024;
/** The characters of a heading in the outline. */
const cut = (heading: string) => cutText(heading, 300);
/** After this long without more text, blocks are parsed again for the names that were defined meanwhile. */
const REST = 500;
/** The place of the first note among the blocks: behind every one of them. */
const NOTES = 2 ** 40;
export const notePlace = (number: number) => NOTES + number;
const LINE = 20;
const LETTERS = 110;

/** What is left of the budget for blocks that are parsed before they are drawn. */
class Budget {
  #left: number;

  constructor(size: number) {
    this.#left = size;
  }

  /** Whether one more block may be parsed. The last block of a text that grows is read again and again, and is not `counted`. */
  takes({ text, marks }: Pick<Block, 'text' | 'marks'>, isCounted: boolean): boolean {
    if (this.#left <= 0) {
      return false;
    }

    if (isCounted) {
      this.#left -= weightOf(text.length, marks);
    }

    return true;
  }
}

const COMMENT = /^ {0,3}<!--/;
/** Whether anything of a block is seen where it stands. */
const isShown = ({ kind, text, plain, parsed, isExtra }: Block) =>
  plain ||
  ((kind !== 'note' || isExtra === true) &&
    parsed?.nodes.length !== 0 &&
    !(
      kind === 'html' &&
      COMMENT.test(text) &&
      text.trimEnd().indexOf('-->') === text.trimEnd().length - 3
    ));

function heightOf({ kind, text }: Block): number {
  let lines = 0;
  for (let at = 0; at < text.length;) {
    const next = text.indexOf('\n', at);
    const end = next < 0 ? text.length : next;
    lines += kind === 'fence' || kind === 'indented' ? 1 : Math.ceil((end - at) / LETTERS);
    at = end + 1;
  }

  if (kind === 'heading') {
    return 40;
  }

  return lines * (kind === 'table' ? LINE + 9 : LINE) + (kind === 'fence' ? 56 : 8);
}

/** Puts blocks into items and groups, in order and for good: what is placed never moves when more follow. */
class Layout {
  readonly closed: Group[] = [];
  #items: Item[] = [];
  #height = 0;
  #members: Block[] = [];
  #tags: readonly string[] = [];
  #size = 0;

  copy(): Layout {
    const copy = new Layout();
    copy.#items = [...this.#items];
    copy.#height = this.#height;
    copy.#members = [...this.#members];
    copy.#tags = this.#tags;
    copy.#size = this.#size;
    return copy;
  }

  add(block: Block) {
    if (!isShown(block)) {
      return;
    }

    if (this.#members.length > 0 || (block.kind === 'html' && !block.plain)) {
      if (block.kind === 'html') {
        this.#tags = openAfter(block.text, this.#tags);
      }

      if (this.#members.length > 0 || this.#tags.length > 0) {
        this.#members.push(block);
        this.#size += block.text.length;
        if (this.#tags.length === 0) {
          this.#closeRegion(true);
        } else if (this.#size > REGION_SIZE || this.#members.length > REGION_BLOCKS) {
          // The tag is most likely never closed, and a region is mounted as one.
          this.#closeRegion(false);
        }

        return;
      }
    }

    this.#push(block, heightOf(block));
  }

  /** The groups with what is still open closed. */
  finish(): readonly Group[] {
    this.#closeRegion(true);
    this.#closeGroup();
    return this.closed;
  }

  #closeRegion(whole: boolean) {
    const members = this.#members;
    this.#members = [];
    this.#tags = [];
    this.#size = 0;
    const [first] = members;
    if (first === undefined) {
      return;
    }

    if (whole) {
      let height = 0;
      for (const member of members) {
        height += heightOf(member);
      }

      this.#push(members.length === 1 ? first : { id: first.id, kind: 'region', members }, height);
    } else {
      for (const member of members) {
        this.#push(member, heightOf(member));
      }
    }
  }

  #push(item: Item, height: number) {
    this.#items.push(item);
    this.#height += height;
    if (this.#height >= GROUP_HEIGHT) {
      this.#closeGroup();
    }
  }

  #closeGroup() {
    const [first] = this.#items;
    if (first !== undefined) {
      this.closed.push({ id: first.id, items: this.#items, height: this.#height });
      this.#items = [];
      this.#height = 0;
    }
  }
}

/** What blocks define for the others. The one for the last blocks stands on the one for those that no longer change. */
class Index {
  /** The addresses by the names of the links. What depends on one keeps its number, as an address can be long. */
  readonly links = new Map<string, { readonly url: string; readonly number: number }>();
  readonly notes = new Map<string, Block>();
  readonly headings: MarkdownHeading[] = [];
  /** The blocks that hold a heading, by its id. */
  readonly places = new Map<string, number>();
  /** The blocks that hold an element that the author gave a name. */
  readonly names = new Map<string, number>();
  /** The blocks that refer to notes. */
  readonly noted: Block[] = [];

  readonly slugs: Slugs;

  constructor(base?: Index) {
    this.slugs = new Slugs(base?.slugs);
  }
}

/** A block that has not been given its ids yet. */
type Draft = Omit<Block, 'slugs'> & { slugs: readonly string[] };

/** A heading whose words are what is written: no mark, reference, tag or bare address. */
const BARE = /^[^*_`~[\]<>&\\!:@]*$/;
const NESTED_HEADING =
  /(?:^|\n)[ \t>*+\-\d.)]*#{1,6}[ \t]|\S[ \t]*\n[ \t>]*(?:=+|-+)[ \t]*(?:\n|$)/;

/** The words of a heading as they are written, without the marks around them. */
function writtenHeading(source: string): Pick<MarkdownHeading, 'level' | 'text'> {
  const line = source.trim();
  const level = /^#+/.exec(line)?.[0].length ?? 1;
  const words = line.slice(level).trim();
  let end = words.length;
  while (words[end - 1] === '#') {
    end -= 1;
  }

  // Marks at the end close the heading only behind a space.
  const text = end === 0 || /\s/.test(words.charAt(end - 1)) ? words.slice(0, end).trim() : words;
  return { level: level as Level, text: text.replaceAll(/\s+/g, ' ') };
}

/** Whether these words are what the parser would make of them, as those of most headings are. */
const isBare = (text: string) => BARE.test(text) && !text.includes('www.');

const DEFINITION = /^ {0,3}\[(?!\^)([^\]\[\\]{1,200})\]: +([^\s<>\\&"'()]+)(?: +"[^"\\&]*")? *$/;

/** The links of a block that defines nothing else and in the plainest way, as the long lists at the end of documents do. */
function plainDefinitions({
  kind,
  text,
}: Pick<Block, 'kind' | 'text'>): ReadonlyArray<readonly [name: string, url: string]> | undefined {
  if (kind !== 'paragraph') {
    return undefined;
  }

  const links: Array<readonly [string, string]> = [];
  for (const line of text.trimEnd().split('\n')) {
    const [, label = '', url] = DEFINITION.exec(line) ?? [];
    const name = identifierOf(label);
    if (url === undefined || name === '') {
      return undefined;
    }

    links.push([name, url]);
  }

  return links;
}

const isLiteral = ({ kind, plain }: Pick<Block, 'kind' | 'plain'>) =>
  plain || kind === 'fence' || kind === 'indented' || kind === 'rule';

/** Whether the parser has to say which headings a block holds. */
function mayHoldHeading(block: Block): boolean {
  const { kind, text } = block;
  if (isLiteral(block) || kind === 'table') {
    return false;
  }

  return kind === 'heading'
    ? !isBare(writtenHeading(text).text)
    : kind === 'html'
      ? /<h[1-6]/i.test(text)
      : NESTED_HEADING.test(text);
}

/** An item has a mark and a box for its words, and a link that leaves the app says where to. */
const elementsOfNode = (node: DocumentNode) =>
  node.type === 'text'
    ? 0
    : node.type === 'listItem' || node.type === 'link' || node.type === 'linkReference'
      ? 3
      : node.type === 'element' && node.tag === 'a'
        ? 3
        : 1;

/** What is left of the elements that a block may have, below zero when it has more or when they stand too deep. */
function leftOf(nodes: readonly DocumentNode[], left: number, depth = 0): number {
  if (depth > DEEPEST_DRAWN) {
    return -1;
  }

  let rest = left;
  for (const node of nodes) {
    // Only HTML has a longer text, and one of many fonts takes long to lay out.
    const words = wordsOf(node) ?? '';
    if (words.length > LONGEST && isForeign(words)) {
      return -1;
    }

    rest -= elementsOfNode(node);
    if (rest >= 0 && 'children' in node) {
      rest = leftOf(node.children, rest, depth + 1);
    }

    if (rest < 0) {
      break;
    }
  }

  return rest;
}

/** Whether a word of involved letters goes on through the nodes of a line for longer than a browser can lay it out quickly. */
function hasEndlessWord(nodes: readonly DocumentNode[]): boolean {
  let length = 0;
  let isWordInvolved = false;
  const end = () => {
    length = 0;
    isWordInvolved = false;
  };

  const goesOn = (some: readonly DocumentNode[]): boolean =>
    some.some((node) => {
      const words = wordsOf(node);
      if (words !== undefined) {
        // A browser breaks a line at these and at none of the other spaces.
        return [...words.matchAll(/[\0- ]+|[^\0- ]+/g)].some(([part]) => {
          if (part.charCodeAt(0) <= 32) {
            end();
            return false;
          }

          length += part.length;
          isWordInvolved ||= isInvolved(part);
          return isWordInvolved && length > ENDLESS_WORD;
        });
      }

      const isInLine = isPhrasing(node) && node.type !== 'break';
      if (!isInLine) {
        end();
      }

      const is = 'children' in node && goesOn(node.children);
      if (!isInLine) {
        end();
      }

      return is;
    });
  return goesOn(nodes);
}

/** Whether there are more words than a browser lays out quickly in letters of many fonts. */
function hasMuchForeign(nodes: readonly DocumentNode[]): boolean {
  let length = 0;
  let isSomeForeign = false;
  for (const node of walk(nodes)) {
    const words = wordsOf(node) ?? '';
    length += words.length;
    isSomeForeign ||= isForeign(words);
  }

  return isSomeForeign && length > MOST_FOREIGN;
}

/** Whether what a text was read to takes more than a page can bear. */
export const isTooMuch = (text: string, nodes: readonly DocumentNode[]) =>
  leftOf(nodes, MOST_IN_BLOCK) < 0 ||
  (text.length > MOST_FOREIGN && hasMuchForeign(nodes)) ||
  (text.length > ENDLESS_WORD && isInvolved(text) && hasEndlessWord(nodes));

/** A block that is drawn with more than a page can bear is drawn as it is written. */
const bounded = ({ head, text }: Block, nodes: readonly DocumentNode[]): readonly DocumentNode[] =>
  isTooMuch(text, nodes) ? asWritten(head + text) : nodes;

function call(turns: Set<() => void>) {
  const all = [...turns];
  turns.clear();
  for (const turn of all) {
    turn();
  }
}

export class MarkdownDocument {
  #source: string | undefined;
  #live = false;
  #text = '';
  #at = 0;
  #count = 0;
  #before: Cut | undefined;
  #open: OpenMark = { start: -1, at: 0 };
  #index = new Index();
  #tail = new Index();
  #layout = new Layout();
  #tailBlocks: readonly Block[] = [];
  /** Goes up when a name is defined or stands for something else. */
  #version = 0;
  /** The same for whoever looks between two texts: the end of a text that grows is read anew each time, and mostly says what it said. */
  #changes = 0;
  /** The number of the last address. */
  #addresses = 0;
  /** For the outline, and for the notes and the links that blocks define. */
  #titles = new Budget(READ_TITLES);
  #definitions = new Budget(READ_DEFINITIONS);
  /** About how many elements the blocks that no longer change are drawn with. */
  #elements = 0;
  readonly #parser = new DocumentParser();
  /** The blocks that wait for the next step, and for the text to stand still. */
  readonly #waiting = new Set<() => void>();
  readonly #behind = new Set<() => void>();
  #cancel: (() => void) | undefined;
  #hasCaughtUp: (() => void) | undefined;
  #rest: ReturnType<typeof setTimeout> | undefined;
  #isWindowed: boolean | undefined;
  /** A heading got other words after it had its id. The ids are given again when the text is whole. */
  #hasLateTitles = false;
  /** The blocks of the last text that may be parsed for their headings. */
  #titled: ReadonlySet<Block> = new Set();
  /** Headings that were read before a name in them was defined, by that name. */
  readonly #unread = new Map<string, Array<{ readonly block: Block; readonly first: number }>>();
  #snapshot: Snapshot = { text: 0, isWindowed: false, elements: 0, groups: [], headings: [] };
  #references = new Map<FootnoteReference, NotePlace>();
  /** The blocks that hold a reference to a note, by the note and which of its references it is. */
  #referenced = new Map<string, number>();
  #numbers: ReadonlyMap<string, number> = new Map();
  #notes: readonly Note[] = [];
  readonly #listeners = new Set<() => void>();

  readonly subscribe = (listener: () => void) => {
    this.#listeners.add(listener);
    return () => {
      this.#listeners.delete(listener);
    };
  };

  /** Tells the blocks on screen that what they refer to may have changed. */
  publish() {
    for (const listener of this.#listeners) {
      listener();
    }
  }

  /** The document of a text. Every call with the same text gives the same answer; `live` says that the text is still being written. */
  read(source: string, live: boolean): Snapshot {
    if (source === this.#source && live === this.#live) {
      return this.#snapshot;
    }

    this.#parser.whileReading(() => {
      this.#read(source, live);
    });
    return this.#snapshot;
  }

  /** Whether the text is read already, or can be read in this step. */
  hasRoomFor(source: string): boolean {
    const before = this.#source ?? '';
    const added = source.startsWith(before) ? source.length - before.length : source.length;
    return added === 0 || page.hasRoomToRead(2 * added);
  }

  get snapshot(): Snapshot {
    return this.#snapshot;
  }

  /** Calls back when the document has another snapshot for the same text. */
  watch(hasCaughtUp: () => void): () => void {
    this.#hasCaughtUp = hasCaughtUp;
    return () => {
      this.#hasCaughtUp = undefined;
    };
  }

  /** A block is drawn with nodes that are not what its text is parsed to. The callback comes when it can be. */
  whenReady(block: Block, turn: () => void): (() => void) | undefined {
    if (block.waits === undefined) {
      return undefined;
    }

    if (block.waits === 'step') {
      return this.#inStep(turn);
    }

    this.#behind.add(turn);
    this.#rest ??= setTimeout(() => {
      this.#catchUp();
    }, REST);
    return () => {
      this.#behind.delete(turn);
    };
  }

  /** The address of a link by its name. */
  linkOf(name: string): string | undefined {
    return this.#linkOf(name)?.url;
  }

  /** The words of a note. */
  contentOf({ identifier, block }: Pick<Note, 'identifier' | 'block'>): readonly DocumentNode[] {
    for (const node of walk(this.nodesOf(block))) {
      if (node.type === 'footnoteDefinition' && identifierOf(node.identifier) === identifier) {
        return node.children;
      }
    }

    return [];
  }

  /** Whether the note is drawn among the notes, and not where it stands. */
  isListed({ identifier, children }: FootnoteDefinition): boolean {
    const name = identifierOf(identifier);
    const block = this.#noteOf(name);
    return block !== undefined && this.contentOf({ identifier: name, block }) === children;
  }

  numberOf(reference: FootnoteReference): NotePlace | undefined {
    return this.#references.get(reference);
  }

  /** The place of one of the references to a note, whose element has the id `key`. */
  referencePlace(identifier: string, occurrence: number, key: string): Place {
    return { key, block: this.#referenced.get(`${occurrence} ${identifier}`) ?? 0 };
  }

  /** Another number when a name is defined, stands for something else or no longer does. */
  get definitions(): number {
    return this.#changes;
  }

  /** What the drawing of a block depends on beside its own text. */
  stampOf(block: Block): string {
    return this.#namedBy(block).stamp;
  }

  /** Parses blocks that are drawn together in one go. */
  prepare(items: readonly Item[]) {
    this.#prepare(items);
  }

  nodesOf(block: Block): readonly DocumentNode[] {
    const { key } = this.#namedBy(block);
    if (block.parsed?.key === key) {
      return block.parsed.nodes;
    }

    this.#keep(block, this.#parse(block));
    // Until then it is drawn as it was.
    return block.parsed?.nodes ?? asWritten(block.head + block.text);
  }

  /** The place a `#link` leads to: a heading, or an element that the author gave a name. */
  placeOf(fragment: string): Place | undefined {
    let name = fragment;
    try {
      name = decodeURIComponent(fragment);
    } catch {
      // Not encoded: it is the name itself.
    }

    for (const key of [name, name.toLowerCase()]) {
      const heading = this.#index.places.get(key) ?? this.#tail.places.get(key);
      if (heading !== undefined) {
        return { key: `h-${key}`, block: heading };
      }

      const element = this.#index.names.get(key) ?? this.#tail.names.get(key);
      if (element !== undefined) {
        return { key: `n-${key}`, block: element };
      }
    }

    return undefined;
  }

  /** Forgets what was read. `isSame`: the text is still that one, and is read again. */
  #reset(isSame = false) {
    this.#at = 0;
    this.#count = 0;
    this.#before = undefined;
    this.#open = { start: -1, at: 0 };
    this.#index = new Index();
    this.#layout = new Layout();
    this.#tailBlocks = [];
    this.#unread.clear();
    this.#titles = new Budget(READ_TITLES);
    this.#definitions = new Budget(READ_DEFINITIONS);
    this.#elements = 0;
    this.#hasLateTitles = false;
    if (!isSame) {
      this.#isWindowed = undefined;
      this.#snapshot = {
        text: this.#snapshot.text + 1,
        isWindowed: false,
        elements: 0,
        groups: [],
        headings: [],
      };
    }
  }

  #advance() {
    const text = this.#text;
    const cuts: Cut[] = [];
    let before = this.#before;
    for (let at = nextText(text, this.#at); at < text.length; at = nextText(text, before.end)) {
      before = cutAt(text, at, this.#open, before);
      cuts.push(before);
    }

    // What a later part of a list says of all of it holds for those before it.
    for (let at = cuts.length - 2; at >= 0; at -= 1) {
      const cut = cuts[at]!;
      if (cut.continues && cuts[at + 1]!.loose) {
        cuts[at] = { ...cut, loose: true };
      }
    }

    // A block is whole when the first line of the next one is: until then that line can still turn out to belong to it.
    let whole = 0;
    while (whole + 1 < cuts.length && text.includes('\n', cuts[whole + 1]!.start)) {
      whole += 1;
    }

    const drafts = cuts.map((cut, index) =>
      this.#draft(
        cut,
        this.#count + index,
        index === cuts.length - 1,
        (cuts[index - 1] ?? this.#before)?.continues === true,
      ),
    );
    const finished = drafts.slice(0, whole);
    const last = drafts.slice(whole);
    const formerTail = this.#tail;
    this.#tail = new Index(this.#index);
    if (formerTail.links.size + formerTail.notes.size > 0) {
      this.#version += 1;
    }

    const renamed = this.#define(finished, this.#index, formerTail);
    const alsoRenamed = this.#define(last, this.#tail, formerTail);
    // What looked like a definition can turn out to be none, after a heading was read with it.
    const isGone =
      [...formerTail.links.keys()].some((name) => this.linkOf(name) === undefined) ||
      [...formerTail.notes.keys()].some((name) => this.#noteOf(name) === undefined);
    this.#hasLateTitles ||= isGone;
    const isNew = [...renamed, ...alsoRenamed].some((name) =>
      name.startsWith('^')
        ? !formerTail.notes.has(name.slice(1))
        : formerTail.links.get(name) !== this.#linkOf(name),
    );
    this.#changes += isGone || isNew ? 1 : 0;
    // Parsed together, as most of what is read here is a line.
    const titled = drafts.filter(
      (draft, index) => mayHoldHeading(draft) && this.#titles.takes(draft, index < whole),
    );
    this.#prepare(titled);
    this.#titled = new Set(titled);
    const former = this.#tailBlocks;
    const settled = finished.map((draft) => this.#title(draft, this.#index, former));
    this.#tailBlocks = last.map((draft) => this.#title(draft, this.#tail, former));
    this.#retitle([...renamed, ...alsoRenamed]);

    for (const block of settled) {
      this.#layout.add(block);
    }

    let elements = this.#elements;
    for (const [at, cut] of cuts.entries()) {
      const drawn = elementsOf(text, cut);
      elements += drawn;
      if (at < whole) {
        this.#elements += drawn;
      }
    }

    if (text !== '') {
      this.#isWindowed =
        elements > MOST_ELEMENTS || (this.#isWindowed ?? text.length > MOUNTED_WHOLE);
    }

    if (whole > 0) {
      const cut = cuts[whole - 1]!;
      this.#count += whole;
      this.#at = cut.end;
      this.#before = cut;
    }

    const open = this.#layout.copy();
    for (const block of this.#tailBlocks) {
      open.add(block);
    }

    const groups = [...this.#layout.closed, ...open.finish()];
    this.#number();
    groups.push(...groupsOf(this.#notes));

    this.#snapshot = {
      text: this.#snapshot.text,
      isWindowed: this.#isWindowed === true,
      elements,
      groups,
      headings: this.#headings(),
    };
  }

  #draft(cut: Cut, id: number, isLast: boolean, follows: boolean): Draft {
    const { kind, plain, ordinal, loose, marks, table } = cut;
    let text = this.#text.slice(cut.start, cut.end);
    const head = table === undefined || table.start === cut.start ? '' : table.head;

    if (isLast && this.#live && !plain) {
      text = settle(text, kind);
    }

    const former = this.#tailBlocks.find((block) => block.id === id);
    const split = kind === 'table' && (cut.continues || follows);
    if (
      former?.text === text &&
      former.head === head &&
      former.kind === kind &&
      former.plain === plain &&
      former.ordinal === ordinal &&
      former.split === split &&
      former.loose === loose
    ) {
      return former;
    }

    return {
      id,
      kind,
      text,
      head,
      marks,
      plain,
      ordinal,
      split,
      follows,
      loose,
      slugs: [],
      names: isLiteral(cut) || kind === 'html' ? [] : namesIn(text),
      // The rows that were parsed stay so while the table grows.
      ...(former?.rows === undefined ? {} : { rows: former.rows }),
    };
  }

  /** Reads what blocks define. The answer: the names of links that were not defined before. */
  #define(blocks: readonly Draft[], index: Index, formerTail: Index): readonly string[] {
    const added: string[] = [];
    const isCounted = index === this.#index;
    const link = (name: string, url: string) => {
      if (this.linkOf(name) === undefined && url.length <= LONGEST_ADDRESS) {
        // An address keeps its number while the text around it is read again.
        const former = formerTail.links.get(name);
        index.links.set(
          name,
          former?.url === url ? former : { url, number: (this.#addresses += 1) },
        );
        this.#version += 1;
        added.push(name);
      }
    };

    const note = (name: string, block: Block) => {
      if (this.#noteOf(name) === undefined) {
        index.notes.set(name, block);
        this.#version += 1;
        added.push(`^${name}`);
      } else if (block.kind === 'note') {
        block.isExtra = true;
      }
    };

    for (const block of blocks) {
      if (isLiteral(block) || block.kind === 'html') {
        continue;
      }

      if (block.kind === 'note') {
        const label = /\[\^([^\]]+)\]:/.exec(block.text)?.[1] ?? '';
        note(identifierOf(label), block);
        if (block.text.indexOf(']:') === block.text.lastIndexOf(']:')) {
          continue;
        }
      } else if (
        block.names.some((name) => name.startsWith('^')) &&
        this.#definitions.takes(block, isCounted)
      ) {
        index.noted.push(block);
      }

      if (!block.text.includes(']:')) {
        continue;
      }

      const plain = plainDefinitions(block);
      if (plain !== undefined) {
        // Nothing of it is shown, so what it names is of no use.
        block.names = [];
        delete block.named;
        block.parsed = { key: '', nodes: [] };
        for (const [name, url] of plain) {
          link(name, url);
        }
      } else if (this.#definitions.takes(block, isCounted)) {
        const { links, notes } = definedIn(this.nodesOf(block));
        for (const { identifier, url } of links) {
          link(identifierOf(identifier), url);
        }

        for (const { identifier } of notes) {
          note(identifierOf(identifier), block);
        }
      }
    }

    return added;
  }

  /** Gives a block the ids of its headings, and the document its outline. */
  #title(block: Draft, index: Index, former: readonly Block[]): Block {
    const headings = this.#headingsOf(block);
    if (block.text.includes('<') && !isLiteral(block)) {
      for (const name of elementNamesIn(block.text)) {
        if (!this.#index.names.has(name) && !index.names.has(name)) {
          index.names.set(name, block.id);
        }
      }
    }

    if (headings.length === 0) {
      return block;
    }

    const slugs = headings.map(({ text }) => index.slugs.next(text));
    for (const [at, { level, text }] of headings.entries()) {
      const id = slugs[at]!;
      index.headings.push({ id, level, text: cut(text) });
      index.places.set(id, block.id);
    }

    if (index === this.#index) {
      const first = index.headings.length - headings.length;
      for (const name of block.names) {
        if (!this.#isDefined(name)) {
          const unread = this.#unread.get(name) ?? [];
          unread.push({ block, first });
          this.#unread.set(name, unread);
        }
      }
    }

    // A block that was shown with these ids is still that block.
    const same =
      block.slugs.length === slugs.length && slugs.every((id, at) => id === block.slugs[at]);
    if (same) {
      return block;
    }

    return former.includes(block) ? { ...block, slugs } : Object.assign(block, { slugs });
  }

  #headingsOf(block: Block): ReadonlyArray<Pick<MarkdownHeading, 'level' | 'text'>> {
    if (block.kind === 'heading' && !block.plain) {
      const written = writtenHeading(block.text);
      const { level, text } = written;
      if (isBare(text)) {
        block.parsed ??= {
          key: '',
          nodes: [
            {
              type: 'heading',
              depth: level,
              children: text === '' ? [] : [{ type: 'text', value: text }],
            },
          ],
        };
        return [written];
      }

      return this.#titled.has(block) ? headingsIn(this.nodesOf(block)) : [written];
    }

    return this.#titled.has(block) ? headingsIn(this.nodesOf(block)) : [];
  }

  /** A link or a note that is defined below a heading changes its words. Its id stays, as it may have been used. */
  #retitle(names: readonly string[]) {
    const changed = new Map<Block, number>();
    for (const name of names) {
      for (const { block, first } of this.#unread.get(name) ?? []) {
        changed.set(block, first);
      }

      this.#unread.delete(name);
    }

    const { headings } = this.#index;
    for (const [block, first] of changed) {
      if (this.#titles.takes(block, true)) {
        for (const [at, { level, text }] of headingsIn(this.nodesOf(block)).entries()) {
          const former = headings[first + at];
          if (former !== undefined) {
            headings[first + at] = { id: former.id, level, text: cut(text) };
            this.#hasLateTitles ||= slugOf(cut(text)) !== slugOf(former.text);
          }
        }
      }
    }
  }

  #headings(): readonly MarkdownHeading[] {
    const former = this.#snapshot.headings;
    const { length } = this.#index.headings;
    const headings = [...this.#index.headings, ...this.#tail.headings];
    return former.length === headings.length &&
      headings.every(
        (heading, at) =>
          heading === former[at] ||
          (at >= length &&
            heading.id === former[at]?.id &&
            heading.text === former[at].text &&
            heading.level === former[at].level),
      )
      ? former
      : headings;
  }

  #noteOf(name: string): Block | undefined {
    return this.#index.notes.get(name) ?? this.#tail.notes.get(name);
  }

  /** Numbers the notes in the order that the text refers to them, then in the order that the notes do. */
  #number() {
    this.#references = new Map();
    this.#referenced = new Map();
    if (this.#index.notes.size + this.#tail.notes.size === 0) {
      this.#notes = [];
      return;
    }

    const counts = new Map<string, number>();
    const numbers = new Map<string, number>();
    const order: string[] = [];
    const count = (nodes: readonly DocumentNode[], block: number) => {
      for (const reference of noteReferencesIn(nodes)) {
        const name = identifierOf(reference.identifier);
        const occurrence = (counts.get(name) ?? 0) + 1;
        counts.set(name, occurrence);
        if (occurrence === 1) {
          order.push(name);
          numbers.set(name, order.length);
        }

        this.#references.set(reference, { number: numbers.get(name) ?? 0, occurrence });
        this.#referenced.set(`${occurrence} ${name}`, block);
      }
    };

    const noted = [...this.#index.noted, ...this.#tail.noted];
    this.#prepare(noted);
    for (const block of noted) {
      count(this.nodesOf(block), block.id);
    }

    // A note can refer to one that nothing else does, which then follows it.
    const budget = new Budget(READ_DEFINITIONS);
    let read = 0;
    while (read < order.length) {
      const some = order.slice(read).flatMap((identifier) => {
        const block = this.#noteOf(identifier);
        return block?.names.some((name) => name !== `^${identifier}`) && budget.takes(block, true)
          ? [{ identifier, block }]
          : [];
      });
      read = order.length;
      this.#prepare(some.map(({ block }) => block));
      for (const note of some) {
        count(this.contentOf(note), notePlace(numbers.get(note.identifier) ?? 0));
      }
    }

    // A note that nothing refers to stands behind the others.
    for (const name of [...this.#index.notes.keys(), ...this.#tail.notes.keys()]) {
      if (!counts.has(name)) {
        counts.set(name, 0);
        numbers.set(name, counts.size);
      }
    }

    if (
      numbers.size !== this.#numbers.size ||
      [...numbers].some(([name, number]) => this.#numbers.get(name) !== number)
    ) {
      this.#version += 1;
    }

    this.#numbers = numbers;
    const former = this.#notes;
    const notes: Note[] = [];
    for (const [identifier, references] of counts) {
      const block = this.#noteOf(identifier);
      if (block !== undefined) {
        const number = notes.length + 1;
        const stamp = this.stampOf(block);
        const last = former[number - 1];
        notes.push(
          last?.identifier === identifier &&
            last.references === references &&
            last.block === block &&
            last.stamp === stamp
            ? last
            : { identifier, number, references, block, stamp },
        );
      }
    }

    if (notes.length !== former.length || notes.some((note, at) => note !== former[at])) {
      this.#notes = notes;
    }
  }

  #prepare(items: readonly Item[]) {
    const blocks = items
      .flatMap((item) => (item.kind === 'region' ? item.members : [item]))
      .filter(
        (block) =>
          !isLiteral(block) &&
          block.kind !== 'table' &&
          block.kind !== 'html' &&
          block.parsed?.key !== this.#namedBy(block).key,
      );
    // What is parsed again must not take the turn of what never was.
    for (const some of [
      blocks.filter(({ parsed }) => parsed === undefined),
      blocks.filter(({ parsed }) => parsed !== undefined),
    ]) {
      const parsed = this.#parser.parse(some.map((block) => this.#unitOf(block)));
      for (const [at, block] of some.entries()) {
        this.#keep(block, parsed[at] ?? []);
      }
    }
  }

  #keep(block: Block, parsed: Parsed) {
    if (typeof parsed === 'string') {
      block.waits = parsed;
    } else {
      delete block.waits;
      block.parsed = { key: this.#namedBy(block).key, nodes: bounded(block, parsed) };
    }
  }

  #read(source: string, live: boolean) {
    const text = withoutLooseSkin(
      (source.codePointAt(0) === 0xfeff ? source.slice(1) : source).replaceAll(/\r\n?/g, '\n'),
    );
    const former = this.#text;
    const isNew = !text.startsWith(former);
    if (isNew) {
      this.#reset();
    }

    this.#source = source;
    this.#live = live;
    this.#text = text;
    this.#parser.renew(isNew ? Infinity : text.length - former.length);
    page.read(text.length - (isNew ? 0 : former.length));
    if (this.#rest !== undefined) {
      clearTimeout(this.#rest);
      this.#rest = setTimeout(() => {
        this.#catchUp();
      }, REST);
    }

    this.#advance();
    if (!live && this.#hasLateTitles) {
      this.#reset(true);
      this.#advance();
      this.#hasLateTitles = false;
    }
  }

  /** Blocks whose turn has come are drawn together: the first ones take what room there is. */
  #inStep(turn: () => void): () => void {
    this.#waiting.add(turn);
    this.#cancel ??= page.next(() => {
      this.#cancel = undefined;
      call(this.#waiting);
    });
    return () => {
      this.#waiting.delete(turn);
      if (this.#waiting.size === 0) {
        this.#cancel?.();
        this.#cancel = undefined;
      }
    };
  }

  /** The text stands still: what names it defined meanwhile is parsed. */
  #catchUp() {
    this.#rest = undefined;
    this.#parser.renew();
    if (this.#behind.size > 0) {
      // A block that names a note only now has a number for it, and the note a place among the others.
      this.#parser.whileReading(() => {
        this.#advance();
      });
      this.#hasCaughtUp?.();
    }

    call(this.#behind);
  }

  #linkOf(name: string) {
    return this.#index.links.get(name) ?? this.#tail.links.get(name);
  }

  #unitOf(block: Block): Unit {
    return {
      kind: block.kind,
      text: block.text,
      names: this.#namedBy(block).names,
      own: block.parsed === undefined ? block.text.length : 0,
    };
  }

  #isDefined(name: string): boolean {
    return name.startsWith('^')
      ? this.#noteOf(name.slice(1)) !== undefined
      : this.#linkOf(name) !== undefined;
  }

  #namedBy(block: Block): Named {
    const { names, named } = block;
    if (named?.version === this.#version) {
      return named;
    }

    const defined: string[] = [];
    let key = '';
    let stamp = '';
    for (const [at, name] of names.entries()) {
      if (this.#isDefined(name)) {
        const number = name.startsWith('^')
          ? this.#numbers.get(name.slice(1))
          : this.#linkOf(name)?.number;
        defined.push(name);
        key += `${at} `;
        stamp += `${at}:${number} `;
      }
    }

    block.named = { version: this.#version, names: defined, key, stamp };
    return block.named;
  }

  #parse(block: Block): Parsed {
    if (block.kind === 'html') {
      return weave([{ type: 'html', value: block.text }], false);
    }

    if (block.kind === 'rule') {
      return [{ type: 'thematicBreak' }];
    }

    return block.kind === 'table'
      ? this.#rows(block)
      : (this.#parser.parse([this.#unitOf(block)])[0] ?? []);
  }

  /** A table is parsed a few rows at a time, so that a row that is added costs the parsing of its neighbours and not of the table. */
  #rows(block: Block): Parsed {
    let { head, text } = block;
    if (head === '') {
      const body = text.indexOf('\n', text.indexOf('\n') + 1) + 1 || text.length;
      head = text.slice(0, body);
      text = text.slice(body);
    }

    if (!head.endsWith('\n')) {
      head += '\n';
    }

    // The text of each few rows, with the heading that makes a table of them.
    const pieces: Array<Unit & { readonly key: string }> = [];
    const headMarks = marksIn(head);
    for (let start = 0; start < text.length || pieces.length === 0;) {
      let end = start;
      let marks = headMarks;
      // They are no fewer than are as long as the heading, so that it costs no more than they do.
      for (
        let count = 0;
        end < text.length && (count < ROWS || end - start < head.length);
        count += 1
      ) {
        const next = text.indexOf('\n', end) + 1 || text.length;
        marks += marksIn(text, end, next);
        const size = head.length + next - start;
        // The names in the rows are written once more in front of them.
        if (count > 0 && (marks > MOST_MARKS / 2 || size > LONGEST / 2)) {
          break;
        }

        end = next;
      }

      const own = text.slice(start, end);
      const some = head + own;
      const all = namesIn(some);
      const names = all.filter((name) => this.#isDefined(name));
      const places = names.map((name) => all.indexOf(name)).join(' ');
      pieces.push({
        kind: 'table',
        text: some,
        names,
        own: block.parsed === undefined ? own.length : 0,
        key: `${places}\n${some}`,
      });
      start = end;
    }

    const known = block.rows;
    const parsed = this.#parser.parse(pieces.filter(({ key }) => known?.has(key) !== true));
    const later = parsed.find((nodes) => typeof nodes === 'string');
    if (later !== undefined) {
      return later;
    }

    const parts = new Map<string, readonly DocumentNode[]>();
    const beside: DocumentNode[] = [];
    const rows: TableRow[] = [];
    let table: Table | undefined;
    let read = 0;
    for (const { key } of pieces) {
      let nodes = known?.get(key);
      if (nodes === undefined) {
        nodes = parsed[read] as readonly DocumentNode[];
        read += 1;
      }

      parts.set(key, nodes);
      const part = nodes.find((node) => node.type === 'table');
      if (part === undefined) {
        return asWritten(block.head + block.text);
      }

      beside.push(...nodes.filter((node) => node !== part));
      rows.push(...(table === undefined ? part.children : part.children.slice(1)));
      table ??= part;
    }

    block.rows = parts;
    return table === undefined ? beside : [{ ...table, children: rows }, ...beside];
  }
}

/** Notes in groups, so that a long list of them is mounted in parts as the text is. */
function groupsOf(notes: readonly Note[]): readonly Group[] {
  const groups: Group[] = [];
  let some: Note[] = [];
  let height = 48;
  for (const note of notes) {
    some.push(note);
    height += heightOf(note.block);
    if (height >= GROUP_HEIGHT || note === notes.at(-1)) {
      groups.push({ id: notePlace(some[0]?.number ?? 0), items: [], notes: some, height });
      some = [];
      height = 0;
    }
  }

  return groups;
}

function headingsIn(
  nodes: readonly DocumentNode[],
): ReadonlyArray<Pick<MarkdownHeading, 'level' | 'text'>> {
  const headings: Array<Pick<MarkdownHeading, 'level' | 'text'>> = [];
  for (const node of walk(nodes)) {
    const level =
      node.type === 'heading'
        ? node.depth
        : node.type === 'element' && /^h[1-6]$/.test(node.tag)
          ? (Number(node.tag[1]) as Level)
          : undefined;
    if (level !== undefined && 'children' in node) {
      headings.push({ level, text: textOf(node.children).replaceAll(/\s+/g, ' ').trim() });
    }
  }

  return headings;
}

/** The start of the next line that is not empty. */
function nextText(text: string, from: number): number {
  let line = from;
  for (let at = from; at < text.length; at += 1) {
    const code = text.charCodeAt(at);
    if (code === 10) {
      line = at + 1;
    } else if (code !== 32 && code !== 9) {
      return line;
    }
  }

  return text.length;
}

/** The parts of a fenced or an indented block. `closed` is false while the text ends before the marks that close it. */
export function codeOf({ kind, text }: Pick<Block, 'kind' | 'text'>): {
  readonly language: string;
  readonly meta: string;
  readonly value: string;
  readonly closed: boolean;
} {
  if (kind === 'indented') {
    // The empty lines at the end are none of the code, and the spaces that end its last line are.
    const last = text.indexOf('\n', text.trimEnd().length);
    const lines = (last < 0 ? text : text.slice(0, last))
      .split('\n')
      .map((line) => line.replace(/^(?: {4}| {0,3}\t| {1,3}$)/, ''));
    return { language: '', meta: '', value: lines.join('\n'), closed: true };
  }

  const end = text.indexOf('\n');
  const [, indent = '', marks = '', info = ''] =
    /^( *)(`{3,}|~{3,})[ \t]*(.*)$/.exec(end < 0 ? text : text.slice(0, end)) ?? [];
  const last = text.lastIndexOf('\n', text.endsWith('\n') ? text.length - 2 : text.length);
  const closing = /^ {0,3}(`+|~+)[ \t]*\n?$/.exec(text.slice(last + 1))?.[1] ?? '';
  const closed =
    end >= 0 &&
    last >= end &&
    closing.startsWith(marks.slice(0, 1)) &&
    closing.length >= marks.length;
  let value = end < 0 ? '' : text.slice(end + 1, closed ? Math.max(end + 1, last) : undefined);
  if (!closed) {
    value = value.replace(/\n$/, '');
  }

  if (indent !== '') {
    value = value.replaceAll(new RegExp(`^ {1,${indent.length}}`, 'gm'), '');
  }

  const words = decode(info.trim()).replaceAll(/\\([!-/:-@[-`{-~])/g, '$1');
  const space = words.search(/\s/);
  return {
    language: space < 0 ? words : words.slice(0, space),
    meta: space < 0 ? '' : words.slice(space).trim(),
    value,
    closed,
  };
}
