import { expect, it } from 'vitest';
import { MarkdownDocument } from './document';
import type { DocumentNode } from './html';
import { settle } from './settle';
import { rowsWithoutLongTargets, withoutLongTargets } from './targets';

const DATA = `data:image/png;base64,${'iVBORw0KGgo'.repeat(3000)}`;

const SVG = `data:image/svg+xml;utf8,${"%3Cg%20a='translate(1,2)'/%3E".repeat(800)}`;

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
  ['with brackets in it', `![Logo](${SVG})`, 'image'],
  ['as a link around it', `[![Logo](${DATA})](https://a.test/)`, 'image'],
  ['by a tag with spaces in the data', `Before <img alt="Logo" src='${DATA} b "c"'> after.`, 'img'],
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
  // Right behind the data and what closes it is where it can show.
  const last = source.lastIndexOf('iVBORw0KGgo') + 11;
  const ends = Array.from({ length: 12 }, (_, at) => last - 2 + at);
  for (const end of [100, 4000, 9000, 14_000, 20_000, 26_000, ...ends]) {
    const { types, longest } = drawnFrom(document, source.slice(0, end), true);
    expect(types).not.toContain('written');
    expect(longest).toBeLessThan(100);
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

it('leaves words that only look like an address', () => {
  for (const source of [DATA, `(${DATA})`, `a]: ${DATA}`]) {
    expect(withoutLongTargets(source)).toBe(source);
  }
});

it('keeps a note whose picture carries its data', () => {
  const document = new MarkdownDocument();
  const source = `Text[^1] more.\n\n[^1]: ![Logo](${DATA}) and words.`;
  const { types } = drawnFrom(document, source);
  expect(types).toContain('footnoteReference');
  expect(document.read(source, false).groups.flatMap(({ notes }) => notes ?? [])).toHaveLength(1);
});

it('does not split a table for the data of its pictures', () => {
  const { groups } = new MarkdownDocument().read(
    `|a|b|\n|-|-|\n${`|c|![Logo](${DATA})|\n`.repeat(12)}`,
    false,
  );
  expect(groups.flatMap(({ items }) => items)).toHaveLength(1);
});

it('cuts a value that is never drawn whole, and no words', () => {
  const words = 'word '.repeat(4000);
  const { types } = drawnFrom(new MarkdownDocument(), `See <a title="${words}" href="b">this</a>.`);
  expect(types).toEqual(['paragraph', 'text', 'a', 'text', 'text']);
  for (const source of [`src="${words}"`, `src=${DATA}`, `a < b title="${words}"`]) {
    expect(withoutLongTargets(source)).toBe(source);
  }
});

it.each([
  ['a tag', `See <a title="${'word '.repeat(4000)} last`],
  ['a tag, with a quote far behind it', `See <a title="${'word '.repeat(4000)} he said "yes" last`],
  ['a tag with an address', `See <a href="${'word '.repeat(4000)} last`],
  ['a tag without its end', `See <a title="${'word '.repeat(4000)}" last`],
  ['an address in angle brackets', `See [a](<${'word '.repeat(4000)} last`],
  [
    'an address in angle brackets, with a tag behind it',
    `See [a](<${'word '.repeat(4000)} <b>bold</b> last`,
  ],
  [
    'an address in angle brackets, without the end of the link',
    `See [a](<${'word '.repeat(4000)}> last`,
  ],
  ['a link', `See [a](${'word'.repeat(4000)} and last`],
])('keeps all words behind %s that is never closed', (_, source) => {
  expect(withoutLongTargets(source)).toBe(source);
  expect(withoutLongTargets(`${source}\n\n`)).toBe(`${source}\n\n`);
});

it('finds a picture behind a tag that is none', () => {
  const source = `Write \`<img src="\` and ![Logo](${DATA} "Our logo") there.`;
  expect(withoutLongTargets(source)).toBe(
    'Write `<img src="` and ![Logo](data:, "Our logo") there.',
  );
});

it.each([
  ['a tag for code', '|<code>a</code>|b|'],
  ['single marks', '|a `|b|'],
  ['an open quote', '|<a title="|b|'],
])('draws a table of pictures with %s in its rows', (_, row) => {
  const pictures = `|c|![Logo](${DATA})|\n`.repeat(6);
  const { types } = drawnFrom(
    new MarkdownDocument(),
    `|a|b|\n|-|-|\n${row}\n${pictures}${row}\n${pictures}`,
  );
  expect(types).not.toContain('written');
  expect(types.filter((type) => type === 'image')).toHaveLength(12);
});

it('draws the later parts of a long table of pictures', () => {
  const rows = `|${'c'.repeat(200)}|d|\n`.repeat(100) + `|c|![Logo](${DATA})|\n`;
  const { types } = drawnFrom(
    new MarkdownDocument(),
    `|${'a'.repeat(2000)}|b|\n|-|-|\n${rows.repeat(6)}`,
  );
  expect(types).not.toContain('written');
  expect(types.filter((type) => type === 'image')).toHaveLength(6);
});

it('ends a row where the parser does', () => {
  // It would take minutes if a row was looked for from each of its characters.
  for (const separator of ['\u2028', '\u2029', '\r']) {
    const rows = `|${'x'.repeat(1_000_000)}${separator}|y|\n|z|`;
    expect(rowsWithoutLongTargets(rows)).toBe(rows);
  }
});

it('leaves what follows a mark that is escaped', () => {
  const long = 'a'.repeat(9000);
  for (const source of [`\\[a](${long})`, `[a\\](${long})`, `\\<a title="${long}">`]) {
    expect(withoutLongTargets(source)).toBe(source);
  }

  expect(withoutLongTargets(`\\\\[a](${long})`)).toBe('\\\\[a](data:,)');
});

it('reads a text of marks in front of nothing once', () => {
  const target = `](${'a'.repeat(9000)})`;
  const marks = '\\'.repeat(1_000_000);
  const from = performance.now();
  for (const text of [`${target}${marks}x y`, `[${marks}${target}`, `${marks}${target}`]) {
    withoutLongTargets(text);
  }

  // The square of a million steps takes minutes.
  expect(performance.now() - from).toBeLessThan(2000);
});

it('finds the bracket that opens a picture whose words have brackets in them', () => {
  for (const words of ['Logo \\[x\\]', 'Logo [x]', 'Logo \\[']) {
    expect(withoutLongTargets(`![${words}](${DATA})`)).toBe(`![${words}](data:,)`);
  }

  expect(withoutLongTargets(`Logo](${DATA})`)).toBe(`Logo](${DATA})`);
});

it.each([
  ['a comment', 'Words <!-- a note for the team', 'Words '],
  ['the beginning of a comment', 'Words <!-', 'Words '],
  ['a comment behind one that is closed', 'Words <!-- a --> b <!-- c', 'Words <!-- a --> b '],
  ['a comment of nothing', 'Words <!--> more', undefined],
  ['an address in angle brackets', 'See <https://bank.co', 'See '],
  ['a mailbox in angle brackets', 'See <me@exa', 'See '],
  ['an address with a mark in it that is closed', 'See <https://a.test/a_b> and', undefined],
  ['a sign', 'a <3 and more', undefined],
  ['an address that cannot be one any more', 'See <https://a.test b', undefined],
  ['words behind a bracket', `[a](${'文'.repeat(400)}`, undefined],
])('while a text is written, holds back %s or shows it', (_, text, shown = text) => {
  expect(settle(text, 'paragraph')).toBe(shown);
});
