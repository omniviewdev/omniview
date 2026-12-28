// A Markdown text as blocks that are parsed when they are drawn. A text that grows at its end is read again from its last block only, and
// every block before that one is the same object as before, so nothing that shows it renders again.
import type { FootnoteDefinition, FootnoteReference, Table, TableRow } from 'mdast';
import { cutAt, type BlockKind, type Cut, type FenceMark } from './blocks';
import { openAfter, type DocumentNode } from './html';
import {
  definedIn,
  identifierOf,
  namesIn,
  noteReferencesIn,
  parseBlock,
  parseBlocks,
  textOf,
  walk,
} from './parse';
import type { MarkdownHeading } from '../types';
import { settle } from './settle';
import { Slugs } from './slug';

/** The levels of a heading. */
type Level = MarkdownHeading['level'];

export type Block = {
  /** The place among the blocks of the document. */
  readonly id: number;
  readonly kind: BlockKind;
  readonly text: string;
  readonly plain: boolean;
  readonly ordinal: number | undefined;
  /** A part of a table that has others: its columns have the width of theirs. */
  readonly split: boolean;
  /** The ids of its headings, in order. */
  readonly slugs: readonly string[];
  /** The names in brackets that another block may define. One that begins with `^` is that of a note. */
  names: readonly string[];
  /** What this block was parsed to, and the names that were defined then. */
  parsed?: { readonly key: string; readonly nodes: readonly DocumentNode[] };
  /** The parsed rows of a table, a few at a time, by their text. */
  rows?: ReadonlyMap<string, Table>;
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
  readonly content: readonly DocumentNode[];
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
  readonly groups: readonly Group[];
  readonly headings: readonly MarkdownHeading[];
};

export type Address = { readonly url: string; readonly title: string | null | undefined };
export type NotePlace = { readonly number: number; readonly occurrence: number };
/** Where a `#link` leads: the end of the id of the element, and the block that has it. */
export type Place = { readonly key: string; readonly block: number };

const GROUP_HEIGHT = 600;
const REGION_SIZE = 64 * 1024;
const REGION_BLOCKS = 400;
const ROWS = 16;
/**
 * The blocks of one document that are parsed for the outline, the notes and the definitions before they are drawn. No document that a person
 * wrote comes near it, and one that was made to keep the page busy is done in a part of a second: what lies past it is drawn, but not listed.
 */
const MOST_READ = 4000;
/** Blocks that are parsed in one go. The parser takes more than twice the time for twice as many. */
const TOGETHER = 48;
const LINE = 20;
const LETTERS = 110;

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
  readonly links = new Map<string, Address>();
  readonly notes = new Map<string, Block>();
  readonly headings: MarkdownHeading[] = [];
  /** The blocks that hold a heading, by its id. */
  readonly places = new Map<string, number>();
  /** The blocks that hold an element that the author gave a name. */
  readonly names = new Map<string, number>();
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
const NESTED_HEADING = /(?:^|\n)[ \t>*+\-\d.)]*#{1,6}[ \t]|\n[ \t>]*(?:=+|-+)[ \t]*(?:\n|$)/;
const NAMED = /<[a-z][^<>]*?\s(?:id|name)\s*=\s*(?:"([^"<>]*)"|'([^'<>]*)'|([^\s"'<>]+))/gi;

/** The heading that a line is when nothing in it needs the parser, as in most. */
function bareHeading(source: string): Pick<MarkdownHeading, 'level' | 'text'> | undefined {
  const line = source.trim();
  const level = /^#+/.exec(line)?.[0].length ?? 1;
  const words = line.slice(level).trim();
  let end = words.length;
  while (words[end - 1] === '#') {
    end -= 1;
  }

  // Marks at the end close the heading only behind a space.
  const text = end === 0 || /\s/.test(words.charAt(end - 1)) ? words.slice(0, end).trim() : words;
  return BARE.test(text) && !text.includes('www.')
    ? { level: level as Level, text: text.replaceAll(/\s+/g, ' ') }
    : undefined;
}

const DEFINITION = /^ {0,3}\[(?!\^)([^\]\[\\]{1,200})\]: +([^\s<>\\&"'()]+)(?: +"([^"\\&]*)")? *$/;

/** The links of a block that defines nothing else and in the plainest way, as the long lists at the end of documents do. */
function plainDefinitions({
  kind,
  text,
}: Pick<Block, 'kind' | 'text'>): ReadonlyArray<readonly [string, Address]> | undefined {
  if (kind !== 'paragraph') {
    return undefined;
  }

  const links: Array<readonly [string, Address]> = [];
  for (const line of text.trimEnd().split('\n')) {
    const [, label = '', url, title] = DEFINITION.exec(line) ?? [];
    const name = identifierOf(label);
    if (url === undefined || name === '') {
      return undefined;
    }

    links.push([name, { url, title }]);
  }

  return links;
}

const isLiteral = ({ kind, plain }: Pick<Block, 'kind' | 'plain'>) =>
  plain || kind === 'fence' || kind === 'indented' || kind === 'rule';

export class MarkdownDocument {
  #source: string | undefined;
  #live = false;
  #text = '';
  #at = 0;
  #count = 0;
  #before: Cut | undefined;
  #fence: FenceMark = { start: -1, at: 0 };
  #index = new Index();
  #tail = new Index();
  #layout = new Layout();
  #tailBlocks: readonly Block[] = [];
  /** How many blocks were parsed for what they define, and not to be drawn. */
  #read = 0;
  /** Headings that were read before a name in them was defined, by that name. */
  readonly #unread = new Map<string, Block[]>();
  #snapshot: Snapshot = { text: 0, groups: [], headings: [] };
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

    const text = (source.codePointAt(0) === 0xfeff ? source.slice(1) : source).replaceAll(
      /\r\n?/g,
      '\n',
    );
    if (!text.startsWith(this.#text)) {
      this.#reset();
    }

    this.#source = source;
    this.#live = live;
    this.#text = text;
    this.#advance();
    return this.#snapshot;
  }

  linkOf(name: string): Address | undefined {
    return this.#index.links.get(name) ?? this.#tail.links.get(name);
  }

  /** The words of a note. */
  noteOf(identifier: string): FootnoteDefinition | undefined {
    const block = this.#noteOf(identifier);
    if (block === undefined) {
      return undefined;
    }

    for (const node of walk(this.nodesOf(block))) {
      if (node.type === 'footnoteDefinition' && identifierOf(node.identifier) === identifier) {
        return node;
      }
    }

    return undefined;
  }

  numberOf(reference: FootnoteReference): NotePlace | undefined {
    return this.#references.get(reference);
  }

  /** The place of one of the references to a note, whose element has the id `key`. */
  referencePlace(identifier: string, occurrence: number, key: string): Place {
    return { key, block: this.#referenced.get(`${occurrence} ${identifier}`) ?? Infinity };
  }

  /** What the drawing of a block depends on beside its own text. */
  stampOf(block: Pick<Block, 'names'>): string {
    let stamp = '';
    for (const name of this.#definedNames(block)) {
      const link = this.linkOf(name);
      stamp += name.startsWith('^')
        ? `${name} ${this.#numbers.get(name.slice(1))}\n`
        : `${name} ${link?.url} ${link?.title}\n`;
    }

    return stamp;
  }

  /** Parses blocks that are drawn together in one go. To start the parser costs as much as a short paragraph does. */
  prepare(items: readonly Item[]) {
    const blocks = items
      .flatMap((item) => (item.kind === 'region' ? item.members : [item]))
      .filter(
        (block) =>
          !isLiteral(block) &&
          block.kind !== 'table' &&
          // Code in a list that nothing closes would take in the empty line between two blocks.
          !(block.kind !== 'paragraph' && /```|~~~/.test(block.text)) &&
          block.parsed?.key !== this.#keyOf(block),
      );
    if (blocks.length < 2) {
      return;
    }

    for (let start = 0; start < blocks.length; start += TOGETHER) {
      const some = blocks.slice(start, start + TOGETHER);
      const names = new Set(some.flatMap((block) => this.#definedNames(block)));
      const parsed = parseBlocks(some, [...names]);
      for (const [at, block] of some.entries()) {
        block.parsed = { key: this.#keyOf(block), nodes: parsed[at] ?? [] };
      }
    }
  }

  nodesOf(block: Block): readonly DocumentNode[] {
    const names = this.#definedNames(block);
    const key = names.join('\n');
    if (block.parsed?.key !== key) {
      block.parsed = {
        key,
        nodes: block.kind === 'table' ? this.#rows(block, names) : parseBlock(block, names),
      };
    }

    return block.parsed.nodes;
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

  #reset() {
    this.#at = 0;
    this.#count = 0;
    this.#before = undefined;
    this.#fence = { start: -1, at: 0 };
    this.#index = new Index();
    this.#layout = new Layout();
    this.#tailBlocks = [];
    this.#unread.clear();
    this.#read = 0;
    this.#snapshot = { text: this.#snapshot.text + 1, groups: [], headings: [] };
  }

  #advance() {
    const text = this.#text;
    const cuts: Cut[] = [];
    let before = this.#before;
    for (let at = nextText(text, this.#at); at < text.length; at = nextText(text, before.end)) {
      before = cutAt(text, at, this.#fence, before);
      cuts.push(before);
    }

    // A block is whole when the first line of the next one is: until then that line can still turn out to belong to it.
    let whole = 0;
    while (whole + 1 < cuts.length && text.includes('\n', cuts[whole + 1]!.start)) {
      whole += 1;
    }

    const drafts = cuts.map((cut, index) =>
      this.#draft(cut, this.#count + index, index === cuts.length - 1),
    );
    const finished = drafts.slice(0, whole);
    const last = drafts.slice(whole);
    this.#tail = new Index(this.#index);
    const renamed = this.#define(finished, this.#index);
    const alsoRenamed = this.#define(last, this.#tail);
    this.prepare(
      drafts
        .filter(({ kind, text }) => kind === 'heading' && bareHeading(text) === undefined)
        .slice(0, MOST_READ),
    );
    const former = this.#tailBlocks;
    const settled = finished.map((draft) => this.#title(draft, this.#index, former));
    this.#tailBlocks = last.map((draft) => this.#title(draft, this.#tail, former));
    for (const name of [...renamed, ...alsoRenamed]) {
      this.#retitle(name);
    }

    for (const block of settled) {
      this.#layout.add(block);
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
    if (this.#notes.length > 0) {
      groups.push({
        id: Infinity,
        items: [],
        notes: this.#notes,
        height: 48 + this.#notes.length * LINE,
      });
    }

    this.#snapshot = { text: this.#snapshot.text, groups, headings: this.#headings() };
  }

  #draft(cut: Cut, id: number, isLast: boolean): Draft {
    const { kind, plain, ordinal } = cut;
    let text = this.#text.slice(cut.start, cut.end);
    if (kind === 'table' && cut.origin !== cut.start) {
      const under = this.#text.indexOf('\n', cut.origin) + 1;
      text = this.#text.slice(cut.origin, this.#text.indexOf('\n', under) + 1) + text;
    }

    if (isLast && this.#live && !plain) {
      text = settle(text, kind);
    }

    const former = this.#tailBlocks.find((block) => block.id === id);
    const split = kind === 'table' && (cut.continues || cut.origin !== cut.start);
    if (
      former?.text === text &&
      former.kind === kind &&
      former.plain === plain &&
      former.ordinal === ordinal &&
      former.split === split
    ) {
      return former;
    }

    return {
      id,
      kind,
      text,
      plain,
      ordinal,
      split,
      slugs: [],
      names: isLiteral(cut) || kind === 'html' ? [] : namesIn(text),
      // The rows that were parsed stay so while the table grows.
      ...(former?.rows === undefined ? {} : { rows: former.rows }),
    };
  }

  /** Reads what blocks define. The answer: the names of links that were not defined before. */
  #define(blocks: readonly Draft[], index: Index): readonly string[] {
    const added: string[] = [];
    const link = (name: string, address: Address) => {
      if (this.linkOf(name) === undefined) {
        index.links.set(name, address);
        added.push(name);
      }
    };

    const note = (name: string, block: Block) => {
      if (this.#noteOf(name) === undefined) {
        index.notes.set(name, block);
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
      } else if (block.names.some((name) => name.startsWith('^')) && this.#mayRead(index)) {
        index.noted.push(block);
      }

      if (!block.text.includes(']:')) {
        continue;
      }

      const plain = plainDefinitions(block);
      if (plain !== undefined) {
        // Nothing of it is shown, so what it names is of no use.
        block.names = [];
        block.parsed = { key: '', nodes: [] };
        for (const [name, address] of plain) {
          link(name, address);
        }
      } else if (this.#mayRead(index)) {
        const { links, notes } = definedIn(this.nodesOf(block));
        for (const { identifier, url, title } of links) {
          link(identifierOf(identifier), { url, title });
        }

        for (const { identifier } of notes) {
          note(identifierOf(identifier), block);
        }
      }
    }

    return added;
  }

  /** Whether one more block may be parsed before it is drawn. Those of a text that still grows are not counted, as they are read again. */
  #mayRead(index: Index): boolean {
    if (index === this.#index) {
      this.#read += 1;
    }

    return this.#read <= MOST_READ;
  }

  /** Gives a block the ids of its headings, and the document its outline. */
  #title(block: Draft, index: Index, former: readonly Block[]): Block {
    const headings = this.#headingsOf(block, index);
    if (block.text.includes('<') && !isLiteral(block)) {
      for (const [, double, single, bare] of block.text.matchAll(NAMED)) {
        const name = double ?? single ?? bare ?? '';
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
      index.headings.push({ id, level, text });
      index.places.set(id, block.id);
    }

    for (const name of block.names) {
      if (!name.startsWith('^') && this.linkOf(name) === undefined && index === this.#index) {
        const unread = this.#unread.get(name) ?? [];
        unread.push({ ...block, slugs });
        this.#unread.set(name, unread);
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

  #headingsOf(block: Block, index: Index): ReadonlyArray<Pick<MarkdownHeading, 'level' | 'text'>> {
    if (isLiteral(block) || block.kind === 'table') {
      return [];
    }

    if (block.kind === 'heading') {
      const bare = bareHeading(block.text);
      if (bare !== undefined) {
        const { level, text } = bare;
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
        return [bare];
      }
    } else if (
      block.kind === 'html' ? !/<h[1-6]/i.test(block.text) : !NESTED_HEADING.test(block.text)
    ) {
      return [];
    }

    return this.#mayRead(index) ? headingsIn(this.nodesOf(block)) : [];
  }

  /** A link that is defined below a heading changes its words. Its id stays, as it may have been used. */
  #retitle(name: string) {
    for (const block of this.#unread.get(name) ?? []) {
      const first = this.#index.headings.findIndex(({ id }) => id === block.slugs[0]);
      for (const [at, { level, text }] of headingsIn(this.nodesOf(block)).entries()) {
        const id = block.slugs[at];
        if (id !== undefined) {
          this.#index.headings[first + at] = { id, level, text };
        }
      }
    }

    this.#unread.delete(name);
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
    const count = (nodes: readonly DocumentNode[], block: number) => {
      for (const reference of noteReferencesIn(nodes)) {
        const name = identifierOf(reference.identifier);
        const occurrence = (counts.get(name) ?? 0) + 1;
        counts.set(name, occurrence);
        if (occurrence === 1) {
          numbers.set(name, counts.size);
        }

        this.#references.set(reference, { number: numbers.get(name) ?? 0, occurrence });
        this.#referenced.set(`${occurrence} ${name}`, block);
      }
    };

    for (const block of [...this.#index.noted, ...this.#tail.noted]) {
      count(this.nodesOf(block), block.id);
    }

    // A note can refer to one that nothing else does, which then follows it.
    for (const name of counts.keys()) {
      count(this.noteOf(name)?.children ?? [], Infinity);
    }

    this.#numbers = numbers;
    const former = this.#notes;
    const notes = Array.from(counts, ([identifier, references], at): Note => {
      const block = this.#noteOf(identifier);
      const note = {
        identifier,
        number: at + 1,
        references,
        content: this.noteOf(identifier)?.children ?? [],
        stamp: block === undefined ? '' : this.stampOf(block),
      };
      const last = former[at];
      return last?.identifier === identifier &&
        last.references === references &&
        last.content === note.content &&
        last.stamp === note.stamp
        ? last
        : note;
    });
    if (notes.length !== former.length || notes.some((note, at) => note !== former[at])) {
      this.#notes = notes;
    }
  }

  #definedNames({ names }: Pick<Block, 'names'>): readonly string[] {
    return names.filter((name) =>
      name.startsWith('^')
        ? this.#noteOf(name.slice(1)) !== undefined
        : this.linkOf(name) !== undefined,
    );
  }

  #keyOf(block: Pick<Block, 'names'>): string {
    return this.#definedNames(block).join('\n');
  }

  /** A table is parsed a few rows at a time, so that a row that is added costs the parsing of its neighbours and not of the table. */
  #rows(block: Block, names: readonly string[]): readonly DocumentNode[] {
    const lines = block.text.replace(/\n$/, '').split('\n');
    const heading = `${lines[0]}\n${lines[1]}\n`;
    const known = block.rows;
    const parts = new Map<string, Table>();
    const rows: TableRow[] = [];
    let table: Table | undefined;
    for (let at = 2; at < lines.length || at === 2; at += ROWS) {
      const text = heading + lines.slice(at, at + ROWS).join('\n');
      const key = `${names.join('\n')}\n\n${text}`;
      const part =
        known?.get(key) ??
        parseBlock({ kind: 'table', text }, names).find((node) => node.type === 'table');
      if (part === undefined) {
        return parseBlock(block, names);
      }

      parts.set(key, part);
      rows.push(...(table === undefined ? part.children : part.children.slice(1)));
      table ??= part;
    }

    block.rows = parts;
    return table === undefined ? [] : [{ ...table, children: rows }];
  }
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
    const lines = text
      .trimEnd()
      .split('\n')
      .map((line) => line.replace(/^(?: {4}| {0,3}\t)/, ''));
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

  const words = info.trim().replaceAll(/\\([!-/:-@[-`{-~])/g, '$1');
  const space = words.search(/\s/);
  return {
    language: space < 0 ? words : words.slice(0, space),
    meta: space < 0 ? '' : words.slice(space).trim(),
    value,
    closed,
  };
}
