import type { Definition, FootnoteDefinition, FootnoteReference, Root, RootContent } from 'mdast';
import { fromMarkdown } from 'mdast-util-from-markdown';
import { gfmFromMarkdown } from 'mdast-util-gfm';
import { gfm } from 'micromark-extension-gfm';
import type { BlockKind } from './blocks';
import { isPhrasing, weave, type DocumentNode } from './html';

const options = { extensions: [gfm()], mdastExtensions: [gfmFromMarkdown()] };

/** The name of a link or a note as the parser compares it. */
export const identifierOf = (label: string) =>
  label
    .replaceAll(/[\t\n\r ]+/g, ' ')
    .replaceAll(/^ | $/g, '')
    .toLowerCase()
    .toUpperCase()
    .toLowerCase();

/** The names in brackets of a text, which can be those of links or notes that another block defines. A note's begins with `^`. */
export function namesIn(text: string): readonly string[] {
  if (!text.includes('[')) {
    return [];
  }

  const names = new Set<string>();
  for (const [, label = ''] of text.matchAll(/\[((?:[^[\]\\]|\\[\s\S]){1,999})\]/g)) {
    names.add(identifierOf(label));
  }

  names.delete('');
  return [...names];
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
const takesIn = ({ kind }: BlockText) => kind === 'list' || kind === 'note' || kind === 'indented';

type BlockText = { readonly kind: BlockKind; readonly text: string };

/**
 * The nodes of each of some blocks. The parser reads `[name]` as a link and `[^name]` as a note only where the name is defined, so `names`, the
 * ones defined elsewhere in the document, are defined again in front of the text and left out of the answer.
 */
export function parseBlocks(
  blocks: readonly BlockText[],
  names: readonly string[],
): ReadonlyArray<readonly DocumentNode[]> {
  let source = '';
  for (const name of names) {
    source = name.startsWith('^') ? `[${name}]: x\n\n${source}` : `${source}[${name}]: x\n`;
  }

  const ends: number[] = [];
  for (const [at, block] of blocks.entries()) {
    const before = blocks[at - 1];
    const isApart =
      before === undefined
        ? source === ''
        : !takesIn(before) || (!takesIn(block) && !/^[ \t]/.test(block.text));
    source += isApart ? (source === '' ? '' : '\n\n') : BETWEEN;
    source += block.text;
    ends.push(source.length);
  }

  const { children }: Root = fromMarkdown(source, options);
  let at = 0;
  return blocks.map(({ text }, index) => {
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

export const parseBlock = (block: BlockText, names: readonly string[]): readonly DocumentNode[] =>
  parseBlocks([block], names)[0] ?? [];

export function* walk(nodes: readonly DocumentNode[]): Generator<DocumentNode> {
  for (const node of nodes) {
    yield node;
    if ('children' in node) {
      yield* walk(node.children);
    }
  }
}

export type Defined = {
  readonly links: readonly Definition[];
  readonly notes: readonly FootnoteDefinition[];
};

/** What a block defines for the whole document. */
export function definedIn(nodes: readonly DocumentNode[]): Defined {
  const links: Definition[] = [];
  const notes: FootnoteDefinition[] = [];
  for (const node of walk(nodes)) {
    if (node.type === 'definition') {
      links.push(node);
    } else if (node.type === 'footnoteDefinition') {
      notes.push(node);
    }
  }

  return { links, notes };
}

/** The references to notes in reading order, without those in the notes themselves. */
export function* noteReferencesIn(nodes: readonly DocumentNode[]): Generator<FootnoteReference> {
  for (const node of nodes) {
    if (node.type === 'footnoteReference') {
      yield node;
    } else if ('children' in node && node.type !== 'footnoteDefinition') {
      yield* noteReferencesIn(node.children);
    }
  }
}

/** The words of a heading as its outline and its id have them. A picture has none. */
export function textOf(nodes: readonly DocumentNode[]): string {
  let text = '';
  for (const node of nodes) {
    if (node.type === 'text' || node.type === 'inlineCode') {
      text += node.value;
    } else if (node.type === 'break' || (node.type === 'element' && node.tag === 'br')) {
      text += ' ';
    } else if ('children' in node) {
      text += textOf(node.children);
    }
  }

  return text;
}
