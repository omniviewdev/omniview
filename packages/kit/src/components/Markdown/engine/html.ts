// The HTML that Markdown documents use for their structure. It is never handed to the browser as HTML: a tag on the list below becomes a node
// of the document, with the few attributes named here, and the page draws that node as it draws a heading. Everything else is text or nothing.
import { decodeNamedCharacterReference } from 'decode-named-character-reference';
import type { PhrasingContent, RootContent } from 'mdast';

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
  readonly title?: string | undefined;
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
export type DocumentNode = RootContent | HtmlElement | Slot;

type Token =
  | { readonly type: 'text'; readonly value: string }
  | { readonly type: 'open'; readonly name: string; readonly source: string }
  | { readonly type: 'close'; readonly name: string };

// Each branch fails at the next angle bracket, so a text of nothing but opening brackets is read once.
const TAG =
  /<!--[\s\S]*?(?:-->|$)|<!\[CDATA\[[\s\S]*?(?:\]\]>|$)|<[!?][^>]*(?:>|$)|<(\/?)([a-z][a-z\d-]*)((?:"[^"]*"|'[^']*'|[^"'<>])*)>/gi;

function* tokensOf(html: string): Generator<Token> {
  let at = 0;
  for (const match of html.matchAll(TAG)) {
    if (match.index > at) {
      yield { type: 'text', value: decode(html.slice(at, match.index)) };
    }

    at = match.index + match[0].length;
    const name = match[2]?.toLowerCase();
    if (name !== undefined) {
      yield match[1] ? { type: 'close', name } : { type: 'open', name, source: match[3] ?? '' };
    }
  }

  if (at < html.length) {
    // A tag that the text ends in is no text.
    yield { type: 'text', value: decode(html.slice(at).replace(/<\/?[a-z][^<>]*$/i, '')) };
  }
}

function decode(text: string): string {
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
    return { name, href: values.get('href'), title: values.get('title') };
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
  const into = () => open.at(-1)?.children ?? root;
  const closeTo = (index: number) => {
    open.length = index;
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

  const add = (node: DocumentNode) => {
    const parent = open.at(-1)?.tag;
    if (parent !== undefined && TABLE_ONLY.test(parent) && !isPart(node, parent)) {
      return;
    }

    into().push(node);
  };

  const start = (name: string, source: string) => {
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

    if (TAGS[name] === 'block') {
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

    const element = elementOf(name, attributesOf(name, source));
    add(element);
    if (!VOID.has(name)) {
      open.push(element);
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
  const open = [...before];
  for (const token of tokensOf(html)) {
    if (token.type === 'open' && HOLDERS.has(token.name)) {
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
