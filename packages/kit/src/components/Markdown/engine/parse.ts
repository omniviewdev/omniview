import type { Definition, FootnoteDefinition, FootnoteReference } from 'mdast';
import type { DocumentNode } from './html';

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
  let open = -1;
  for (let at = 0; at < text.length; at += 1) {
    const character = text[at];
    if (character === '\\') {
      at += 1;
    } else if (character === '[') {
      open = at + 1;
    } else if (character === ']') {
      // A name holds no bracket, so only the last one that opened can begin it.
      if (open >= 0 && at - open <= 999) {
        names.add(identifierOf(text.slice(open, at)));
      }

      open = -1;
    }
  }

  names.delete('');
  return [...names];
}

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

/** The words that a node is drawn with, beside those of its children. */
export function wordsOf(node: DocumentNode): string | undefined {
  if (node.type === 'text' || node.type === 'inlineCode') {
    return node.value;
  }

  if (node.type === 'image' || node.type === 'imageReference') {
    return node.alt ?? '';
  }

  if (node.type === 'footnoteReference') {
    return `[^${node.label ?? node.identifier}]`;
  }

  return node.type === 'element' && node.tag === 'img' ? (node.attributes.alt ?? '') : undefined;
}

/** The words of a heading as its outline and its id have them. A picture has none. */
export function textOf(nodes: readonly DocumentNode[]): string {
  let text = '';
  for (const node of nodes) {
    if (node.type === 'text' || node.type === 'inlineCode' || node.type === 'written') {
      text += node.value;
    } else if (node.type === 'break' || (node.type === 'element' && node.tag === 'br')) {
      text += ' ';
    } else if ('children' in node) {
      text += textOf(node.children);
    }
  }

  return text;
}
