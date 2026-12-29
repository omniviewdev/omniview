import { act, cleanup, render } from '@testing-library/react';
import { fromMarkdown } from 'mdast-util-from-markdown';
import type * as Parser from 'mdast-util-from-markdown';
import { afterEach, expect, it, vi } from 'vitest';
import type * as Limits from './engine/limits';
import { MOST_TIMES, SPARE } from './engine/limits';
import { DocumentParser } from './engine/parser';
import { Markdown } from './Markdown';
import './MarkdownContent';

vi.mock('mdast-util-from-markdown', async (load) => {
  const parser = await load<typeof Parser>();
  return { ...parser, fromMarkdown: vi.fn(parser.fromMarkdown) };
});
// The guess says that nothing is drawn, and little is allowed.
vi.mock('./engine/elements', () => ({ elementsOf: () => 0 }));
vi.mock('./engine/limits', async (load) => ({
  ...(await load<typeof Limits>()),
  MOST_ELEMENTS: 1000,
  MOST_IN_SLICE: 200,
}));

afterEach(cleanup);

it('counts what is really drawn, and stops to mount a document that has more of it than was guessed', async () => {
  const paragraph = '*a* '.repeat(20);
  const { container, rerender } = render(<Markdown source={`${paragraph}\n\n`.repeat(400)} />);
  await act(async () => vi.dynamicImportSettled());
  expect(container.querySelector('[data-ov-windowed]')).not.toBeNull();
  expect(container.querySelectorAll('em').length).toBeLessThan(1500);
  // Another text is counted anew, and is mounted whole in a few steps.
  const short = `${paragraph}\n\n`.repeat(40);
  rerender(<Markdown source={short} />);
  await act(async () => vi.dynamicImportSettled());
  expect(container.querySelector('[data-ov-windowed]')).toBeNull();
  expect(container.querySelectorAll('em')).toHaveLength(800);
  rerender(<Markdown streaming source={short + `${paragraph}\n\n`.repeat(20)} />);
  await act(async () => vi.dynamicImportSettled());
  expect(container.querySelector('[data-ov-windowed]')).not.toBeNull();
});

it('parses no more than some times the length of a text, whatever is repeated with its parts', () => {
  const head = `|${'a'.repeat(4000)}|\n|-|\n`;
  const units = Array.from({ length: 800 }, () => ({
    kind: 'table' as const,
    text: `${head}b\n`,
    names: [],
    own: 2,
  }));
  const parser = new DocumentParser();
  const parsedOf = () => {
    vi.mocked(fromMarkdown).mockClear();
    const nodes = parser.parse(units);
    expect(nodes).toHaveLength(units.length);
    expect(JSON.stringify(nodes.at(-1))).toContain('b');
    return vi.mocked(fromMarkdown).mock.calls.reduce((sum, [text]) => sum + String(text).length, 0);
  };

  const first = parsedOf();
  expect(first).toBeGreaterThan(SPARE / 2);
  expect(first).toBeLessThan(SPARE + units.length * 2 * MOST_TIMES);
  expect(parsedOf()).toBeLessThan(units.length * 2 * MOST_TIMES + SPARE - first + 1);
  parser.renew();
  expect(parsedOf()).toBe(first);
});
