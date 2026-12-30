import type { Block, Group, MarkdownDocument } from '../engine/document';
import type { Addresses } from './addresses';

const HREF = /\]\([ \t]*<?([^\s<>()]+)|<a\s[^<>]*?href\s*=\s*["']?([^\s"'<>]+)/gi;
/** What is always drawn with something that takes the focus: a bare address, code, a table, and what can be opened. */
const CONTROL = /https?:\/\/|www\.|```|~~~|\|[ \t]*:?-|<(?:summary|table|pre)\b/i;

function blockTakesFocus(block: Block, document: MarkdownDocument, addresses: Addresses): boolean {
  const { kind, plain, text, names } = block;
  if (plain) {
    return false;
  }

  if (kind === 'fence' || kind === 'indented' || kind === 'table' || CONTROL.test(text)) {
    return true;
  }

  const leads = (href: string) =>
    href.startsWith('#')
      ? document.placeOf(href.slice(1)) !== undefined
      : addresses.link(href) !== '';
  for (const name of names) {
    const href = document.linkOf(name);
    if (name.startsWith('^') || (href !== undefined && leads(href))) {
      return true;
    }
  }

  for (const [, inline, element] of text.matchAll(HREF)) {
    if (leads(inline ?? element ?? '')) {
      return true;
    }
  }

  return false;
}

/** Whether the Tab key stops in a group, from its text alone, as the group need not be mounted. */
export const takesFocus = (
  { items, notes }: Group,
  document: MarkdownDocument,
  addresses: Addresses,
): boolean =>
  notes !== undefined ||
  items.some((item) =>
    item.kind === 'region'
      ? item.members.some((member) => blockTakesFocus(member, document, addresses))
      : blockTakesFocus(item, document, addresses),
  );
