// The HTML that Markdown documents use for their structure. It is never handed to the browser as HTML: a tag on the list below becomes a node
// of the document, with the few attributes named here, and the page draws that node as it draws a heading. Everything else is text or nothing.
import { decodeNamedCharacterReference } from 'decode-named-character-reference';
import type { PhrasingContent, RootContent } from 'mdast';
import { WIDEST } from './limits';

/** The tags that are drawn, and whether each can stand in a line of text. */
const TAGS = {
  a: 'inline',
  b: 'inline',
  strong: 'inline',
  i: 'inline',
  em: 'inline',
  s: 'inline',
  del: 'inline',
  ins: 'inline',
  u: 'inline',
  kbd: 'inline',
  code: 'inline',
  samp: 'inline',
  var: 'inline',
  sub: 'inline',
  sup: 'inline',
  small: 'inline',
  mark: 'inline',
  br: 'inline',
  img: 'inline',
  p: 'block',
  div: 'block',
  center: 'block',
  h1: 'block',
  h2: 'block',
  h3: 'block',
  h4: 'block',
  h5: 'block',
  h6: 'block',
  blockquote: 'block',
  pre: 'block',
  hr: 'block',
  ul: 'block',
  ol: 'block',
  li: 'block',
  dl: 'block',
  dt: 'block',
  dd: 'block',
  details: 'block',
  summary: 'block',
  table: 'block',
  caption: 'block',
  thead: 'block',
  tbody: 'block',
  tfoot: 'block',
  tr: 'block',
  td: 'block',
  th: 'block',
} as const;

export type HtmlTag = keyof typeof TAGS;
const isTag = (name: string): name is HtmlTag => Object.hasOwn(TAGS, name);

/** Tags whose content is not for a reader. */
const HIDDEN = new Set(
  'script style template iframe object noscript noframes noembed textarea select title head svg math video audio canvas'.split(
    ' ',
  ),
);
/** Blocks that a link around them goes on in. */
const KEEPS_LINK = new Set(['p', 'div', 'center', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6']);
const VOID = new Set(['br', 'hr', 'img']);
/** Tags that can hold whole Markdown blocks: one that is open keeps the blocks after it. */
const HOLDERS = new Set(
  'div center details blockquote ul ol li dl dt dd table thead tbody tfoot tr td th'.split(' '),
);
const PARENTS: Partial<Record<HtmlTag, readonly HtmlTag[]>> = {
  li: ['ul', 'ol'],
  dt: ['dl'],
  dd: ['dl'],
  summary: ['details'],
  caption: ['table'],
  thead: ['table'],
  tbody: ['table'],
  tfoot: ['table'],
  tr: ['thead', 'tbody', 'tfoot'],
  td: ['tr'],
  th: ['tr'],
};
/** What each tag closes when it opens, and the tag that this never goes past. */
const CLOSES: Partial<Record<HtmlTag, readonly [closed: RegExp, within: RegExp]>> = {
  li: [/^li$/, /^[uo]l$/],
  dt: [/^d[td]$/, /^dl$/],
  dd: [/^d[td]$/, /^dl$/],
  tr: [/^(?:tr|caption)$/, /^table$/],
  td: [/^t[dh]$/, /^table$/],
  th: [/^t[dh]$/, /^table$/],
  thead: [/^(?:t(?:head|body|foot)|caption)$/, /^table$/],
  tbody: [/^(?:t(?:head|body|foot)|caption)$/, /^table$/],
  tfoot: [/^(?:t(?:head|body|foot)|caption)$/, /^table$/],
};
const TABLE_ONLY = /^(?:table|thead|tbody|tfoot|tr)$/;
const DEEPEST = 24;

export type HtmlAttributes = {
  readonly align?: 'left' | 'center' | 'right' | undefined;
  readonly alt?: string | undefined;
  readonly colSpan?: number | undefined;
  readonly height?: number | undefined;
  readonly href?: string | undefined;
  /** The name that a `#link` finds the element by. */
  readonly name?: string | undefined;
  readonly open?: boolean | undefined;
  readonly rowSpan?: number | undefined;
  readonly src?: string | undefined;
  readonly start?: number | undefined;
  readonly width?: number | undefined;
};

/** A tag of the list as a node of the document. */
export type HtmlElement = {
  readonly type: 'element';
  readonly tag: HtmlTag;
  readonly attributes: HtmlAttributes;
  readonly children: DocumentNode[];
};
/** A Markdown block that stands between two tags. `index` is its place among the blocks of the region. */
export type Slot = { readonly type: 'slot'; readonly index: number };
/** Text that is not read, and is drawn as it is written. */
export type Written = { readonly type: 'written'; readonly value: string };
export type DocumentNode = RootContent | HtmlElement | Slot | Written;

type Token =
  | { readonly type: 'text'; readonly value: string }
  | { readonly type: 'open'; readonly name: string; readonly source: string }
  | { readonly type: 'close'; readonly name: string };

const isLetter = (code: number) => (code >= 97 && code <= 122) || (code >= 65 && code <= 90);

/** The place after the name of a tag. */
function nameEnd(html: string, start: number): number {
  let at = start;
  for (; at < html.length; at += 1) {
    const code = html.charCodeAt(at);
    if (!isLetter(code) && code !== 45 && !(code >= 48 && code <= 57)) {
      break;
    }
  }

  return at;
}

/**
 * The bracket that closes a tag, or -1 for one that never is. One in quotes closes nothing. A scan ends at the next opening bracket outside
 * quotes; as there are two kinds of quotes, no more than three scans can pass over the same character.
 */
function tagEnd(html: string, start: number): number {
  for (let at = start; at < html.length; at += 1) {
    const character = html[at];
    if (character === '>') {
      return at;
    }

    if (character === '<') {
      return -1;
    }

    if (character === '"' || character === "'") {
      at = html.indexOf(character, at + 1);
      if (at < 0) {
        return -1;
      }
    }
  }

  return -1;
}

const after = (html: string, mark: string, from: number) => {
  const at = html.indexOf(mark, from);
  return at < 0 ? html.length : at + mark.length;
};

function* tokensOf(html: string): Generator<Token> {
  let text = 0;
  let at = html.indexOf('<');
  while (at >= 0) {
    const isClose = html[at + 1] === '/';
    const name = at + (isClose ? 2 : 1);
    let end = -1;
    let tag: Token | undefined;
    if (html.startsWith('<!--', at)) {
      end = after(html, '-->', at + 4);
    } else if (html.startsWith('<![CDATA[', at)) {
      end = after(html, ']]>', at);
    } else if (html[at + 1] === '!' || html[at + 1] === '?') {
      end = after(html, '>', at);
    } else if (isLetter(html.charCodeAt(name))) {
      const attributes = nameEnd(html, name);
      const close = tagEnd(html, attributes);
      if (close >= 0) {
        end = close + 1;
        const lower = html.slice(name, attributes).toLowerCase();
        tag = isClose
          ? { type: 'close', name: lower }
          : { type: 'open', name: lower, source: html.slice(attributes, close) };
      } else if (!html.includes('<', at + 1)) {
        // A tag that the text ends in is no text.
        end = html.length;
      }
    }

    if (end < 0) {
      at = html.indexOf('<', at + 1);
      continue;
    }

    if (at > text) {
      yield { type: 'text', value: decode(html.slice(text, at)) };
    }

    if (tag !== undefined) {
      yield tag;
    }

    text = end;
    at = html.indexOf('<', end);
  }

  if (text < html.length) {
    yield { type: 'text', value: decode(html.slice(text)) };
  }
}

/** The names that a `#link` can find the elements of a text by. */
export function* elementNamesIn(html: string): Generator<string> {
  for (const token of tokensOf(html)) {
    if (token.type === 'open' && isTag(token.name)) {
      const { name } = attributesOf(token.name, token.source);
      if (name !== undefined) {
        yield name;
      }
    }
  }
}

export function decode(text: string): string {
  return text.includes('&')
    ? text.replace(
        /&(?:#x([\da-f]{1,6})|#(\d{1,7})|([a-z][a-z\d]{1,31}));/gi,
        (whole, hex: string | undefined, digits: string | undefined, name: string | undefined) => {
          if (name !== undefined) {
            return decodeNamedCharacterReference(name) || whole;
          }

          const code = hex === undefined ? Number(digits) : Number.parseInt(hex, 16);
          return code > 0 && code <= 0x10ffff && !(code >= 0xd800 && code <= 0xdfff)
            ? String.fromCodePoint(code)
            : '\uFFFD';
        },
      )
    : text;
}

const ATTRIBUTE = /([a-z][a-z\d-]*)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?/gi;
const ALIGN = new Set(['left', 'center', 'right']);

/** A whole number up to `most`. A percentage or a length with a unit is no number of pixels. */
function whole(value: string | undefined, most: number): number | undefined {
  const digits = value === undefined ? null : /^\s*(\d{1,5})(?:px)?\s*$/i.exec(value);
  const number = digits === null ? 0 : Number(digits[1]);
  return number > 0 && number <= most ? number : undefined;
}

function attributesOf(tag: HtmlTag, source: string): HtmlAttributes {
  if (!/\S/.test(source)) {
    return {};
  }

  const values = new Map<string, string>();
  for (const [, name, double, single, bare] of source.matchAll(ATTRIBUTE)) {
    const key = name?.toLowerCase() ?? '';
    if (!values.has(key)) {
      values.set(key, decode(double ?? single ?? bare ?? ''));
    }
  }

  const align = values.get('align')?.toLowerCase();
  const id = values.get('id') ?? (tag === 'a' ? values.get('name') : undefined);
  const name = id === '' ? undefined : id;
  const shared: HtmlAttributes = {
    name,
    align: align !== undefined && ALIGN.has(align) ? (align as HtmlAttributes['align']) : undefined,
  };
  if (tag === 'a') {
    return { name, href: values.get('href') };
  }

  if (tag === 'img') {
    return {
      src: values.get('src'),
      alt: values.get('alt'),
      width: whole(values.get('width'), 10_000),
      height: whole(values.get('height'), 10_000),
    };
  }

  if (tag === 'details') {
    return { ...shared, open: values.has('open') };
  }

  if (tag === 'ol') {
    return { ...shared, start: whole(values.get('start'), 99_999) };
  }

  return tag === 'td' || tag === 'th'
    ? {
        ...shared,
        colSpan: whole(values.get('colspan'), 100),
        rowSpan: whole(values.get('rowspan'), 1000),
      }
    : shared;
}

export const elementOf = (
  tag: HtmlTag,
  attributes: HtmlAttributes = {},
  children: DocumentNode[] = [],
): HtmlElement => ({ type: 'element', tag, attributes, children });

const PHRASING = new Set([
  'text',
  'emphasis',
  'strong',
  'delete',
  'inlineCode',
  'break',
  'link',
  'linkReference',
  'image',
  'imageReference',
  'footnoteReference',
]);
export const isPhrasing = (node: DocumentNode): node is PhrasingContent =>
  PHRASING.has(node.type) || (node.type === 'element' && TAGS[node.tag] === 'inline');

/** The tables that stand in each other. The words of one further inside stay, without its rows. */
const MOST_TABLES = 2;
const OF_TABLE = /^(?:caption|t(?:head|body|foot|r|h|d))$/;

/**
 * The nodes with each `html` node among them turned into elements that hold what stands between their tags. `inline`: they stand in a line of
 * text, where only a tag that can stand in one is an element and the content of any other is drawn without it.
 */
export function weave(nodes: readonly DocumentNode[], inline: boolean): DocumentNode[] {
  const root: DocumentNode[] = [];
  const open: HtmlElement[] = [];
  /** Where the hidden tag that is open began: its content goes when the tag is closed, and stays, as text, when it never is. */
  let hidden:
    | { readonly name: string; readonly into: DocumentNode[]; readonly at: number }
    | undefined;
  /** The columns that are taken in the row of each table that is open, and the cells of rows above that reach into it. */
  const grids: Array<{ used: number; reaching: Array<{ columns: number; rows: number }> }> = [];
  /** The tables in it that are left out: a browser measures the words of a cell again for each table around it. */
  let skipped = 0;
  const into = () => open.at(-1)?.children ?? root;
  const closeTo = (index: number) => {
    for (const { tag } of open.splice(index)) {
      if (tag === 'table') {
        grids.pop();
        // Those stood in this one.
        skipped = 0;
      }
    }
  };

  const closeAll = (closed: RegExp, within?: RegExp) => {
    for (let index = open.length - 1; index >= 0; index -= 1) {
      const { tag } = open[index]!;
      if (within?.test(tag) === true) {
        return;
      }

      if (closed.test(tag)) {
        closeTo(index);
        if (within === undefined) {
          return;
        }
      }
    }
  };

  /** The nodes among which each element stands. */
  const places = new Map<DocumentNode, DocumentNode[]>();
  const put = (node: DocumentNode, siblings: DocumentNode[], at = siblings.length) => {
    siblings.splice(at, 0, node);
    if (node.type === 'element') {
      places.set(node, siblings);
    }
  };

  /** No link goes on into a block: a control in a link would open the link. The answer: the link that was open. */
  const closeLink = (): HtmlElement | undefined => {
    const index = open.findLastIndex(({ tag }) => tag === 'a');
    const link = open[index];
    if (link === undefined) {
      return undefined;
    }

    closeTo(index);
    const { name } = link.attributes;
    if (link.children.every((child) => child.type === 'text' && !/\S/.test(child.value))) {
      // It has no words of its own. Its name can still be where another link leads.
      const siblings = places.get(link) ?? root;
      siblings.splice(
        siblings.lastIndexOf(link),
        1,
        ...(name === undefined ? [] : [elementOf('a', { name })]),
      );
    }

    return link;
  };

  const add = (node: DocumentNode) => {
    if (!isPhrasing(node)) {
      closeLink();
    }

    const parent = open.at(-1)?.tag;
    if (parent === undefined || !TABLE_ONLY.test(parent) || isPart(node, parent)) {
      put(node, into());
      return;
    }

    if (node.type === 'text' && !/\S/.test(node.value)) {
      return;
    }

    // What stands between the cells of a table has no place in it, and is never dropped. As in a browser, it goes in front of the table. A
    // Markdown block that follows is what comes after a table that nobody closed.
    const table = open.findLastIndex(({ tag }) => tag === 'table');
    if (node.type === 'element' || isPhrasing(node)) {
      const siblings = open[table - 1]?.children ?? root;
      put(node, siblings, siblings.length - 1);
    } else {
      closeTo(table);
      put(node, into());
    }
  };

  const startRow = () => {
    const grid = grids.at(-1);
    if (grid !== undefined) {
      grid.used = 0;
      grid.reaching = grid.reaching.filter((cell) => (cell.rows -= 1) > 0);
      for (const { columns } of grid.reaching) {
        grid.used += columns;
      }
    }
  };

  /** Keeps a cell within the columns that a table may have. */
  const place = ({ colSpan = 1, rowSpan = 1, ...attributes }: HtmlAttributes): HtmlAttributes => {
    const grid = grids.at(-1);
    if (grid === undefined) {
      return attributes;
    }

    const columns = Math.min(colSpan, WIDEST - grid.used);
    grid.used += columns;
    // The rows below keep room for cells of their own.
    const reaches = rowSpan > 1 && grid.used <= WIDEST / 2;
    if (reaches) {
      grid.reaching.push({ columns, rows: rowSpan });
    }

    return {
      ...attributes,
      ...(columns > 1 ? { colSpan: columns } : {}),
      ...(reaches ? { rowSpan } : {}),
    };
  };

  const start = (name: string, source: string) => {
    if (name === 'table' && grids.length >= MOST_TABLES) {
      skipped += 1;
      return;
    }

    if (skipped > 0 && OF_TABLE.test(name)) {
      add({ type: 'text', value: ' ' });
      return;
    }

    const isCell = name === 'td' || name === 'th';
    if (isCell && (grids.at(-1)?.used ?? 0) >= WIDEST) {
      // What the row holds beyond its last column goes on in that column.
      const row = open.at(-1);
      const last = row?.tag === 'tr' ? row.children.at(-1) : undefined;
      if (last?.type === 'element') {
        open.push(last);
      }

      return;
    }

    if (name === 'th' || name === 'td') {
      if (/^t(?:able|head|body|foot)$/.test(open.at(-1)?.tag ?? '')) {
        start('tr', '');
      }
    } else if (name === 'tr' && open.at(-1)?.tag === 'table') {
      start('tbody', '');
    }

    if (!isTag(name) || (inline && TAGS[name] === 'block')) {
      return;
    }

    let link: HtmlElement | undefined;
    if (TAGS[name] === 'block') {
      link = closeLink();
      closeAll(/^(?:p|h[1-6])$/, /^(?:t[dh]|li|summary|blockquote|d[td])$/);
    }

    const closes = CLOSES[name];
    if (closes !== undefined) {
      closeAll(...closes);
      if (name === 'tr' && open.at(-1)?.tag === 'table') {
        start('tbody', '');
      }
    }

    const parents = PARENTS[name];
    const parent = open.at(-1)?.tag;
    if (
      open.length >= DEEPEST ||
      (parents !== undefined && (parent === undefined || !parents.includes(parent))) ||
      (name === 'a' && open.some(({ tag }) => tag === 'a'))
    ) {
      return;
    }

    const attributes = attributesOf(name, source);
    const element = elementOf(name, isCell ? place(attributes) : attributes);
    add(element);
    if (!VOID.has(name)) {
      open.push(element);
    }

    if (name === 'table') {
      grids.push({ used: 0, reaching: [] });
    } else if (name === 'tr') {
      startRow();
    } else if (link?.attributes.href !== undefined && KEEPS_LINK.has(name)) {
      // A heading in a link is a link in a heading.
      const inner = elementOf('a', { href: link.attributes.href });
      add(inner);
      open.push(inner);
    }
  };

  for (const node of nodes) {
    if (node.type !== 'html') {
      if (!isPhrasing(node)) {
        closeAll(/^(?:p|h[1-6])$/, /^(?:t[dh]|li|summary|blockquote|d[td])$/);
      }

      add(node);
      continue;
    }

    for (const token of tokensOf(node.value)) {
      if (hidden !== undefined) {
        if (token.type === 'close' && token.name === hidden.name) {
          hidden.into.length = hidden.at;
          hidden = undefined;
        } else if (token.type === 'text') {
          add({ type: 'text', value: token.value });
        }
      } else if (token.type === 'text') {
        add({ type: 'text', value: token.value });
      } else if (token.type === 'open') {
        if (HIDDEN.has(token.name)) {
          hidden = { name: token.name, into: into(), at: into().length };
        } else {
          start(token.name, token.source);
        }
      } else if (skipped > 0 && (token.name === 'table' || OF_TABLE.test(token.name))) {
        skipped -= token.name === 'table' ? 1 : 0;
      } else {
        const index = open.findLastIndex(({ tag }) => tag === token.name);
        if (index >= 0) {
          closeTo(index);
        }
      }
    }
  }

  return root;
}

function isPart(node: DocumentNode, parent: string): boolean {
  if (node.type !== 'element') {
    return false;
  }

  return PARENTS[node.tag]?.some((allowed) => allowed === parent) === true;
}

/** Follows the tags that hold blocks through one HTML block: the tags that are still open after it. */
export function openAfter(html: string, before: readonly string[]): readonly string[] {
  // Tags past the depth that is drawn hold nothing.
  const open = [...before];
  for (const token of tokensOf(html)) {
    if (token.type === 'open' && open.length < DEEPEST && HOLDERS.has(token.name)) {
      open.push(token.name);
    } else if (token.type === 'close') {
      const index = open.lastIndexOf(token.name);
      if (index >= 0) {
        open.length = index;
      }
    }
  }

  return open;
}
