import { describe, expect, it, vi } from 'vitest';
import { MarkdownDocument, type Block, type Snapshot } from './document';
import type { DocumentNode } from './html';
import { namesIn, textOf, walk } from './parse';
import { settle } from './settle';

const blocksOf = ({ groups }: Snapshot): readonly Block[] =>
  groups.flatMap(({ items }) =>
    items.flatMap((item) => (item.kind === 'region' ? item.members : [item])),
  );
const read = (source: string, live = false) => new MarkdownDocument().read(source, live);

describe('the blocks of a document', () => {
  it.each([
    [
      'a fence that holds what looks like blocks',
      '```\n# a\n\n- b\n```\nafter',
      ['fence', 'paragraph'],
    ],
    ['a fence in an item', '- a\n\n  ```\n  b\n\n  c\n  ```\n\nafter', ['list', 'paragraph']],
    ['a fence that closes an item', '- a\n```\nb\n\nc\n```', ['list', 'fence']],
    ['a comment with empty lines', '<!-- a\n\n# b\n\n-->\n# c', ['heading']],
    ['an underlined heading', 'a\nb\n---\nc', ['paragraph', 'paragraph']],
    ['a list that a paragraph does not become', 'a\n2. b\n- c', ['paragraph', 'list']],
    ['a rule between items', '- a\n- - -\n- b', ['list', 'rule', 'list']],
    ['a table', '| a | b |\n| - | - |\n| c |\n\nafter', ['table', 'paragraph']],
    ['pipes that are no table', '| a | b |\n| - |', ['paragraph']],
  ])('cuts %s', (_name, source, kinds) => {
    expect(blocksOf(read(source)).map(({ kind }) => kind)).toEqual(kinds);
  });

  it('keeps the blocks between two tags together, and gives up on a tag that is never closed', () => {
    const inside = '<details>\n\na\n\n<div>\n\nb\n\n</div>\n\n</details>';
    expect(read(`${inside}\n\nc`).groups[0]?.items.map(({ kind }) => kind)).toEqual([
      'region',
      'paragraph',
    ]);
    const open = `<div>\n\n${'a\n\n'.repeat(500)}`;
    expect(
      read(open)
        .groups.flatMap(({ items }) => items)
        .some(({ kind }) => kind === 'region'),
    ).toBe(false);
  });

  it('numbers the parts of a long list on, and repeats the heading in the parts of a long table', () => {
    const list = blocksOf(
      read(Array.from({ length: 300 }, () => `1. ${'word '.repeat(6)}`).join('\n')),
    );
    expect(list.length).toBeGreaterThan(1);
    expect(list[1]?.ordinal).toBe(1 + (list[0]?.text.match(/^1\./gm)?.length ?? 0));
    const table = blocksOf(read(`| a | b |\n| - | - |\n${'| c | d |\n'.repeat(1300)}`));
    expect(table.length).toBeGreaterThan(1);
    expect(table.every(({ text, columns }) => columns !== undefined && text !== '')).toBe(true);
  });

  it.each([
    ['quotes in quotes', '>'.repeat(17), '>'.repeat(16)],
    ['items in items', '1. '.repeat(17), '1. '.repeat(16)],
    ['items in items, line by line', nested(17), nested(16)],
    ['items in items of a quote, line by line', nested(16, '> '), nested(15, '> ')],
    ['notes in notes', `> ${'[^a]: '.repeat(16)}x`, `> ${'[^a]: '.repeat(15)}x`],
    ['marks in a paragraph', ']'.repeat(1001), ']'.repeat(1000)],
    ['marks in a heading', `# ${'*a'.repeat(1001)}`, `# ${'*a'.repeat(1000)}`],
    ['marks behind a definition', `[a]: x\n${']'.repeat(999)}`, `[a]: x\n${']'.repeat(998)}`],
    [
      'letters behind a definition',
      `[a]: x\n${'a'.repeat(16_400)}`,
      `[a]: x\n${'a'.repeat(16_300)}`,
    ],
    ['marks in a row', `|a|\n|-|\n|${']'.repeat(999)}|`, `|a|\n|-|\n|${']'.repeat(998)}|`],
    ['letters in a row', `|a|\n|-|\n|${'a'.repeat(16_400)}|`, `|a|\n|-|\n|${'a'.repeat(16_300)}|`],
    ['columns', table(121), table(120)],
    ['letters in a heading of columns', table(1, 4100), table(1, 4000)],
    ['tags', '<p>'.repeat(6001), '<p>'.repeat(6000)],
  ])('shows too many %s as they are written', (_name, beyond, within) => {
    expect(blocksOf(read(beyond)).map(({ plain }) => plain)).toEqual([true]);
    expect(blocksOf(read(within)).map(({ plain }) => plain)).toEqual([false]);
  });

  it('never cuts a table that is too wide, and shares the heading of one that it cuts', () => {
    expect(blocksOf(read(`${table(121)}\n${'a\n'.repeat(50)}`))).toHaveLength(1);
    const parts = blocksOf(read(`${table(120)}\n${'a\n'.repeat(2000)}`));
    expect(parts.length).toBeGreaterThan(2);
    expect(parts.slice(1).every(({ head }) => head === `${table(120)}\n`)).toBe(true);
    expect(parts.slice(1).every(({ text }) => /^(?:a\n)+$/.test(text))).toBe(true);
  });

  it('ends a part of a list before an item that does not fit in it', () => {
    const parts = blocksOf(read(`${'- a\n'.repeat(900)}- ${'[a]'.repeat(490)}\n- b`));
    expect(parts.length).toBeGreaterThan(1);
    expect(
      parts.every(({ plain, marks, text }) => !plain && marks <= 1000 && text.length <= 16_384),
    ).toBe(true);
    const plain = blocksOf(read(`1. a\n1. ${'[a]'.repeat(600)}\n1. b`));
    expect(plain.map((part) => [part.plain, part.ordinal])).toEqual([
      [false, 1],
      [true, 2],
      [false, 3],
    ]);
  });

  it('goes on with the number and the spacing of a list in its next part', () => {
    const items = (mark: string) =>
      Array.from({ length: 200 }, () => `${mark} ${'word '.repeat(12)}`);
    const tight = blocksOf(read([...items('1)'), ...items('7.')].join('\n')));
    const starts = tight.map(({ text, ordinal, follows }) => [text.slice(0, 2), ordinal, follows]);
    expect(starts[0]).toEqual(['1)', 1, false]);
    expect(starts[1]).toEqual(['1)', 1 + (tight[0]?.text.match(/^1\)/gm)?.length ?? 0), true]);
    const second = tight.findIndex(({ text }) => text.startsWith('7.'));
    const before = tight[second - 1]?.text.match(/^7\./gm)?.length ?? 0;
    expect(tight[second]?.ordinal).toBe(7 + before);
    expect(tight.some(({ loose }) => loose)).toBe(false);
    const loose = blocksOf(read(`${items('-').join('\n')}\n\n- last`));
    expect(loose.length).toBeGreaterThan(1);
    expect(loose.every((part) => part.loose)).toBe(true);
  });

  it('cuts a list by its marks', () => {
    const list = blocksOf(read('- [a](b) [a](b) [a](b)\n'.repeat(200)));
    expect(list.length).toBeGreaterThan(1);
    expect(list.every(({ plain, marks }) => !plain && marks <= 1000)).toBe(true);
  });
});

function table(columns: number, letters = 1) {
  return `|${`${'a'.repeat(letters)}|`.repeat(columns)}\n|${'-|'.repeat(columns)}`;
}

function nested(depth: number, before = '') {
  return Array.from({ length: depth }, (_, at) => `${before}${'  '.repeat(at)}- a`).join('\n');
}

describe('what a document reads before it is drawn', () => {
  it('stops at a budget: the headings after it have the words that are written', () => {
    const { headings } = read('# `a`\n\n'.repeat(9000));
    expect(headings).toHaveLength(9000);
    expect(headings[0]?.text).toBe('a');
    expect(headings.at(-1)?.text).toBe('`a`');
  });

  it.each([
    '# a[^1]\n\n[^1]: note',
    '> # a[^1]\n\ntext\n\n> [^1]: note',
    '- # [a][r]\n\ntext\n\n> [r]: /u',
    '# [a][r]\n\n# a\n\n- b\n\n  [r]: /u',
  ])('has the same ids for %j when it has grown as when it is read at once', (source) => {
    const whole = read(source).headings;
    expect(whole[0]).toEqual({ id: 'a', level: 1, text: 'a' });
    for (const live of [true, false]) {
      const document = new MarkdownDocument();
      for (let end = 1; end < source.length; end += 1) {
        document.read(source.slice(0, end), live);
      }

      expect(document.read(source, false).headings).toEqual(whole);
    }
  });

  it('stands for a long address by a number, which stays while the text grows', () => {
    const document = new MarkdownDocument();
    const source = `[a] [b]\n\n[a]: https://a.test/${'a'.repeat(4000)}\n`;
    const [block] = blocksOf(document.read(source, true));
    const stamp = block === undefined ? '' : document.stampOf(block);
    expect(stamp.length).toBeLessThan(20);
    document.read(`${source}[c]: https://c.test\n`, true);
    expect(document.stampOf(block!)).toBe(stamp);
    document.read(`${source}[c]: https://c.test\n[b]: https://b.test\n`, true);
    expect(document.stampOf(block!)).not.toBe(stamp);
  });

  it('defines a name whose address is longer than a browser takes as one that leads nowhere', () => {
    const document = new MarkdownDocument();
    document.read(`[a]: https://a.test/${'a'.repeat(8192)}\n[b]: https://b.test/`, false);
    expect(document.linkOf('a')).toBe('data:,');
    expect(document.linkOf('b')).toBe('https://b.test/');
  });

  it('mounts many notes in groups', () => {
    const { groups } = read(
      Array.from({ length: 60 }, (_, at) => `[^${at}]\n\n[^${at}]: note`).join('\n\n'),
    );
    const notes = groups.flatMap((group) => (group.notes === undefined ? [] : [group.notes]));
    expect(notes.length).toBeGreaterThan(1);
    expect(notes.flat().map(({ number }) => number)).toEqual(
      Array.from({ length: 60 }, (_, at) => at + 1),
    );
  });
});

describe('the names in brackets', () => {
  it('are found without going back', () => {
    expect(namesIn('[a] [b [c]] \\[d] [e\\]f] [^g] [] ![h][i]')).toEqual([
      'a',
      'c',
      'e\\]f',
      '^g',
      'h',
      'i',
    ]);
  });
});

describe('a text that grows', () => {
  it('keeps every block before the last ones, and ends as the whole text does', () => {
    const source =
      '# A\n\ntext [r] and[^n]\n\n- a\n- b\n\n  c\n\n<details>\n\nin\n\n</details>\n\n| a | b |\n| - | - |\n| 1 | 2 |\n\n```sh\nls\n\ncd\n```\n\n# A\n\n[r]: https://example.com\n\n[^n]: note\n';
    const document = new MarkdownDocument();
    let before: readonly Block[] = [];
    for (let end = 1; end <= source.length; end += 1) {
      const blocks = blocksOf(document.read(source.slice(0, end), true));
      // The last two can still change.
      const kept = before.slice(0, -2);
      expect(blocks.findIndex((block, at) => block !== kept[at])).toBe(kept.length);
      before = blocks;
    }

    const grown = document.read(source, false);
    const whole = read(source);
    const shown = (snapshot: Snapshot) =>
      blocksOf(snapshot).map(({ kind, text, slugs }) => ({ kind, text, slugs }));
    expect(shown(grown)).toEqual(shown(whole));
    expect(grown.headings).toEqual(whole.headings);
  });

  it('starts again when the text is another one', () => {
    const document = new MarkdownDocument();
    const { text } = document.read('# One\n\na', true);
    const next = document.read('# Two\n\na', true);
    expect(next.text).not.toBe(text);
    expect(next.headings).toEqual([{ id: 'two', level: 1, text: 'Two' }]);
  });

  it.each([
    ['a **bo', 'a **bo**'],
    ['a **bold*', 'a **bold**'],
    ['a `co', 'a `co`'],
    ['a [link](https://exa', 'a link'],
    ['a ![picture](https://exa', 'a '],
    ['a\n-', 'a\n'],
    ['a <deta', 'a '],
    ['a <img alt="L" src="https://exa', 'a '],
    ['a <b and c is d', 'a <b and c is d'],
    ['a <b, and c', 'a <b, and c'],
    ['a [link](foo bar **ba', 'a [link](foo bar **ba**'],
    ['a [link](https://a.test/x_(y', 'a link'],
    ['a [link](https://a.test "The ti', 'a link'],
    ['a [link](<https://a.test> ', 'a link'],
    [`a [link](x "${'word '.repeat(80)}b`, `a [link](x "${'word '.repeat(80)}b`],
    [`a ![${'word '.repeat(80)}b`, `a ![${'word '.repeat(80)}b`],
    [`a <b title="${'word '.repeat(80)}b`, `a <b title="${'word '.repeat(80)}b`],
    ['<p>a <b', '<p>a '],
    ['<p>a <!-- some words, and', '<p>a '],
    ['<p>if a < b and c', '<p>if a < b and c'],
    ['| a | b', ''],
    ['| a | b |\n| -', '| a | b |\n| - | - |'],
    ['- [ ', '- '],
    ['> [!NO', '> '],
    ['2 * 3', '2 * 3'],
    ['snake_case', 'snake_case'],
    ['[Tip]: use the fast path', '[Tip]: use the fast path'],
    ['text\n[1]: word more words', 'text\n[1]: word more words'],
    ['[a]: x\u2028y', '[a]: x\u2028y'],
    ['- ```\n  **a', '- ```\n  **a'],
  ])('reads the end of %j as %j', (source, settled) => {
    expect(blocksOf(read(source, true))[0]?.text).toBe(settled);
    expect(blocksOf(read(source))[0]?.text).toBe(source);
  });
});

it.each([
  ['[a]: https://a.test "a ti', '[a]: https://a.test'],
  ['[a]: https://a.test "a title"', '[a]: https://a.test "a title"'],
  ['[a]: x\n[b]:', '[a]: x\n'],
  ['[a]: <https://a.te', ''],
])('holds back the end of the definition %j', (source, settled) => {
  expect(settle(source, 'paragraph')).toBe(settled);
});

it('cuts the words and the id of a heading in the outline', () => {
  const [heading] = read(`# ${'word '.repeat(100)}`).headings;
  expect(heading?.text).toHaveLength(300);
  expect(heading?.id).toHaveLength(256);
});

describe('the window of a document', () => {
  const words = (size: number) => 'word word word word\n\n'.repeat(Math.ceil(size / 21));

  it('is for one that is longer than is mounted whole', () => {
    expect(read(words(200 * 1024 - 21)).isWindowed).toBe(false);
    expect(read(words(200 * 1024 + 21)).isWindowed).toBe(true);
  });

  it('never opens on one that is mounted whole while text is added', () => {
    const document = new MarkdownDocument();
    expect(document.read('', true).isWindowed).toBe(false);
    expect(document.read(words(1000), true).isWindowed).toBe(false);
    expect(document.read(words(300 * 1024), true).isWindowed).toBe(false);
    expect(document.read(words(300 * 1024), false).isWindowed).toBe(false);
    expect(document.read(`x${words(300 * 1024)}`, false).isWindowed).toBe(true);
  });

  it('opens on a short text that is drawn with more elements than a page can hold', () => {
    const items = `${'- + '.repeat(8)}a\n\n`;
    expect(read(items.repeat(2000)).isWindowed).toBe(true);
    expect(read(items.repeat(200)).isWindowed).toBe(false);
  });
});

describe('the headings of a document', () => {
  it('have the ids of the whole text when it is written', () => {
    const source = '# [One][a]\n\ntext\n\n# Onea\n\n[a]: https://a.test\n';
    const document = new MarkdownDocument();
    for (let end = 1; end < source.length; end += 1) {
      document.read(source.slice(0, end), true);
    }

    const before = document.read(source, true);
    const { headings, text } = document.read(source, false);
    expect(headings).toEqual(read(source).headings);
    expect(headings.map(({ id }) => id)).toEqual(['one', 'onea']);
    expect(text).toBe(before.text);
  });

  const ids = (source: string) => read(source).headings.map(({ id }) => id);

  it('have the ids of GitHub', () => {
    expect(
      ids(
        '# Hello, World!\n\n## `code` & *more* #\n\n## Größe 9_a-b\n\nTitle\n===\n\n> ## In a quote\n\n- # In a list\n\n<h2>In <b>HTML</b></h2>\n\n## [Link](https://example.com)',
      ),
    ).toEqual([
      'hello-world',
      'code--more',
      'größe-9_a-b',
      'title',
      'in-a-quote',
      'in-a-list',
      'in-html',
      'link',
    ]);
  });

  it('never share an id', () => {
    expect(ids('# a\n# a\n# a-1\n# a')).toEqual(['a', 'a-1', 'a-1-1', 'a-2']);
  });

  it('are found by the name of a link however it is written', () => {
    const document = new MarkdownDocument();
    document.read('# Größe\n\n<a id="Here"></a>', false);
    expect(document.placeOf('Gr%C3%B6%C3%9Fe')).toEqual({ key: 'h-größe', block: 0 });
    expect(document.placeOf('Here')).toEqual({ key: 'n-Here', block: 1 });
    expect(document.placeOf('%')).toBeUndefined();
  });

  it('take the words of a link that is defined later', () => {
    const document = new MarkdownDocument();
    document.read('# [1.0][one]\n\na\n\nb\n', true);
    const { headings } = document.read(
      '# [1.0][one]\n\na\n\nb\n\n[one]: https://example.com\n',
      true,
    );
    expect(headings).toMatchObject([{ text: '1.0' }]);
  });
});

it('parses blocks that are drawn together as it does each alone', () => {
  const source = 'a\n\n- b\n\n* c\n\n      code\n\n   d\n\n[^n]\n\n[^n]: e\n\n      f';
  const together = new MarkdownDocument();
  const { groups } = together.read(source, false);
  together.prepare(groups[0]?.items ?? []);
  const alone = new MarkdownDocument();
  const types = (document: MarkdownDocument) =>
    blocksOf(document.read(source, false)).map((block) =>
      Array.from(walk(document.nodesOf(block)), ({ type }) => type),
    );
  expect(types(together)).toEqual(types(alone));
});

it('finds a heading with a long name by that name, and no element with one', () => {
  const name = 'a'.repeat(400);
  const document = new MarkdownDocument();
  const { headings } = document.read(
    `# ${name}\n\n<a name="b${name}">x</a>\n\n<a name="c">y</a>\n\n# ${name}`,
    false,
  );
  expect(document.placeOf(headings[1]!.id)).toEqual({ key: `h-${headings[1]!.id}`, block: 3 });
  expect(document.placeOf(name)).toEqual({ key: `h-${'a'.repeat(256)}`, block: 0 });
  expect(document.placeOf(`b${name}`)).toBeUndefined();
  expect(document.placeOf('c')?.key).toBe('n-c');
});

it('draws two tables in each other, and only the words of one further inside', () => {
  const document = new MarkdownDocument();
  const table = (inside: string) => `<table><tr><td>a${inside}</td><td>b</td></tr></table>`;
  const [block] = blocksOf(document.read(`${table(table(table(table(''))))} end`, false));
  const nodes = document.nodesOf(block!);
  const count = (some: readonly DocumentNode[], tag: string): number =>
    some.reduce(
      (sum, node) =>
        sum +
        (node.type === 'element' && node.tag === tag ? 1 : 0) +
        ('children' in node ? count(node.children, tag) : 0),
      0,
    );
  expect([count(nodes, 'table'), count(nodes, 'td')]).toEqual([2, 4]);
  expect(textOf(nodes).replaceAll(/\s+/g, ' ')).toBe('aa a a b bbb end');
});

it('keeps the grid of a table behind tables in each other that are never closed', () => {
  const document = new MarkdownDocument();
  const source = `<div>${'<table><tr><td>a'.repeat(3)}</div><table><tr><td>b</td><td>c</td></tr></table>`;
  const [block] = blocksOf(document.read(source, false));
  const last = document.nodesOf(block!).at(-1);
  expect(last).toMatchObject({ type: 'element', tag: 'table' });
  expect(
    [...walk([last!])].filter((node) => node.type === 'element' && node.tag === 'td'),
  ).toHaveLength(2);
});

it('reads the end of a text in a time that follows from its length', () => {
  const calls = vi.spyOn(String.prototype, 'slice');
  for (const part of ['](a', '<b ', '[a](b ', '<b c="', '![', '[a](<', '<b c=d ']) {
    settle(part.repeat(20_000), 'paragraph');
  }

  expect(calls.mock.calls.length).toBeLessThan(2_000_000);
  calls.mockRestore();
});

it('holds back the end of a note', () => {
  expect(settle('[^1]: a [link](https://exa', 'note')).toBe('[^1]: a link');
  expect(settle('[^1]: a **bo', 'note')).toBe('[^1]: a **bo**');
  expect(settle('[^1]', 'note')).toBe('[^1]');
});
