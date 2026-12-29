import { expect, it } from 'vitest';
import { MarkdownDocument } from './document';
import type { DocumentNode } from './html';
import { withoutLongTargets } from './targets';

const DATA = `data:image/png;base64,${'iVBORw0KGgo'.repeat(3000)}`;

/** The kinds of the nodes that a text is drawn with, and the longest of its strings. */
function drawnFrom(document: MarkdownDocument, source: string, live = false) {
  const { groups } = document.read(source, live);
  const types: string[] = [];
  let longest = 0;
  const visit = (nodes: readonly DocumentNode[]) => {
    for (const node of nodes) {
      types.push(node.type === 'element' ? node.tag : node.type);
      longest = Math.max(longest, 'value' in node ? node.value.length : 0);
      if ('children' in node) {
        visit(node.children);
      }
    }
  };
  for (const { items } of groups) {
    for (const item of items) {
      for (const block of item.kind === 'region' ? item.members : [item]) {
        visit(document.nodesOf(block));
      }
    }
  }

  return { types, longest };
}

const SOURCES: ReadonlyArray<readonly [name: string, source: string, picture: string]> = [
  ['in a paragraph', `Before ![Logo](${DATA} "Our logo") after.`, 'image'],
  ['in angle brackets', `![Logo](<${DATA}>)`, 'image'],
  ['by a name that is defined at the end', `# a\n\n![Logo][l]\n\n[l]: ${DATA}`, 'imageReference'],
  ['by a name in angle brackets', `![Logo][l]\n\n[l]: <${DATA}>`, 'imageReference'],
  ['by a tag in a paragraph', `Before <img alt="Logo" src="${DATA}"> after.`, 'img'],
  ['by a tag in capitals', `Before <IMG ALT="Logo" SRC="${DATA}"> after.`, 'img'],
  ['in a heading', `# ![Logo](${DATA})`, 'image'],
  ['in a list, beside others', `- a\n- ![Logo](${DATA})\n- b`, 'image'],
  ['in a quote', `> ![Logo](${DATA})`, 'image'],
  ['in a table', `|a|b|\n|-|-|\n|c|![Logo](${DATA})|\n|d|e|`, 'image'],
  ['beside code', `Use \`a\` and ![Logo](${DATA}) or \`b\`.`, 'image'],
];

it.each(SOURCES)('draws a picture that carries its data %s', (_, source, picture) => {
  const { types, longest } = drawnFrom(new MarkdownDocument(), source);
  expect(types).toContain(picture);
  expect(types).not.toContain('written');
  expect(longest).toBeLessThan(100);
});

it.each(SOURCES)('never shows the data while the text grows, %s', (_, source) => {
  const document = new MarkdownDocument();
  for (let end = 9000; end < source.length; end += 5000) {
    const { types } = drawnFrom(document, source.slice(0, end), true);
    expect(types).not.toContain('written');
  }

  expect(drawnFrom(document, source)).toEqual(drawnFrom(new MarkdownDocument(), source));
});

it('takes the first of two definitions, as with short ones', () => {
  const document = new MarkdownDocument();
  document.read(`![Logo][l]\n\n[l]: ${DATA}\n\n[l]: https://a.test/b.png`, false);
  expect(document.linkOf('l')).toBe('data:,');
});

it('treats every address that is too long like that', () => {
  const { types } = drawnFrom(
    new MarkdownDocument(),
    `[Guide](https://a.test/${'a'.repeat(20_000)}) and more`,
  );
  expect(types).toEqual(['paragraph', 'link', 'text', 'text']);
});

it.each([
  ['a span', `Write \`![Logo](${DATA})\` there.`],
  ['a span of two marks', `Write \`\`a \` ![Logo](${DATA})\`\` there.`],
  ['a fence in a list', `- a\n\n  \`\`\`html\n  <img src="${DATA}">\n  \`\`\``],
  ['a fence in a quote', `> ~~~\n> [l]: ${DATA}\n> ~~~`],
  ['a tag', `<pre>\n[l]: ${DATA}\n</pre>`],
  ['an indented line of a list', `- a\n\n      [l]: ${DATA}`],
])('leaves the data in %s', (_, source) => {
  expect(withoutLongTargets(source)).toBe(source);
});

it.each([
  ['a fence', `\`\`\`md\n![Logo](${DATA})\n\`\`\``],
  ['an indented block', `    ![Logo](${DATA})`],
])('leaves the data in %s of the document', (_, source) => {
  const document = new MarkdownDocument();
  const [group] = document.read(source, false).groups;
  const [block] = group!.items;
  expect(block?.kind === 'region' ? '' : block?.text).toContain(DATA);
});

it('leaves words that only look like an address, and an address with a bracket', () => {
  for (const source of [DATA, `(${DATA})`, `[a](https://a.test/${'a'.repeat(9000)}(b)c)`]) {
    expect(withoutLongTargets(source)).toBe(source);
  }
});
