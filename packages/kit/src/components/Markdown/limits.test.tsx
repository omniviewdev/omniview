import { readdirSync, readFileSync } from 'node:fs';
import { act, cleanup, render } from '@testing-library/react';
import { fromMarkdown } from 'mdast-util-from-markdown';
import type * as Parser from 'mdast-util-from-markdown';
import { expect, it, vi } from 'vitest';
import { LinkProvider, type LinkHandler } from '../Link';
import { MarkdownDocument } from './engine/document';
import { LONGEST, marksIn, MOST_MARKS } from './engine/limits';
import { Markdown } from './Markdown';
import { PAIRS, SHAPES } from './shapes.fixture';
import './MarkdownContent';
import './highlight/scan';

vi.mock('mdast-util-from-markdown', async (load) => {
  const parser = await load<typeof Parser>();
  return { ...parser, fromMarkdown: vi.fn(parser.fromMarkdown) };
});

const PIECES = [
  'a ',
  '*a* ',
  '[a](//b.c) ',
  '`a` ',
  '<b>a',
  '1=',
  '\n',
  '> - ',
  '|',
  '&amp;',
  '- ```\n',
  '      a\n\n',
];
const SIZE = 3000;
const texts = [
  ...Object.entries(SHAPES).flatMap(([shape, of]) =>
    PIECES.map((piece) => [`${shape} of ${JSON.stringify(piece)}`, of(piece, SIZE)] as const),
  ),
  ...Object.entries(PAIRS).map(([shape, of]) => [shape, of(SIZE)] as const),
  // Large enough to be cut in parts and units.
  ...Object.entries(PAIRS).map(([shape, of]) => [`more ${shape}`, of(6 * SIZE)] as const),
];
const leaving: LinkHandler = {
  hrefOf: () => '#',
  onOpen: () => undefined,
  external: async () => Promise.resolve({ ok: true }),
};

it('hands no text to the parser that is past the limits, and draws no more than twice what was expected', async () => {
  const wrong: string[] = [];
  for (const [name, source] of texts) {
    const { elements } = new MarkdownDocument().read(source, false);
    vi.mocked(fromMarkdown).mockClear();
    const { container } = render(
      <LinkProvider handler={leaving}>
        <Markdown baseUrl="https://a.test/" source={source} />
      </LinkProvider>,
    );
    await act(async () => vi.dynamicImportSettled());
    const drawn = container.querySelectorAll('*').length;
    if (drawn > elements * 2 + 20) {
      wrong.push(`${name}: expected ${elements}, drew ${drawn}`);
    }

    let read = 0;
    for (const [text] of vi.mocked(fromMarkdown).mock.calls) {
      const size = String(text).length;
      const marks = marksIn(String(text));
      read += size;
      if (size > LONGEST || marks > MOST_MARKS) {
        wrong.push(`${name}: parsed ${size} characters with ${marks} marks`);
      }
    }

    if (read > source.length * 8 + LONGEST) {
      wrong.push(`${name}: parsed ${read} characters for ${source.length}`);
    }

    cleanup();
  }

  expect(wrong).toEqual([]);
}, 60_000);

it('hands text to the parser in one place', () => {
  const users = readdirSync(import.meta.dirname, { recursive: true, encoding: 'utf8' }).filter(
    (file) =>
      /\.tsx?$/.test(file) &&
      !file.includes('.test.') &&
      /from '(?:micromark|mdast-util)/.test(readFileSync(`${import.meta.dirname}/${file}`, 'utf8')),
  );
  expect(users).toEqual(['engine/parser.ts']);
});
